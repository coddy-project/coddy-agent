// Package extensions stores operator-uploaded UI bundles. It never executes code.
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
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const MaxArchive = 8 << 20
const maxExpanded = 16 << 20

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
}

var locks sync.Map

type Manifest struct {
	API              int      `json:"api"`
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Description      string   `json:"description,omitempty"`
	Permissions      []string `json:"permissions,omitempty"`
	RequiredFeatures []string `json:"required_features,omitempty"`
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

type Store struct{ dir string }

type parsed struct {
	digest string
	bundle *bundle
}

// One derived bundle per installed id, keyed by the folder it lives in. The
// store is built per request, so the cache sits out here rather than on it:
// without it List, Asset and CheckEnabled each re-read and re-expand the whole
// ZIP, and the UI polls List every 15 seconds and on every window focus. The
// entry records the digest it was parsed from, so bytes that changed always
// miss and replace it - the check against the record's own digest is repeated
// either way. At most one bundle per id is held, and Remove drops it.
var parsedBundles sync.Map // dir + "\x00" + id -> *parsed

func NewStore(home string) *Store { return &Store{dir: filepath.Join(home, "extensions")} }

func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func validID(id string) bool    { return len(id) <= 32 && idPattern.MatchString(id) }
func validPath(name string) bool {
	return name != "." && name != ".." && !strings.HasPrefix(name, "/") && path.Clean(name) == name && !strings.HasPrefix(name, "../") && filePattern.MatchString(name)
}

func parse(data []byte) (*bundle, error) {
	bad := func(msg string) (*bundle, error) { return nil, fmt.Errorf("%w: %s", ErrInvalid, msg) }
	if len(data) > MaxArchive {
		return bad("ZIP exceeds 8 MiB")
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
			return bad("expanded ZIP exceeds 16 MiB")
		}
		b.files[name] = body
	}
	var m Manifest
	if err := json.Unmarshal(b.files["manifest.json"], &m); err != nil {
		return bad("manifest.json is missing or invalid")
	}
	if m.API > 2 {
		return bad(fmt.Sprintf("extension api %d is not supported; this Coddy supports api 1 and 2", m.API))
	}
	if (m.API != 1 && m.API != 2) || !validID(m.ID) || strings.TrimSpace(m.Name) == "" || len(m.Name) > 120 || strings.TrimSpace(m.Version) == "" || len(m.Version) > 64 || len(m.Description) > 2000 {
		return bad("expected api 1 or 2, an id (up to 32 lowercase letters, digits and hyphens), name and version")
	}
	if len(m.Permissions) > 32 {
		return bad("too many permissions")
	}
	for _, scope := range m.Permissions {
		if len(scope) > 64 || !scopePattern.MatchString(scope) {
			return bad("permissions must be dotted lowercase scope names")
		}
		if !knownScopes[scope] {
			return bad("permissions must name known scopes")
		}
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
	if m.API == 2 {
		if err := validateV2(b); err != nil {
			return nil, err
		}
	}
	entryBody := b.files[m.UI.Entry]
	if len(entryBody) == 0 && m.Backend.Entry != "" {
		entryBody = b.files[m.Backend.Entry]
	}
	b.entry = Entry{Manifest: m, SHA256: b.SHA256, EntrySHA256: digest(entryBody)}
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

// errNoStore answers a read of an extensions store whose folder is gone.
var errNoStore = errors.New("no extensions store")

// readRoot runs a read against the store folder and never changes it. Unlike
// withRoot it takes no file lock and creates neither the folder nor its lock:
// a read of a home with no extensions leaves the home as it is, and a read that
// arrives while a home is being removed cannot put `extensions/.lock` back
// into it (which is what made t.TempDir() cleanups fail with "directory not
// empty"). The in-process mutex still orders the read against this process's
// mutations, whose writes land by rename, so a read sees a whole file.
func (s *Store) readRoot(fn func(*os.Root) error) error {
	if s.dir == "" {
		return errNoStore
	}
	v, _ := locks.LoadOrStore(s.dir, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errNoStore
		}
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
	if b.entry.ID != id || b.SHA256 != r.SHA256 {
		return nil, ErrUnavailable
	}
	if !cached {
		parsedBundles.Store(key, &parsed{digest: sum, bundle: b})
	}
	out := *b
	out.Enabled = r.Enabled
	out.entry.Enabled = r.Enabled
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

func (s *Store) List() ([]Entry, error) {
	out := []Entry{}
	err := s.readRoot(func(root *os.Root) error {
		f, err := root.Open(".")
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		names, err := f.Readdirnames(-1)
		if err != nil {
			return err
		}
		sort.Strings(names)
		for _, name := range names {
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			// One unreadable record - a stray or hand-edited file in the operator's
			// extension folder - must not take the whole catalog down: the bundles
			// that still read stay listed, and Remove still reaches the bad file by id.
			b, err := s.read(root, strings.TrimSuffix(name, ".json"))
			if err != nil {
				continue
			}
			out = append(out, b.entry)
		}
		return nil
	})
	// A home that has no extensions folder holds no extensions; that is the
	// catalog, not a failure of the read.
	if errors.Is(err, errNoStore) {
		return out, nil
	}
	return out, err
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
		b.Enabled = enabled
		b.entry.Enabled = enabled
		out = b.entry
		return write(root, id, b.record)
	})
	return out, err
}

func (s *Store) Remove(id string) error {
	if !validID(id) {
		return ErrInvalid
	}
	return s.withRoot(func(root *os.Root) error {
		err := root.Remove(id + ".json")
		parsedBundles.Delete(s.dir + "\x00" + id)
		return err
	})
}

// CheckEnabled authorizes a server-side operation for one approved bundle.
func (s *Store) CheckEnabled(id, sha string) error {
	err := s.readRoot(func(root *os.Root) error {
		b, err := s.read(root, id)
		if err != nil {
			return err
		}
		if !b.Enabled || sha != b.SHA256 {
			return ErrUnavailable
		}
		return nil
	})
	if errors.Is(err, errNoStore) {
		return ErrUnavailable
	}
	return err
}

// Asset returns bytes from the exact approved bundle, without extracting it.
func (s *Store) Asset(id, sha, name string) ([]byte, error) {
	var out []byte
	err := s.readRoot(func(root *os.Root) error {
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
	if errors.Is(err, errNoStore) {
		return nil, os.ErrNotExist
	}
	return out, err
}
