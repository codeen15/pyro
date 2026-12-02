package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aead.dev/minisign"

	"github.com/codeen15/pyro/internal/store"
	"github.com/codeen15/pyro/pkg/engine"
	"github.com/codeen15/pyro/pkg/engine/plugin"
	"github.com/codeen15/pyro/pkg/engine/protocol/httpdriver"
)

// redisZipVersion is the redis-js example as an archive with another version.
func redisZipVersion(t *testing.T, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range []string{plugin.ManifestFile, "plugin.js"} {
		b, err := os.ReadFile(filepath.Join("../../plugins/examples/redis-js", f))
		if err != nil {
			t.Fatal(err)
		}
		if f == plugin.ManifestFile {
			b = bytes.Replace(b, []byte("version: 0.1.0"), []byte("version: "+version), 1)
		}
		w, _ := zw.Create(f)
		w.Write(b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// signedRepo is a catalogue whose index is signed (index.json.minisig) and
// can change during a test.
type signedRepo struct {
	mu    sync.Mutex
	priv  minisign.PrivateKey
	pub   plugin.PublicKey
	files map[string][]byte
	index plugin.Index
	srv   *httptest.Server
}

func newSignedRepo(t *testing.T) *signedRepo {
	t.Helper()
	pk, sk, err := minisign.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := plugin.ParsePublicKey(pk.String())
	if err != nil {
		t.Fatal(err)
	}
	r := &signedRepo{priv: sk, pub: pub, files: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		idx, _ := json.Marshal(r.index)
		switch req.URL.Path {
		case "/index.json":
			w.Write(idx)
		case "/index.json.minisig":
			now := time.Now()
			sig, err := plugin.SignIndex(r.priv, idx, plugin.IndexNote{Signed: now.Unix(), Expires: now.Add(time.Hour).Unix()})
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			w.Write(sig)
		default:
			if b, ok := r.files[req.URL.Path]; ok {
				w.Write(b)
				return
			}
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *signedRepo) add(t *testing.T, version string) {
	t.Helper()
	archive := redisZipVersion(t, version)
	sig, err := plugin.SignArchive(r.priv, archive, plugin.Note{Name: "redis-js", Version: version, Author: "github:alice"})
	if err != nil {
		t.Fatal(err)
	}
	name := "redis-js-" + version + ".pyro-plugin"
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files["/"+name] = archive
	r.index.Plugins = append(r.index.Plugins, plugin.IndexEntry{
		Name: "redis-js", Version: version, Author: "github:alice", URL: name, SHA256: plugin.Checksum(archive), Signature: string(sig),
	})
}

func (r *signedRepo) revoke(rv plugin.Revocation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.index.Revoked = append(r.index.Revoked, rv)
}

func (r *signedRepo) source() plugin.Source {
	return plugin.Source{Name: "Acme", IndexURL: r.srv.URL + "/index.json", Keys: []plugin.PublicKey{r.pub}}
}

// trustServer is a Server on an empty plugins folder whose manager the test
// can reach.
func trustServer(t *testing.T, sources ...plugin.Source) (*httptest.Server, *plugin.Manager) {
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
	return ts, pm
}

func TestAPIUpdatesReportsNewerAndRevoked(t *testing.T) {
	repo := newSignedRepo(t)
	repo.add(t, "0.1.0")
	ts, pm := trustServer(t, repo.source())
	if res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js"}`, true); res.StatusCode != 201 {
		t.Fatalf("install: %d %s", res.StatusCode, body)
	}
	if _, err := pm.Approve("redis-js"); err != nil {
		t.Fatal(err)
	}
	repo.add(t, "0.2.0")
	res, body := do(t, ts, "GET", "/api/v1/plugins/updates", "", true)
	var out plugin.CheckResult
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("updates: %d %s", res.StatusCode, body)
	}
	if len(out.Plugins) != 1 || out.Plugins[0].Latest != "0.2.0" || out.Plugins[0].Revoked != nil {
		t.Fatalf("plugins: %s", body)
	}
	if len(out.Sources) != 1 || !out.Sources[0].IndexSigned {
		t.Fatalf("sources: %s", body)
	}

	repo.revoke(plugin.Revocation{Name: "redis-js", Version: "0.1.0", Reason: "leaks credentials"})
	_, body = do(t, ts, "GET", "/api/v1/plugins/updates", "", true)
	if !strings.Contains(body, `"reason":"leaks credentials"`) {
		t.Fatalf("revoked: %s", body)
	}
	_, body = do(t, ts, "GET", "/api/v1/plugins", "", true)
	var list struct {
		Plugins []plugin.Info `json:"plugins"`
	}
	json.Unmarshal([]byte(body), &list)
	if len(list.Plugins) != 1 || list.Plugins[0].Revoked == nil || list.Plugins[0].Ready {
		t.Fatalf("list: %s", body)
	}

	// The revoked version can't be installed by name.
	res, body = do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js","version":"0.1.0"}`, true)
	if m := decodeBody(t, body); res.StatusCode != 422 || m["code"] != "revoked" {
		t.Fatalf("install revoked: %d %s", res.StatusCode, body)
	}
	// Updating clears the mark.
	if res, body := do(t, ts, "POST", "/api/v1/plugins/index/install", `{"name":"redis-js","source":"Acme"}`, true); res.StatusCode != 201 || strings.Contains(body, `"revoked"`) {
		t.Fatalf("update: %d %s", res.StatusCode, body)
	}
}

func TestAPIDowngradeNeedsConfirmation(t *testing.T) {
	ts, _ := trustServer(t)
	if res, body := do(t, ts, "POST", "/api/v1/plugins", string(redisZipVersion(t, "0.2.0")), true); res.StatusCode != 201 {
		t.Fatalf("install: %d %s", res.StatusCode, body)
	}
	old := string(redisZipVersion(t, "0.1.0"))
	res, body := do(t, ts, "POST", "/api/v1/plugins", old, true)
	m := decodeBody(t, body)
	if res.StatusCode != 409 || m["code"] != "downgrade" || m["from"] != "0.2.0" || m["to"] != "0.1.0" {
		t.Fatalf("downgrade: %d %s", res.StatusCode, body)
	}
	if res, body := do(t, ts, "POST", "/api/v1/plugins?downgrade=1", old, true); res.StatusCode != 201 {
		t.Fatalf("confirmed: %d %s", res.StatusCode, body)
	}
}

func TestAPIRequireSignedPolicy(t *testing.T) {
	ts, pm := trustServer(t)
	pm.SetRequireSigned(true)
	res, body := do(t, ts, "POST", "/api/v1/plugins", string(redisZipVersion(t, "0.1.0")), true)
	if m := decodeBody(t, body); res.StatusCode != 422 || m["code"] != "unsigned_blocked" {
		t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	_, body = do(t, ts, "GET", "/api/v1/plugins", "", true)
	if m := decodeBody(t, body); m["requireSigned"] != true {
		t.Fatalf("list: %s", body)
	}
}
