package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

// The signing key is slow to make and to open, so the tests share one, and
// the signed archive made with it.
var catalogueKey struct {
	once         sync.Once
	pub, priv    []byte
	err          error
	archiveOnce  sync.Once
	archive, sig []byte
}

const catalogueKeyPassword = "pw"

const redisJSDir = "../../plugins/examples/redis-js"

// signedCatalogue publishes redis-js 0.1.0, signed as github:alice, on a
// loopback server, trusts it as the source Acme, and gives the test an empty
// plugins folder. It returns the catalogue's folder and the signed archive.
func signedCatalogue(t *testing.T) (dir, archive string) {
	t.Helper()
	catalogueKey.once.Do(func() {
		catalogueKey.pub, catalogueKey.priv, catalogueKey.err = plugin.GenerateKey(catalogueKeyPassword)
	})
	if catalogueKey.err != nil {
		t.Fatal(catalogueKey.err)
	}
	pub, err := plugin.ParsePublicKey(string(catalogueKey.pub))
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "acme.key")
	if err := os.WriteFile(keyFile, catalogueKey.priv, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYRO_SIGNING_PASSWORD", catalogueKeyPassword)

	dir = t.TempDir()
	archive = filepath.Join(dir, "redis-js-0.1.0.pyro-plugin")
	catalogueKey.archiveOnce.Do(func() {
		packed := packExample(t, t.TempDir())
		if _, _, err := runPluginCmd(t, "sign", packed, "--key", keyFile, "--author", "github:alice"); err != nil {
			t.Fatal(err)
		}
		catalogueKey.archive, _ = os.ReadFile(packed)
		catalogueKey.sig, _ = os.ReadFile(packed + ".minisig")
	})
	if catalogueKey.archive == nil || catalogueKey.sig == nil {
		t.Fatal("no signed archive")
	}
	if err := os.WriteFile(archive, catalogueKey.archive, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive+".minisig", catalogueKey.sig, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runPluginCmd(t, "index", dir); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(srv.Close)

	t.Setenv("PYRO_PLUGIN_OFFICIAL", "off")
	t.Setenv("PYRO_PLUGIN_INDEX", "")
	t.Setenv("PYRO_PLUGIN_SOURCES", "Acme "+srv.URL+"/index.json "+pub.String())
	usePluginsDir(t)
	return dir, archive
}

// usePluginsDir points PYRO_PLUGINS_DIR at an empty folder that shares the
// test binary's compilation cache.
func usePluginsDir(t *testing.T) {
	t.Helper()
	shared, err := pluginsDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(shared, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	pd := t.TempDir()
	if err := os.Symlink(filepath.Join(shared, "cache"), filepath.Join(pd, "cache")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYRO_PLUGINS_DIR", pd)
}

// signV2 packs and signs redis-js 0.2.0 into dir and returns its archive.
func signV2(t *testing.T, dir string) string {
	t.Helper()
	src := t.TempDir()
	for _, f := range []string{"pyro-plugin.yaml", "plugin.js"} {
		b, err := os.ReadFile(filepath.Join(redisJSDir, f))
		if err != nil {
			t.Fatal(err)
		}
		if f == "pyro-plugin.yaml" {
			b = bytes.Replace(b, []byte("version: 0.1.0"), []byte("version: 0.2.0"), 1)
		}
		if err := os.WriteFile(filepath.Join(src, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(dir, "redis-js-0.2.0.pyro-plugin")
	if _, _, err := runPluginCmd(t, "pack", src, "-o", archive); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "acme.key")
	if err := os.WriteFile(keyFile, catalogueKey.priv, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runPluginCmd(t, "sign", archive, "--key", keyFile, "--author", "github:alice"); err != nil {
		t.Fatal(err)
	}
	return archive
}

// listRow returns `pyro plugin list`'s row for redis-js ("" when absent).
func listRow(t *testing.T) string {
	t.Helper()
	out, _, err := runPluginCmd(t, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "redis-js ") {
			return line
		}
	}
	return ""
}

func TestCLISearchShowsSigner(t *testing.T) {
	signedCatalogue(t)
	out, stderr, err := runPluginCmd(t, "search", "redis")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	for _, want := range []string{"redis-js", "Signed by Acme", "Acme"} {
		if !strings.Contains(out, want) {
			t.Errorf("search output lacks %q:\n%s", want, out)
		}
	}
}

func TestCLISearchWithoutSources(t *testing.T) {
	t.Setenv("PYRO_PLUGIN_OFFICIAL", "off")
	t.Setenv("PYRO_PLUGIN_INDEX", "")
	t.Setenv("PYRO_PLUGIN_SOURCES", "")
	_, _, err := runPluginCmd(t, "search")
	if err == nil || err.Error() != "no plugin catalogue configured: set PYRO_PLUGIN_SOURCES (or PYRO_PLUGIN_INDEX)" {
		t.Fatalf("err = %v", err)
	}
}

func TestCLISearchWarnsPerSource(t *testing.T) {
	signedCatalogue(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	t.Setenv("PYRO_PLUGIN_INDEX", dead.URL+"/index.json")
	out, stderr, err := runPluginCmd(t, "search")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "redis-js") || !strings.Contains(stderr, "warning: Custom: ") {
		t.Errorf("stdout = %q\nstderr = %q", out, stderr)
	}
}

func TestCLIInstallFromCatalogue(t *testing.T) {
	signedCatalogue(t)
	out, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(out, "Signer: Signed by Acme (author github:alice)") {
		t.Errorf("install output = %q", out)
	}
	if row := listRow(t); !strings.Contains(row, "Signed by Acme") {
		t.Errorf("list row = %q", row)
	}
}

func TestCLIInstallFromKeylessSourceWarns(t *testing.T) {
	dir, _ := signedCatalogue(t)
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(srv.Close)
	out, stderr, err := runPluginCmd(t, "install", "redis-js", "--index", srv.URL+"/index.json", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "warning: redis-js from Custom is unsigned") || !strings.Contains(out, "Signer: Unsigned") {
		t.Errorf("stdout = %q\nstderr = %q", out, stderr)
	}
}

func TestCLIInstallArchiveWithBadSig(t *testing.T) {
	_, archive := signedCatalogue(t)
	other := signV2(t, t.TempDir())
	_, _, err := runPluginCmd(t, "install", archive, "--sig", other+".minisig", "--yes")
	if err == nil || !strings.Contains(err.Error(), other+".minisig") {
		t.Fatalf("err = %v", err)
	}
	if row := listRow(t); row != "" {
		t.Errorf("installed anyway: %q", row)
	}
}

func TestCLIInstallArchiveAdjacentSig(t *testing.T) {
	_, archive := signedCatalogue(t)
	// A copy elsewhere, with its signature beside it and no catalogue entry
	// needed: the key alone identifies Acme.
	dir := t.TempDir()
	for _, f := range []string{archive, archive + ".minisig"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, stderr, err := runPluginCmd(t, "install", filepath.Join(dir, filepath.Base(archive)), "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(out, "Signer: Signed by Acme (author github:alice)") {
		t.Errorf("install output = %q", out)
	}
	if row := listRow(t); !strings.Contains(row, "Signed by Acme") {
		t.Errorf("list row = %q", row)
	}
}

func TestCLIInstallArchiveIdentified(t *testing.T) {
	_, archive := signedCatalogue(t)
	// Without its signature file the archive is found in the catalogue by checksum.
	dir := t.TempDir()
	b, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(dir, filepath.Base(archive))
	if err := os.WriteFile(copyPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runPluginCmd(t, "install", copyPath, "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if row := listRow(t); !strings.Contains(row, "Signed by Acme") {
		t.Errorf("list row = %q", row)
	}
}

func TestCLISignerChangeNeedsForce(t *testing.T) {
	signedCatalogue(t)
	if _, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	_, _, err := runPluginCmd(t, "install", redisJSDir, "--yes")
	if err == nil || err.Error() != "redis-js is installed Signed by Acme; this one is Unsigned. Pass --force to replace it" {
		t.Fatalf("err = %v", err)
	}
	if row := listRow(t); !strings.Contains(row, "Signed by Acme") {
		t.Errorf("list row after refusal = %q", row)
	}
	if _, stderr, err := runPluginCmd(t, "install", redisJSDir, "--yes", "--force"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if row := listRow(t); !strings.Contains(row, "Unsigned") {
		t.Errorf("list row after --force = %q", row)
	}
}

func TestPluginDevReplacesSignedPlugin(t *testing.T) {
	signedCatalogue(t)
	if _, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	out, _, err := runPluginCmd(t, "dev", copyDir(t, redisJSDir), "--once")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if row := listRow(t); !strings.Contains(row, "Unsigned") {
		t.Errorf("list row = %q", row)
	}
}

// copyArchive copies archive (and, with sig, its .minisig) into a new folder
// and returns the copy's path.
func copyArchive(t *testing.T, archive, sig string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), filepath.Base(archive))
	b, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if sig != "" {
		s, err := os.ReadFile(sig)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst+".minisig", s, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func TestCLIInstallArchiveAdjacentSigUnknownKey(t *testing.T) {
	_, archive := signedCatalogue(t)
	// No configured source has the signing key: the adjacent signature
	// cannot be checked, so the archive installs as Unsigned with a warning.
	t.Setenv("PYRO_PLUGIN_SOURCES", "")
	copyPath := copyArchive(t, archive, archive+".minisig")
	out, stderr, err := runPluginCmd(t, "install", copyPath, "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if want := "warning: " + copyPath + ".minisig not checked: no configured source has its key"; !strings.Contains(stderr, want) {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	if !strings.Contains(out, "Signer: Unsigned") {
		t.Errorf("install output = %q", out)
	}
	if row := listRow(t); !strings.Contains(row, "Unsigned") {
		t.Errorf("list row = %q", row)
	}
}

func TestCLIInstallArchiveAdjacentSigTampered(t *testing.T) {
	_, archive := signedCatalogue(t)
	// The key is Acme's but the signature is for other bytes: refused.
	other := signV2(t, t.TempDir())
	copyPath := copyArchive(t, other, archive+".minisig")
	_, _, err := runPluginCmd(t, "install", copyPath, "--yes")
	if err == nil || !strings.Contains(err.Error(), copyPath+".minisig") {
		t.Fatalf("err = %v", err)
	}
	if row := listRow(t); row != "" {
		t.Errorf("installed anyway: %q", row)
	}
}

func TestCLIInstallArchiveExplicitSigUnknownKey(t *testing.T) {
	_, archive := signedCatalogue(t)
	t.Setenv("PYRO_PLUGIN_SOURCES", "")
	copyPath := copyArchive(t, archive, "")
	_, _, err := runPluginCmd(t, "install", copyPath, "--sig", archive+".minisig", "--yes")
	if err == nil || !strings.Contains(err.Error(), "no trusted plugin source has keys") {
		t.Fatalf("err = %v", err)
	}
	if row := listRow(t); row != "" {
		t.Errorf("installed anyway: %q", row)
	}
}
