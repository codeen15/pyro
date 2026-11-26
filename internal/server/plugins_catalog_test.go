package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codeen15/pyro/internal/store"
	"github.com/codeen15/pyro/pkg/engine"
	"github.com/codeen15/pyro/pkg/engine/plugin"
	"github.com/codeen15/pyro/pkg/engine/protocol/httpdriver"
)

// Making a signing key is slow, so the tests share one, and the archives
// signed with it.
var catalogueFixture struct {
	once     sync.Once
	pub      plugin.PublicKey
	signed   []byte // redis-js 0.1.0, signed
	sig      []byte
	unsigned []byte // the same plugin, different bytes
	err      error
}

const fixturePassword = "pw"

func redisZip(comment string) ([]byte, error) {
	dir := "../../plugins/examples/redis-js"
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range []string{plugin.ManifestFile, "plugin.js"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return nil, err
		}
		w, _ := zw.Create(f)
		w.Write(b)
	}
	if err := zw.SetComment(comment); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fixture(t *testing.T) {
	t.Helper()
	f := &catalogueFixture
	f.once.Do(func() {
		pubText, privText, err := plugin.GenerateKey(fixturePassword)
		if err != nil {
			f.err = err
			return
		}
		if f.pub, f.err = plugin.ParsePublicKey(string(pubText)); f.err != nil {
			return
		}
		priv, err := plugin.LoadPrivateKey(privText, fixturePassword)
		if err != nil {
			f.err = err
			return
		}
		if f.signed, f.err = redisZip("signed"); f.err != nil {
			return
		}
		if f.unsigned, f.err = redisZip("unsigned"); f.err != nil {
			return
		}
		note := plugin.Note{Name: "redis-js", Version: "0.1.0", Author: "github:alice"}
		f.sig, f.err = plugin.SignArchive(priv, f.signed, note)
	})
	if f.err != nil {
		t.Fatal(f.err)
	}
}

