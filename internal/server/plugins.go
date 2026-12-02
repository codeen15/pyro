package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

const maxPluginArchive = 256 << 20

func (s *Server) plugins(w http.ResponseWriter) *plugin.Manager {
	if s.cfg.Engine == nil || s.cfg.Engine.Plugins == nil {
		writeError(w, http.StatusServiceUnavailable, "plugins are not available (the plugin directory couldn't be opened)")
		return nil
	}
	return s.cfg.Engine.Plugins
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	sources := make([]string, len(s.cfg.PluginSources))
	for i, src := range s.cfg.PluginSources {
		sources[i] = src.Name
	}
	out := map[string]any{"plugins": []plugin.Info{}, "available": false, "indexConfigured": len(sources) > 0, "sources": sources}
	if s.cfg.Engine != nil && s.cfg.Engine.Plugins != nil {
		out["plugins"] = s.cfg.Engine.Plugins.List()
		out["available"] = true
		out["dir"] = s.cfg.Engine.Plugins.Dir()
		out["requireSigned"] = s.cfg.Engine.Plugins.RequireSigned()
	}
	// The last background check, when there is one: updates per plugin.
	if u := s.cfg.PluginUpdates; u != nil {
		if res, ok := u.Last(); ok {
			out["check"] = res
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// pluginInstallTimeout bounds catalogue lookups and downloads.
const pluginInstallTimeout = 5 * time.Minute

// installPlugin takes a plugin archive (.pyro-plugin / .zip) as the body.
// The plugin is installed but needs approval before it can run. An archive
// that a keyed catalogue source lists (by checksum) is installed as signed
// by that source; replacing a verified plugin with another signer needs
// ?replace=1.
func (s *Server) installPlugin(w http.ResponseWriter, r *http.Request) {
	m := s.plugins(w)
	if m == nil {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPluginArchive))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "plugin archive is larger than 256 MB")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), pluginInstallTimeout)
	defer cancel()
	prov, note, failed, err := s.catalog().Identify(ctx, data)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// Sources that could not be read: the archive might be one of theirs.
	var unchecked []string
	for _, e := range failed {
		unchecked = append(unchecked, e.Source)
	}
	q := r.URL.Query()
	info, err := m.InstallArchiveWith(data, plugin.InstallOptions{Provenance: prov, Expect: note, Replace: replaceRequested(q.Get("replace")), Downgrade: replaceRequested(q.Get("downgrade"))})
	if err != nil {
		writeInstallError(w, err, unchecked)
		return
	}
	if len(unchecked) == 0 {
		writeJSON(w, http.StatusCreated, info)
		return
	}
	raw, _ := json.Marshal(info)
	out := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &out)
	out["unchecked"], _ = json.Marshal(unchecked)
	writeJSON(w, http.StatusCreated, out)
}

