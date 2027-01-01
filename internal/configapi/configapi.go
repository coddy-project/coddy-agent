// Package configapi serves the routes the settings form of the web UI reads and
// saves the configuration through - its schema, the configuration as a
// document, a dry validation and the save - for every surface that offers the
// form: the HTTP server of an agent, and a swarm relay for its own deployment
// (issue #401). The surfaces differ in what the form shows (the schema), in how
// a saved configuration is put in place, and in the credentials they report as
// set; the transaction in between is the same, and lives here once.
package configapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const decisionsCapabilitiesKey = "decisions_model_capabilities"

// Backend is one surface's configuration editor.
type Backend struct {
	// Live returns the configuration running now. Required.
	Live func() *config.Config
	// Install puts a configuration that was just written and loaded again in
	// place: the session manager's ReplaceConfig on an agent, the runtime's on
	// a relay. It runs under the process-wide config file lock. Required.
	Install func(*config.Config) error
	// Schema renders the JSON Schema the settings form is drawn from. Required.
	Schema func() ([]byte, error)
	// Decorate adjusts a document a read serves, after it is built from the live
	// configuration: the effective state of credentials the file does not
	// carry (a token given by flag or environment). Optional.
	Decorate func(dto *config.ConfigJSON)
	// Revisions remembers the configurations the reads handed out, so a save is
	// measured against what its client read. Optional: without it a save is
	// measured against the configuration live when it arrives.
	Revisions *Revisions
	// Sections limits the document to these top-level sections: a relay's own
	// settings are its deployment and its log ("swarm", "logger"), and the rest
	// of the host's configuration - a provider's key, the HTTP server - is none
	// of a relay client's business. A read serves only them (and the
	// revision); a validation or a save takes only them from the body and
	// refuses any other section, and every other section stays as the client's
	// configuration had it, so the file keeps it as written. Empty serves and
	// takes the whole document.
	Sections []string
	// Log records the failures a client is only told about in general terms.
	Log *slog.Logger
}

// Register mounts the four routes on mux.
func (b *Backend) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /coddy/config/schema", b.schemaGet)
	mux.HandleFunc("GET /coddy/config", b.configGet)
	mux.HandleFunc("POST /coddy/config/validate", b.validatePost)
	mux.HandleFunc("PUT /coddy/config", b.configPut)
}

func (b *Backend) log() *slog.Logger {
	if b.Log != nil {
		return b.Log
	}
	return slog.Default()
}

// Sentinel failures of the save, mapped to distinct HTTP replies.
var (
	errUnavailable = errors.New("coddy config unavailable")
	errParse       = errors.New("coddy config parse failed")
	errSerialize   = errors.New("coddy config serialize failed")
	errBackup      = errors.New("coddy config backup failed")
	errWrite       = errors.New("coddy config write failed")
)

