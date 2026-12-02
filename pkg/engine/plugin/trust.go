package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const trustFile = "sources.json"

// Revocation is a version a source withdraws: it is no longer listed or
// installed, and an installed copy from that source stops running. An empty
// Version withdraws every version.
type Revocation struct {
	Name    string `yaml:"name" json:"name"`
	Version string `yaml:"version,omitempty" json:"version,omitempty"`
	Reason  string `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// Matches reports whether r withdraws name@version.
func (r Revocation) Matches(name, version string) bool {
	return r.Name == name && (r.Version == "" || r.Version == version)
}

func revokedBy(rs []Revocation, name, version string) (Revocation, bool) {
	for _, r := range rs {
		if r.Matches(name, version) {
			return r, true
		}
	}
	return Revocation{}, false
}

// SourceStatus says how a source's index was checked.
type SourceStatus struct {
	Source string `json:"source"`
	// IndexSigned: the index itself was signed and fresh (keyed sources).
	IndexSigned bool  `json:"indexSigned"`
	Signed      int64 `json:"signed,omitempty"`  // Unix seconds
	Expires     int64 `json:"expires,omitempty"` // Unix seconds
}

// TrustStore remembers, per keyed source, the signing time of the newest
// signed index accepted, in <plugins dir>/sources.json. Once a source has
// served a signed index, an older one (rollback) or an unsigned one is
// refused. Processes sharing a plugins folder share the record.
type TrustStore struct{ dir string }

// OpenTrustStore keeps its record in dir (the plugins folder).
func OpenTrustStore(dir string) *TrustStore { return &TrustStore{dir: dir} }

type trustRecord struct {
	IndexURL string `json:"indexUrl"`
	Signed   int64  `json:"signed"`
}

type trustState struct {
	Sources map[string]trustRecord `json:"sources"`
}

func (t *TrustStore) read() (trustState, error) {
	st := trustState{Sources: map[string]trustRecord{}}
	data, err := os.ReadFile(filepath.Join(t.dir, trustFile))
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("plugin sources record: %w", err)
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("plugin sources record: %w", err)
	}
	if st.Sources == nil {
		st.Sources = map[string]trustRecord{}
	}
	return st, nil
}

// last is the newest signing time accepted from s (0 = none). A record for
// another index URL under the same name does not count: that is a new source.
func (t *TrustStore) last(s Source) (int64, error) {
	if t == nil {
		return 0, nil
	}
	st, err := t.read()
	if err != nil {
		return 0, err
	}
	rec, ok := st.Sources[strings.ToLower(s.Name)]
	if !ok || rec.IndexURL != s.IndexURL {
		return 0, nil
	}
	return rec.Signed, nil
}

// record keeps signed as s's newest accepted signing time, unless a newer
// one is already recorded.
func (t *TrustStore) record(s Source, signed int64) error {
	if t == nil {
		return nil
	}
	unlock, err := lockState(t.dir)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := t.read()
	if err != nil {
		return err
	}
	key := strings.ToLower(s.Name)
	if rec, ok := st.Sources[key]; ok && rec.IndexURL == s.IndexURL && rec.Signed >= signed {
		return nil
	}
	st.Sources[key] = trustRecord{IndexURL: s.IndexURL, Signed: signed}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(t.dir, "."+trustFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(t.dir, trustFile)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// readSource fetches s's index and, for a keyed source, its signature
// (<index-url>.minisig). A signature present must verify under s's keys, be
// unexpired and be no older than the last one accepted; once one was
// accepted, a missing signature is refused. A keyed source that has never
// signed its index is read as before (its entries are still verified one by
// one), and its revocations are ignored: without a signature anyone who can
// change the index could use them to switch plugins off.
func (c Catalog) readSource(ctx context.Context, s Source) (*Index, SourceStatus, error) {
	st := SourceStatus{Source: s.Name}
	idx, raw, err := fetchIndex(ctx, s.IndexURL)
	if err != nil {
		return nil, st, err
	}
	if !s.Keyed() {
		return idx, st, nil
	}
	last, err := c.Trust.last(s)
	if err != nil {
		return nil, st, err
	}
	sig, err := getOptional(ctx, indexSigURL(s.IndexURL), 64<<10)
	if err != nil {
		return nil, st, fmt.Errorf("fetching the index signature: %w", err)
	}
	// A host that answers every path (an HTML fallback page, an empty 200)
	// has no signature there either: only a minisign file counts.
	if !bytes.HasPrefix(bytes.TrimSpace(sig), []byte("untrusted comment:")) {
		sig = nil
	}
	if sig == nil {
		if last > 0 {
			return nil, st, fmt.Errorf("%w: %s is missing", ErrIndexUnsigned, indexSigURL(s.IndexURL))
		}
		idx.Revoked = nil
		return idx, st, nil
	}
	n, _, err := VerifyIndex(s.Keys, raw, sig)
	if err != nil {
		return nil, st, fmt.Errorf("index signature: %w", err)
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	if err := checkFresh(n, now(), last); err != nil {
		return nil, st, err
	}
	if err := c.Trust.record(s, n.Signed); err != nil {
		return nil, st, err
	}
	st.IndexSigned, st.Signed, st.Expires = true, n.Signed, n.Expires
	return idx, st, nil
}

// indexSigURL is where a source's index signature lives.
func indexSigURL(indexURL string) string {
	u, err := url.Parse(indexURL)
	if err != nil {
		return indexURL + ".minisig"
	}
	u.Path += ".minisig"
	return u.String()
}
