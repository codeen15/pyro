package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	acmeProv = Provenance{Source: "Acme", Signer: "Acme", Author: "github:alice", Verified: true}
	pyroProv = Provenance{Source: "Pyro", Signer: "Pyro", Author: "github:pyro", Verified: true}
)

func redisJSDir() string {
	return filepath.Join("..", "..", "..", "plugins", "examples", "redis-js")
}

func openTemp(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, dir
}

func TestInstallRecordsProvenance(t *testing.T) {
	m, dir := openTemp(t)
	info, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv})
	if err != nil {
		t.Fatal(err)
	}
	if info.Provenance != acmeProv {
		t.Fatalf("provenance = %+v", info.Provenance)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Close)
	got, err := again.Get("redis-js")
	if err != nil || got.Provenance != acmeProv {
		t.Fatalf("after reopen: %+v, %v", got.Provenance, err)
	}
}

func TestInstallSignerChangeNeedsReplace(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv, Approve: true}); err != nil {
		t.Fatal(err)
	}
	_, err := m.InstallDirWith(redisJSDir(), InstallOptions{})
	var sc *SignerChangedError
	if !errors.As(err, &sc) || sc.From != "Signed by Acme" || sc.To != "Unsigned" || sc.Name != "redis-js" {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "redis-js is installed Signed by Acme; this one is Unsigned") {
		t.Fatalf("message = %q", err)
	}
	got, _ := m.Get("redis-js")
	if got.Provenance != acmeProv || !got.Approved {
		t.Fatalf("plugin changed: %+v approved=%v", got.Provenance, got.Approved)
	}

	info, err := m.InstallDirWith(redisJSDir(), InstallOptions{Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	if info.Approved || info.Provenance != (Provenance{}) {
		t.Fatalf("after replace: approved=%v provenance=%+v", info.Approved, info.Provenance)
	}
}

func TestInstallSameSignerKeepsApproval(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Approve("redis-js"); err != nil {
		t.Fatal(err)
	}
	info, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv})
	if err != nil || !info.Approved {
		t.Fatalf("approved = %v, err = %v", info.Approved, err)
	}
}

func TestInstallUnsignedToSignedNoConfirm(t *testing.T) {
	m, _ := openTemp(t)
	if _, err := m.InstallDir(redisJSDir(), true); err != nil {
		t.Fatal(err)
	}
	info, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: pyroProv})
	if err != nil {
		t.Fatal(err)
	}
	if info.Approved || info.Provenance != pyroProv {
		t.Fatalf("approved=%v provenance=%+v", info.Approved, info.Provenance)
	}
}

func TestInstallSignerChangeResetsApprovalEvenWithApprove(t *testing.T) {
	// Approve in the same call applies after the reset, so it still sticks.
	m, _ := openTemp(t)
	if _, err := m.InstallDir(redisJSDir(), false); err != nil {
		t.Fatal(err)
	}
	info, err := m.InstallDirWith(redisJSDir(), InstallOptions{Provenance: acmeProv, Approve: true})
	if err != nil || !info.Approved {
		t.Fatalf("approved=%v err=%v", info.Approved, err)
	}
}

func TestInstallExpectMismatch(t *testing.T) {
	m, _ := openTemp(t)
	_, err := m.InstallDirWith(redisJSDir(), InstallOptions{Expect: &Note{Name: "redis-js", Version: "9.9.9"}})
	if err == nil || !strings.Contains(err.Error(), "9.9.9") || !strings.Contains(err.Error(), "0.1.0") {
		t.Fatalf("err = %v", err)
	}
	if len(m.List()) != 0 {
		t.Fatalf("installed: %+v", m.List())
	}
	if _, err := os.Stat(filepath.Join(m.Dir(), "redis-js")); err == nil {
		t.Fatal("plugin folder exists")
	}
}
