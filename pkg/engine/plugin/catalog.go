package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrSourceUnavailable: a catalogue source needed to answer could not be
// read. Find's errors match it when a source failed and so the answer can't
// be trusted (the plugin may have been meant to come from that source).
var ErrSourceUnavailable = errors.New("plugin source unavailable")

// Provenance records where an installed plugin came from and who vouched for
// it.
type Provenance struct {
	Source   string `json:"source,omitempty"`
	Signer   string `json:"signer,omitempty"`
	Author   string `json:"author,omitempty"`
	KeyID    string `json:"keyId,omitempty"`
	Verified bool   `json:"verified"`
}

// Listing is an index entry as a catalogue source offers it. Author is the
// signed author (empty when unverified), never the entry's own claim.
//
// For a verified listing the signature covers the name, version and author
// (through the trusted comment, checked when listing) and the archive bytes
// (checked at install by Download). Title, description, kinds and repository
// are unsigned index metadata: the index can change them freely.
type Listing struct {
	IndexEntry
	Source   string `json:"source"`
	Signer   string `json:"signer,omitempty"`
	Verified bool   `json:"verified"`
	Author   string `json:"author,omitempty"`
}

// SourceError is a source that could not be read.
type SourceError struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

// Catalog reads plugins from several sources. Keyed sources list only entries
// whose signed note matches the entry; their archives are verified before
// they are returned.
type Catalog struct {
	Sources []Source
	Timeout time.Duration // per source index fetch; zero means 10 s
	// Trust remembers each keyed source's newest signed index, so an older
	// one is refused. Nil: nothing is remembered (signatures and expiry are
	// still checked).
	Trust *TrustStore
	// Now is the clock for index expiry (nil = time.Now).
	Now func() time.Time
}

const defaultSourceTimeout = 10 * time.Second

// sourceListings is one source's verified listings, or why it failed.
type sourceListings struct {
	src      Source
	listings []Listing
	revoked  []Revocation
	status   SourceStatus
	err      error
}

// fetch reads every source concurrently, each under its own timeout. The
// result is in source order.
func (c Catalog) fetch(ctx context.Context, srcs []Source) []sourceListings {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultSourceTimeout
	}
	out := make([]sourceListings, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			out[i] = sourceListings{src: s}
			idx, st, err := c.readSource(ctx, s)
			out[i].status = st
			if err != nil {
				out[i].err = err
				return
			}
			out[i].revoked = idx.Revoked
			out[i].listings = listEntries(s, idx.Plugins, idx.Revoked)
		}()
	}
	wg.Wait()
	return out
}

// listEntries labels a source's entries, leaving out revoked versions. A
// keyed source keeps only entries whose signature's note is valid under its
// keys and names the entry.
func listEntries(s Source, entries []IndexEntry, revoked []Revocation) []Listing {
	var out []Listing
	for _, e := range entries {
		if _, ok := revokedBy(revoked, e.Name, e.Version); ok {
			continue
		}
		if !s.Keyed() {
			out = append(out, Listing{IndexEntry: e, Source: s.Name})
			continue
		}
		n, _, err := verifyEntryNote(s, e)
		if err != nil {
			continue
		}
		out = append(out, Listing{IndexEntry: e, Source: s.Name, Signer: s.Signer(), Verified: true, Author: n.Author})
	}
	return out
}

// verifyEntryNote checks the entry's signed note against the source's keys
// and the entry's name, version and (when given) author.
func verifyEntryNote(s Source, e IndexEntry) (Note, PublicKey, error) {
	if e.Signature == "" {
		return Note{}, PublicKey{}, fmt.Errorf("%s@%s has no signature: %w", e.Name, e.Version, ErrBadSignature)
	}
	n, k, err := VerifyNote(s.Keys, []byte(e.Signature))
	if err != nil {
		return Note{}, PublicKey{}, err
	}
	if err := noteMatches(n, e.Name, e.Version, e.Author); err != nil {
		return Note{}, PublicKey{}, err
	}
	return n, k, nil
}

// noteMatches binds a signed note to what the index lists. author is checked
// only when non-empty.
func noteMatches(n Note, name, version, author string) error {
	if n.Name != name || n.Version != version || (author != "" && n.Author != author) {
		return fmt.Errorf("signature is for %s@%s by %s, not %s@%s: %w", n.Name, n.Version, n.Author, name, version, ErrBadSignature)
	}
	return nil
}

func sourceErrors(res []sourceListings) []SourceError {
	var out []SourceError
	for _, r := range res {
		if r.err != nil {
			out = append(out, SourceError{Source: r.src.Name, Error: r.err.Error()})
		}
	}
	return out
}