// catalogueServer serves a signed index listing redis-js 0.1.0 on loopback.
func catalogueServer(t *testing.T) *httptest.Server {
	t.Helper()
	fixture(t)
	f := &catalogueFixture
	index := plugin.Index{Plugins: []plugin.IndexEntry{{
		Name: "redis-js", Version: "0.1.0", Title: "Redis (JS)", Author: "github:alice",
		URL: "redis-js-0.1.0.pyro-plugin", SHA256: plugin.Checksum(f.signed), Signature: string(f.sig),
	}}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			_ = json.NewEncoder(w).Encode(index)
		case "/redis-js-0.1.0.pyro-plugin":
			w.Write(f.signed)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

var (
	sharedCacheOnce sync.Once
	sharedCache     string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedCache != "" {
		os.RemoveAll(filepath.Dir(sharedCache))
	}
	os.Exit(code)
}

// pluginDirWithSharedCache is an empty plugins folder whose compilation cache
// is shared by the test binary, so the JS runtime compiles once, not per test.
func pluginDirWithSharedCache(t *testing.T) string {
	t.Helper()
	sharedCacheOnce.Do(func() {
		dir, err := os.MkdirTemp("", "pyro-server-cache-")
		if err != nil {
			return
		}
		sharedCache = filepath.Join(dir, "cache")
		os.MkdirAll(sharedCache, 0o755)
	})
	dir := t.TempDir()
	if sharedCache != "" {
		if err := os.Symlink(sharedCache, filepath.Join(dir, "cache")); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// pluginServer is a Server with an empty plugin folder and these sources.
func pluginServer(t *testing.T, sources ...plugin.Source) *httptest.Server {
	t.Helper()
	ws, _ := store.Init(t.TempDir(), "test")
	pm, err := plugin.Open(pluginDirWithSharedCache(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pm.Close() })
	eng := engine.New(httpdriver.New(httpdriver.Options{}))
	eng.Plugins = pm
	ts := httptest.NewServer(New(Config{Workspace: ws, Engine: eng, Token: testToken, PluginSources: sources}).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func acme(t *testing.T, srv *httptest.Server) plugin.Source {
	fixture(t)
	return plugin.Source{Name: "Acme", IndexURL: srv.URL + "/index.json", Keys: []plugin.PublicKey{catalogueFixture.pub}}
}

func decodeBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON: %s", body)
	}
	return m
}

func TestAPIListReportsSources(t *testing.T) {
	srv := catalogueServer(t)
	_, body := do(t, pluginServer(t, acme(t, srv)), "GET", "/api/v1/plugins", "", true)
	m := decodeBody(t, body)
	if m["indexConfigured"] != true || fmt.Sprint(m["sources"]) != "[Acme]" {
		t.Fatalf("with a source: %s", body)
	}
	_, body = do(t, pluginServer(t), "GET", "/api/v1/plugins", "", true)
	m = decodeBody(t, body)
	if m["indexConfigured"] != false || fmt.Sprint(m["sources"]) != "[]" {
		t.Fatalf("with none: %s", body)
	}
}

func TestAPISearchCatalogue(t *testing.T) {
	srv := catalogueServer(t)
	down := plugin.Source{Name: "Down", IndexURL: "http://127.0.0.1:1/index.json"}
	ts := pluginServer(t, acme(t, srv), down)
	res, body := do(t, ts, "GET", "/api/v1/plugins/index?q=redis", "", true)
	if res.StatusCode != 200 {
		t.Fatalf("search: %d %s", res.StatusCode, body)
	}
	var out struct {
		Entries []plugin.Listing     `json:"entries"`
		Errors  []plugin.SourceError `json:"errors"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 1 {
		t.Fatalf("entries: %s", body)
	}
	e := out.Entries[0]
	if e.Name != "redis-js" || e.Source != "Acme" || e.Signer != "Acme" || !e.Verified || e.Author != "github:alice" {
		t.Fatalf("entry: %+v", e)
	}
	if len(out.Errors) != 1 || out.Errors[0].Source != "Down" || out.Errors[0].Error == "" {
		t.Fatalf("errors: %s", body)
	}
	if res, _ := do(t, pluginServer(t), "GET", "/api/v1/plugins/index", "", true); res.StatusCode != 404 {
		t.Fatalf("no sources: %d", res.StatusCode)
	}
}

func TestAPIInstallFromSourceAndConflict(t *testing.T) {
	srv := catalogueServer(t)
	ts := pluginServer(t, acme(t, srv))
	res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js","source":"Acme"}`, true)
	if res.StatusCode != 201 {
		t.Fatalf("install: %d %s", res.StatusCode, body)
	}
	prov, _ := decodeBody(t, body)["provenance"].(map[string]any)
	if prov["signer"] != "Acme" || prov["verified"] != true || prov["author"] != "github:alice" {
		t.Fatalf("provenance: %s", body)
	}

	unsigned := string(catalogueFixture.unsigned)
	res, body = do(t, ts, "POST", "/api/v1/plugins", unsigned, true)
	if res.StatusCode != 409 {
		t.Fatalf("unsigned over signed: %d %s", res.StatusCode, body)
	}
	m := decodeBody(t, body)
	if m["code"] != "signer_changed" || m["name"] != "redis-js" || m["from"] != "Signed by Acme" || m["to"] != "Unsigned" ||
		m["error"] != "redis-js is installed Signed by Acme; this one is Unsigned" {
		t.Fatalf("conflict body: %s", body)
	}
	res, body = do(t, ts, "POST", "/api/v1/plugins?replace=1", unsigned, true)
	if res.StatusCode != 201 {
		t.Fatalf("replace: %d %s", res.StatusCode, body)
	}
	if prov, _ := decodeBody(t, body)["provenance"].(map[string]any); prov["verified"] != false {
		t.Fatalf("replaced provenance: %s", body)
	}
	if _, has := decodeBody(t, body)["unchecked"]; has {
		t.Fatalf("unchecked present with no failing source: %s", body)
	}

	// Installing from the catalogue over the unsigned copy needs no confirmation.
	if res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js"}`, true); res.StatusCode != 201 {
		t.Fatalf("reinstall: %d %s", res.StatusCode, body)
	}
}

// A signer change through the catalogue needs confirming, like an upload.
func TestAPIInstallFromIndexSignerChange(t *testing.T) {
	srv := catalogueServer(t)
	a := acme(t, srv)
	b := a
	b.Name = "Beta" // same key and index, so a different signer name
	ts := pluginServer(t, a, b)
	if res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js","source":"Acme"}`, true); res.StatusCode != 201 {
		t.Fatalf("install from Acme: %d %s", res.StatusCode, body)
	}
	res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js","source":"Beta"}`, true)
	m := decodeBody(t, body)
	if res.StatusCode != 409 || m["code"] != "signer_changed" || m["from"] != "Signed by Acme" || m["to"] != "Signed by Beta" {
		t.Fatalf("Beta over Acme: %d %s", res.StatusCode, body)
	}
	res, body = do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js","source":"Beta","replace":true}`, true)
	if res.StatusCode != 201 {
		t.Fatalf("replace: %d %s", res.StatusCode, body)
	}
	if prov, _ := decodeBody(t, body)["provenance"].(map[string]any); prov["signer"] != "Beta" || prov["verified"] != true {
		t.Fatalf("provenance after replace: %s", body)
	}
}

func TestAPIInstallFromIndexErrors(t *testing.T) {
	srv := catalogueServer(t)
	down := plugin.Source{Name: "Down", IndexURL: "http://127.0.0.1:1/index.json"}
	ts := pluginServer(t, down, acme(t, srv))
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"redis-js","source":"Nope"}`, 404},
		{`{"name":"nothing-here","source":"Acme"}`, 404},
		{`{"name":"redis-js"}`, 502},                 // an earlier source can't be read: fails closed
		{`{"name":"redis-js","source":"Down"}`, 502}, // the named source is down
		{`{"name":"nothing-here"}`, 502},             // not found, but a source couldn't be read
		{`{"name":"redis-js","source":"Acme"}`, 201},
	} {
		if res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", c.body, true); res.StatusCode != c.want {
			t.Errorf("%s: %d %s, want %d", c.body, res.StatusCode, body, c.want)
		}
	}
	if res, _ := do(t, pluginServer(t), "POST", "/api/v1/plugins/index/install", `{"name":"x"}`, true); res.StatusCode != 404 {
		t.Errorf("no sources: %d", res.StatusCode)
	}
}

func TestAPIInstallBadSignature(t *testing.T) {
	fixture(t)
	f := &catalogueFixture
	// The index lists the signed archive's name and checksum, but serves
	// other bytes under the same checksum claim: the signature can't verify.
	tampered, err := redisZip("tampered")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			_ = json.NewEncoder(w).Encode(plugin.Index{Plugins: []plugin.IndexEntry{{
				Name: "redis-js", Version: "0.1.0", Author: "github:alice", URL: "r.pyro-plugin",
				SHA256: plugin.Checksum(tampered), Signature: string(f.sig),
			}}})
		case "/r.pyro-plugin":
			w.Write(tampered)
		}
	}))
	defer ts.Close()
	api := pluginServer(t, acme(t, ts))
	res, body := do(t, api, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js"}`, true)
	if res.StatusCode != 422 || !strings.Contains(body, "signature") {
		t.Fatalf("tampered archive: %d %s", res.StatusCode, body)
	}
	if _, body := do(t, api, "GET", "/api/v1/plugins", "", true); strings.Contains(body, `"redis-js"`) {
		t.Fatalf("installed anyway: %s", body)
	}
}

