package plugin

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"aead.dev/minisign"
)

// Encrypting a key is deliberately expensive (scrypt, 1 GiB), so the tests
// share one generated key pair.
var (
	signOnce     sync.Once
	signPub      []byte
	signPriv     minisign.PrivateKey
	signKeyErr   error
	signKeyBytes []byte
)

func testKey(t *testing.T) ([]byte, minisign.PrivateKey) {
	t.Helper()
	signOnce.Do(func() {
		signPub, signKeyBytes, signKeyErr = GenerateKey("pw")
		if signKeyErr == nil {
			signPriv, signKeyErr = LoadPrivateKey(signKeyBytes, "pw")
		}
	})
	if signKeyErr != nil {
		t.Fatal(signKeyErr)
	}
	return signPub, signPriv
}

func mustKey(t *testing.T, text string) PublicKey {
	t.Helper()
	k, err := ParsePublicKey(text)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var testNote = Note{Name: "tcp", Version: "0.1.0", Author: "github:alice"}

func TestNoteRoundTrip(t *testing.T) {
	const want = "pyro-plugin name=tcp version=0.1.0 author=github:alice"
	if got := testNote.String(); got != want {
		t.Fatalf("String = %q", got)
	}
	n, err := ParseNote(want)
	if err != nil || n != testNote {
		t.Fatalf("ParseNote = %+v, %v", n, err)
	}
	for _, bad := range []string{
		"pyro-plugin name=tcp",
		"timestamp:1 file:x",
		want + " evil=1",
		"pyro-plugin name=tcp name=tcp version=0.1.0 author=a",
		"pyro-plugin version=0.1.0 name=tcp author=a",
		"pyro-plugin name=TCP version=0.1.0 author=a",
		"pyro-plugin name=tcp version=latest author=a",
		"pyro-plugin name=tcp version=0.1.0 author=",
	} {
		if _, err := ParseNote(bad); err == nil {
			t.Errorf("ParseNote(%q) accepted", bad)
		}
	}
}

func TestValidAuthor(t *testing.T) {
	for _, ok := range []string{"github:alice", "a@b.com", "org/team+x_y-z"} {
		if !ValidAuthor(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "has space", "new\nline", "a=b", strings.Repeat("a", 101)} {
		if ValidAuthor(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSignAndVerify(t *testing.T) {
	pub, priv := testKey(t)
	key := mustKey(t, string(pub))
	archive := []byte("zip bytes")
	sig, err := SignArchive(priv, archive, testNote)
	if err != nil {
		t.Fatal(err)
	}
	n, k, err := VerifyArchive([]PublicKey{key}, archive, sig)
	if err != nil || n != testNote || k.ID() != key.ID() {
		t.Fatalf("VerifyArchive = %+v, %v, %v", n, k.ID(), err)
	}
	n, k, err = VerifyNote([]PublicKey{key}, sig)
	if err != nil || n != testNote || k.ID() != key.ID() {
		t.Fatalf("VerifyNote = %+v, %v, %v", n, k.ID(), err)
	}
	if _, err := SignArchive(priv, archive, Note{Name: "Bad Name", Version: "1.0.0", Author: "a"}); err == nil {
		t.Error("signed an invalid note")
	}
}

func TestVerifyRejects(t *testing.T) {
	pub, priv := testKey(t)
	key := mustKey(t, string(pub))
	archive := []byte("zip bytes")
	sig, err := SignArchive(priv, archive, testNote)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := VerifyArchive([]PublicKey{key}, []byte("zip byteS"), sig); !errors.Is(err, ErrBadSignature) {
		t.Errorf("changed archive: %v", err)
	}
	if _, _, err := VerifyNote([]PublicKey{key}, sig); err != nil {
		t.Errorf("VerifyNote with changed archive should still pass: %v", err)
	}

	forged := []byte(strings.Replace(string(sig), "author=github:alice", "author=github:mallory", 1))
	if string(forged) == string(sig) {
		t.Fatal("edit did not apply")
	}
	if _, _, err := VerifyArchive([]PublicKey{key}, archive, forged); !errors.Is(err, ErrBadSignature) {
		t.Errorf("forged comment, archive: %v", err)
	}
	if _, _, err := VerifyNote([]PublicKey{key}, forged); !errors.Is(err, ErrBadSignature) {
		t.Errorf("forged comment, note: %v", err)
	}

	otherPub, _, err := minisign.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	other := mustKey(t, otherPub.String())
	if _, _, err := VerifyArchive([]PublicKey{other}, archive, sig); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("other key, archive: %v", err)
	}
	if _, _, err := VerifyNote([]PublicKey{other}, sig); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("other key, note: %v", err)
	}
	if _, _, err := VerifyNote([]PublicKey{key}, []byte("not a signature")); !errors.Is(err, ErrBadSignature) {
		t.Errorf("garbage signature: %v", err)
	}
}

func TestSignatureIsPrehashed(t *testing.T) {
	_, priv := testKey(t)
	sig, err := SignArchive(priv, []byte("x"), testNote)
	if err != nil {
		t.Fatal(err)
	}
	var s minisign.Signature
	if err := s.UnmarshalText(sig); err != nil {
		t.Fatal(err)
	}
	if s.Algorithm != minisign.HashEdDSA {
		t.Errorf("algorithm = %#x, want HashEdDSA", s.Algorithm)
	}
	if s.UntrustedComment != "signature from pyro" || s.TrustedComment != testNote.String() {
		t.Errorf("comments = %q / %q", s.UntrustedComment, s.TrustedComment)
	}
}

func TestParsePublicKey(t *testing.T) {
	pub, priv := testKey(t)
	file := string(pub)
	lines := strings.Split(strings.TrimSpace(file), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "untrusted comment:") {
		t.Fatalf("unexpected .pub contents %q", file)
	}
	fromFile := mustKey(t, file)
	bare := mustKey(t, lines[1])
	if fromFile.String() != bare.String() || bare.String() != lines[1] {
		t.Errorf("keys differ: %q vs %q", fromFile, bare)
	}
	if id := bare.ID(); len(id) != 16 || id != strings.ToUpper(id) {
		t.Errorf("ID = %q", id)
	}
	if got := strings.TrimPrefix(lines[0], "untrusted comment: minisign public key: "); got != bare.ID() {
		t.Errorf("ID %q != comment %q", bare.ID(), got)
	}
	if got := fmt.Sprintf("%016X", priv.ID()); got != bare.ID() {
		t.Errorf("ID %q != private key ID %q", bare.ID(), got)
	}

	for _, bad := range []string{
		"RWQ garbage",
		"",
		lines[1][:20],
		lines[1] + "AAAA",
		strings.Replace(lines[1], lines[1][10:12], lines[1][10:12]+" ", 1),
		"untrusted comment: only a comment",
	} {
		if _, err := ParsePublicKey(bad); err == nil {
			t.Errorf("ParsePublicKey(%q) accepted", bad)
		}
	}
}

func TestLoadPrivateKeyWrongPassword(t *testing.T) {
	testKey(t)
	if _, err := LoadPrivateKey(signKeyBytes, "wrong"); err == nil {
		t.Error("wrong password accepted")
	}
}