// newest returns one listing per name (its newest version), sorted by name.
func newest(ls []Listing) []Listing {
	latest := map[string]Listing{}
	for _, l := range ls {
		if cur, ok := latest[l.Name]; !ok || versionLess(cur.Version, l.Version) {
			latest[l.Name] = l
		}
	}
	out := make([]Listing, 0, len(latest))
	for _, l := range latest {
		out = append(out, l)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// Search matches name, title and description in every source. Rows are in
// source order, then by name, one per (source, name) at its newest version.
// Sources that fail are reported and the others still answer.
func (c Catalog) Search(ctx context.Context, q string) ([]Listing, []SourceError) {
	q = strings.ToLower(strings.TrimSpace(q))
	res := c.fetch(ctx, c.Sources)
	var out []Listing
	for _, r := range res {
		var hits []Listing
		for _, l := range r.listings {
			if q == "" || strings.Contains(strings.ToLower(l.Name+" "+l.Title+" "+l.Description), q) {
				hits = append(hits, l)
			}
		}
		out = append(out, newest(hits)...)
	}
	return out, sourceErrors(res)
}

func (c Catalog) source(name string) (Source, error) {
	names := make([]string, len(c.Sources))
	for i, s := range c.Sources {
		if strings.EqualFold(s.Name, name) {
			return s, nil
		}
		names[i] = s.Name
	}
	if len(names) == 0 {
		return Source{}, fmt.Errorf("unknown plugin source %q (no sources are configured)", name)
	}
	return Source{}, fmt.Errorf("unknown plugin source %q (configured: %s)", name, strings.Join(names, ", "))
}

// Find returns name from source, or from the first source in order that has
// it when source is empty; the newest version unless version is given. With
// no source, a source that fails before the one that has the plugin is an
// error: the plugin may have been meant to come from it.
func (c Catalog) Find(ctx context.Context, name, version, source string) (Listing, error) {
	srcs := c.Sources
	if source != "" {
		s, err := c.source(source)
		if err != nil {
			return Listing{}, err
		}
		srcs = []Source{s}
	}
	want := name
	if version != "" {
		want += "@" + version
	}
	var failed []string
	for _, r := range c.fetch(ctx, srcs) {
		if r.err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", r.src.Name, r.err))
			continue
		}
		var hits []Listing
		for _, l := range r.listings {
			if l.Name == name && (version == "" || l.Version == version) {
				hits = append(hits, l)
			}
		}
		if len(hits) == 0 {
			if rv, ok := revokedBy(r.revoked, name, version); ok && version != "" {
				why := ""
				if rv.Reason != "" {
					why = ": " + rv.Reason
				}
				return Listing{}, fmt.Errorf("%s was revoked by %s%s: %w", want, r.src.Name, why, ErrRevoked)
			}
			continue
		}
		if len(failed) > 0 {
			return Listing{}, fmt.Errorf("plugin %s is in source %s, but an earlier source could not be read (%s); name the source to install from it: %w", want, r.src.Name, strings.Join(failed, "; "), ErrSourceUnavailable)
		}
		sort.Slice(hits, func(a, b int) bool { return versionLess(hits[b].Version, hits[a].Version) })
		return hits[0], nil
	}
	if len(failed) > 0 {
		return Listing{}, fmt.Errorf("plugin %s not found; some sources could not be read (%s): %w, %w", want, strings.Join(failed, "; "), ErrSourceUnavailable, ErrNotFound)
	}
	if source != "" {
		return Listing{}, fmt.Errorf("plugin %s not found in source %s: %w", want, srcs[0].Name, ErrNotFound)
	}
	return Listing{}, fmt.Errorf("plugin %s not found in any plugin source: %w", want, ErrNotFound)
}

// Download fetches the listing's archive and checks its sha256. For a keyed
// source it then verifies the archive's signature and that the signed note
// names the listing, and returns that note for the manifest check (nil for a
// keyless source). Any failure is a refusal, never a downgrade to unsigned.
func (c Catalog) Download(ctx context.Context, l Listing) ([]byte, Provenance, *Note, error) {
	s, err := c.source(l.Source)
	if err != nil {
		return nil, Provenance{}, nil, err
	}
	base, err := url.Parse(s.IndexURL)
	if err != nil {
		return nil, Provenance{}, nil, fmt.Errorf("plugin source %s: bad index URL: %w", s.Name, err)
	}
	body, err := (&Index{base: base}).Download(ctx, l.IndexEntry)
	if err != nil {
		return nil, Provenance{}, nil, err
	}
	if !s.Keyed() {
		return body, Provenance{Source: s.Name}, nil, nil
	}
	if l.Signature == "" {
		return nil, Provenance{}, nil, fmt.Errorf("%s@%s from %s has no signature: %w", l.Name, l.Version, s.Name, ErrBadSignature)
	}
	n, k, err := VerifyArchive(s.Keys, body, []byte(l.Signature))
	if err != nil {
		return nil, Provenance{}, nil, fmt.Errorf("verifying %s@%s from %s: %w", l.Name, l.Version, s.Name, err)
	}
	if err := noteMatches(n, l.Name, l.Version, l.Author); err != nil {
		return nil, Provenance{}, nil, fmt.Errorf("verifying %s@%s from %s: %w", l.Name, l.Version, s.Name, err)
	}
	return body, Provenance{Source: s.Name, Signer: s.Signer(), Author: n.Author, KeyID: k.ID(), Verified: true}, &n, nil
}

// Identify looks an archive up by sha256 in the keyed sources (in order), so
// a plugin installed from a file can still show who signed it. A match whose
// signature does not verify against the bytes is an error. A match also
// returns the signed note, for the manifest check at install (InstallOptions
// Expect). No match gives a zero (unsigned) Provenance and a nil note, with
// the errors of the sources that could not be read.
func (c Catalog) Identify(ctx context.Context, archive []byte) (Provenance, *Note, []SourceError, error) {
	var keyed []Source
	for _, s := range c.Sources {
		if s.Keyed() {
			keyed = append(keyed, s)
		}
	}
	sum := Checksum(archive)
	res := c.fetch(ctx, keyed)
	errs := sourceErrors(res)
	for _, r := range res {
		for _, l := range r.listings {
			if !strings.EqualFold(l.SHA256, sum) {
				continue
			}
			n, k, err := VerifyArchive(r.src.Keys, archive, []byte(l.Signature))
			if err == nil {
				err = noteMatches(n, l.Name, l.Version, l.Author)
			}
			if err != nil {
				return Provenance{}, nil, errs, fmt.Errorf("archive matches %s@%s in %s, but its signature does not verify: %w", l.Name, l.Version, r.src.Name, err)
			}
			return Provenance{Source: r.src.Name, Signer: r.src.Signer(), Author: n.Author, KeyID: k.ID(), Verified: true}, &n, errs, nil
		}
	}
	return Provenance{}, nil, errs, nil
}
