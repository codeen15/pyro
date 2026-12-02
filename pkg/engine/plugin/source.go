package plugin

import (
	"fmt"
	"net/url"
	"strings"
)

// Source names of the two built-in kinds.
const (
	OfficialName = "Pyro"   // the project's own index; its entries are "Approved by Pyro"
	CustomName   = "Custom" // the keyless source made from PYRO_PLUGIN_INDEX
)

// The official source. These are empty until the public index
// (codeen15/pyro-plugins) exists; release builds fill them in with
// -ldflags -X. officialKeys holds space-separated public key texts. While
// either is empty the official source is inert: it is not listed and is not
// an error.
var (
	officialIndexURL = ""
	officialKeys     = ""
)

// Source is a plugin catalogue: an index URL and the keys whose signatures it
// is trusted to carry. A source with no keys is Unsigned.
type Source struct {
	Name     string
	IndexURL string
	Keys     []PublicKey
}

// Keyed reports whether the source has public keys, so its archives can be
// verified.
func (s Source) Keyed() bool { return len(s.Keys) > 0 }

// Signer is the name shown as the signer of a verified archive from this
// source ("Pyro" for the official source, else the source name); empty when
// the source has no keys.
func (s Source) Signer() string {
	if !s.Keyed() {
		return ""
	}
	return s.Name
}

// Official returns the built-in official source. It reports false while its
// URL or keys are empty, or when they are invalid (CheckOfficial says why).
func Official() (Source, bool) {
	s, err := official()
	return s, err == nil && s.Name != ""
}

// CheckOfficial reports an invalid built-in official source: a URL that is
// not https (plain http only on loopback) or a key that does not parse. It is
// nil while the source is inert (URL or keys empty). SourcesFromEnv calls it,
// so a bad release build fails at startup instead of silently dropping the
// official catalogue.
func CheckOfficial() error {
	_, err := official()
	return err
}

func official() (Source, error) {
	if officialIndexURL == "" || strings.TrimSpace(officialKeys) == "" {
		return Source{}, nil
	}
	if err := checkSourceURL(OfficialName, officialIndexURL); err != nil {
		return Source{}, fmt.Errorf("built-in official plugin source: %w", err)
	}
	keys, err := parseKeys(strings.Fields(officialKeys))
	if err != nil {
		return Source{}, fmt.Errorf("built-in official plugin source: %w", err)
	}
	return Source{Name: OfficialName, IndexURL: officialIndexURL, Keys: keys}, nil
}

// ParseSources reads the PYRO_PLUGIN_SOURCES syntax: entries separated by ";"
// or newlines, each "<name> <index-url> [<public-key>...]" separated by
// spaces. Blank entries are ignored.
func ParseSources(spec string) ([]Source, error) {
	var out []Source
	seen := map[string]bool{}
	for _, entry := range strings.FieldsFunc(spec, func(r rune) bool { return r == ';' || r == '\n' }) {
		f := strings.Fields(entry)
		if len(f) == 0 {
			continue
		}
		name := f[0]
		if strings.EqualFold(name, OfficialName) {
			return nil, fmt.Errorf("plugin source %q: the name is reserved for the official source", name)
		}
		if len(f) < 2 {
			return nil, fmt.Errorf("plugin source %q: expected \"<name> <index-url> [<public-key>...]\"", name)
		}
		if seen[strings.ToLower(name)] {
			return nil, fmt.Errorf("plugin source %q is listed twice", name)
		}
		seen[strings.ToLower(name)] = true
		if err := checkSourceURL(name, f[1]); err != nil {
			return nil, err
		}
		keys, err := parseKeys(f[2:])
		if err != nil {
			return nil, fmt.Errorf("plugin source %q: %w", name, err)
		}
		out = append(out, Source{Name: name, IndexURL: f[1], Keys: keys})
	}
	return out, nil
}

// SourcesFromEnv builds the catalogue sources in install order: the official
// source (unless PYRO_PLUGIN_OFFICIAL is off, false or 0; an invalid built-in
// official source is an error, see CheckOfficial), then
// PYRO_PLUGIN_SOURCES, then PYRO_PLUGIN_INDEX as a keyless source named Custom.
func SourcesFromEnv(getenv func(string) string) ([]Source, error) {
	var out []Source
	switch strings.ToLower(strings.TrimSpace(getenv("PYRO_PLUGIN_OFFICIAL"))) {
	case "off", "false", "0":
	default:
		s, err := official()
		if err != nil {
			return nil, err
		}
		if s.Name != "" {
			out = append(out, s)
		}
	}
	extra, err := ParseSources(getenv("PYRO_PLUGIN_SOURCES"))
	if err != nil {
		return nil, err
	}
	out = append(out, extra...)
	if u := strings.TrimSpace(getenv("PYRO_PLUGIN_INDEX")); u != "" {
		for _, s := range extra {
			if strings.EqualFold(s.Name, CustomName) {
				return nil, fmt.Errorf("plugin source %q conflicts with PYRO_PLUGIN_INDEX, which is named %s", s.Name, CustomName)
			}
		}
		if err := checkSourceURL(CustomName, u); err != nil {
			return nil, fmt.Errorf("PYRO_PLUGIN_INDEX: %w", err)
		}
		out = append(out, Source{Name: CustomName, IndexURL: u})
	}
	return out, nil
}

func checkSourceURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !secureURL(u) {
		return fmt.Errorf("plugin source %q: index URL %q must use https (plain http only for localhost)", name, raw)
	}
	return nil
}

func parseKeys(texts []string) ([]PublicKey, error) {
	var keys []PublicKey
	for _, t := range texts {
		k, err := ParsePublicKey(t)
		if err != nil {
			return nil, fmt.Errorf("public key %q: %w", t, err)
		}
		keys = append(keys, k)
	}
	return keys, nil
}
