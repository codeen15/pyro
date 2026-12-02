package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"aead.dev/minisign"
)

// A keyed source can sign its whole index.json (the file next to it,
// <index-url>.minisig). The trusted comment carries when it was signed and
// when it stops being valid, so a client can refuse an index older than one
// it has already seen (rollback) or one that is no longer fresh (a frozen
// mirror hiding new versions and revocations). The note's prefix differs
// from a plugin note's, so neither signature can stand in for the other.

const indexNotePrefix = "pyro-index "

// ErrIndexRollback: a source served an index older than one already accepted.
var ErrIndexRollback = errors.New("plugin index is older than one already seen")

// ErrIndexExpired: a source's signed index is past its expiry.
var ErrIndexExpired = errors.New("plugin index has expired")

// ErrIndexUnsigned: a source whose index was signed before served one without
// a signature.
var ErrIndexUnsigned = errors.New("plugin index is no longer signed")

// IndexNote is what an index signature vouches for, as Unix seconds.
type IndexNote struct {
	Signed  int64
	Expires int64
}

func (n IndexNote) String() string {
	return indexNotePrefix + "signed=" + strconv.FormatInt(n.Signed, 10) + " expires=" + strconv.FormatInt(n.Expires, 10)
}

func (n IndexNote) validate() error {
	if n.Signed <= 0 || n.Expires <= n.Signed {
		return fmt.Errorf("index note: expiry must be after the signing time")
	}
	return nil
}

// ParseIndexNote parses a trusted comment written by IndexNote.String.
func ParseIndexNote(s string) (IndexNote, error) {
	rest, ok := strings.CutPrefix(s, indexNotePrefix)
	if !ok {
		return IndexNote{}, errors.New("signature note is not a pyro index note")
	}
	fields := strings.Split(rest, " ")
	if len(fields) != 2 {
		return IndexNote{}, errors.New("index note must have signed and expires")
	}
	var n IndexNote
	for i, key := range []string{"signed", "expires"} {
		v, ok := strings.CutPrefix(fields[i], key+"=")
		if !ok {
			return IndexNote{}, fmt.Errorf("index note: expected %s= in field %d", key, i+1)
		}
		t, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return IndexNote{}, fmt.Errorf("index note: %s: %w", key, err)
		}
		if i == 0 {
			n.Signed = t
		} else {
			n.Expires = t
		}
	}
	if err := n.validate(); err != nil {
		return IndexNote{}, err
	}
	return n, nil
}

// SignIndex signs the exact bytes of an index.json, binding n into the
// signature. The result is the text of index.json.minisig.
func SignIndex(priv minisign.PrivateKey, index []byte, n IndexNote) ([]byte, error) {
	if err := n.validate(); err != nil {
		return nil, err
	}
	r := minisign.NewReader(bytes.NewReader(index))
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	return r.SignWithComments(priv, n.String(), "index signature from pyro"), nil
}

// VerifyIndex checks an index signature against the source's keys and returns
// its note. It does not check freshness (see checkFresh).
func VerifyIndex(keys []PublicKey, index, sig []byte) (IndexNote, PublicKey, error) {
	c, k, err := verifyBytes(keys, index, sig)
	if err != nil {
		return IndexNote{}, PublicKey{}, err
	}
	n, err := ParseIndexNote(c)
	if err != nil {
		return IndexNote{}, PublicKey{}, fmt.Errorf("%w: %v", ErrBadSignature, err)
	}
	return n, k, nil
}

// checkFresh refuses an expired note, or one older than the last accepted
// signing time (0 = none seen).
func checkFresh(n IndexNote, now time.Time, lastSigned int64) error {
	if now.Unix() >= n.Expires {
		return fmt.Errorf("%w (expired %s)", ErrIndexExpired, time.Unix(n.Expires, 0).UTC().Format(time.RFC3339))
	}
	if n.Signed < lastSigned {
		return fmt.Errorf("%w (signed %s; already seen one signed %s)", ErrIndexRollback,
			time.Unix(n.Signed, 0).UTC().Format(time.RFC3339), time.Unix(lastSigned, 0).UTC().Format(time.RFC3339))
	}
	return nil
}
