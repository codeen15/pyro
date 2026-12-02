package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/codeen15/pyro/pkg/engine/check"
	"github.com/codeen15/pyro/pkg/engine/model"
	"github.com/codeen15/pyro/pkg/engine/protocol"
)

var (
	ErrNotFound    = errors.New("plugin not found")
	ErrNotApproved = errors.New("plugin needs approval")
	ErrDisabled    = errors.New("plugin is disabled")
	// ErrBusy: every instance a plugin may run (limits.maxInstances) is in use.
	ErrBusy = errors.New("plugin busy")
	// ErrReloaded: the plugin was replaced or removed between looking it
	// up and calling it. Execute, Sign and Process retry once on it.
	ErrReloaded = errors.New("plugin was reloaded")
	// ErrRevoked: the source the plugin came from has withdrawn this version.
	ErrRevoked = errors.New("plugin version was revoked by its source")
	// ErrUnsignedBlocked: the policy (PYRO_PLUGIN_REQUIRE_SIGNED) allows only
	// plugins with a verified signature.
	ErrUnsignedBlocked = errors.New("unsigned plugins are blocked by policy (PYRO_PLUGIN_REQUIRE_SIGNED)")
)

// reloaded is ErrReloaded with the plugin's name.
func reloaded(name string) error {
	return fmt.Errorf("plugin %s was reloaded; try again: %w", name, ErrReloaded)
}

// DefaultTimeout bounds one plugin call.
const DefaultTimeout = 60 * time.Second

// verifyTimeout bounds an install's check of a module: starting it (for a
// JS plugin, loading its script) and describe. A var so tests can shorten it.
var verifyTimeout = 30 * time.Second

// Info describes an installed plugin.
type Info struct {
	Manifest
	Enabled  bool `json:"enabled"`
	Approved bool `json:"approved"`
	// Config holds the saved settings. (The manifest's "config" holds the
	// field definitions, so this is "settings" in JSON.)
	Config map[string]string `json:"settings,omitempty"`
	Ready  bool              `json:"ready"`
	Error  string            `json:"error,omitempty"`
	// Provenance says where the plugin came from and who signed it (zero
	// for plugins installed from a folder or file).
	Provenance Provenance `json:"provenance"`
	// Revoked is set when the plugin's source has withdrawn this version;
	// the plugin does not run until it is updated or removed.
	Revoked *Revocation `json:"revoked,omitempty"`
	// Blocked: the plugin is unsigned and the policy allows only signed
	// plugins, so it does not run.
	Blocked bool `json:"blocked,omitempty"`
}

type loaded struct {
	man  *Manifest
	dir  string
	pool *pool
	err  error
	fp   fingerprint
}

// Manager owns installed plugins under one directory (~/.pyro/plugins).
// Safe for concurrent use.
type Manager struct {
	dir string
	// cacheDir overrides the compilation cache folder ("" = <dir>/cache).
	cacheDir string
	mu       sync.Mutex
	// hosts holds one runtime per distinct memory limit (MB); all share
	// the compilation cache in <dir>/cache.
	hosts map[int]*host
	st    state
	byNm  map[string]*loaded
	// closed: Close ran; no new runtimes are made.
	closed bool
	// precompile: Precompile ran; Reload precompiles the JS runtime for
	// JS plugins it finds.
	precompile bool
	// requireSigned: only plugins with a verified signature install and run.
	requireSigned bool

	subMu   sync.Mutex
	subs    map[int]func()
	nextSub int
}

// Open loads installed plugins from dir; modules compile on first use
// (long-lived processes call Precompile to compile the JS runtime early).
func Open(dir string) (*Manager, error) { return OpenWithCache(dir, "") }

// OpenWithCache is Open with the compilation cache kept in cacheDir instead
// of <dir>/cache (empty means the default). Throwaway managers, like the one
// behind `pyro plugin test`, use it to reuse the real plugins folder's cache.
func OpenWithCache(dir, cacheDir string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, cacheDir: cacheDir, byNm: map[string]*loaded{}, st: state{Plugins: map[string]*pluginState{}}}
	st, err := readState(dir)
	if err != nil {
		return nil, err
	}
	found, err := scan(dir)
	if err != nil {
		return nil, err
	}
	m.st, m.byNm = st, found
	m.saveMigration(migrateApprovals(&m.st, memIn(found)))
	return m, nil
}

