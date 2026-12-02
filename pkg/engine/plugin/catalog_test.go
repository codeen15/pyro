package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aead.dev/minisign"
)

// testRepo is a plugin index served on loopback, with its archives.
type testRepo struct {
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	index Index
	// idxKey, when set, signs the served index with idxNote.
	idxKey  *minisign.PrivateKey
	idxNote IndexNote
	// frozen, when set, is served as the index and its signature instead.
	frozen, frozenSig []byte
}

// indexBytes returns the index and its signature (nil when unsigned) as
// served now. The caller holds r.mu.
func (r *testRepo) indexBytes() ([]byte, []byte) {
	if r.frozen != nil {
		return r.frozen, r.frozenSig
	}
	b, err := json.Marshal(r.index)
	if err != nil {
		r.t.Fatal(err)
	}
	if r.idxKey == nil {
		return b, nil
	}
	sig, err := SignIndex(*r.idxKey, b, r.idxNote)
	if err != nil {
		r.t.Fatal(err)
	}
	return b, sig
}

func newRepo(t *testing.T) *testRepo {
	r := &testRepo{t: t, files: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if req.URL.Path == "/index.json" || req.URL.Path == "/index.json.minisig" {
			idx, sig := r.indexBytes()
			if req.URL.Path == "/index.json" {
				_, _ = w.Write(idx)
			} else if sig != nil {
				_, _ = w.Write(sig)
			} else if b, ok := r.files[req.URL.Path]; ok {
				_, _ = w.Write(b)
			} else {
				http.NotFound(w, req)
			}
			return
		}
		b, ok := r.files[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *testRepo) url() string { return r.srv.URL + "/index.json" }

// add stores an archive for n and lists it, signed with priv unless priv is
// nil. It returns the archive bytes.
func (r *testRepo) add(priv *minisign.PrivateKey, n Note) []byte {
	r.t.Helper()
	archive := []byte("archive " + n.String())
	path := "/" + n.Name + "-" + n.Version + ".pyro-plugin"
	e := IndexEntry{Name: n.Name, Version: n.Version, Author: n.Author, URL: path[1:], SHA256: Checksum(archive)}
	if priv != nil {
		sig, err := SignArchive(*priv, archive, n)
		if err != nil {
			r.t.Fatal(err)
		}
		e.Signature = string(sig)
	}
	r.mu.Lock()
	r.files[path] = archive
	r.index.Plugins = append(r.index.Plugins, e)
	r.mu.Unlock()
	return archive
}

// edit changes the listed entry for name.
func (r *testRepo) edit(name string, f func(*IndexEntry)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.index.Plugins {
		if r.index.Plugins[i].Name == name {
			f(&r.index.Plugins[i])
		}
	}
}

// signedIndex serves an index of entries signed with priv.
func signedIndex(t *testing.T, priv minisign.PrivateKey, entries ...Note) *testRepo {
	t.Helper()
	r := newRepo(t)
	for _, n := range entries {
		r.add(&priv, n)
	}
	return r
}

func testPrivKey(t *testing.T) (PublicKey, minisign.PrivateKey) {
	t.Helper()
	pub, priv := testKey(t)
	return mustKey(t, string(pub)), priv
}

func otherKey(t *testing.T) (PublicKey, minisign.PrivateKey) {
	t.Helper()
	pk, sk, err := minisign.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return mustKey(t, pk.String()), sk
}

func TestCatalogSearchLabels(t *testing.T) {
	pub, priv := testPrivKey(t)
	official := signedIndex(t, priv, testNote)
	defer SetOfficial(official.url(), pub.String())()
	off, ok := Official()
	if !ok {
		t.Fatal("official source is inert")
	}
	acme := signedIndex(t, priv, testNote)
	custom := newRepo(t)
	custom.add(nil, testNote)

	c := Catalog{Sources: []Source{off, {Name: "Acme", IndexURL: acme.url(), Keys: []PublicKey{pub}}, {Name: CustomName, IndexURL: custom.url()}}}
	rows, errs := c.Search(context.Background(), "tcp")
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	want := []struct {
		source, signer, author string
		verified               bool
	}{{"Pyro", "Pyro", "github:alice", true}, {"Acme", "Acme", "github:alice", true}, {"Custom", "", "", false}}
	for i, w := range want {
		r := rows[i]
		if r.Name != "tcp" || r.Source != w.source || r.Signer != w.signer || r.Author != w.author || r.Verified != w.verified {
			t.Errorf("row %d = %+v, want %+v", i, r, w)
		}
	}
}

func TestCatalogHidesForeignSignature(t *testing.T) {
	pub, priv := testPrivKey(t)
	_, other := otherKey(t)
	repo := signedIndex(t, priv, testNote, Note{Name: "hmac", Version: "0.1.0", Author: "github:alice"})
	var tcpSig string
	repo.edit("tcp", func(e *IndexEntry) { tcpSig = e.Signature })
	repo.edit("hmac", func(e *IndexEntry) { e.Signature = tcpSig })
	repo.add(nil, Note{Name: "nosig", Version: "0.1.0", Author: "github:alice"})
	repo.add(&other, Note{Name: "foreign", Version: "0.1.0", Author: "github:alice"})
	// A matching signature whose author differs from the entry's claim.
	repo.add(&priv, Note{Name: "liar", Version: "0.1.0", Author: "github:alice"})
	repo.edit("liar", func(e *IndexEntry) { e.Author = "github:bob" })

	c := Catalog{Sources: []Source{{Name: "Acme", IndexURL: repo.url(), Keys: []PublicKey{pub}}}}
	rows, errs := c.Search(context.Background(), "")
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if len(rows) != 1 || rows[0].Name != "tcp" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestCatalogSearchSourceDown(t *testing.T) {
	pub, priv := testPrivKey(t)
	good := signedIndex(t, priv, testNote)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	block := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hang.Close)
	t.Cleanup(func() { close(block) })

	c := Catalog{Timeout: 200 * time.Millisecond, Sources: []Source{
		{Name: "Broken", IndexURL: broken.URL + "/index.json"},
		{Name: "Hang", IndexURL: hang.URL + "/index.json"},
		{Name: "Acme", IndexURL: good.url(), Keys: []PublicKey{pub}},
	}}
	start := time.Now()
	rows, errs := c.Search(context.Background(), "")
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Errorf("Search took %v", d)
	}
	if len(rows) != 1 || rows[0].Source != "Acme" {
		t.Errorf("rows = %+v", rows)
	}
	if len(errs) != 2 || errs[0].Source != "Broken" || errs[1].Source != "Hang" || errs[0].Error == "" || errs[1].Error == "" {
		t.Errorf("errs = %+v", errs)
	}
}

func TestCatalogFindOrder(t *testing.T) {
	pub, priv := testPrivKey(t)
	official := signedIndex(t, priv, testNote)
	defer SetOfficial(official.url(), pub.String())()
	off, _ := Official()
	acme := signedIndex(t, priv, testNote, Note{Name: "tcp", Version: "0.2.0", Author: "github:alice"})
	c := Catalog{Sources: []Source{off, {Name: "Acme", IndexURL: acme.url(), Keys: []PublicKey{pub}}}}
	ctx := context.Background()

	l, err := c.Find(ctx, "tcp", "", "")
	if err != nil || l.Source != "Pyro" {
		t.Fatalf("Find = %+v, %v", l, err)
	}
	l, err = c.Find(ctx, "tcp", "", "Acme")
	if err != nil || l.Source != "Acme" || l.Version != "0.2.0" {
		t.Fatalf("Find Acme = %+v, %v", l, err)
	}
	l, err = c.Find(ctx, "tcp", "0.1.0", "Acme")
	if err != nil || l.Source != "Acme" || l.Version != "0.1.0" {
		t.Fatalf("Find Acme@0.1.0 = %+v, %v", l, err)
	}
	if _, err := c.Find(ctx, "tcp", "", "Nope"); err == nil || !strings.Contains(err.Error(), "Pyro, Acme") {
		t.Errorf("unknown source: %v", err)
	}
	if _, err := c.Find(ctx, "missing", "", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestCatalogFindFailsClosed(t *testing.T) {
	pub, priv := testPrivKey(t)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	acme := signedIndex(t, priv, testNote)
	c := Catalog{Sources: []Source{
		{Name: "Broken", IndexURL: broken.URL + "/index.json", Keys: []PublicKey{pub}},
		{Name: "Acme", IndexURL: acme.url(), Keys: []PublicKey{pub}},
	}}
	ctx := context.Background()

	// A higher-priority source is down: refuse rather than fall through.
	l, err := c.Find(ctx, "tcp", "", "")
	if !errors.Is(err, ErrSourceUnavailable) || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "Broken") {
		t.Fatalf("Find = %+v, %v", l, err)
	}
	// Naming the source still works.
	if l, err := c.Find(ctx, "tcp", "", "Acme"); err != nil || l.Source != "Acme" {
		t.Fatalf("Find Acme = %+v, %v", l, err)
	}
	// In no source: not found, naming the source that could not be read.
	_, err = c.Find(ctx, "missing", "", "")
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, ErrSourceUnavailable) || !strings.Contains(err.Error(), "Broken") {
		t.Fatalf("missing = %v", err)
	}
	// Naming a source that is down is unavailable too, not a plain not-found.
	if _, err := c.Find(ctx, "tcp", "", "Broken"); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("Broken = %v", err)
	}
}

