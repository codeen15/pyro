package plugin

import (
	"strings"
	"testing"
)

// testKeyText returns a bare base64 public key (what a source spec holds).
func testKeyText(t *testing.T) string {
	t.Helper()
	pub, _ := testKey(t)
	return mustKey(t, string(pub)).String()
}

func sourceNames(srcs []Source) []string {
	var names []string
	for _, s := range srcs {
		names = append(names, s.Name)
	}
	return names
}

func TestParseSources(t *testing.T) {
	k := testKeyText(t)

	got, err := ParseSources("Acme https://a.example/index.json " + k)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Acme" || got[0].IndexURL != "https://a.example/index.json" || len(got[0].Keys) != 1 || !got[0].Keyed() {
		t.Fatalf("one keyed source: %+v", got)
	}
	if got[0].Signer() != "Acme" {
		t.Errorf("signer = %q", got[0].Signer())
	}

	for _, sep := range []string{";", "\n", " ;\n; "} {
		spec := "  Acme https://a/i.json " + k + " " + k + sep + "  " + sep + "Beta   https://b/i.json  \n"
		got, err := ParseSources(spec)
		if err != nil {
			t.Fatalf("separator %q: %v", sep, err)
		}
		if len(got) != 2 || got[0].Name != "Acme" || len(got[0].Keys) != 2 || got[1].Name != "Beta" {
			t.Fatalf("separator %q: %+v", sep, got)
		}
		if got[1].Keyed() || got[1].Signer() != "" {
			t.Errorf("a keyless source is unsigned: %+v", got[1])
		}
	}

	if got, err := ParseSources(" ; \n "); err != nil || len(got) != 0 {
		t.Errorf("blank spec: %v %v", got, err)
	}
}

func TestSourcesFromEnvErrors(t *testing.T) {
	defer SetOfficial("", "")()
	for _, spec := range []string{
		"Acme",
		"Acme ftp://x/i.json",
		"Acme http://plugins.acme.com/i.json",
		"Acme https://a/i.json notakey",
		"Acme https://a/i.json;Acme https://b/i.json",
	} {
		_, err := SourcesFromEnv(env(map[string]string{"PYRO_PLUGIN_SOURCES": spec}))
		if err == nil || !strings.Contains(err.Error(), "Acme") {
			t.Errorf("%q: error = %v, want one naming Acme", spec, err)
		}
	}

	srcs, err := SourcesFromEnv(env(map[string]string{"PYRO_PLUGIN_SOURCES": "Local http://127.0.0.1:9/i.json"}))
	if err != nil || len(srcs) != 1 || srcs[0].Name != "Local" {
		t.Errorf("loopback http: %v %v", srcs, err)
	}

	for _, name := range []string{"Pyro", "pyro"} {
		_, err = SourcesFromEnv(env(map[string]string{"PYRO_PLUGIN_SOURCES": name + " https://a/i.json"}))
		if err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("%s: error = %v, want reserved", name, err)
		}
	}

	if _, err = SourcesFromEnv(env(map[string]string{"PYRO_PLUGIN_INDEX": "http://plugins.acme.com/i.json"})); err == nil {
		t.Error("PYRO_PLUGIN_INDEX over plain http should fail")
	}
	_, err = SourcesFromEnv(env(map[string]string{
		"PYRO_PLUGIN_SOURCES": "Custom https://a/i.json",
		"PYRO_PLUGIN_INDEX":   "https://c/i.json",
	}))
	if err == nil || !strings.Contains(err.Error(), "Custom") {
		t.Errorf("duplicate Custom: %v", err)
	}
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestSourcesFromEnvOrder(t *testing.T) {
	k := testKeyText(t)
	defer SetOfficial("https://official.example/index.json", k)()
	vars := map[string]string{
		"PYRO_PLUGIN_SOURCES": "Acme https://a/i.json",
		"PYRO_PLUGIN_INDEX":   "https://c/i.json",
	}

	srcs, err := SourcesFromEnv(env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sourceNames(srcs), " "); got != "Pyro Acme Custom" {
		t.Fatalf("names = %s", got)
	}
	if !srcs[0].Keyed() || srcs[0].Signer() != "Pyro" || srcs[2].Keyed() {
		t.Errorf("official is keyed, custom is not: %+v", srcs)
	}

	for _, off := range []string{"off", "false", "0"} {
		vars["PYRO_PLUGIN_OFFICIAL"] = off
		srcs, err = SourcesFromEnv(env(vars))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(sourceNames(srcs), " "); got != "Acme Custom" {
			t.Errorf("official=%s: names = %s", off, got)
		}
	}
	delete(vars, "PYRO_PLUGIN_OFFICIAL")

	restore := SetOfficial("", "")
	defer restore()
	srcs, err = SourcesFromEnv(env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sourceNames(srcs), " "); got != "Acme Custom" {
		t.Errorf("inert official: names = %s", got)
	}
	if _, ok := Official(); ok {
		t.Error("Official() should be false while empty")
	}
}

func TestCheckOfficial(t *testing.T) {
	k := testKeyText(t)
	cases := []struct {
		url, keys, want string
	}{
		{"", "", ""},
		{"https://official.example/index.json", "", ""},
		{"", k, ""},
		{"https://official.example/index.json", k, ""},
		{"https://official.example/index.json", "not-a-key", `built-in official plugin source: public key "not-a-key"`},
		{"http://official.example/index.json", k, `built-in official plugin source: plugin source "Pyro": index URL "http://official.example/index.json" must use https`},
	}
	for _, c := range cases {
		restore := SetOfficial(c.url, c.keys)
		err := CheckOfficial()
		_, envErr := SourcesFromEnv(env(nil))
		_, offErr := SourcesFromEnv(env(map[string]string{"PYRO_PLUGIN_OFFICIAL": "off"}))
		_, ok := Official()
		restore()
		if c.want == "" {
			if err != nil || envErr != nil {
				t.Errorf("%q %q: err = %v, SourcesFromEnv err = %v", c.url, c.keys, err, envErr)
			}
			continue
		}
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%q %q: err = %v, want prefix %q", c.url, c.keys, err, c.want)
		}
		if envErr == nil || envErr.Error() != err.Error() {
			t.Errorf("%q %q: SourcesFromEnv err = %v", c.url, c.keys, envErr)
		}
		if offErr != nil {
			t.Errorf("%q %q: with the official source off, err = %v", c.url, c.keys, offErr)
		}
		if ok {
			t.Errorf("%q %q: Official() is usable", c.url, c.keys)
		}
	}
}