func TestAPIUploadIdentifiesSignedArchive(t *testing.T) {
	srv := catalogueServer(t)
	ts := pluginServer(t, acme(t, srv))
	res, body := do(t, ts, "POST", "/api/v1/plugins", string(catalogueFixture.signed), true)
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	prov, _ := decodeBody(t, body)["provenance"].(map[string]any)
	if prov["verified"] != true || prov["signer"] != "Acme" || prov["source"] != "Acme" {
		t.Fatalf("provenance: %s", body)
	}
}

func TestAPIUploadReportsUncheckedSources(t *testing.T) {
	fixture(t)
	down := plugin.Source{Name: "Down", IndexURL: "http://127.0.0.1:1/index.json", Keys: []plugin.PublicKey{catalogueFixture.pub}}
	ts := pluginServer(t, down)
	start := time.Now()
	res, body := do(t, ts, "POST", "/api/v1/plugins", string(catalogueFixture.unsigned), true)
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	m := decodeBody(t, body)
	if fmt.Sprint(m["unchecked"]) != "[Down]" || m["name"] != "redis-js" {
		t.Fatalf("response: %s (%s)", body, time.Since(start))
	}
}

func TestAPIUploadConflictReportsUncheckedSources(t *testing.T) {
	srv := catalogueServer(t)
	down := plugin.Source{Name: "Down", IndexURL: "http://127.0.0.1:1/index.json", Keys: []plugin.PublicKey{catalogueFixture.pub}}
	ts := pluginServer(t, acme(t, srv), down)
	if res, body := do(t, ts, "POST", "/api/v1/plugins", string(catalogueFixture.signed), true); res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	res, body := do(t, ts, "POST", "/api/v1/plugins", string(catalogueFixture.unsigned), true)
	m := decodeBody(t, body)
	if res.StatusCode != 409 || m["code"] != "signer_changed" || fmt.Sprint(m["unchecked"]) != "[Down]" {
		t.Fatalf("conflict: %d %s", res.StatusCode, body)
	}
}
