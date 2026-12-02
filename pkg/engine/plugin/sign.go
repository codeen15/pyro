package plugin

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"aead.dev/minisign"
)

// Plugin archives are signed with minisign (prehashed Ed25519), so the stock
// `minisign -V` verifies them. The signature's trusted comment carries the
// plugin's name, version and author, which makes them tamper-evident: changing
// any of them invalidates the comment signature.

// Errors wrapped by the verification functions.
var (
	ErrBadSignature = errors.New("signature does not verify")
	ErrUnknownKey   = errors.New("signature was made by an unknown key")
)

const (
	notePrefix       = "pyro-plugin "
	untrustedComment = "signature from pyro"
	maxAuthorLen     = 100
)

var authorRe = regexp.MustCompile(`^[A-Za-z0-9._:@/+-]+$`)

// ValidAuthor reports whether s can be used as a signed author: non-empty,
// at most 100 characters from letters, digits and ._:@/+-.
func ValidAuthor(s string) bool {
	return s != "" && len(s) <= maxAuthorLen && authorRe.MatchString(s)
}

// Note is what a signature vouches for: which plugin, which version, and who
// published it.
type Note struct {
	Name    string
	Version string
	Author  string
}

// String renders the note as a minisign trusted comment.
func (n Note) String() string {
	return notePrefix + "name=" + n.Name + " version=" + n.Version + " author=" + n.Author
}

func (n Note) validate() error {
	switch {
	case !nameRe.MatchString(n.Name):
		return fmt.Errorf("invalid plugin name %q", n.Name)
	case !versionRe.MatchString(n.Version):
		return fmt.Errorf("invalid plugin version %q", n.Version)
	case !ValidAuthor(n.Author):
		return fmt.Errorf("invalid author %q", n.Author)
	}
	return nil
}

// ParseNote parses a trusted comment written by Note.String. It is strict:
// exactly the three fields, in order, each valid.
func ParseNote(s string) (Note, error) {
	rest, ok := strings.CutPrefix(s, notePrefix)
	if !ok {
		return Note{}, errors.New("signature note is not a pyro plugin note")
	}
	fields := strings.Split(rest, " ")
	if len(fields) != 3 {
		return Note{}, errors.New("signature note must have name, version and author")
	}
	var n Note
	for i, key := range []string{"name", "version", "author"} {
		v, ok := strings.CutPrefix(fields[i], key+"=")
		if !ok {
			return Note{}, fmt.Errorf("signature note: expected %s= in field %d", key, i+1)
		}
		switch key {
		case "name":
			n.Name = v
		case "version":
			n.Version = v
		default:
			n.Author = v
		}
	}
	if err := n.validate(); err != nil {
		return Note{}, fmt.Errorf("signature note: %w", err)
	}
	return n, nil
}

// PublicKey is a minisign public key.
type PublicKey struct {
	key minisign.PublicKey
	raw ed25519.PublicKey
}

// ParsePublicKey reads a key given as bare base64 (the second line of a .pub
// file) or as the full text of a .pub file.
func ParsePublicKey(text string) (PublicKey, error) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "untrusted comment:") {
		_, rest, found := strings.Cut(text, "\n")
		if !found {
			return PublicKey{}, errors.New("public key file has no key line")
		}
		text = strings.TrimSpace(rest)
	}
	if text == "" || strings.ContainsAny(text, " \t\r\n") {
		return PublicKey{}, errors.New("invalid public key")
	}
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return PublicKey{}, fmt.Errorf("invalid public key: %w", err)
	}
	if len(b) != 2+8+ed25519.PublicKeySize {
		return PublicKey{}, errors.New("invalid public key length")
	}
	if binary.LittleEndian.Uint16(b[:2]) != minisign.EdDSA {
		return PublicKey{}, errors.New("unsupported public key algorithm")
	}
	var k PublicKey
	if err := k.key.UnmarshalText([]byte(text)); err != nil {
		return PublicKey{}, fmt.Errorf("invalid public key: %w", err)
	}
	k.raw = ed25519.PublicKey(b[10:])
	return k, nil
}

// ID is the key ID as minisign prints it: 16 upper-case hex digits.
func (k PublicKey) ID() string { return fmt.Sprintf("%016X", k.key.ID()) }

// String is the key as bare base64.
func (k PublicKey) String() string { return k.key.String() }