func (m *Manager) Dir() string { return m.dir }

// SetRequireSigned turns the signed-only policy on or off: when on, only
// plugins whose signature was verified against a configured source install
// and run; others stay listed but blocked.
func (m *Manager) SetRequireSigned(on bool) {
	m.mu.Lock()
	m.requireSigned = on
	m.mu.Unlock()
	m.notify()
}

// RequireSigned reports whether the signed-only policy is on.
func (m *Manager) RequireSigned() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requireSigned
}

// RequireSignedFromEnv reads PYRO_PLUGIN_REQUIRE_SIGNED (1, true, yes or on).
func RequireSignedFromEnv(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv("PYRO_PLUGIN_REQUIRE_SIGNED"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (m *Manager) info(l *loaded) Info {
	ps := m.st.Plugins[l.man.Name]
	in := Info{Manifest: *l.man}
	if ps != nil {
		in.Enabled = ps.Enabled
		in.Approved = ps.Approved != nil && ps.Approved.Equal(l.man.Capabilities) && ps.approvedMem() == l.man.Limits.MemoryMB
		in.Config = ps.Config
		if ps.Provenance != nil {
			in.Provenance = *ps.Provenance
		}
		if r := ps.Revoked; r != nil && r.Version == l.man.Version {
			in.Revoked = &Revocation{Name: l.man.Name, Version: r.Version, Reason: r.Reason}
		}
	}
	in.Blocked = m.requireSigned && !in.Provenance.Verified
	if l.err != nil {
		in.Error = l.err.Error()
	}
	in.Ready = in.Enabled && in.Approved && l.err == nil && in.Revoked == nil && !in.Blocked
	return in
}

// List returns installed plugins sorted by name.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.byNm))
	for _, l := range m.byNm {
		out = append(out, m.info(l))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns one plugin's info.
func (m *Manager) Get(name string) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.byNm[name]
	if l == nil {
		return Info{}, ErrNotFound
	}
	return m.info(l), nil
}

// InstallOptions tune an install.
type InstallOptions struct {
	// Approve approves the plugin's capabilities and memory limit.
	Approve bool
	// Provenance records where the archive came from and who signed it
	// (zero = unsigned).
	Provenance Provenance
	// Expect, when set, is the name and version the archive's signature
	// vouches for; an archive whose manifest says otherwise is refused.
	Expect *Note
	// Replace confirms an install that changes the signer of a plugin whose
	// installed copy was verified (see SignerChangedError).
	Replace bool
	// Downgrade confirms an install of an older version than the one
	// installed (see DowngradeError).
	Downgrade bool
}

// DowngradeError: the install would replace a plugin with an older version.
type DowngradeError struct{ Name, From, To string }

func (e *DowngradeError) Error() string {
	return fmt.Sprintf("%s %s is installed; %s is older", e.Name, e.From, e.To)
}

// SignerChangedError: the install would replace a verified plugin with one
// signed by someone else (or by no one). From and To are display labels.
type SignerChangedError struct{ Name, From, To string }

func (e *SignerChangedError) Error() string {
	return fmt.Sprintf("%s is installed %s; this one is %s", e.Name, e.From, e.To)
}

// SignerLabel is how p is shown to users: "Approved by Pyro", "Signed by
// <signer>" or "Unsigned".
func SignerLabel(p Provenance) string {
	switch {
	case p.Verified && p.Signer == "Pyro":
		return "Approved by Pyro"
	case p.Verified:
		return "Signed by " + p.Signer
	}
	return "Unsigned"
}

// InstallDir installs (or upgrades) a plugin from a directory holding its
// manifest and module. It is enabled but not usable until approved, unless
// approve is true or the capabilities are unchanged from an earlier approval.
func (m *Manager) InstallDir(src string, approve bool) (Info, error) {
	return m.InstallDirWith(src, InstallOptions{Approve: approve})
}

// InstallDirWith is InstallDir with options.
func (m *Manager) InstallDirWith(src string, o InstallOptions) (Info, error) {
	data, err := os.ReadFile(filepath.Join(src, ManifestFile))
	if err != nil {
		return Info{}, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	man, err := ParseManifest(data)
	if err != nil {
		return Info{}, err
	}
	module, err := os.ReadFile(filepath.Join(src, man.Module))
	if err != nil {
		return Info{}, fmt.Errorf("module %s: %w", man.Module, err)
	}
	return m.install(man, data, module, o)
}

// InstallArchive installs a plugin from a zip archive (.zip or
// .pyro-plugin) containing pyro-plugin.yaml and the module.
func (m *Manager) InstallArchive(archive []byte, approve bool) (Info, error) {
	return m.InstallArchiveWith(archive, InstallOptions{Approve: approve})
}

// InstallArchiveWith is InstallArchive with options.
func (m *Manager) InstallArchiveWith(archive []byte, o InstallOptions) (Info, error) {
	data, man, files, err := readArchive(archive)
	if err != nil {
		return Info{}, err
	}
	module, ok := files[man.Module]
	if !ok {
		return Info{}, fmt.Errorf("archive has no %s", man.Module)
	}
	return m.install(man, data, module, o)
}

// ArchiveManifest reads the manifest out of a plugin archive.
func ArchiveManifest(archive []byte) (*Manifest, error) {
	_, man, _, err := readArchive(archive)
	return man, err
}

// readArchive unpacks a plugin archive: the raw manifest, the parsed
// manifest, and the manifest and module files by base name.
func readArchive(archive []byte) (manifest []byte, man *Manifest, files map[string][]byte, err error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("not a plugin archive (zip): %w", err)
	}
	files = map[string][]byte{}
	for _, f := range zr.File {
		name := filepath.Base(f.Name) // archives may wrap files in a folder
		if f.FileInfo().IsDir() || (name != ManifestFile && !strings.HasSuffix(name, ".wasm") && !strings.HasSuffix(name, ".js")) {
			continue
		}
		if f.UncompressedSize64 > 256<<20 {
			return nil, nil, nil, fmt.Errorf("%s is larger than 256 MB", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 256<<20))
		rc.Close()
		if err != nil {
			return nil, nil, nil, err
		}
		files[name] = b
	}
	manifest, ok := files[ManifestFile]
	if !ok {
		return nil, nil, nil, fmt.Errorf("archive has no %s", ManifestFile)
	}
	man, err = ParseManifest(manifest)
	if err != nil {
		return nil, nil, nil, err
	}
	return manifest, man, files, nil
}

func (m *Manager) install(man *Manifest, manifest, module []byte, o InstallOptions) (Info, error) {
	if o.Expect != nil && (o.Expect.Name != man.Name || o.Expect.Version != man.Version) {
		return Info{}, fmt.Errorf("archive is %s %s, but its signature is for %s %s", man.Name, man.Version, o.Expect.Name, o.Expect.Version)
	}
	if man.IsJS() {
		if err := checkScript(man.Module, module); err != nil {
			return Info{}, err
		}
	} else if !bytes.HasPrefix(module, []byte("\x00asm")) {
		return Info{}, fmt.Errorf("%s is not a WebAssembly module", man.Module)
	}
	// Check the module actually provides what the manifest declares.
	if err := m.verify(man, module); err != nil {
		return Info{}, err
	}
	dest := filepath.Join(m.dir, man.Name)
	tmp, err := os.MkdirTemp(m.dir, ".install-*")
	if err != nil {
		return Info{}, err
	}
	defer os.RemoveAll(tmp)
	if err := os.WriteFile(filepath.Join(tmp, ManifestFile), manifest, 0o644); err != nil {
		return Info{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, man.Module), module, 0o644); err != nil {
		return Info{}, err
	}

	m.mu.Lock()
	info, err := m.replace(man, tmp, dest, o)
	m.mu.Unlock()
	if info.Name != "" {
		m.notify()
	}
	return info, err
}

// replace moves an unpacked plugin into place and records it. The caller
// holds m.mu. Info is empty when nothing changed on disk.
func (m *Manager) replace(man *Manifest, tmp, dest string, o InstallOptions) (Info, error) {
	if m.requireSigned && !o.Provenance.Verified {
		return Info{}, fmt.Errorf("%s: %w", man.Name, ErrUnsignedBlocked)
	}
	// An older version, or a verified plugin swapped for another signer,
	// needs the caller's say-so; checked before anything on disk changes.
	if old := m.byNm[man.Name]; old != nil && versionLess(man.Version, old.man.Version) && !o.Downgrade {
		return Info{}, &DowngradeError{Name: man.Name, From: old.man.Version, To: man.Version}
	}
	if ps := m.st.Plugins[man.Name]; ps != nil && ps.Provenance != nil {
		if p := *ps.Provenance; p.Verified && p.Signer != o.Provenance.Signer && !o.Replace {
			return Info{}, &SignerChangedError{Name: man.Name, From: SignerLabel(p), To: SignerLabel(o.Provenance)}
		}
	}
	old := m.byNm[man.Name]
	if old != nil && old.pool != nil {
		old.pool.retire() // calls in flight finish on the old code
	}
	if err := os.RemoveAll(dest); err != nil {
		if old != nil {
			m.byNm[man.Name] = old.fresh()
		}
		return Info{}, err
	}
	if err := os.Rename(tmp, dest); err != nil {
		delete(m.byNm, man.Name) // the old files are gone
		return Info{}, err
	}
	l := &loaded{man: man, dir: dest, fp: fingerprintOf(dest, man)}
	// mutate runs the legacy approval migration against the manifest the
	// user had (old), so the new one's memory limit isn't approved by it.
	err := m.mutate(func(st *state) error {
		ps := st.Plugins[man.Name]
		if ps == nil {
			ps = &pluginState{Enabled: true}
			st.Plugins[man.Name] = ps
		}
		// Approval belongs to whoever signed what was approved: any change
		// of signer (an unsigned plugin has signer "") resets it.
		oldSigner := ""
		if ps.Provenance != nil {
			oldSigner = ps.Provenance.Signer
		}
		if oldSigner != o.Provenance.Signer {
			ps.Approved, ps.ApprovedMemoryMB = nil, 0
		}
		ps.Provenance = nil
		ps.Revoked = nil
		if o.Provenance != (Provenance{}) {
			prov := o.Provenance
			ps.Provenance = &prov
		}
		if o.Approve {
			caps := man.Capabilities
			ps.Approved = &caps
			ps.ApprovedMemoryMB = man.Limits.MemoryMB
		}
		return nil
	})
	m.byNm[man.Name] = l
	return m.info(l), err
}

// verify instantiates the module once and checks describe() against the
// manifest. A JS plugin's script is loaded first, so a script that doesn't
// parse or throws fails here with the JS error.
func (m *Manager) verify(man *Manifest, module []byte) error {
	var js *pool
	if man.IsJS() {
		// The runtime's one-time compile (a minute or more on a slow
		// machine or under -race) doesn't count against verify's deadline.
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Minute)
		h, cm, err := m.compileJS(cctx, man.Limits.MemoryMB)
		ccancel()
		if err != nil {
			return err
		}
		js = jsPool(h, cm, man, module, 0)
	}
	p := js
	if p == nil {
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Minute)
		h, err := m.host(cctx, man.Limits.MemoryMB)
		if err != nil {
			ccancel()
			return err
		}
		cm, err := h.rt.CompileModule(cctx, module)
		ccancel()
		if err != nil {
			return fmt.Errorf("compiling %s: %w", man.Module, err)
		}
		p = newPool(h, cm, man.Name, 0)
	}
	defer p.retire()
	// Starting the module (for JS, loading the script) and describe get a
	// budget of their own, so a top-level infinite loop fails the install
	// quickly.
	ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
	defer cancel()
	var r struct {
		ABI      int `json:"abi"`
		Provides []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"provides"`
		Error string `json:"error"`
	}
	if err := p.call(ctx, &callState{plugin: man.Name, conns: map[int32]net.Conn{}}, map[string]string{"op": "describe"}, &r); err != nil {
		return err
	}
	if r.Error != "" {
		return fmt.Errorf("describe: %s", r.Error)
	}
	if r.ABI != ABIVersion {
		return fmt.Errorf("module speaks ABI %d, this Pyro speaks %d", r.ABI, ABIVersion)
	}
	have := map[string]bool{}
	for _, p := range r.Provides {
		have[p.Kind+":"+p.ID] = true
	}
	for _, p := range man.Provides {
		if !have[p.Kind+":"+p.ID] {
			return fmt.Errorf("the manifest declares %s %q but the module doesn't register it", p.Kind, p.ID)
		}
	}
	return nil
}

// host returns the runtime for a memory limit in MB, creating it on first use.
func (m *Manager) host(ctx context.Context, memoryMB int) (*host, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h := m.hosts[memoryMB]; h != nil {
		return h, nil
	}
	if m.closed {
		return nil, errors.New("plugins are shut down")
	}
	cacheDir := filepath.Join(m.dir, "cache")
	if m.cacheDir != "" {
		cacheDir = m.cacheDir
	}
	if testCacheDir != "" {
		cacheDir = testCacheDir
	}
	h, err := newHost(ctx, cacheDir, memoryMB)
	if err != nil {
		return nil, err
	}
	if m.hosts == nil {
		m.hosts = map[int]*host{}
	}
	m.hosts[memoryMB] = h
	return h, nil
}

// Remove uninstalls a plugin.
func (m *Manager) Remove(name string) error {
	m.mu.Lock()
	err := m.remove(name)
	m.mu.Unlock()
	if !errors.Is(err, ErrNotFound) {
		m.notify()
	}
	return err
}

func (m *Manager) remove(name string) error {
	l := m.byNm[name]
	if l == nil {
		return ErrNotFound
	}
	if l.pool != nil {
		l.pool.retire()
	}
	if err := os.RemoveAll(l.dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.byNm[name] = l.fresh()
		return err
	}
	delete(m.byNm, name)
	return m.mutate(func(st *state) error {
		delete(st.Plugins, name)
		return nil
	})
}

// fresh returns a copy of l without its (retired) pool, for a plugin that
// stays installed after its pool had to be retired.
func (l *loaded) fresh() *loaded {
	return &loaded{man: l.man, dir: l.dir, err: l.err, fp: l.fp}
}

// Approve records the plugin's current capabilities and memory limit as approved.
func (m *Manager) Approve(name string) (Info, error) {
	return m.update(name, func(l *loaded, ps *pluginState) {
		caps := l.man.Capabilities
		ps.Approved = &caps
		ps.ApprovedMemoryMB = l.man.Limits.MemoryMB
	})
}

func (m *Manager) SetEnabled(name string, enabled bool) (Info, error) {
	return m.update(name, func(_ *loaded, ps *pluginState) { ps.Enabled = enabled })
}

func (m *Manager) SetConfig(name string, cfg map[string]string) (Info, error) {
	return m.update(name, func(_ *loaded, ps *pluginState) { ps.Config = cfg })
}

func (m *Manager) update(name string, f func(*loaded, *pluginState)) (Info, error) {
	m.mu.Lock()
	info, err := m.updateLocked(name, f)
	m.mu.Unlock()
	if err == nil {
		m.notify()
	}
	return info, err
}

func (m *Manager) updateLocked(name string, f func(*loaded, *pluginState)) (Info, error) {
	l := m.byNm[name]
	if l == nil {
		return Info{}, ErrNotFound
	}
	err := m.mutate(func(st *state) error {
		ps := st.Plugins[name]
		if ps == nil {
			ps = &pluginState{Enabled: true}
			st.Plugins[name] = ps
		}
		f(l, ps)
		return nil
	})
	if err != nil {
		return Info{}, err
	}
	return m.info(l), nil
}

// find returns the ready plugin providing kind/id, compiling it on first use.
func (m *Manager) find(ctx context.Context, kind, id string) (*loaded, *pluginState, error) {
	m.mu.Lock()
	var hit *loaded
	for _, l := range m.byNm {
		for _, p := range l.man.Provides {
			if p.Kind == kind && p.ID == id {
				hit = l
			}
		}
	}
	if hit == nil {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("no installed plugin provides %s %q: %w", kind, id, ErrNotFound)
	}
	info := m.info(hit)
	ps := m.st.Plugins[hit.man.Name]
	m.mu.Unlock()
	switch {
	case hit.err != nil:
		return nil, nil, fmt.Errorf("plugin %s is broken: %v", hit.man.Name, hit.err)
	case !info.Enabled:
		return nil, nil, fmt.Errorf("plugin %s: %w", hit.man.Name, ErrDisabled)
	case info.Blocked:
		return nil, nil, fmt.Errorf("plugin %s: %w", hit.man.Name, ErrUnsignedBlocked)
	case info.Revoked != nil:
		return nil, nil, fmt.Errorf("plugin %s %s: %w (%s); update or remove it", hit.man.Name, hit.man.Version, ErrRevoked, revokedText(info))
	case !info.Approved:
		return nil, nil, fmt.Errorf("plugin %s: %w (review its capabilities in Plugins)", hit.man.Name, ErrNotApproved)
	}
	if err := m.compile(ctx, hit); err != nil {
		return nil, nil, err
	}
	return hit, ps, nil
}

// Check reports whether a plugin provides kind/id and is ready to use
// (installed, enabled, approved, compiled).
func (m *Manager) Check(ctx context.Context, kind, id string) error {
	_, _, err := m.find(ctx, kind, id)
	return err
}

func (m *Manager) compile(ctx context.Context, l *loaded) error {
	if l.man.IsJS() {
		return m.compileJSPlugin(ctx, l)
	}
	h, err := m.host(ctx, l.man.Limits.MemoryMB)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.needsPool(l); err != nil || l.pool != nil {
		return err
	}
	module, err := os.ReadFile(filepath.Join(l.dir, l.man.Module))
	if err != nil {
		return err
	}
	cm, err := h.rt.CompileModule(context.WithoutCancel(ctx), module)
	if err != nil {
		return fmt.Errorf("compiling plugin %s: %w", l.man.Name, err)
	}
	l.pool = newPool(h, cm, l.man.Name, l.man.Limits.MaxInstances)
	return nil
}

// compileJSPlugin gives a JS plugin its pool on the shared runtime,
// waiting (outside m.mu) for the runtime's compile if it is still running.
func (m *Manager) compileJSPlugin(ctx context.Context, l *loaded) error {
	h, cm, err := m.compileJS(ctx, l.man.Limits.MemoryMB)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.needsPool(l); err != nil || l.pool != nil {
		return err
	}
	src, err := readScript(l)
	if err != nil {
		return err
	}
	l.pool = jsPool(h, cm, l.man, src, l.man.Limits.MaxInstances)
	return nil
}

// needsPool reports an error when l was removed or replaced since find
// looked it up: a pool made now would never be retired. The caller holds m.mu.
func (m *Manager) needsPool(l *loaded) error {
	if l.pool == nil && m.byNm[l.man.Name] != l {
		return reloaded(l.man.Name)
	}
	return nil
}

// wireRequest is the request as plugins see it.
type wireRequest struct {
	Kind    string            `json:"kind"`
	Name    string            `json:"name"`
	Method  string            `json:"method,omitempty"`
	URL     string            `json:"url"`
	Headers []model.KeyValue  `json:"headers,omitempty"`
	Query   []model.KeyValue  `json:"query,omitempty"`
	Body    string            `json:"body,omitempty"`
	Options map[string]string `json:"options,omitempty"`
}

func toWire(r *model.Request) wireRequest {
	w := wireRequest{Kind: string(r.Kind), Name: r.Name, Method: r.Method, URL: r.URL, Headers: r.Headers, Query: r.Query, Options: r.Options}
	if r.Body != nil {
		w.Body = r.Body.Content
	}
	return w
}

// Execute runs a protocol plugin request. Timings.Total is measured here.
func (m *Manager) Execute(ctx context.Context, id string, req *model.Request) (*protocol.Response, []Log, error) {
	var r struct {
		Response *struct {
			Status     int              `json:"status"`
			StatusText string           `json:"statusText"`
			Headers    []model.KeyValue `json:"headers"`
			Body       []byte           `json:"body"`
			RemoteAddr string           `json:"remoteAddr"`
		} `json:"response"`
		Error string `json:"error"`
	}
	st, total, err := m.invoke(ctx, KindProtocol, id, nil, func(ps *pluginState) any {
		return map[string]any{"op": "execute", "id": id, "request": toWire(req), "config": cfgOf(ps)}
	}, &r)
	if err != nil {
		return nil, st.logs, err
	}
	if r.Error != "" {
		return nil, st.logs, errors.New(r.Error)
	}
	if r.Response == nil {
		return nil, st.logs, errors.New("plugin returned no response")
	}
	res := &protocol.Response{
		Status: r.Response.Status, StatusText: r.Response.StatusText, Headers: r.Response.Headers,
		Body: r.Response.Body, Size: int64(len(r.Response.Body)), RemoteAddr: r.Response.RemoteAddr,
		Proto:   strings.ToUpper(id),
		Timings: protocol.Timings{Total: total},
	}
	if res.StatusText == "" && res.Status == 0 {
		res.StatusText = "OK"
	}
	return res, st.logs, nil
}

// Sign runs an auth plugin on a resolved request, updating its headers,
// query and URL in place.
func (m *Manager) Sign(ctx context.Context, id string, req *model.Request, params map[string]string) ([]Log, error) {
	var r struct {
		Request *wireRequest `json:"request"`
		Error   string       `json:"error"`
	}
	st, _, err := m.invoke(ctx, KindAuth, id, nil, func(ps *pluginState) any {
		return map[string]any{"op": "sign", "id": id, "request": toWire(req), "params": params, "config": cfgOf(ps)}
	}, &r)
	if err != nil {
		return st.logs, err
	}
	if r.Error != "" {
		return st.logs, errors.New(r.Error)
	}
	if r.Request != nil {
		req.Headers, req.Query, req.URL = r.Request.Headers, r.Request.Query, r.Request.URL
	}
	return st.logs, nil
}

// ProcessInput is one processor call. Request is the request as it stands
// (unresolved before it is sent, resolved after); Response is set after.
type ProcessInput struct {
	Phase    string // pre | post
	Request  *model.Request
	Response *protocol.Response
	Vars     map[string]string
	Options  map[string]string
}

// ProcessOutput is what a processor returned: variables to set, a
// rewritten request (pre only, nil when unchanged), test results and logs.
type ProcessOutput struct {
	Vars    map[string]string
	Request *model.Request
	Tests   []check.Result
	Logs    []Log
}

type wireResponse struct {
	Status     int              `json:"status"`
	StatusText string           `json:"statusText,omitempty"`
	Headers    []model.KeyValue `json:"headers,omitempty"`
	Body       []byte           `json:"body,omitempty"`
	TimeMs     float64          `json:"timeMs"`
}

// Process runs a processor plugin.
func (m *Manager) Process(ctx context.Context, id string, in ProcessInput) (ProcessOutput, error) {
	phases := func(l *loaded) error {
		for _, p := range l.man.Provides {
			if p.Kind == KindProcessor && p.ID == id && len(p.Phases) > 0 && !slices.Contains(p.Phases, in.Phase) {
				return fmt.Errorf("processor %s doesn't run %s-request", id, in.Phase)
			}
		}
		return nil
	}
	msg := func(ps *pluginState) any {
		msg := map[string]any{"op": "process", "id": id, "phase": in.Phase, "request": toWire(in.Request), "vars": in.Vars, "params": in.Options, "config": cfgOf(ps)}
		if in.Response != nil {
			msg["response"] = wireResponse{
				Status: in.Response.Status, StatusText: in.Response.StatusText, Headers: in.Response.Headers, Body: in.Response.Body,
				TimeMs: float64(in.Response.Timings.Total.Microseconds()) / 1000,
			}
		}
		return msg
	}
	var r struct {
		Vars    map[string]string `json:"vars"`
		Request *wireRequest      `json:"request"`
		Tests   []struct {
			Name   string `json:"name"`
			Passed bool   `json:"passed"`
			Error  string `json:"error"`
		} `json:"tests"`
		Error string `json:"error"`
	}
	st, _, err := m.invoke(ctx, KindProcessor, id, phases, msg, &r)
	if err != nil {
		return ProcessOutput{Logs: st.logs}, err
	}
	out := ProcessOutput{Vars: r.Vars, Logs: st.logs}
	if r.Error != "" {
		return out, errors.New(r.Error)
	}
	for _, t := range r.Tests {
		out.Tests = append(out.Tests, check.Result{Name: t.Name, Passed: t.Passed, Error: t.Error, Source: "plugin"})
	}
	if r.Request != nil && in.Phase == "pre" {
		cp := *in.Request
		cp.Method, cp.URL, cp.Headers, cp.Query = r.Request.Method, r.Request.URL, r.Request.Headers, r.Request.Query
		if orig := toWire(in.Request).Body; r.Request.Body != orig && r.Request.Body != "" {
			body := model.Body{Type: model.BodyText}
			if cp.Body != nil {
				body = *cp.Body
			}
			body.Content = r.Request.Body
			cp.Body = &body
		}
		out.Request = &cp
	}
	return out, nil
}

// invoke finds the ready plugin providing kind/id, checks it with check
// (if set) and sends it msg(its state), decoding the reply into out. A
// plugin reloaded between the lookup and the call is looked up and called
// once more. It returns the call's state (never nil) and how long the call
// itself took.
func (m *Manager) invoke(ctx context.Context, kind, id string, check func(*loaded) error, msg func(*pluginState) any, out any) (*callState, time.Duration, error) {
	for attempt := 0; ; attempt++ {
		st, took, err := m.invokeOnce(ctx, kind, id, check, msg, out)
		if err != nil && attempt == 0 && errors.Is(err, ErrReloaded) {
			continue
		}
		return st, took, err
	}
}

func (m *Manager) invokeOnce(ctx context.Context, kind, id string, check func(*loaded) error, msg func(*pluginState) any, out any) (*callState, time.Duration, error) {
	st := &callState{conns: map[int32]net.Conn{}}
	l, ps, err := m.find(ctx, kind, id)
	if err != nil {
		return st, 0, err
	}
	if check != nil {
		if err := check(l); err != nil {
			return st, 0, err
		}
	}
	st.caps, st.plugin = l.man.Capabilities, l.man.Name
	ctx, cancel := withTimeout(ctx)
	defer cancel()
	start := time.Now()
	err = l.pool.call(ctx, st, msg(ps), out)
	return st, time.Since(start), err
}

func cfgOf(ps *pluginState) map[string]string {
	if ps == nil {
		return nil
	}
	return ps.Config
}

func withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, DefaultTimeout)
}

// Provider returns the provide entry for a kind/id, for editors.
func (m *Manager) Provider(kind, id string) (Provide, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.byNm {
		for _, p := range l.man.Provides {
			if p.Kind == kind && p.ID == id {
				return p, true
			}
		}
	}
	return Provide{}, false
}

// Lookup returns the info of the plugin providing kind/id, ready or not.
func (m *Manager) Lookup(kind, id string) (Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.byNm {
		for _, p := range l.man.Provides {
			if p.Kind == kind && p.ID == id {
				return m.info(l), true
			}
		}
	}
	return Info{}, false
}

// Close releases every instance and the runtimes. A runtime still
// compiling the JS runtime is closed once that compile finishes.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, l := range m.byNm {
		if l.pool != nil {
			l.pool.retire()
		}
	}
	hosts := m.hosts
	m.hosts = nil
	m.mu.Unlock()
	ctx := context.Background()
	for _, h := range hosts {
		h.close(ctx)
	}
}