func replaceRequested(v string) bool {
	switch strings.ToLower(v) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// catalog is the catalogue, remembering signed indexes in the plugins folder.
func (s *Server) catalog() plugin.Catalog {
	if u := s.cfg.PluginUpdates; u != nil {
		return u.Catalog
	}
	c := plugin.Catalog{Sources: s.cfg.PluginSources}
	if s.cfg.Engine != nil && s.cfg.Engine.Plugins != nil {
		c.Trust = plugin.OpenTrustStore(s.cfg.Engine.Plugins.Dir())
	}
	return c
}

// checkPluginUpdates checks the installed plugins against their sources now,
// records revocations and answers the result.
func (s *Server) checkPluginUpdates(w http.ResponseWriter, r *http.Request) {
	m := s.plugins(w)
	if m == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var res plugin.CheckResult
	if u := s.cfg.PluginUpdates; u != nil {
		res = u.CheckNow(ctx)
	} else {
		res = s.catalog().Check(ctx, m.List())
		if _, err := m.ApplyRevocations(res); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// writeInstallError answers a failed install: a signer change or a downgrade
// that needs confirming is 409 with the details (and the sources that could
// not be read, when any), anything else is 422 (code unsigned_blocked when
// the policy refused an unsigned plugin).
func writeInstallError(w http.ResponseWriter, err error, unchecked []string) {
	if de := (*plugin.DowngradeError)(nil); errors.As(err, &de) {
		body := map[string]any{"error": de.Error(), "code": "downgrade", "name": de.Name, "from": de.From, "to": de.To}
		if len(unchecked) > 0 {
			body["unchecked"] = unchecked
		}
		writeErrorBody(w, http.StatusConflict, body)
		return
	}
	if errors.Is(err, plugin.ErrUnsignedBlocked) {
		writeErrorBody(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": "unsigned_blocked"})
		return
	}
	if sc := (*plugin.SignerChangedError)(nil); errors.As(err, &sc) {
		body := map[string]any{"error": sc.Error(), "code": "signer_changed", "name": sc.Name, "from": sc.From, "to": sc.To}
		if len(unchecked) > 0 {
			body["unchecked"] = unchecked
		}
		writeErrorBody(w, http.StatusConflict, body)
		return
	}
	writeError(w, http.StatusUnprocessableEntity, err.Error())
}

func (s *Server) pluginAction(w http.ResponseWriter, r *http.Request, f func(*plugin.Manager, string) (plugin.Info, error)) {
	m := s.plugins(w)
	if m == nil {
		return
	}
	info, err := f(m, chi.URLParam(r, "name"))
	if errors.Is(err, plugin.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) approvePlugin(w http.ResponseWriter, r *http.Request) {
	s.pluginAction(w, r, func(m *plugin.Manager, name string) (plugin.Info, error) { return m.Approve(name) })
}

func (s *Server) enablePlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &body) {
		return
	}
	s.pluginAction(w, r, func(m *plugin.Manager, name string) (plugin.Info, error) { return m.SetEnabled(name, body.Enabled) })
}

func (s *Server) configurePlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Config map[string]string `json:"config"`
	}
	if !decode(w, r, &body) {
		return
	}
	s.pluginAction(w, r, func(m *plugin.Manager, name string) (plugin.Info, error) { return m.SetConfig(name, body.Config) })
}

func (s *Server) removePlugin(w http.ResponseWriter, r *http.Request) {
	m := s.plugins(w)
	if m == nil {
		return
	}
	if err := m.Remove(chi.URLParam(r, "name")); errors.Is(err, plugin.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) searchPluginIndex(w http.ResponseWriter, r *http.Request) {
	if len(s.cfg.PluginSources) == 0 {
		writeError(w, http.StatusNotFound, "no plugin index configured (set PYRO_PLUGIN_SOURCES or PYRO_PLUGIN_INDEX before starting pyro serve)")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	entries, errs := s.catalog().Search(ctx, r.URL.Query().Get("q"))
	if entries == nil {
		entries = []plugin.Listing{}
	}
	if errs == nil {
		errs = []plugin.SourceError{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "errors": errs})
}

func (s *Server) installFromIndex(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string `json:"name"`
		Version   string `json:"version,omitempty"`
		Source    string `json:"source,omitempty"`
		Replace   bool   `json:"replace,omitempty"`
		Downgrade bool   `json:"downgrade,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	m := s.plugins(w)
	if m == nil {
		return
	}
	if len(s.cfg.PluginSources) == 0 {
		writeError(w, http.StatusNotFound, "no plugin index configured")
		return
	}
	if body.Source != "" && !s.hasSource(body.Source) {
		writeError(w, http.StatusNotFound, "unknown plugin source "+body.Source)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), pluginInstallTimeout)
	defer cancel()
	cat := s.catalog()
	// Install what Find returned, never a listing built from the request.
	l, err := cat.Find(ctx, body.Name, body.Version, body.Source)
	if errors.Is(err, plugin.ErrRevoked) {
		writeErrorBody(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": "revoked"})
		return
	}
	// A source that couldn't be read is 502 even when nothing was found.
	if errors.Is(err, plugin.ErrSourceUnavailable) {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if errors.Is(err, plugin.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	data, prov, note, err := cat.Download(ctx, l)
	if errors.Is(err, plugin.ErrBadSignature) {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	info, err := m.InstallArchiveWith(data, plugin.InstallOptions{Provenance: prov, Expect: note, Replace: body.Replace, Downgrade: body.Downgrade})
	if err != nil {
		writeInstallError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) hasSource(name string) bool {
	for _, src := range s.cfg.PluginSources {
		if strings.EqualFold(src.Name, name) {
			return true
		}
	}
	return false
}
