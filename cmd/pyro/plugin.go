package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/spf13/cobra"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

// pluginsDir is ~/.pyro/plugins, or $PYRO_PLUGINS_DIR.
func pluginsDir() (string, error) {
	if d := os.Getenv("PYRO_PLUGINS_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pyro", "plugins"), nil
}

// openPlugins opens the plugin manager; failures disable plugins rather
// than stopping the command.
func openPlugins() *plugin.Manager {
	dir, err := pluginsDir()
	if err == nil {
		var m *plugin.Manager
		if m, err = plugin.Open(dir); err == nil {
			m.SetRequireSigned(plugin.RequireSignedFromEnv(os.Getenv))
			return m
		}
	}
	slog.Warn("plugins disabled", "err", err)
	return nil
}

// watchPlugins keeps a long-running command's manager in step with changes
// other processes (the CLI) make to the plugins folder, and compiles the JS
// runtime in the background for the JS plugins in use. The returned func
// stops the watch and waits for it; call it before closing the manager.
func watchPlugins(ctx context.Context, m *plugin.Manager) (stop func()) {
	m.Precompile()
	wctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Watch(wctx, time.Second)
	}()
	return func() { cancel(); <-done }
}

// startPluginChecks checks the installed plugins against their sources now
// and every 6 hours in the background (updates for the UI, revocations
// applied), until ctx ends. Nil when there is no manager or no source.
func startPluginChecks(ctx context.Context, m *plugin.Manager, srcs []plugin.Source) *plugin.UpdateChecker {
	if m == nil || len(srcs) == 0 {
		return nil
	}
	u := &plugin.UpdateChecker{Catalog: plugin.Catalog{Sources: srcs, Trust: plugin.OpenTrustStore(m.Dir())}, Manager: m}
	go u.Run(ctx)
	return u
}

// catalog returns the plugin catalogue: the sources from the environment
// (PYRO_PLUGIN_OFFICIAL, PYRO_PLUGIN_SOURCES, PYRO_PLUGIN_INDEX), or, when
// indexFlag is set, that index alone as the keyless source Custom.
func catalog(indexFlag string) (plugin.Catalog, error) {
	getenv := os.Getenv
	if indexFlag != "" {
		getenv = func(k string) string {
			switch k {
			case "PYRO_PLUGIN_OFFICIAL":
				return "off"
			case "PYRO_PLUGIN_INDEX":
				return indexFlag
			}
			return ""
		}
	}
	srcs, err := plugin.SourcesFromEnv(getenv)
	if err != nil {
		return plugin.Catalog{}, err
	}
	cat := plugin.Catalog{Sources: srcs}
	if dir, err := pluginsDir(); err == nil {
		cat.Trust = plugin.OpenTrustStore(dir)
	}
	return cat, nil
}

const noCatalogue = "no plugin catalogue configured: set PYRO_PLUGIN_SOURCES (or PYRO_PLUGIN_INDEX)"

func pluginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugin",
		Short: "Install and manage plugins (request types, auth types and processors)",
		Long: "Plugins are WebAssembly modules that add request types (e.g. raw TCP), auth types\n" +
			"and pre/post processors. They run sandboxed and may only reach the network addresses they declare,\n" +
			"which you approve when installing. Installed plugins live in ~/.pyro/plugins\n" +
			"(or $PYRO_PLUGINS_DIR).",
	}
	var index string
	var yes bool

	list := &cobra.Command{
		Use:   "list",
		Short: "List installed plugins",
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := managerOrErr()
			if err != nil {
				return err
			}
			defer m.Close()
			out := cmd.OutOrStdout()
			infos := m.List()
			if len(infos) == 0 {
				fmt.Fprintln(out, "No plugins installed. Try: pyro plugin install ./my-plugin  (or a .pyro-plugin archive)")
				return nil
			}
			for _, in := range infos {
				fmt.Fprintf(out, "%-14s %-9s %-16s %-18s %s (%s)\n", in.Name, in.Version, status(in), plugin.SignerLabel(in.Provenance), provides(in.Manifest), limits(in.Manifest))
			}
			return nil
		},
	}

	var sigFile, source string
	var force bool
	install := &cobra.Command{
		Use:   "install <dir | archive | name[@version]>",
		Short: "Install a plugin from a directory, an archive, or a plugin catalogue",
		Long: "Installs a plugin folder (Unsigned), an archive, or a plugin by name from the catalogue\n" +
			"(PYRO_PLUGIN_SOURCES, PYRO_PLUGIN_INDEX). A --sig signature must verify against a trusted\n" +
			"source's keys. An <archive>.minisig beside it must verify when a source has its key; when\n" +
			"none does, it is skipped with a warning. Otherwise the archive is looked up in the catalogue\n" +
			"by checksum. Replacing a plugin signed by someone else (or\n" +
			"signed, with an unsigned one), or with an older version, needs --force. With\n" +
			"PYRO_PLUGIN_REQUIRE_SIGNED set, only plugins a source's key verifies install.",
		Example: "  pyro plugin install ./plugins/examples/tcp\n  pyro plugin install tcp-0.1.0.pyro-plugin\n" +
			"  pyro plugin install redis-js@0.1.0 --source Acme",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := managerOrErr()
			if err != nil {
				return err
			}
			defer m.Close()
			out, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()
			src := args[0]
			var info plugin.Info
			st, statErr := os.Stat(src)
			if statErr == nil && source != "" {
				return fmt.Errorf("--source applies to installing by name, and %s is a file or folder", src)
			}
			if statErr == nil && st.IsDir() {
				if sigFile != "" {
					return errors.New("--sig applies to an archive, not a directory")
				}
				info, err = m.InstallDirWith(src, plugin.InstallOptions{Replace: force, Downgrade: force})
			} else {
				cat, cerr := catalog(index)
				if cerr != nil {
					return cerr
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				if statErr == nil {
					info, err = installArchiveFile(ctx, m, cat, src, sigFile, force, stderr)
				} else {
					if sigFile != "" {
						return fmt.Errorf("--sig applies to an archive file, and %q is not a file", src)
					}
					info, err = installFromCatalog(ctx, m, cat, src, source, force, stderr)
				}
			}
			if sc := (*plugin.SignerChangedError)(nil); errors.As(err, &sc) {
				return fmt.Errorf("%s. Pass --force to replace it", sc)
			}
			if de := (*plugin.DowngradeError)(nil); errors.As(err, &de) {
				return fmt.Errorf("%s. Pass --force to install it anyway", de)
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Installed %s %s: %s\n", info.Name, info.Version, provides(info.Manifest))
			if info.Provenance.Verified && info.Provenance.Author != "" {
				fmt.Fprintf(out, "Signer: %s (author %s)\n", plugin.SignerLabel(info.Provenance), info.Provenance.Author)
			} else {
				fmt.Fprintf(out, "Signer: %s\n", plugin.SignerLabel(info.Provenance))
			}
			if info.Approved {
				fmt.Fprintln(out, "Capabilities unchanged since your last approval; it's ready.")
				return nil
			}
			return approveFlow(out, m, info, yes)
		},
	}
	install.Flags().StringVar(&index, "index", "", "use only this plugin index URL, as an unsigned source (default: the configured sources)")
	install.Flags().StringVar(&source, "source", "", "install by name from this catalogue source only")
	install.Flags().StringVar(&sigFile, "sig", "", "the archive's signature file (default <archive>.minisig when present)")
	install.Flags().BoolVar(&force, "force", false, "replace an installed plugin even if its signer changes or the version is older")
	install.Flags().BoolVarP(&yes, "yes", "y", false, "approve the plugin's capabilities without asking")

	approve := &cobra.Command{
		Use:   "approve <name>",
		Short: "Review and approve a plugin's capabilities",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := managerOrErr()
			if err != nil {
				return err
			}
			defer m.Close()
			info, err := m.Get(args[0])
			if err != nil {
				return err
			}
			return approveFlow(cmd.OutOrStdout(), m, info, yes)
		},
	}
	approve.Flags().BoolVarP(&yes, "yes", "y", false, "approve without asking")

	toggle := func(use string, enabled bool) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <name>",
			Short: strings.ToUpper(use[:1]) + use[1:] + " a plugin",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				m, err := managerOrErr()
				if err != nil {
					return err
				}
				defer m.Close()
				info, err := m.SetEnabled(args[0], enabled)
				if err == nil {
					fmt.Printf("%s: %s\n", info.Name, status(info))
				}
				return err
			},
		}
	}

	remove := &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"uninstall"},
		Short:   "Uninstall a plugin",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := managerOrErr()
			if err != nil {
				return err
			}
			defer m.Close()
			if err := m.Remove(args[0]); err != nil {
				return err
			}
			fmt.Printf("Removed %s\n", args[0])
			return nil
		},
	}

	search := &cobra.Command{
		Use:   "search [query]",
		Short: "Search the plugin catalogue (every configured source)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := catalog(index)
			if err != nil {
				return err
			}
			if len(cat.Sources) == 0 {
				return errors.New(noCatalogue)
			}
			q := ""
			if len(args) == 1 {
				q = args[0]
			}
			hits, errs := cat.Search(cmd.Context(), q)
			for _, e := range errs {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s: %s\n", e.Source, e.Error)
			}
			out := cmd.OutOrStdout()
			if len(hits) == 0 {
				fmt.Fprintln(out, "No plugins match.")
			}
			for _, l := range hits {
				label := plugin.SignerLabel(plugin.Provenance{Signer: l.Signer, Verified: l.Verified})
				fmt.Fprintf(out, "%-14s %-9s %-18s %-10s %s\n", l.Name, l.Version, label, l.Source, firstNonEmpty(l.Title, l.Description))
			}
			return nil
		},
	}
	search.Flags().StringVar(&index, "index", "", "search only this plugin index URL (default: the configured sources)")

	cmd.AddCommand(list, install, outdatedCmd(), updateCmd(), approve, toggle("enable", true), toggle("disable", false), remove, search, newPluginCmd(), packCmd(), keygenCmd(), signCmd(), indexCmd(), pluginTestCmd(), pluginDevCmd())
	return cmd
}