func TestCatalogDownload(t *testing.T) {
	pub, priv := testPrivKey(t)
	acme := signedIndex(t, priv, testNote)
	custom := newRepo(t)
	custom.add(nil, testNote)
	c := Catalog{Sources: []Source{{Name: "Acme", IndexURL: acme.url(), Keys: []PublicKey{pub}}, {Name: CustomName, IndexURL: custom.url()}}}
	ctx := context.Background()

	l, err := c.Find(ctx, "tcp", "", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	body, prov, note, err := c.Download(ctx, l)
	if err != nil || len(body) == 0 || note == nil || *note != testNote {
		t.Fatalf("Download = %d bytes, %+v, %v", len(body), note, err)
	}
	want := Provenance{Source: "Acme", Signer: "Acme", Author: "github:alice", KeyID: pub.ID(), Verified: true}
	if prov != want {
		t.Errorf("provenance = %+v", prov)
	}

	l, err = c.Find(ctx, "tcp", "", CustomName)
	if err != nil {
		t.Fatal(err)
	}
	_, prov, note, err = c.Download(ctx, l)
	if err != nil || note != nil || prov != (Provenance{Source: CustomName}) {
		t.Errorf("keyless Download = %+v, %v, %v", prov, note, err)
	}
}

func TestCatalogDownloadRefusesSwappedArchive(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	other := repo.add(nil, Note{Name: "evil", Version: "0.1.0", Author: "github:mallory"})
	repo.edit("tcp", func(e *IndexEntry) {
		e.URL = "evil-0.1.0.pyro-plugin"
		e.SHA256 = Checksum(other)
	})
	c := Catalog{Sources: []Source{{Name: "Acme", IndexURL: repo.url(), Keys: []PublicKey{pub}}}}
	ctx := context.Background()
	l, err := c.Find(ctx, "tcp", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := c.Download(ctx, l); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v", err)
	}
	// A listing claiming to be verified but naming no signature is refused too.
	l.Signature = ""
	if _, _, _, err := c.Download(ctx, l); err == nil {
		t.Fatal("unsigned listing from a keyed source downloaded")
	}
}

func TestCatalogIdentify(t *testing.T) {
	pub, priv := testPrivKey(t)
	repo := signedIndex(t, priv, testNote)
	var archive []byte
	repo.mu.Lock()
	archive = repo.files["/tcp-0.1.0.pyro-plugin"]
	repo.mu.Unlock()
	c := Catalog{Sources: []Source{{Name: "Acme", IndexURL: repo.url(), Keys: []PublicKey{pub}}}}
	ctx := context.Background()

	prov, note, errs, err := c.Identify(ctx, archive)
	want := Provenance{Source: "Acme", Signer: "Acme", Author: "github:alice", KeyID: pub.ID(), Verified: true}
	if err != nil || len(errs) != 0 || prov != want {
		t.Fatalf("Identify = %+v, %+v, %v", prov, errs, err)
	}
	if note == nil || *note != testNote {
		t.Fatalf("Identify note = %+v, want %+v", note, testNote)
	}

	prov, note, errs, err = c.Identify(ctx, []byte("something else"))
	if err != nil || len(errs) != 0 || prov != (Provenance{}) || note != nil {
		t.Fatalf("unknown bytes = %+v, %+v, %v", prov, errs, err)
	}

	// The entry's sha256 matches these bytes, but its signature covers others.
	forged := []byte("forged archive")
	repo.edit("tcp", func(e *IndexEntry) { e.SHA256 = Checksum(forged) })
	if _, _, _, err := c.Identify(ctx, forged); err == nil {
		t.Fatal("forged archive identified")
	}

	// An unreachable source is reported.
	down := Catalog{Timeout: 200 * time.Millisecond, Sources: []Source{{Name: "Down", IndexURL: "http://127.0.0.1:1/index.json", Keys: []PublicKey{pub}}}}
	prov, note, errs, err = down.Identify(ctx, archive)
	if err != nil || prov != (Provenance{}) || note != nil || len(errs) != 1 || errs[0].Source != "Down" {
		t.Fatalf("down = %+v, %+v, %v", prov, errs, err)
	}
}
