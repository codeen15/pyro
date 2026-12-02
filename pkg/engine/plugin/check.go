package plugin

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// PluginStatus is what an installed plugin's source says about it.
type PluginStatus struct {
	Name    string `json:"name"`
	Version string `json:"version"` // installed
	Source  string `json:"source"`
	// Latest is a newer version the source lists (empty when current).
	Latest  string      `json:"latest,omitempty"`
	Revoked *Revocation `json:"revoked,omitempty"`
}

// CheckResult is one check of the installed plugins against their sources.
type CheckResult struct {
	Checked time.Time      `json:"checked"`
	Plugins []PluginStatus `json:"plugins"` // installed plugins whose source was read
	Sources []SourceStatus `json:"sources"` // sources that were read
	Errors  []SourceError  `json:"errors"`  // sources that could not be read
}

// Update returns the newer version for name, if any.
func (r CheckResult) Update(name string) (PluginStatus, bool) {
	for _, p := range r.Plugins {
		if p.Name == name && p.Latest != "" {
			return p, true
		}
	}
	return PluginStatus{}, false
}

// Check compares installed plugins with the source each came from
// (Provenance.Source): a newer version there is an update, and a version
// the source revoked is reported. Plugins with no configured source
// (installed from a folder or an unrecognised file) are not checked.
func (c Catalog) Check(ctx context.Context, installed []Info) CheckResult {
	res := CheckResult{Checked: time.Now().UTC(), Plugins: []PluginStatus{}, Sources: []SourceStatus{}, Errors: []SourceError{}}
	read := c.fetch(ctx, c.Sources)
	for _, r := range read {
		if r.err == nil {
			res.Sources = append(res.Sources, r.status)
		}
	}
	res.Errors = append(res.Errors, sourceErrors(read)...)
	for _, in := range installed {
		var r *sourceListings
		for i := range read {
			if read[i].err == nil && in.Provenance.Source != "" && strings.EqualFold(read[i].src.Name, in.Provenance.Source) {
				r = &read[i]
			}
		}
		if r == nil {
			continue
		}
		st := PluginStatus{Name: in.Name, Version: in.Version, Source: r.src.Name}
		if rv, ok := revokedBy(r.revoked, in.Name, in.Version); ok {
			st.Revoked = &Revocation{Name: in.Name, Version: in.Version, Reason: rv.Reason}
		}
		for _, l := range r.listings {
			if l.Name != in.Name || !versionLess(in.Version, l.Version) {
				continue
			}
			// A verified plugin is only offered updates its signer vouched for.
			if in.Provenance.Verified && !l.Verified {
				continue
			}
			if st.Latest == "" || versionLess(st.Latest, l.Version) {
				st.Latest = l.Version
			}
		}
		res.Plugins = append(res.Plugins, st)
	}
	return res
}

// ApplyRevocations records the revocations in res: an installed plugin whose
// version its source revoked stops running; one whose source was read and no
// longer revokes it runs again. Plugins whose source was not read keep their
// mark. It reports whether anything changed.
func (m *Manager) ApplyRevocations(res CheckResult) (bool, error) {
	read := map[string]bool{}
	for _, s := range res.Sources {
		read[strings.ToLower(s.Source)] = true
	}
	status := map[string]PluginStatus{}
	for _, p := range res.Plugins {
		status[p.Name] = p
	}
	m.mu.Lock()
	changed := false
	err := m.mutate(func(st *state) error {
		for name, l := range m.byNm {
			ps := st.Plugins[name]
			if ps == nil || ps.Provenance == nil || !read[strings.ToLower(ps.Provenance.Source)] {
				continue
			}
			p, ok := status[name]
			var want *revokedMark
			if ok && p.Revoked != nil && p.Version == l.man.Version {
				want = &revokedMark{Source: p.Source, Version: p.Version, Reason: p.Revoked.Reason}
			}
			if (ps.Revoked == nil) != (want == nil) || (want != nil && *ps.Revoked != *want) {
				ps.Revoked = want
				changed = true
			}
		}
		return nil
	})
	m.mu.Unlock()
	if changed {
		m.notify()
	}
	return changed, err
}

func revokedText(in Info) string {
	if in.Revoked == nil {
		return ""
	}
	src := in.Provenance.Source
	if in.Revoked.Reason != "" {
		return "revoked by " + src + ": " + in.Revoked.Reason
	}
	return "revoked by " + src
}

// UpdateChecker checks installed plugins against the catalogue in the
// background (serve and the team server), applying revocations and keeping
// the last result for the UI.
type UpdateChecker struct {
	Catalog  Catalog
	Manager  *Manager
	Interval time.Duration // zero means 6 hours

	mu   sync.Mutex
	last *CheckResult
	run  sync.Mutex // one check at a time
}

// Last returns the most recent result, if any.
func (u *UpdateChecker) Last() (CheckResult, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.last == nil {
		return CheckResult{}, false
	}
	return *u.last, true
}

// CheckNow runs a check, applies revocations and stores the result.
func (u *UpdateChecker) CheckNow(ctx context.Context) CheckResult {
	u.run.Lock()
	defer u.run.Unlock()
	res := u.Catalog.Check(ctx, u.Manager.List())
	if _, err := u.Manager.ApplyRevocations(res); err != nil {
		slog.Warn("plugin revocations not recorded", "err", err)
	}
	u.mu.Lock()
	u.last = &res
	u.mu.Unlock()
	return res
}

// Run checks once at start, then every Interval, until ctx ends.
func (u *UpdateChecker) Run(ctx context.Context) {
	every := u.Interval
	if every <= 0 {
		every = 6 * time.Hour
	}
	for {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		res := u.CheckNow(cctx)
		cancel()
		for _, e := range res.Errors {
			slog.Warn("plugin source check failed", "source", e.Source, "err", e.Error)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
