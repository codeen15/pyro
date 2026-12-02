package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

// signIndex rebuilds dir's index signed with the shared catalogue key, with
// the given extra index arguments.
func signIndex(t *testing.T, dir string, extra ...string) {
	t.Helper()
	keyFile := filepath.Join(t.TempDir(), "acme.key")
	if err := os.WriteFile(keyFile, catalogueKey.priv, 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"index", dir, "--key", keyFile}, extra...)
	if _, stderr, err := runPluginCmd(t, args...); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
}

func TestCLIIndexKeySignsIndex(t *testing.T) {
	dir, _ := signedCatalogue(t)
	signIndex(t, dir, "--valid-days", "7")
	data, _ := os.ReadFile(filepath.Join(dir, "index.json"))
	sig, err := os.ReadFile(filepath.Join(dir, "index.json.minisig"))
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := plugin.ParsePublicKey(string(catalogueKey.pub))
	n, _, err := plugin.VerifyIndex([]plugin.PublicKey{pub}, data, sig)
	if err != nil {
		t.Fatal(err)
	}
	if d := n.Expires - n.Signed; d != 7*24*3600 {
		t.Errorf("valid for %d s", d)
	}
}

func TestCLIOutdatedAndUpdate(t *testing.T) {
	dir, _ := signedCatalogue(t)
	if _, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	out, _, err := runPluginCmd(t, "outdated")
	if err != nil || !strings.Contains(out, "up to date") {
		t.Fatalf("outdated = %q, %v", out, err)
	}
	signV2(t, dir)
	signIndex(t, dir)
	out, stderr, err := runPluginCmd(t, "outdated")
	if err != nil || !strings.Contains(out, "0.1.0     -> 0.2.0") || !strings.Contains(out, "Acme") {
		t.Fatalf("outdated = %q, %v\n%s", out, err, stderr)
	}
	out, stderr, err = runPluginCmd(t, "update", "--yes")
	if err != nil || !strings.Contains(out, "Updated redis-js 0.1.0 -> 0.2.0 (Signed by Acme)") {
		t.Fatalf("update = %q, %v\n%s", out, err, stderr)
	}
	if row := listRow(t); !strings.Contains(row, "0.2.0") || !strings.Contains(row, "ready") {
		t.Errorf("list row = %q", row)
	}
	if out, _, _ := runPluginCmd(t, "update"); !strings.Contains(out, "Everything is up to date.") {
		t.Errorf("second update = %q", out)
	}
}

func TestCLIRevokedVersion(t *testing.T) {
	dir, _ := signedCatalogue(t)
	if _, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	revoked := filepath.Join(t.TempDir(), "revoked.yaml")
	if err := os.WriteFile(revoked, []byte("- name: redis-js\n  version: 0.1.0\n  reason: leaks credentials\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	signIndex(t, dir, "--revoked", revoked)
	out, stderr, err := runPluginCmd(t, "outdated")
	if err != nil || !strings.Contains(out, "REVOKED: leaks credentials") {
		t.Fatalf("outdated = %q, %v\n%s", out, err, stderr)
	}
	if row := listRow(t); !strings.Contains(row, "revoked") {
		t.Errorf("list row = %q", row)
	}
	_, _, err = runPluginCmd(t, "install", "redis-js@0.1.0", "--force")
	if err == nil || !strings.Contains(err.Error(), "revoked by Acme: leaks credentials") {
		t.Fatalf("install err = %v", err)
	}
}

func TestCLIDowngradeNeedsForce(t *testing.T) {
	dir, _ := signedCatalogue(t)
	signV2(t, dir)
	if _, _, err := runPluginCmd(t, "index", dir); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	_, _, err := runPluginCmd(t, "install", "redis-js@0.1.0")
	if err == nil || !strings.Contains(err.Error(), "redis-js 0.2.0 is installed; 0.1.0 is older. Pass --force") {
		t.Fatalf("err = %v", err)
	}
	if _, stderr, err := runPluginCmd(t, "install", "redis-js@0.1.0", "--force", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if row := listRow(t); !strings.Contains(row, "0.1.0") {
		t.Errorf("list row = %q", row)
	}
}

func TestCLIRequireSigned(t *testing.T) {
	signedCatalogue(t)
	t.Setenv("PYRO_PLUGIN_REQUIRE_SIGNED", "1")
	_, _, err := runPluginCmd(t, "install", redisJSDir, "--yes")
	if err == nil || !strings.Contains(err.Error(), "unsigned plugins are blocked by policy") {
		t.Fatalf("folder install err = %v", err)
	}
	if _, stderr, err := runPluginCmd(t, "install", "redis-js", "--yes"); err != nil {
		t.Fatalf("signed install: %v\n%s", err, stderr)
	}
	if row := listRow(t); !strings.Contains(row, "ready") {
		t.Errorf("list row = %q", row)
	}
}