func (b *Backend) schemaGet(w http.ResponseWriter, _ *http.Request) {
	data, err := b.Schema()
	if err != nil {
		b.log().Error("coddy config schema", "error", err)
		WriteError(w, http.StatusInternalServerError, "schema generation failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (b *Backend) configGet(w http.ResponseWriter, _ *http.Request) {
	c := b.Live()
	if c == nil {
		WriteError(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	dto := config.ConfigToJSONDTO(c)
	if len(b.Sections) == 0 {
		dto.DecisionsModelCapabilities = c.DecisionsCatalogCapabilities()
	}
	// The document names the configuration it was read from, and a PUT that
	// sends it back is measured against that one.
	if b.Revisions != nil {
		dto.Revision = b.Revisions.Revision(c)
	}
	if b.Decorate != nil {
		b.Decorate(dto)
	}
	var doc any = dto
	if len(b.Sections) > 0 {
		scoped, err := b.project(dto)
		if err != nil {
			b.log().Error("coddy config get project", "error", err)
			WriteError(w, http.StatusInternalServerError, "config unavailable")
			return
		}
		doc = scoped
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(doc); err != nil {
		b.log().Error("coddy config get encode", "error", err)
	}
}

// project keeps the sections the backend serves, and the revision.
func (b *Backend) project(dto *config.ConfigJSON) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(dto)
	if err != nil {
		return nil, err
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(raw, &full); err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(b.Sections)+1)
	for _, k := range append([]string{"revision"}, b.Sections...) {
		if v, ok := full[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

// scope turns a body that names only the backend's sections into the whole
// document the save path works on: those sections as sent, every other one
// as base has it. A body naming any other section is refused.
func (b *Backend) scope(body []byte, base *config.Config) ([]byte, error) {
	if len(b.Sections) == 0 {
		return body, nil
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(body, &sent); err != nil {
		return nil, err
	}
	if sent == nil {
		return nil, fmt.Errorf("the settings are a JSON object")
	}
	delete(sent, decisionsCapabilitiesKey)
	taken := map[string]bool{"revision": true}
	for _, k := range b.Sections {
		taken[k] = true
	}
	for k, v := range sent {
		if !taken[k] {
			return nil, fmt.Errorf("%q is not part of these settings; they are %s", k, strings.Join(b.Sections, ", "))
		}
		// A section sent as null (or as anything but an object) would decode
		// as its zero value - swarm with enable: false - and be written so.
		if k != "revision" && !isJSONObject(v) {
			return nil, fmt.Errorf("%q is a JSON object", k)
		}
	}
	raw, err := json.Marshal(config.ConfigToJSONDTO(base))
	if err != nil {
		return nil, err
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(raw, &full); err != nil {
		return nil, err
	}
	for k, v := range sent {
		full[k] = v
	}
	return json.Marshal(full)
}

// isJSONObject reports whether raw is a JSON object (not null, not a list).
func isJSONObject(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && t[0] == '{'
}

// served is the configuration a body's revision names, else the live one.
func (b *Backend) served(body []byte, live *config.Config) *config.Config {
	if b.Revisions == nil {
		return live
	}
	var read struct {
		Revision string `json:"revision"`
	}
	if json.Unmarshal(body, &read) == nil {
		if old := b.Revisions.Lookup(read.Revision); old != nil {
			return old
		}
	}
	return live
}

func parseSettings(body []byte, live *config.Config) (*config.Config, error) {
	candidate, err := config.ParseConfigJSONPreservingSecrets(body, live.Paths, live)
	if err != nil {
		return nil, err
	}
	return candidate, candidate.CheckProviderRoutes()
}

func (b *Backend) validatePost(w http.ResponseWriter, r *http.Request) {
	c := b.Live()
	if c == nil {
		WriteError(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "read body")
		return
	}
	body, err = b.scope(body, b.served(body, c))
	if err == nil {
		_, err = parseSettings(body, c)
	}
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

func (b *Backend) configPut(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "read body")
		return
	}
	// The whole transaction - reading the current config the secret-preserving
	// parse merges into, backup, write, reload, and installing the result - runs
	// under the process-wide config file lock shared with the agent's
	// config_commit / config_rollback tools. Anything less lets two writers
	// interleave and install runtime state that no longer matches the file.
	var cfgPath string
	txErr := config.WithConfigFileLock(func() error {
		var err error
		cfgPath, err = b.saveLocked(body)
		return err
	})
	switch {
	case errors.Is(txErr, errUnavailable):
		WriteError(w, http.StatusInternalServerError, "config unavailable")
		return
	case errors.Is(txErr, errParse):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":    false,
			"error": strings.TrimPrefix(txErr.Error(), errParse.Error()+": "),
		})
		return
	case errors.Is(txErr, errSerialize):
		WriteError(w, http.StatusInternalServerError, "serialize yaml")
		return
	case errors.Is(txErr, errBackup):
		WriteError(w, http.StatusInternalServerError, "backup failed")
		return
	case errors.Is(txErr, errWrite):
		WriteError(w, http.StatusInternalServerError, "write failed")
		return
	case txErr != nil:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":    false,
			"error": txErr.Error(),
		})
		return
	}
	b.log().Info("config updated", "path", cfgPath)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

// saveLocked writes one configuration document through the transaction a
// settings save runs under: a minimal write over the file as it is, backup,
// reload, and installing the result, with the file rolled back when the
// reload refuses it. The caller holds the process-wide config file lock.
func (b *Backend) saveLocked(body []byte) (string, error) {
	c := b.Live()
	if c == nil {
		return "", errUnavailable
	}
	paths := c.Paths
	cfgPath := paths.ConfigPath
	// What the client read: the configuration its document names by
	// revision, or the live one for a document without it (another client,
	// a script) or from further back than this process remembers. The
	// sections a scoped backend does not serve are taken from it as they
	// were, so the save below leaves them as the file has them.
	served := b.served(body, c)
	doc, err := b.scope(body, served)
	if err != nil {
		return cfgPath, fmt.Errorf("%w: %s", errParse, err.Error())
	}
	newCfg, err := parseSettings(doc, c)
	if err != nil {
		return cfgPath, fmt.Errorf("%w: %s", errParse, err.Error())
	}
	edit, err := newCfg.StageCredentials()
	var installed *config.Config
	retainCredentials := false
	defer func() {
		if retainCredentials {
			return
		}
		if cleanupErr := edit.Finish(c, installed); cleanupErr != nil {
			b.log().Warn("host credential cleanup failed", "error", cleanupErr)
		}
	}()
	if err != nil {
		return cfgPath, err
	}
	// Rendered over the file that is there, so the operator's comments, the
	// editor schema modeline and the spelling of every value the form did not
	// change survive a save from the settings screen. A value sent back as it
	// was served keeps what the file says now - not what this process made of
	// it, and not what the client was shown before another save replaced it.
	yb, err := config.MarshalConfigYAMLForEdit(newCfg, served, c, cfgPath)
	if err != nil {
		return cfgPath, errSerialize
	}
	// Parse without LoadWithPaths: loading refreshes .bak and can recover a
	// rejected candidate from that file before Install gets to see it.
	reloaded, err := config.PrepareConfigYAMLWrite(paths, yb)
	if err != nil {
		return cfgPath, err
	}
	previous, existed, readErr := snapshotConfigFile(cfgPath)
	if readErr != nil {
		return cfgPath, errBackup
	}
	backupPath := config.BackupPath(cfgPath)
	previousBackup, backupExisted, readErr := snapshotConfigFile(backupPath)
	if readErr != nil {
		return cfgPath, errBackup
	}
	if err := config.AtomicWriteConfigYAML(cfgPath, yb); err != nil {
		b.log().Error("coddy config write", "error", err)
		return cfgPath, errWrite
	}
	backupWritten := false
	if err = config.WriteBackup(cfgPath, yb); err != nil {
		b.log().Error("coddy config backup", "error", err)
		err = errBackup
	} else {
		backupWritten = true
		err = b.Install(reloaded)
	}
	if err != nil {
		rollbackErr := restoreConfigFile(cfgPath, previous, existed)
		if backupWritten {
			rollbackErr = errors.Join(rollbackErr, restoreConfigFile(backupPath, previousBackup, backupExisted))
		}
		if rollbackErr != nil {
			b.log().Error("coddy config rollback", "error", rollbackErr)
			retainCredentials = true
			return cfgPath, errors.New("config rollback failed; credentials retained")
		}
		return cfgPath, err
	}
	installed = reloaded
	return cfgPath, nil
}

func snapshotConfigFile(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("not a regular file: %s", path)
	}
	data, err := os.ReadFile(path)
	return data, true, err
}

func restoreConfigFile(path string, data []byte, existed bool) error {
	if existed {
		return config.AtomicWriteFile(path, data, 0600)
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ApplyPath writes one JSON path of the configuration document - an object
// key, an array index, or `+` to append to an array - through the same
// transaction a settings save runs under. An extension's config API stands
// on it: one minimal write, comments preserved, install and rollback.
func (b *Backend) ApplyPath(path string, value json.RawMessage) error {
	if len(path) == 0 || len(path) > 512 {
		return fmt.Errorf("%w: bad path", errParse)
	}
	segs := strings.Split(path, ".")
	if len(segs) > 32 {
		return fmt.Errorf("%w: bad path", errParse)
	}
	if len(b.Sections) > 0 && !containsString(b.Sections, segs[0]) {
		return fmt.Errorf("%w: section %s is not served here", errParse, segs[0])
	}
	return config.WithConfigFileLock(func() error {
		c := b.Live()
		if c == nil {
			return errUnavailable
		}
		raw, err := json.Marshal(config.ConfigToJSONDTO(c))
		if err != nil {
			return errSerialize
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return errParse
		}
		var val any
		if err := json.Unmarshal(value, &val); err != nil {
			return fmt.Errorf("%w: %s", errParse, err.Error())
		}
		if _, err := setPath(doc, segs, val); err != nil {
			return fmt.Errorf("%w: %s", errParse, err.Error())
		}
		body, err := json.Marshal(doc)
		if err != nil {
			return errSerialize
		}
		_, err = b.saveLocked(body)
		return err
	})
}

type NamedProvider struct {
	Name             string `json:"name"`
	Type             string `json:"type,omitempty"`
	APIKey           string `json:"api_key,omitempty"`
	APIBase          string `json:"api_base,omitempty"`
	Proxy            string `json:"proxy,omitempty"`
	TimeoutMS        *int   `json:"timeout_ms,omitempty"`
	UsageLimitsPanel *bool  `json:"usage_limits_panel,omitempty"`
}

type NamedModel struct {
	Model      string `json:"model"`
	MaxTokens  *int   `json:"max_tokens,omitempty"`
	Multimodal *bool  `json:"multimodal,omitempty"`
	Stream     *bool  `json:"stream,omitempty"`
}

// UpsertProvider updates a provider and its models by their stable names in
// one save. Existing fields that the request omits stay as they were.
func (b *Backend) UpsertProvider(provider NamedProvider, models []NamedModel) error {
	if len(b.Sections) > 0 && (!containsString(b.Sections, "providers") || !containsString(b.Sections, "models")) {
		return fmt.Errorf("%w: providers and models are not served here", errParse)
	}
	return config.WithConfigFileLock(func() error {
		c := b.Live()
		if c == nil {
			return errUnavailable
		}
		raw, err := json.Marshal(config.ConfigToJSONDTO(c))
		if err != nil {
			return errSerialize
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return errParse
		}
		providerValue, err := namedRow(provider)
		if err != nil {
			return errSerialize
		}
		doc["providers"], err = upsertNamedRow(doc["providers"], "name", providerValue)
		if err != nil {
			return fmt.Errorf("%w: %s", errParse, err.Error())
		}
		rows := doc["models"]
		for _, model := range models {
			var value map[string]any
			value, err = namedRow(model)
			if err != nil {
				return errSerialize
			}
			rows, err = upsertNamedRow(rows, "model", value)
			if err != nil {
				return fmt.Errorf("%w: %s", errParse, err.Error())
			}
		}
		doc["models"] = rows
		body, err := json.Marshal(doc)
		if err != nil {
			return errSerialize
		}
		_, err = b.saveLocked(body)
		return err
	})
}

func namedRow(value any) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, err
	}
	return row, nil
}

func upsertNamedRow(node any, key string, value map[string]any) ([]any, error) {
	name, _ := value[key].(string)
	if name == "" {
		return nil, fmt.Errorf("%s must be non-empty", key)
	}
	var rows []any
	if node != nil {
		var ok bool
		rows, ok = node.([]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a list", key)
		}
	}
	found := -1
	for i, item := range rows {
		row, _ := item.(map[string]any)
		if existing, _ := row[key].(string); existing == name {
			if found >= 0 {
				return nil, fmt.Errorf("duplicate %s %q", key, name)
			}
			found = i
		}
	}
	if found < 0 {
		if key == "name" {
			if providerType, _ := value["type"].(string); providerType == "" {
				return nil, errors.New("a new provider needs a type")
			}
		}
		return append(rows, value), nil
	}
	current, _ := rows[found].(map[string]any)
	for field, fieldValue := range value {
		current[field] = fieldValue
	}
	rows[found] = current
	return rows, nil
}

// setPath writes value at a dot path of a JSON document and returns the
// (possibly reallocated) node it addressed. A missing intermediate key
// becomes an object; `+` appends to an array; an index past the end extends
// the array with nulls. Nothing else invents structure.
func setPath(node any, segs []string, value any) (any, error) {
	if len(segs) == 0 {
		return nil, errors.New("empty path")
	}
	seg := segs[0]
	rest := segs[1:]
	switch current := node.(type) {
	case map[string]any:
		if seg == "" || seg == "+" {
			return nil, fmt.Errorf("bad path segment %q", seg)
		}
		if len(rest) == 0 {
			current[seg] = value
			return current, nil
		}
		next, ok := current[seg]
		if !ok || next == nil {
			if rest[0] == "+" {
				next = []any{}
			} else {
				next = map[string]any{}
			}
		}
		updated, err := setPath(next, rest, value)
		if err != nil {
			return nil, err
		}
		current[seg] = updated
		return current, nil
	case []any:
		if seg == "+" {
			if len(rest) != 0 {
				return nil, fmt.Errorf("%q must address the last segment", seg)
			}
			return append(current, value), nil
		}
		index, err := strconv.Atoi(seg)
		if err != nil || index < 0 {
			return nil, fmt.Errorf("bad array index %q", seg)
		}
		for len(current) <= index {
			current = append(current, nil)
		}
		if len(rest) == 0 {
			current[index] = value
			return current, nil
		}
		next := current[index]
		if next == nil {
			if rest[0] == "+" {
				next = []any{}
			} else {
				next = map[string]any{}
			}
		}
		updated, err := setPath(next, rest, value)
		if err != nil {
			return nil, err
		}
		current[index] = updated
		return current, nil
	default:
		return nil, fmt.Errorf("segment %q addresses a scalar", seg)
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// ConfigBadRequest reports a refusal the client sent a bad document for:
// a path that addresses nothing writable, or a value that is not JSON.
func ConfigBadRequest(err error) bool {
	return errors.Is(err, errParse)
}

// WriteError answers with the error document of the configuration routes:
// `{"ok": false, "error": msg}`.
func WriteError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":    false,
		"error": msg,
	})
}