func managerOrErr() (*plugin.Manager, error) {
	dir, err := pluginsDir()
	if err != nil {
		return nil, err
	}
	m, err := plugin.Open(dir)
	if err != nil {
		return nil, err
	}
	m.SetRequireSigned(plugin.RequireSignedFromEnv(os.Getenv))
	return m, nil
}

// installFromCatalog installs name[@version] from the catalogue (from
// source only, when given).
func installFromCatalog(ctx context.Context, m *plugin.Manager, cat plugin.Catalog, ref, source string, force bool, stderr io.Writer) (plugin.Info, error) {
	if len(cat.Sources) == 0 {
		return plugin.Info{}, fmt.Errorf("%q is not a file or directory, and %s", ref, noCatalogue)
	}
	name, version, _ := strings.Cut(ref, "@")
	l, err := cat.Find(ctx, name, version, source)
	if err != nil {
		return plugin.Info{}, err
	}
	data, prov, note, err := cat.Download(ctx, l)
	if err != nil {
		return plugin.Info{}, err
	}
	if !prov.Verified {
		fmt.Fprintf(stderr, "warning: %s from %s is unsigned\n", l.Name, l.Source)
	}
	return m.InstallArchiveWith(data, plugin.InstallOptions{Provenance: prov, Expect: note, Replace: force, Downgrade: force})
}

// installArchiveFile installs an archive file. An explicit signature file
// (sigFile) must verify against a keyed source's keys. A <path>.minisig found
// beside it must verify when a configured source has its key; when none does,
// it is not checked (with a warning) and the archive is looked up in the
// catalogue like an archive with no signature file.
func installArchiveFile(ctx context.Context, m *plugin.Manager, cat plugin.Catalog, path, sigFile string, force bool, stderr io.Writer) (plugin.Info, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return plugin.Info{}, err
	}
	explicit := sigFile != ""
	if !explicit {
		if _, err := os.Stat(path + ".minisig"); err == nil {
			sigFile = path + ".minisig"
		}
	}
	o := plugin.InstallOptions{Replace: force, Downgrade: force}
	if sigFile != "" {
		sig, err := os.ReadFile(sigFile)
		if err != nil {
			return plugin.Info{}, err
		}
		prov, note, err := verifyWithSources(cat, data, sig)
		switch {
		case err == nil:
			o.Provenance, o.Expect = prov, &note
			return m.InstallArchiveWith(data, o)
		case !explicit && errors.Is(err, plugin.ErrUnknownKey):
			fmt.Fprintf(stderr, "warning: %s not checked: no configured source has its key\n", sigFile)
		default:
			return plugin.Info{}, fmt.Errorf("%s: %w", sigFile, err)
		}
	}
	prov, note, errs, err := cat.Identify(ctx, data)
	for _, e := range errs {
		fmt.Fprintf(stderr, "warning: %s: %s\n", e.Source, e.Error)
	}
	if err != nil {
		return plugin.Info{}, err
	}
	o.Provenance, o.Expect = prov, note
	return m.InstallArchiveWith(data, o)
}

