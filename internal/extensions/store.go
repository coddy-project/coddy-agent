// Package extensions stores the packages an operator uploaded and runs the
// backends of them. A UI bundle is served to the web console and is never run
// by Coddy; a WASM backend runs on wazero and reaches the host only through
// the calls its manifest was granted.
package extensions

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const MaxArchive = 32 << 20
const maxExpanded = 64 << 20

var ErrConflict = errors.New("extension already installed; remove it before installing another version")
var ErrInvalid = errors.New("invalid extension")
var ErrUnavailable = errors.New("extension unavailable or digest changed")
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
var filePattern = regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`)
var scopePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9]*)*$`)
var versionComparatorPattern = regexp.MustCompile(`^(>=|<=|>|<|=)?v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// The permission vocabulary is closed: a manifest only declares these scopes,
// and until a later phase enforces them the declaration rides along with the
// package record beside ui. `ide.actions` is reserved for the IDE bridge that
// answers host events with editor actions.
var knownScopes = map[string]bool{
	"hooks.run":             true,
	"permissions.decide":    true,
	"api.publish":           true,
	"tools.execute":         true,
	"context.submit":        true,
	"context.manage":        true,
	"ui.page":               true,
	"ui.alter":              true,
	"sessions.read":         true,
	"sessions.assets.write": true,
	"sessions.title":        true,
	"sessions.prompt":       true,
	"workspace.switch":      true,
	"events.publish":        true,
	"ide.actions":           true,
	"kv":                    true,
	"config.read":           true,
	"config.write":          true,
	"llm.complete":          true,
	"workspace.read":        true,
	"workspace.write":       true,
	"process.exec":          true,
	"net.fetch":             true,
	"channels.listen":       true,
	"schedules.run":         true,
	"events.read":           true,
	"events.content.read":   true,
	"sessions.stop":         true,
	"sessions.append":       true,
	"tools.call":            true,
	"questions.ask":         true,
	"questions.answer":      true,
	"permissions.answer":    true,
	"messages.transform":    true,
	"channels.serve":        true,
	"channels.deliver":      true,
	"channels.commands":     true,
	"blobs":                 true,
	"crypto.hmac":           true,
}

func knownScopeNames() string {
	names := make([]string, 0, len(knownScopes))
	for scope := range knownScopes {
		names = append(names, scope)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

var locks sync.Map

type Manifest struct {
	Views            *ViewsManifest `json:"views,omitempty"`
	API              int            `json:"api"`
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Version          string         `json:"version"`
	Description      string         `json:"description,omitempty"`
	Permissions      []string       `json:"permissions,omitempty"`
	RequiredFeatures []string       `json:"required_features,omitempty"`
	Engines          struct {
		Coddy string `json:"coddy,omitempty"`
	} `json:"engines,omitempty"`
	UI struct {
		Entry        string   `json:"entry"`
		Styles       []string `json:"styles,omitempty"`
		CompatStyles []string `json:"compat_styles,omitempty"`
	} `json:"ui"`
	Backend     BackendManifest       `json:"backend,omitempty"`
	Grants      GrantsManifest        `json:"grants,omitempty"`
	Contributes ContributionsManifest `json:"contributes,omitempty"`
}

type Entry struct {
	Manifest
	SHA256      string `json:"sha256"`
	EntrySHA256 string `json:"entry_sha256"`
	Enabled     bool   `json:"enabled"`
}

type record struct {
	Archive []byte `json:"archive"`
	SHA256  string `json:"sha256"`
	Enabled bool   `json:"enabled"`
}

type bundle struct {
	record
	entry Entry
	files map[string][]byte
}

type Store struct {
	home, dir string
	product   *productStore
}

type productStore struct {
	dir   string
	pins  map[string]string
	order []string
	deps  map[string]map[string]string
}

var products sync.Map

// BindProduct selects a verified generation for one process and home. Keep
// channels, caches and session state in the stable home across upgrades.
func BindProduct(home, generation string, pins map[string]string, order []string, deps map[string]map[string]string) func() {
	key := filepath.Clean(home)
	p := &productStore{filepath.Join(generation, "extensions"), pins, order, deps}
	products.Store(key, p)
	return func() { products.CompareAndDelete(key, p) }
}

type parsed struct {
	digest string
	bundle *bundle
	info   os.FileInfo
	entry  Entry
}

// One verified bundle and its last known file identity per installed id. The
// archive digest keeps parsing cheap when only the enabled flag changes; an
// unchanged record identity also avoids decoding the archive on host calls.
var parsedBundles sync.Map // dir + "\x00" + id -> *parsed

func NewStore(home string) *Store {
	s := &Store{home: home, dir: filepath.Join(home, "extensions")}
	if v, ok := products.Load(filepath.Clean(home)); ok {
		s.product = v.(*productStore)
		s.dir = s.product.dir
	}
	return s
}

func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func validID(id string) bool    { return len(id) <= 32 && idPattern.MatchString(id) }
func validPath(name string) bool {
	return name != "." && name != ".." && !strings.HasPrefix(name, "/") && path.Clean(name) == name && !strings.HasPrefix(name, "../") && filePattern.MatchString(name)
}

func parse(data []byte) (*bundle, error) {
	bad := func(msg string) (*bundle, error) { return nil, fmt.Errorf("%w: %s", ErrInvalid, msg) }
	if len(data) > MaxArchive {
		return bad("ZIP exceeds 32 MiB")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return bad("expected a ZIP archive")
	}
	if len(z.File) > 128 {
		return bad("too many files")
	}
	b := &bundle{record: record{Archive: data, SHA256: digest(data)}, files: map[string][]byte{}}
	seen := map[string]bool{}
	total := 0
	for _, f := range z.File {
		name := f.Name
		if f.FileInfo().IsDir() {
			name = strings.TrimSuffix(name, "/")
		}
		if !validPath(name) || seen[strings.ToLower(name)] || f.Mode()&os.ModeSymlink != 0 {
			return bad("unsafe or duplicate file path")
		}
		seen[strings.ToLower(name)] = true
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > maxExpanded {
			return bad("unsupported file or file too large")
		}
		r, err := f.Open()
		if err != nil {
			return bad("cannot read ZIP entry")
		}
		body, readErr := io.ReadAll(io.LimitReader(r, int64(maxExpanded-total+1)))
		closeErr := r.Close()
		if readErr != nil || closeErr != nil {
			return bad("damaged ZIP entry")
		}
		total += len(body)
		if total > maxExpanded {
			return bad("expanded ZIP exceeds 64 MiB")
		}
		b.files[name] = body
	}
	// A future API may change the types of fields this host already knows.
	// Identify it before trying to decode those fields with today's schema.
	var header struct {
		API int `json:"api"`
	}
	if err := json.Unmarshal(b.files["manifest.json"], &header); err != nil {
		return bad("manifest.json is missing or invalid")
	}
	if header.API > LatestAPI {
		return bad(fmt.Sprintf("extension api %d is not supported; this Coddy supports api 1 to %d", header.API, LatestAPI))
	}
	var m Manifest
	if err := json.Unmarshal(b.files["manifest.json"], &m); err != nil {
		return bad("manifest.json is missing or invalid")
	}
	if !supportedAPI(m.API) || !validID(m.ID) || strings.TrimSpace(m.Name) == "" || len(m.Name) > 120 || strings.TrimSpace(m.Version) == "" || len(m.Version) > 64 || len(m.Description) > 2000 {
		return bad(fmt.Sprintf("expected api 1 to %d, an id (up to 32 lowercase letters, digits and hyphens), name and version", LatestAPI))
	}
	if len(m.Permissions) > 32 {
		return bad("too many permissions")
	}
	for _, scope := range m.Permissions {
		if len(scope) > 64 || !scopePattern.MatchString(scope) {
			return bad("permissions must be dotted lowercase scope names")
		}
		if !knownScopes[scope] {
			return bad(fmt.Sprintf("permission %q is not a known scope; allowed scopes: %s", scope, knownScopeNames()))
		}
		if m.API < 3 && v3Scopes[scope] {
			return bad(fmt.Sprintf("permission %s requires api 3", scope))
		}
	}
	// backend.net and backend.secret_env are what API 3 added, and a package
	// that carries them was written for it.
	if m.API < 3 && (m.Backend.Net != nil || len(m.Backend.SecretEnv) > 0) {
		return bad("backend.net and backend.secret_env require api 3")
	}
	if len(m.RequiredFeatures) > 32 {
		return bad("too many required features")
	}
	for _, feature := range m.RequiredFeatures {
		if len(feature) > 64 || !scopePattern.MatchString(feature) {
			return bad("required_features must be dotted lowercase names")
		}
	}
	var rawManifest map[string]json.RawMessage
	if err := json.Unmarshal(b.files["manifest.json"], &rawManifest); err != nil {
		return bad("manifest.json is missing or invalid")
	}
	// Do not treat a misspelled surface restriction as an opt-in to both clients.
	if raw, ok := rawManifest["views"]; ok {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		var views *ViewsManifest
		if err := decoder.Decode(&views); err != nil || views == nil {
			return bad("invalid views manifest or unknown field")
		}
	}
	if raw, ok := rawManifest["engines"]; ok {
		var engines map[string]json.RawMessage
		if err := json.Unmarshal(raw, &engines); err != nil {
			return bad("engines must be an object")
		}
		for name := range engines {
			if name != "coddy" {
				return bad("engines accepts only coddy")
			}
		}
	}
	if m.Engines.Coddy != "" {
		if strings.TrimSpace(m.Engines.Coddy) == "" {
			return bad("engines.coddy must contain semver comparisons")
		}
		if len(m.Engines.Coddy) > 128 {
			return bad("engines.coddy range is too long")
		}
		for _, term := range strings.Fields(m.Engines.Coddy) {
			if !versionComparatorPattern.MatchString(term) {
				return bad("engines.coddy must contain semver comparisons")
			}
		}
	}
	if (m.API == 1 || m.UI.Entry != "") && (!validPath(m.UI.Entry) || !strings.HasSuffix(m.UI.Entry, ".js") || len(b.files[m.UI.Entry]) == 0) {
		return bad("ui.entry must name a nonempty .js file")
	}
	for _, style := range m.UI.Styles {
		if !validPath(style) || !strings.HasSuffix(style, ".css") || b.files[style] == nil {
			return bad("ui.styles must name CSS files in the archive")
		}
	}
	for _, style := range m.UI.CompatStyles {
		if !validPath(style) || !strings.HasSuffix(style, ".css") || b.files[style] == nil {
			return bad("ui.compat_styles must name CSS files in the archive")
		}
	}
	b.entry.Manifest = m
	if err := validateV5(b); err != nil {
		return nil, err
	}
	if err := validateV4(m); err != nil {
		return nil, err
	}
	if m.API >= 2 {
		if err := validateV2(b); err != nil {
			return nil, err
		}
	}
	if m.API >= 3 {
		if err := validateV3(b); err != nil {
			return nil, err
		}
	}
	entryBody := b.files[m.UI.Entry]
	if len(entryBody) == 0 && m.Views != nil {
		entryBody = b.files[m.Views.Entry]
	}
	if len(entryBody) == 0 && m.Backend.Entry != "" {
		entryBody = b.files[m.Backend.Entry]
	}
	b.entry = Entry{Manifest: b.entry.Manifest, SHA256: b.SHA256, EntrySHA256: digest(entryBody)}
	return b, nil
}

// withRoot serializes mutations across requests and processes. Rooted file
// operations keep archive data and state inside the operator's extension folder.
func (s *Store) withRoot(fn func(*os.Root) error) error {
	v, _ := locks.LoadOrStore(s.dir, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	unlock, err := platform.LockFile(filepath.Join(s.dir, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return fn(root)
}

func (s *Store) read(root *os.Root, id string) (*bundle, error) {
	if !validID(id) {
		return nil, ErrInvalid
	}
	f, err := root.Open(id + ".json")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 2*MaxArchive {
		return nil, ErrInvalid
	}
	var r record
	if err := json.NewDecoder(io.LimitReader(f, 2*MaxArchive+1)).Decode(&r); err != nil {
		return nil, err
	}
	key := s.dir + "\x00" + id
	sum := digest(r.Archive)
	var b *bundle
	cached := false
	if v, ok := parsedBundles.Load(key); ok && v.(*parsed).digest == sum {
		b = v.(*parsed).bundle
		cached = true
	}
	if !cached {
		if b, err = parse(r.Archive); err != nil {
			return nil, err
		}
	}
	if b.entry.ID != id || b.SHA256 != r.SHA256 || (s.product != nil && s.product.pins[id] != "" && s.product.pins[id] != r.SHA256) {
		return nil, ErrUnavailable
	}
	out := *b
	out.Enabled = r.Enabled
	out.entry.Enabled = r.Enabled
	parsedBundles.Store(key, &parsed{digest: sum, bundle: b, info: info, entry: out.entry})
	return &out, nil
}

func write(root *os.Root, id string, r record) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// The shared lock protects the staging name. A partial write never replaces
	// the installed bundle, including on Windows where Rename replaces a file.
	temp := id + ".tmp"
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		if err = root.Remove(temp); err != nil {
			return err
		}
		f, err = root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temp) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(temp, id+".json")
}

func (s *Store) List() ([]Entry, error) { return s.list(false) }

// ViewEntries uses the same atomic record identity check as CheckEnabled.
// Polling panels must not decode every installed ZIP on each refresh.
func (s *Store) ViewEntries() ([]Entry, error) { return s.list(true) }

func (s *Store) list(viewsOnly bool) ([]Entry, error) {
	out := []Entry{}
	// Listing is a read-only operation. Record writes replace complete JSON
	// files atomically, so a reader needs neither a lock file nor a newly
	// created extension directory when no packages are installed.
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	if s.product != nil {
		ordered := make([]string, 0, len(names))
		for _, id := range s.product.order {
			ordered = append(ordered, id+".json")
		}
		for _, name := range names {
			if s.product.pins[strings.TrimSuffix(name, ".json")] == "" {
				ordered = append(ordered, name)
			}
		}
		names = ordered
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		// One unreadable record - a stray or hand-edited file in the operator's
		// extension folder - must not take the whole catalog down: the bundles
		// that still read stay listed, and Remove still reaches the bad file by id.
		if viewsOnly {
			e, err := s.verifiedEntry(strings.TrimSuffix(name, ".json"))
			if err == nil {
				out = append(out, e)
			}
			continue
		}
		b, err := s.read(root, strings.TrimSuffix(name, ".json"))
		if err != nil {
			continue
		}
		out = append(out, b.entry)
	}
	return out, nil
}

func (s *Store) Install(data []byte) (Entry, error) {
	b, err := parse(data)
	if err != nil {
		return Entry{}, err
	}
	err = s.withRoot(func(root *os.Root) error {
		_, err := root.Lstat(b.entry.ID + ".json")
		if err == nil {
			return ErrConflict
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return write(root, b.entry.ID, b.record)
	})
	return b.entry, err
}

func (s *Store) SetEnabled(id, sha string, enabled bool) (Entry, error) {
	var out Entry
	err := s.withRoot(func(root *os.Root) error {
		b, err := s.read(root, id)
		if err != nil {
			return err
		}
		if b.SHA256 != sha {
			return ErrUnavailable
		}
		if s.product != nil && s.product.pins[id] != "" {
			for owner, deps := range s.product.deps {
				if enabled && owner == id {
					for dep := range deps {
						if _, err := s.readEnabled(root, dep, s.product.pins[dep]); err != nil {
							return fmt.Errorf("%w: %s requires %s", ErrConflict, id, dep)
						}
					}
				}
				if _, uses := deps[id]; !enabled && uses {
					if _, err := s.readEnabled(root, owner, s.product.pins[owner]); err == nil {
						return fmt.Errorf("%w: disable %s before %s", ErrConflict, owner, id)
					}
				}
			}
		}
		b.Enabled = enabled
		b.entry.Enabled = enabled
		out = b.entry
		if err := write(root, id, b.record); err != nil {
			return err
		}
		if !enabled {
			s.revokeRunning(id)
		}
		return nil
	})
	return out, err
}

func (s *Store) Remove(id string) error {
	if s.product != nil && s.product.pins[id] != "" {
		return fmt.Errorf("%w: disable a bundled extension or update the product", ErrConflict)
	}
	if !validID(id) {
		return ErrInvalid
	}
	return s.withRoot(func(root *os.Root) error {
		if err := root.Remove(id + ".json"); err != nil {
			return err
		}
		parsedBundles.Delete(s.dir + "\x00" + id)
		s.revokeRunning(id)
		return nil
	})
}

type extensionRunKey struct{ dir, id string }

// revokeRunning runs under the store mutation lock, so a new service or
// channel registration cannot pass admission before the revocation finishes.
func (s *Store) revokeRunning(id string) {
	if value, ok := hostGenerations.LoadAndDelete(extensionRunKey{s.dir, id}); ok {
		value.(*atomic.Bool).Store(true)
	}
	s.stopServices(id)
	if broker, ok := channelHostBrokers.Load(s.home); ok {
		broker.(*ChannelHostBroker).revoke(id)
	}
}

// CheckEnabled authorizes a server-side operation for one approved bundle.
func (s *Store) CheckEnabled(id, sha string) error {
	_, err := s.enabledEntry(id, sha)
	return err
}

func (s *Store) enabledEntry(id, sha string) (Entry, error) {
	entry, err := s.verifiedEntry(id)
	if err != nil {
		return Entry{}, err
	}
	return approvedEntry(entry, sha)
}

func (s *Store) verifiedEntry(id string) (Entry, error) {
	if !validID(id) {
		return Entry{}, ErrInvalid
	}
	// Atomic record replacement gives readers a complete snapshot without
	// taking the mutation lock or creating an extension directory.
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return Entry{}, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(id + ".json")
	if err != nil {
		return Entry{}, err
	}
	if !info.Mode().IsRegular() {
		return Entry{}, ErrInvalid
	}
	if value, ok := parsedBundles.Load(s.dir + "\x00" + id); ok {
		cached := value.(*parsed)
		if os.SameFile(info, cached.info) && info.Size() == cached.info.Size() && info.ModTime().Equal(cached.info.ModTime()) {
			return cached.entry, nil
		}
	}
	bundle, err := s.read(root, id)
	if err != nil {
		return Entry{}, err
	}
	return bundle.entry, nil
}

func (s *Store) readEnabled(root *os.Root, id, sha string) (Entry, error) {
	b, err := s.read(root, id)
	if err != nil {
		return Entry{}, err
	}
	return approvedEntry(b.entry, sha)
}

func approvedEntry(entry Entry, sha string) (Entry, error) {
	if !entry.Enabled || sha != entry.SHA256 {
		return Entry{}, ErrUnavailable
	}
	return entry, nil
}

// Asset returns bytes from the exact approved bundle, without extracting it.
func (s *Store) Asset(id, sha, name string) ([]byte, error) {
	data, err := s.EnabledAsset(id, sha, name)
	return data, err
}

// EnabledAsset authorizes and reads one asset in a single store pass. Backend
// invocations sit on a hot path; reading the record separately for the enabled
// check and again for the asset base64-decodes the same archived ZIP several
// times per call. The authorization itself stays exactly the same: the record
// is re-read, its enabled flag and approved digest are checked, and the bundle
// digest is verified before bytes are returned.
func (s *Store) EnabledAsset(id, sha, name string) ([]byte, error) {
	var out []byte
	err := s.withRoot(func(root *os.Root) error {
		b, err := s.read(root, id)
		if err != nil {
			return err
		}
		if !b.Enabled || sha != b.SHA256 {
			return ErrUnavailable
		}
		data, ok := b.files[name]
		if !ok || !validPath(name) {
			return os.ErrNotExist
		}
		out = data
		return nil
	})
	return out, err
}
