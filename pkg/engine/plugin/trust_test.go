package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aead.dev/minisign"
)

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func noteAt(signed time.Time, valid time.Duration) IndexNote {
	return IndexNote{Signed: signed.Unix(), Expires: signed.Add(valid).Unix()}
}

// signIndexWith makes r sign its index with priv as of signed, valid 30 days.
func (r *testRepo) signIndexWith(priv minisign.PrivateKey, signed time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.idxKey, r.idxNote = &priv, noteAt(signed, 30*24*time.Hour)
}

// freeze keeps serving the current index and signature from now on.
func (r *testRepo) freeze() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frozen, r.frozenSig = nil, nil
	r.frozen, r.frozenSig = r.indexBytes()
}

func (r *testRepo) unfreeze() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frozen, r.frozenSig = nil, nil
}

func (r *testRepo) revoke(rv Revocation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.index.Revoked = append(r.index.Revoked, rv)
}

func TestIndexNoteRoundTrip(t *testing.T) {
	n := noteAt(t0, time.Hour)
	got, err := ParseIndexNote(n.String())
	if err != nil || got != n {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, bad := range []string{
		"pyro-plugin name=a version=1 author=b",
		"pyro-index signed=10",
		"pyro-index signed=10 expires=5",
		"pyro-index expires=20 signed=10",
		"pyro-index signed=x expires=20",
	} {
		if _, err := ParseIndexNote(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestPluginSignatureIsNotAnIndexSignature(t *testing.T) {
	pub, priv := testPrivKey(t)
	data := []byte(`{"plugins":[]}`)
	sig, err := SignArchive(priv, data, testNote)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyIndex([]PublicKey{pub}, data, sig); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v", err)
	}
	isig, err := SignIndex(priv, data, noteAt(t0, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyArchive([]PublicKey{pub}, data, isig); err == nil {
		t.Fatal("index signature accepted as a plugin signature")
	}
}

func trustCatalog(t *testing.T, repo *testRepo, pub PublicKey, dir string, now time.Time) Catalog {
	return Catalog{
		Sources: []Source{{Name: "Acme", IndexURL: repo.url(), Keys: []PublicKey{pub}}},
		Trust:   OpenTrustStore(dir),
		Now:     func() time.Time { return now },
	}
}

func TestSignedIndexAcceptedAndRecorded(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.signIndexWith(priv, t0)
	dir := t.TempDir()
	res := trustCatalog(t, repo, pub, dir, t0.Add(time.Hour)).Check(context.Background(), nil)
	if len(res.Errors) != 0 || len(res.Sources) != 1 || !res.Sources[0].IndexSigned || res.Sources[0].Signed != t0.Unix() {
		t.Fatalf("result = %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(dir, trustFile)); err != nil || !strings.Contains(string(b), `"signed": `) {
		t.Fatalf("record = %s, %v", b, err)
	}
}

func TestIndexRollbackRefused(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.signIndexWith(priv, t0)
	repo.freeze() // the old snapshot an attacker keeps
	old := repo.frozen
	repo.unfreeze()
	repo.signIndexWith(priv, t0.Add(24*time.Hour))
	dir := t.TempDir()
	c := trustCatalog(t, repo, pub, dir, t0.Add(25*time.Hour))
	if _, errs := c.Search(context.Background(), ""); len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	// Serve the older snapshot again.
	repo.mu.Lock()
	repo.frozen = old
	repo.frozenSig, _ = SignIndex(priv, old, noteAt(t0, 30*24*time.Hour))
	repo.mu.Unlock()
	_, err := c.Find(context.Background(), "tcp", "", "Acme")
	if !errors.Is(err, ErrSourceUnavailable) || !strings.Contains(err.Error(), "older than one already seen") {
		t.Fatalf("err = %v", err)
	}
	// Another catalogue on the same plugins folder remembers too.
	c2 := trustCatalog(t, repo, pub, dir, t0.Add(25*time.Hour))
	if _, errs := c2.Search(context.Background(), ""); len(errs) != 1 || !strings.Contains(errs[0].Error, "older than one already seen") {
		t.Fatalf("errors: %+v", errs)
	}
	// Without the record (a fresh machine) the old snapshot is accepted.
	if _, errs := trustCatalog(t, repo, pub, t.TempDir(), t0.Add(25*time.Hour)).Search(context.Background(), ""); len(errs) != 0 {
		t.Fatalf("fresh machine: %+v", errs)
	}
}

func TestIndexExpiredRefused(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.signIndexWith(priv, t0)
	_, errs := trustCatalog(t, repo, pub, t.TempDir(), t0.Add(31*24*time.Hour)).Search(context.Background(), "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error, "expired") {
		t.Fatalf("errors: %+v", errs)
	}
}

func TestIndexSignatureDroppedRefused(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.signIndexWith(priv, t0)
	dir := t.TempDir()
	c := trustCatalog(t, repo, pub, dir, t0.Add(time.Hour))
	if _, errs := c.Search(context.Background(), ""); len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	repo.mu.Lock()
	repo.idxKey = nil
	repo.mu.Unlock()
	_, errs := c.Search(context.Background(), "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error, "no longer signed") {
		t.Fatalf("errors: %+v", errs)
	}
}

func TestIndexSignedByOtherKeyRefused(t *testing.T) {
	pub, priv := testPrivKey(t)
	_, other := otherKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.signIndexWith(other, t0)
	_, errs := trustCatalog(t, repo, pub, t.TempDir(), t0.Add(time.Hour)).Search(context.Background(), "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error, "index signature") {
		t.Fatalf("errors: %+v", errs)
	}
}

func TestTamperedSignedIndexRefused(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.signIndexWith(priv, t0)
	repo.freeze()
	repo.mu.Lock()
	repo.frozen = []byte(strings.Replace(string(repo.frozen), `"plugins"`, `"plugins" `, 1))
	repo.mu.Unlock()
	_, errs := trustCatalog(t, repo, pub, t.TempDir(), t0.Add(time.Hour)).Search(context.Background(), "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error, "does not verify") {
		t.Fatalf("errors: %+v", errs)
	}
}

func TestRevokedVersionHiddenAndRefused(t *testing.T) {
	pub, priv := testPrivKey(t)
	v2 := Note{Name: "tcp", Version: "0.2.0", Author: testNote.Author}
	repo := signedIndex(t, priv, testNote, v2)
	repo.revoke(Revocation{Name: "tcp", Version: "0.2.0", Reason: "leaks the auth header"})
	repo.signIndexWith(priv, t0)
	c := trustCatalog(t, repo, pub, t.TempDir(), t0.Add(time.Hour))
	l, err := c.Find(context.Background(), "tcp", "", "")
	if err != nil || l.Version != "0.1.0" {
		t.Fatalf("newest = %+v, %v", l, err)
	}
	_, err = c.Find(context.Background(), "tcp", "0.2.0", "")
	if !errors.Is(err, ErrRevoked) || !strings.Contains(err.Error(), "leaks the auth header") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnsignedIndexRevocationsIgnoredForKeyedSource(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.revoke(Revocation{Name: "tcp"})
	c := trustCatalog(t, repo, pub, t.TempDir(), t0)
	res := c.Check(context.Background(), []Info{{Manifest: Manifest{Name: "tcp", Version: "0.1.0"}, Provenance: acmeProv}})
	if len(res.Sources) != 1 || res.Sources[0].IndexSigned || len(res.Plugins) != 1 || res.Plugins[0].Revoked != nil {
		t.Fatalf("result = %+v", res)
	}
	if _, err := c.Find(context.Background(), "tcp", "", ""); err != nil {
		t.Fatalf("find: %v", err)
	}
}

func TestCheckReportsUpdatesAndRevocations(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote, Note{Name: "tcp", Version: "0.3.0", Author: testNote.Author}, Note{Name: "hmac", Version: "1.0.0", Author: testNote.Author})
	repo.revoke(Revocation{Name: "hmac", Version: "1.0.0", Reason: "bad"})
	repo.signIndexWith(priv, t0)
	installed := []Info{
		{Manifest: Manifest{Name: "tcp", Version: "0.1.0"}, Provenance: acmeProv},
		{Manifest: Manifest{Name: "hmac", Version: "1.0.0"}, Provenance: acmeProv},
		{Manifest: Manifest{Name: "local", Version: "1.0.0"}}, // from a folder: not checked
		{Manifest: Manifest{Name: "other", Version: "1.0.0"}, Provenance: pyroProv},
	}
	res := trustCatalog(t, repo, pub, t.TempDir(), t0.Add(time.Hour)).Check(context.Background(), installed)
	if len(res.Plugins) != 2 {
		t.Fatalf("plugins = %+v", res.Plugins)
	}
	if p := res.Plugins[0]; p.Name != "tcp" || p.Latest != "0.3.0" || p.Revoked != nil || p.Source != "Acme" {
		t.Errorf("tcp = %+v", p)
	}
	if p := res.Plugins[1]; p.Name != "hmac" || p.Latest != "" || p.Revoked == nil || p.Revoked.Reason != "bad" {
		t.Errorf("hmac = %+v", p)
	}
	if u, ok := res.Update("tcp"); !ok || u.Latest != "0.3.0" {
		t.Errorf("Update(tcp) = %+v %v", u, ok)
	}
}

func TestApplyRevocationsStopsAndRestoresPlugin(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv, Approve: true}); err != nil {
		t.Fatal(err)
	}
	revoked := CheckResult{
		Sources: []SourceStatus{{Source: "Acme", IndexSigned: true}},
		Plugins: []PluginStatus{{Name: "redis-js", Version: "0.1.0", Source: "Acme", Revoked: &Revocation{Name: "redis-js", Version: "0.1.0", Reason: "bad"}}},
	}
	if changed, err := m.ApplyRevocations(revoked); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	got, _ := m.Get("redis-js")
	if got.Revoked == nil || got.Ready {
		t.Fatalf("after revoke: %+v", got)
	}
	err := m.Check(context.Background(), KindProtocol, "redis")
	if !errors.Is(err, ErrRevoked) || !strings.Contains(err.Error(), "revoked by Acme: bad") {
		t.Fatalf("check = %v", err)
	}
	// A check whose source could not be read keeps the mark.
	if changed, _ := m.ApplyRevocations(CheckResult{}); changed {
		t.Fatal("unread source cleared the mark")
	}
	// Reopened (another process) it is still revoked.
	again, err := Open(m.Dir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Close)
	if g, _ := again.Get("redis-js"); g.Revoked == nil {
		t.Fatal("mark not persisted")
	}
	// The source withdraws the revocation.
	ok := CheckResult{Sources: revoked.Sources, Plugins: []PluginStatus{{Name: "redis-js", Version: "0.1.0", Source: "Acme"}}}
	if changed, err := m.ApplyRevocations(ok); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if got, _ := m.Get("redis-js"); got.Revoked != nil || !got.Ready {
		t.Fatalf("after restore: %+v", got)
	}
}

func TestReinstallClearsRevocation(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv, Approve: true}); err != nil {
		t.Fatal(err)
	}
	m.ApplyRevocations(CheckResult{
		Sources: []SourceStatus{{Source: "Acme"}},
		Plugins: []PluginStatus{{Name: "redis-js", Version: "0.1.0", Source: "Acme", Revoked: &Revocation{}}},
	})
	info, err := m.InstallDirWith(redisJSVersion(t, "0.2.0"), InstallOptions{Provenance: acmeProv})
	if err != nil {
		t.Fatal(err)
	}
	if info.Revoked != nil {
		t.Fatalf("still revoked: %+v", info)
	}
}

// redisJSVersion copies the redis-js example with another version.
func redisJSVersion(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"pyro-plugin.yaml", "plugin.js"} {
		b, err := os.ReadFile(filepath.Join(redisJSDir(), f))
		if err != nil {
			t.Fatal(err)
		}
		if f == "pyro-plugin.yaml" {
			b = []byte(strings.Replace(string(b), "version: 0.1.0", "version: "+version, 1))
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDowngradeNeedsConfirmation(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDirWith(redisJSVersion(t, "0.2.0"), InstallOptions{Approve: true}); err != nil {
		t.Fatal(err)
	}
	_, err := m.InstallDirWith(redisJSDir(), InstallOptions{})
	var de *DowngradeError
	if !errors.As(err, &de) || de.From != "0.2.0" || de.To != "0.1.0" {
		t.Fatalf("err = %v", err)
	}
	if got, _ := m.Get("redis-js"); got.Version != "0.2.0" {
		t.Fatalf("version = %s", got.Version)
	}
	// The same version again is not a downgrade.
	if _, err := m.InstallDirWith(redisJSVersion(t, "0.2.0"), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	info, err := m.InstallDirWith(redisJSDir(), InstallOptions{Downgrade: true})
	if err != nil || info.Version != "0.1.0" {
		t.Fatalf("%+v, %v", info, err)
	}
}

func TestRequireSignedPolicy(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDirWith(redisJSDir(), InstallOptions{Approve: true}); err != nil {
		t.Fatal(err)
	}
	m.SetRequireSigned(true)
	got, _ := m.Get("redis-js")
	if !got.Blocked || got.Ready {
		t.Fatalf("installed unsigned: %+v", got)
	}
	if err := m.Check(context.Background(), KindProtocol, "redis"); !errors.Is(err, ErrUnsignedBlocked) {
		t.Fatalf("check = %v", err)
	}
	if _, err := m.InstallDirWith(redisJSVersion(t, "0.2.0"), InstallOptions{}); !errors.Is(err, ErrUnsignedBlocked) {
		t.Fatalf("install = %v", err)
	}
	info, err := m.InstallDirWith(redisJSVersion(t, "0.2.0"), InstallOptions{Provenance: acmeProv, Approve: true})
	if err != nil || info.Blocked || !info.Ready {
		t.Fatalf("signed: %+v, %v", info, err)
	}
	for v, want := range map[string]bool{"1": true, "true": true, "ON": true, "": false, "0": false, "no": false} {
		if got := RequireSignedFromEnv(func(string) string { return v }); got != want {
			t.Errorf("%q = %v", v, got)
		}
	}
}

func TestIndexSignatureFallbackPageIsNoSignature(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	repo.mu.Lock()
	repo.files["/index.json.minisig"] = []byte("<!doctype html><title>Not found</title>")
	repo.mu.Unlock()
	res := trustCatalog(t, repo, pub, t.TempDir(), t0).Check(context.Background(), nil)
	if len(res.Errors) != 0 || len(res.Sources) != 1 || res.Sources[0].IndexSigned {
		t.Fatalf("result = %+v", res)
	}
}

func TestUpdateCheckerAppliesAndKeepsLast(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, Note{Name: "redis-js", Version: "0.1.0", Author: "github:alice"})
	repo.revoke(Revocation{Name: "redis-js", Version: "0.1.0", Reason: "bad"})
	repo.signIndexWith(priv, time.Now().Add(-time.Minute))
	m, dir := openTemp(t)
	if _, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv, Approve: true}); err != nil {
		t.Fatal(err)
	}
	u := &UpdateChecker{Catalog: Catalog{Sources: []Source{{Name: "Acme", IndexURL: repo.url(), Keys: []PublicKey{pub}}}, Trust: OpenTrustStore(dir)}, Manager: m}
	if _, ok := u.Last(); ok {
		t.Fatal("a result before any check")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { u.Run(ctx); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if res, ok := u.Last(); ok {
			if len(res.Plugins) != 1 || res.Plugins[0].Revoked == nil {
				t.Fatalf("result = %+v", res)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no check ran")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if got, _ := m.Get("redis-js"); got.Revoked == nil || got.Ready {
		t.Fatalf("not revoked: %+v", got)
	}
}