// GenerateKey makes a key pair. pub and encryptedPriv are the contents of a
// minisign .pub and .key file; the private key is encrypted with password.
func GenerateKey(password string) (pub, encryptedPriv []byte, err error) {
	pk, sk, err := minisign.GenerateKey(nil)
	if err != nil {
		return nil, nil, err
	}
	encryptedPriv, err = minisign.EncryptKey(password, sk)
	if err != nil {
		return nil, nil, err
	}
	// Written by hand because the library drops leading zeros from the ID.
	pub = []byte(fmt.Sprintf("untrusted comment: minisign public key: %016X\n%s\n", pk.ID(), pk))
	return pub, encryptedPriv, nil
}

// LoadPrivateKey decrypts the contents of a minisign .key file.
func LoadPrivateKey(data []byte, password string) (minisign.PrivateKey, error) {
	return minisign.DecryptKey(password, data)
}

// SignArchive signs the archive bytes, binding n into the signature. The
// result is the text of a .minisig file.
func SignArchive(priv minisign.PrivateKey, archive []byte, n Note) ([]byte, error) {
	if err := n.validate(); err != nil {
		return nil, err
	}
	// The reader signs the digest of what has been read so far, so read it all.
	r := minisign.NewReader(bytes.NewReader(archive))
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	return r.SignWithComments(priv, n.String(), untrustedComment), nil
}

// parseSig decodes sig and finds the key that made it.
func parseSig(keys []PublicKey, sig []byte) (minisign.Signature, PublicKey, error) {
	var s minisign.Signature
	if err := s.UnmarshalText(sig); err != nil {
		return s, PublicKey{}, fmt.Errorf("%w: %v", ErrBadSignature, err)
	}
	for _, k := range keys {
		if k.key.ID() == s.KeyID {
			return s, k, nil
		}
	}
	return s, PublicKey{}, fmt.Errorf("%w (key %016X)", ErrUnknownKey, s.KeyID)
}

func verifyComment(s minisign.Signature, k PublicKey) (Note, error) {
	if err := checkComment(s, k); err != nil {
		return Note{}, err
	}
	return ParseNote(s.TrustedComment)
}

// checkComment verifies the signature over the trusted comment.
func checkComment(s minisign.Signature, k PublicKey) error {
	msg := append(append([]byte{}, s.Signature[:]...), s.TrustedComment...)
	if !ed25519.Verify(k.raw, msg, s.CommentSignature[:]) {
		return ErrBadSignature
	}
	return nil
}

// verifyBytes checks sig over data (as `minisign -V` does) and the trusted
// comment's own signature, returning the comment and the key.
func verifyBytes(keys []PublicKey, data, sig []byte) (string, PublicKey, error) {
	s, k, err := parseSig(keys, sig)
	if err != nil {
		return "", PublicKey{}, err
	}
	r := minisign.NewReader(bytes.NewReader(data))
	if _, err := io.Copy(io.Discard, r); err != nil {
		return "", PublicKey{}, err
	}
	if !r.Verify(k.key, sig) {
		return "", PublicKey{}, ErrBadSignature
	}
	if err := checkComment(s, k); err != nil {
		return "", PublicKey{}, err
	}
	return s.TrustedComment, k, nil
}

// VerifyNote checks only the trusted comment's signature, which is enough to
// trust the note without having the archive (a catalogue lists plugins this
// way). It returns the note and the key that vouched for it.
func VerifyNote(keys []PublicKey, sig []byte) (Note, PublicKey, error) {
	s, k, err := parseSig(keys, sig)
	if err != nil {
		return Note{}, PublicKey{}, err
	}
	n, err := verifyComment(s, k)
	if err != nil {
		return Note{}, PublicKey{}, err
	}
	return n, k, nil
}

// VerifyArchive fully verifies the archive against sig (as `minisign -V`
// does), then returns the note and the key.
func VerifyArchive(keys []PublicKey, archive, sig []byte) (Note, PublicKey, error) {
	c, k, err := verifyBytes(keys, archive, sig)
	if err != nil {
		return Note{}, PublicKey{}, err
	}
	n, err := ParseNote(c)
	if err != nil {
		return Note{}, PublicKey{}, err
	}
	return n, k, nil
}

// SignatureNote reads the note out of sig WITHOUT verifying anything. It is
// for tools that build a catalogue from signatures they just made; anything
// that trusts a signature must use VerifyNote or VerifyArchive.
func SignatureNote(sig []byte) (Note, error) {
	var s minisign.Signature
	if err := s.UnmarshalText(sig); err != nil {
		return Note{}, fmt.Errorf("%w: %v", ErrBadSignature, err)
	}
	return ParseNote(s.TrustedComment)
}