// verifyWithSources finds the keyed source whose keys verify sig over the
// archive. A signature made by a key no source has wraps
// plugin.ErrUnknownKey; a signature that a source's key fails to verify, or
// that does not parse, is a refusal: a bad signature is never installed as
// unsigned.
func verifyWithSources(cat plugin.Catalog, archive, sig []byte) (plugin.Provenance, plugin.Note, error) {
	var unknown error
	for _, s := range cat.Sources {
		if !s.Keyed() {
			continue
		}
		n, k, err := plugin.VerifyArchive(s.Keys, archive, sig)
		if errors.Is(err, plugin.ErrUnknownKey) {
			unknown = err
			continue
		}
		if err != nil {
			return plugin.Provenance{}, plugin.Note{}, fmt.Errorf("the signature does not verify with %s's key: %w", s.Name, err)
		}
		return plugin.Provenance{Source: s.Name, Signer: s.Signer(), Author: n.Author, KeyID: k.ID(), Verified: true}, n, nil
	}
	if unknown != nil {
		return plugin.Provenance{}, plugin.Note{}, fmt.Errorf("the signature does not verify with any trusted plugin source's keys: %w", unknown)
	}
	// No source has keys; a malformed signature is still an error of its own.
	if _, _, err := plugin.VerifyArchive(nil, archive, sig); !errors.Is(err, plugin.ErrUnknownKey) {
		return plugin.Provenance{}, plugin.Note{}, err
	}
	return plugin.Provenance{}, plugin.Note{}, fmt.Errorf("no trusted plugin source has keys to check this signature with (set PYRO_PLUGIN_SOURCES): %w", plugin.ErrUnknownKey)
}

func approveFlow(out io.Writer, m *plugin.Manager, info plugin.Info, yes bool) error {
	net := info.Capabilities.Network
	if len(net) == 0 {
		fmt.Fprintln(out, "It asks for no network access.")
	} else {
		fmt.Fprintf(out, "It asks to connect to: %s\n", strings.Join(net, ", "))
	}
	if info.IsJS() {
		fmt.Fprintln(out, "runtime: js")
	}
	fmt.Fprintf(out, "memory: %d MB\n", info.Limits.MemoryMB)
	if !yes {
		if !stdinIsTerminal() {
			fmt.Fprintf(out, "Not approved yet. Approve with: pyro plugin approve %s --yes\n", info.Name)
			return nil
		}
		fmt.Fprint(out, "Approve? [y/N] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintf(out, "Not approved. The plugin stays installed but unusable until you run: pyro plugin approve %s\n", info.Name)
			return nil
		}
	}
	info, err := m.Approve(info.Name)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s is ready.\n", info.Name)
	return nil
}

func status(in plugin.Info) string {
	switch {
	case in.Revoked != nil:
		return "revoked"
	case in.Blocked:
		return "blocked: unsigned"
	case in.Error != "":
		return "broken"
	case !in.Enabled:
		return "disabled"
	case !in.Approved:
		return "needs approval"
	}
	return "ready"
}

func provides(m plugin.Manifest) string {
	var parts []string
	for _, p := range m.Provides {
		parts = append(parts, fmt.Sprintf("%s plugin:%s", p.Kind, p.ID))
	}
	return strings.Join(parts, ", ")
}

// limits summarises a plugin's runtime and memory limit for listings.
func limits(m plugin.Manifest) string {
	s := fmt.Sprintf("memory: %d MB", m.Limits.MemoryMB)
	if m.IsJS() {
		s = "runtime: js, " + s
	}
	return s
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// packTime is the modified time of every file in a packed archive, so packing
// the same folder twice gives the same bytes (and the same checksum).
var packTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

func packCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "pack <dir>",
		Short: "Package a built plugin (manifest + module) as a .pyro-plugin archive",
		Long:  "Writes <name>-<version>.pyro-plugin and prints its sha256 for an index entry.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := args[0]
			data, err := os.ReadFile(filepath.Join(dir, plugin.ManifestFile))
			if err != nil {
				return err
			}
			man, err := plugin.ParseManifest(data)
			if err != nil {
				return err
			}
			module, err := os.ReadFile(filepath.Join(dir, man.Module))
			switch {
			case err != nil && man.IsJS() && errors.Is(err, os.ErrNotExist):
				return fmt.Errorf("missing %s", man.Module)
			case err != nil && man.IsJS():
				return err
			case err != nil:
				return fmt.Errorf("%w (build it first: GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o %s .)", err, man.Module)
			}
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			// A fixed order and time keep the archive byte-for-byte reproducible.
			for _, f := range []struct {
				name string
				data []byte
			}{{plugin.ManifestFile, data}, {man.Module, module}} {
				w, err := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: packTime})
				if err != nil {
					return err
				}
				if _, err := w.Write(f.data); err != nil {
					return err
				}
			}
			if err := zw.Close(); err != nil {
				return err
			}
			if out == "" {
				out = fmt.Sprintf("%s-%s.pyro-plugin", man.Name, man.Version)
			}
			if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\nsha256 %s\n", out, plugin.Checksum(buf.Bytes()))
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "archive path")
	return cmd
}

