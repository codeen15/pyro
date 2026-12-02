package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

// runPluginCmd runs `pyro plugin <args>` in-process.
func runPluginCmd(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := pluginCmd()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errb.String(), err
}

// packExample packs plugins/examples/redis-js into dir and returns the archive path.
func packExample(t *testing.T, dir string) string {
	t.Helper()
	archive := filepath.Join(dir, "redis-js-0.1.0.pyro-plugin")
	if _, _, err := runPluginCmd(t, "pack", filepath.Join("..", "..", "plugins", "examples", "redis-js"), "-o", archive); err != nil {
		t.Fatal(err)
	}
	return archive
}

func TestKeygenSignIndex(t *testing.T) {
	t.Setenv("PYRO_SIGNING_PASSWORD", "pw")
	dir := t.TempDir()
	base := filepath.Join(dir, "k")
	out, _, err := runPluginCmd(t, "keygen", "--out", base)
	if err != nil {
		t.Fatal(err)
	}
	pubText, err := os.ReadFile(base + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := plugin.ParsePublicKey(string(pubText))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, pub.String()) || !strings.Contains(out, `PYRO_PLUGIN_SOURCES="`) {
		t.Errorf("keygen output lacks the key or the sources line:\n%s", out)
	}
	if _, err := os.Stat(base + ".key"); err != nil {
		t.Fatal(err)
	}

	pubDir := filepath.Join(dir, "catalogue")
	if err := os.Mkdir(pubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := packExample(t, pubDir)
	// A newer version without a signature is listed unsigned, with a warning.
	src := filepath.Join("..", "..", "plugins", "examples", "redis-js")
	v2 := filepath.Join(dir, "redis-js-v2")
	if err := os.Mkdir(v2, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"pyro-plugin.yaml", "plugin.js"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		if f == "pyro-plugin.yaml" {
			b = bytes.Replace(b, []byte("version: 0.1.0"), []byte("version: 0.2.0"), 1)
		}
		if err := os.WriteFile(filepath.Join(v2, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := runPluginCmd(t, "pack", v2, "-o", filepath.Join(pubDir, "redis-js-0.2.0.pyro-plugin")); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(archive)

	if _, _, err := runPluginCmd(t, "sign", archive, "--key", base+".key", "--author", "github:alice"); err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(archive + ".minisig")
	if err != nil {
		t.Fatal(err)
	}
	note, _, err := plugin.VerifyNote([]plugin.PublicKey{pub}, sig)
	if err != nil {
		t.Fatal(err)
	}
	if note.Name != "redis-js" || note.Version != "0.1.0" || note.Author != "github:alice" {
		t.Errorf("note = %+v", note)
	}
	if _, _, err := plugin.VerifyArchive([]plugin.PublicKey{pub}, data, sig); err != nil {
		t.Errorf("archive does not verify: %v", err)
	}

	_, warn, err := runPluginCmd(t, "index", pubDir, "--base-url", "https://example.com/p")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warn, "redis-js-0.2.0.pyro-plugin") {
		t.Errorf("no warning for the unsigned archive: %q", warn)
	}
	first, err := os.ReadFile(filepath.Join(pubDir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx plugin.Index
	if err := json.Unmarshal(first, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Plugins) != 2 {
		t.Fatalf("entries = %+v", idx.Plugins)
	}
	// Sorted by version within the name; the unsigned one carries no signature.
	e := &idx.Plugins[0]
	if idx.Plugins[1].Version != "0.2.0" || idx.Plugins[1].Signature != "" || idx.Plugins[1].Author != "" {
		t.Errorf("unsigned entry = %+v", idx.Plugins[1])
	}
	if e.Version != "0.1.0" {
		t.Fatalf("entries out of order: %+v", idx.Plugins)
	}
	if e.Name != "redis-js" || e.Author != "github:alice" || e.SHA256 != plugin.Checksum(data) ||
		e.URL != "https://example.com/p/redis-js-0.1.0.pyro-plugin" || e.Title == "" || len(e.Kinds) != 1 {
		t.Errorf("entry = %+v", *e)
	}
	if _, _, err := plugin.VerifyNote([]plugin.PublicKey{pub}, []byte(e.Signature)); err != nil {
		t.Errorf("entry signature does not verify: %v", err)
	}

	if _, _, err := runPluginCmd(t, "index", pubDir, "--base-url", "https://example.com/p"); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(pubDir, "index.json"))
	if !bytes.Equal(first, second) {
		t.Error("index output differs between runs")
	}
}

func TestKeygenRefusesOverwrite(t *testing.T) {
	t.Setenv("PYRO_SIGNING_PASSWORD", "pw")
	base := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(base+".pub", []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runPluginCmd(t, "keygen", "--out", base); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(base + ".pub"); string(b) != "keep" {
		t.Error("existing file was overwritten")
	}
	if _, err := os.Stat(base + ".key"); err == nil {
		t.Error("wrote the key although the public file exists")
	}
}

func TestKeygenRefusesEmptyPassword(t *testing.T) {
	t.Setenv("PYRO_SIGNING_PASSWORD", "")
	// No terminal on stdin in tests, so there is nothing to prompt.
	base := filepath.Join(t.TempDir(), "k")
	if _, _, err := runPluginCmd(t, "keygen", "--out", base); err == nil {
		t.Fatal("expected an error without a password")
	}
}

func TestSignRejectsBadAuthor(t *testing.T) {
	t.Setenv("PYRO_SIGNING_PASSWORD", "pw")
	dir := t.TempDir()
	archive := packExample(t, dir)
	_, _, err := runPluginCmd(t, "sign", archive, "--key", filepath.Join(dir, "none.key"), "--author", "alice smith")
	if err == nil || !strings.Contains(err.Error(), "author") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(archive + ".minisig"); err == nil {
		t.Error("wrote a signature")
	}
}

func TestPackIsDeterministic(t *testing.T) {
	first, err := os.ReadFile(packExample(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		again, err := os.ReadFile(packExample(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, again) {
			t.Fatalf("pack %d differs from the first", i+2)
		}
	}
	zr, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if !f.Modified.Equal(packTime) {
			t.Errorf("%s modified %v, want %v", f.Name, f.Modified, packTime)
		}
	}
	if strings.Join(names, ",") != plugin.ManifestFile+",plugin.js" {
		t.Errorf("entries = %v", names)
	}
}