// sdkVersion is the published Go SDK the plugin template requires (tag
// plugins/sdk/go/<version>; bump it with each SDK release).
const sdkVersion = "v0.2.0"

// pluginTemplates holds the files `pyro plugin new` writes, per language:
// templates/<lang>/<file>.tmpl is a text/template; other files are copied as is.
//
//go:embed templates
var pluginTemplates embed.FS

// newFiles lists what a new plugin contains: output name -> template file.
func newFiles(lang, kind string) map[string]string {
	if lang == "js" {
		return map[string]string{
			"pyro-plugin.yaml": "pyro-plugin.yaml.tmpl",
			"plugin.js":        kind + ".js.tmpl",
			"pyro.d.ts":        "pyro.d.ts",
			"README.md":        "README.md.tmpl",
		}
	}
	return map[string]string{
		"go.mod":           "go.mod.tmpl",
		"pyro-plugin.yaml": "pyro-plugin.yaml.tmpl",
		"main.go":          kind + ".go.tmpl",
		"README.md":        "README.md.tmpl",
	}
}

func newPluginCmd() *cobra.Command {
	var kind, id, sdk, lang string
	cmd := &cobra.Command{
		Use:   "new <dir>",
		Short: "Create a new plugin from a template (Go or JavaScript)",
		Example: "  pyro plugin new ./redis-plugin --kind protocol --id redis\n" +
			"  pyro plugin new ./redis-js --lang js --kind protocol --id redis\n" +
			"  pyro plugin new ./sigv4 --kind auth --id sigv4 --sdk ../pyro/plugins/sdk/go\n" +
			"  pyro plugin new ./jwt-check --kind processor --id jwt-check",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := args[0]
			if lang != "go" && lang != "js" {
				return errors.New("--lang must be go or js")
			}
			if lang == "js" && sdk != "" {
				return errors.New("--sdk only applies to --lang go")
			}
			if kind != plugin.KindProtocol && kind != plugin.KindAuth && kind != plugin.KindProcessor {
				return errors.New("--kind must be protocol, auth or processor")
			}
			if id == "" {
				id = strings.ToLower(filepath.Base(dir))
			}
			if _, err := os.Stat(dir); err == nil {
				if entries, _ := os.ReadDir(dir); len(entries) > 0 {
					return fmt.Errorf("%s exists and is not empty", dir)
				}
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if sdk != "" {
				abs, err := filepath.Abs(sdk)
				if err != nil {
					return err
				}
				sdk = abs
			}
			version := sdkVersion
			if sdk != "" {
				version = "v0.0.0" // the replace directive points at the local copy
			}
			data := map[string]string{"ID": id, "Kind": kind, "SDK": sdk, "SDKVersion": version}
			for name, file := range newFiles(lang, kind) {
				src, err := pluginTemplates.ReadFile("templates/" + lang + "/" + file)
				if err != nil {
					return err
				}
				if strings.HasSuffix(file, ".tmpl") {
					var b bytes.Buffer
					if err := template.Must(template.New(name).Parse(string(src))).Execute(&b, data); err != nil {
						return err
					}
					src = b.Bytes()
				}
				if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
					return err
				}
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Created %s plugin %q in %s\n", kind, id, dir)
			if lang == "go" {
				fmt.Fprintf(out, "Fetch dependencies once: cd %s && go mod tidy\n", dir)
			}
			fmt.Fprintf(out, "Then build, install and rebuild on every save: pyro plugin dev %s\n", dir)
			return nil
		},
	}
	cmd.Flags().StringVar(&lang, "lang", "go", "go or js (JavaScript: no build step, runs on the embedded runtime)")
	cmd.Flags().StringVar(&kind, "kind", plugin.KindProtocol, "protocol, auth or processor")
	cmd.Flags().StringVar(&id, "id", "", "the type id (plugin:<id>); default: directory name")
	cmd.Flags().StringVar(&sdk, "sdk", "", "Go: use a local copy of the Go SDK instead of the published "+sdkVersion+" (adds a replace directive)")
	return cmd
}
