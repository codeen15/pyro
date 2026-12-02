package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

const (
	signingPasswordEnv = "PYRO_SIGNING_PASSWORD"
	archiveExt         = ".pyro-plugin"
)

// signingPassword returns the key password from PYRO_SIGNING_PASSWORD, or asks
// on the terminal without echo (twice when confirm is set, for a new key).
func signingPassword(confirm bool) (string, error) {
	if pw := os.Getenv(signingPasswordEnv); pw != "" {
		return pw, nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", fmt.Errorf("no password: set %s or run this in a terminal", signingPasswordEnv)
	}
	fmt.Fprint(os.Stderr, "Key password: ")
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if confirm {
		fmt.Fprint(os.Stderr, "Again: ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(a) != string(b) {
			return "", errors.New("the passwords don't match")
		}
	}
	if len(a) == 0 {
		return "", errors.New("an empty password is not allowed")
	}
	return string(a), nil
}

func keygenCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "keygen",
		Short: "Make a signing key pair for publishing plugins",
		Long: "Writes <out>.key (the private key, encrypted with a password) and <out>.pub, and prints\n" +
			"the PYRO_PLUGIN_SOURCES line for people who install from your catalogue. The files are\n" +
			"compatible with minisign. Set the password in " + signingPasswordEnv + ", or type it when asked.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			keyPath, pubPath := out+".key", out+".pub"
			for _, p := range []string{keyPath, pubPath} {
				if _, err := os.Lstat(p); err == nil {
					return fmt.Errorf("%s already exists; refusing to overwrite it (pick another --out)", p)
				}
			}
			pw, err := signingPassword(true)
			if err != nil {
				return err
			}
			pubText, priv, err := plugin.GenerateKey(pw)
			if err != nil {
				return err
			}
			pub, err := plugin.ParsePublicKey(string(pubText))
			if err != nil {
				return err
			}
			// O_EXCL closes the gap between the check above and the write.
			if err := writeNew(keyPath, priv, 0o600); err != nil {
				return err
			}
			if err := writeNew(pubPath, pubText, 0o644); err != nil {
				os.Remove(keyPath)
				return err
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "Wrote %s (keep it secret, back it up) and %s\n", keyPath, pubPath)
			fmt.Fprintf(w, "Public key: %s\n\n", pub)
			fmt.Fprintln(w, "People who install from your catalogue trust it by setting:")
			fmt.Fprintf(w, "  PYRO_PLUGIN_SOURCES=\"<name> <index-url> %s\"\n", pub)
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "pyro-signing", "file name base: writes <out>.key and <out>.pub")
	return cmd
}

// writeNew creates path, failing if it exists.
func writeNew(path string, data []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s already exists; refusing to overwrite it", path)
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func signCmd() *cobra.Command {
	var keyFile, author string
	cmd := &cobra.Command{
		Use:   "sign <archive>",
		Short: "Sign a plugin archive, writing <archive>.minisig",
		Long: "Signs a .pyro-plugin archive with your key. The signature records the plugin's name and\n" +
			"version (read from the archive) and the author you give, so none of them can be changed\n" +
			"without breaking it. `minisign -V` verifies the result.",
		Example: "  pyro plugin sign redis-js-0.1.0.pyro-plugin --key pyro-signing.key --author github:alice",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !plugin.ValidAuthor(author) {
				return errors.New("--author must be 1 to 100 characters from letters, digits and ._:@/+- (for example github:alice)")
			}
			archive, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			man, err := plugin.ArchiveManifest(archive)
			if err != nil {
				return fmt.Errorf("%s: %w", args[0], err)
			}
			keyData, err := os.ReadFile(keyFile)
			if err != nil {
				return err
			}
			pw, err := signingPassword(false)
			if err != nil {
				return err
			}
			priv, err := plugin.LoadPrivateKey(keyData, pw)
			if err != nil {
				return fmt.Errorf("opening %s (wrong password?): %w", keyFile, err)
			}
			sig, err := plugin.SignArchive(priv, archive, plugin.Note{Name: man.Name, Version: man.Version, Author: author})
			if err != nil {
				return err
			}
			if err := os.WriteFile(args[0]+".minisig", sig, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Signed %s %s as %s: %s.minisig\n", man.Name, man.Version, author, args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&keyFile, "key", "", "the private key file (from `pyro plugin keygen`)")
	cmd.Flags().StringVar(&author, "author", "", "who publishes it, e.g. github:alice (recorded in the signature)")
	cmd.MarkFlagRequired("key")
	cmd.MarkFlagRequired("author")
	return cmd
}

func indexCmd() *cobra.Command {
	var baseURL, out, keyFile, revokedFile string
	var validDays int
	cmd := &cobra.Command{
		Use:   "index <dir>",
		Short: "Build a catalogue index.json from the archives in a directory",
		Long: "Lists every *.pyro-plugin in <dir>. An archive with a sibling .minisig is listed with its\n" +
			"signature and author; one without is listed unsigned (with a warning). Entry urls are the\n" +
			"file names, or <base-url>/<file name>. Publish the index and the archives together.\n" +
			"The output is the same on every run for the same files.\n\n" +
			"With --key the index itself is signed too (index.json.minisig, valid for --valid-days):\n" +
			"Pyro then refuses an older or expired copy of it. Re-sign it before it expires. A\n" +
			"--revoked YAML file lists withdrawn versions (name, version, reason; no version = all);\n" +
			"they are left out of the index and, in a signed index, stop running where installed.",
		Example: "  pyro plugin index ./catalogue --base-url https://plugins.example.com\n" +
			"  pyro plugin index ./catalogue --key pyro-plugins.key --revoked revoked.yaml",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := args[0]
			if out == "" {
				out = filepath.Join(dir, "index.json")
			}
			files, err := filepath.Glob(filepath.Join(dir, "*"+archiveExt))
			if err != nil {
				return err
			}
			revoked, err := readRevocations(revokedFile)
			if err != nil {
				return err
			}
			entries := []plugin.IndexEntry{}
			for _, path := range files {
				e, err := indexEntry(cmd, path, baseURL)
				if err != nil {
					return err
				}
				if revokedEntry(revoked, e) {
					fmt.Fprintf(cmd.ErrOrStderr(), "%s %s is revoked; not listed\n", e.Name, e.Version)
					continue
				}
				entries = append(entries, e)
			}
			sort.SliceStable(entries, func(i, j int) bool {
				if entries[i].Name != entries[j].Name {
					return entries[i].Name < entries[j].Name
				}
				return entries[i].Version < entries[j].Version
			})
			data, err := json.MarshalIndent(plugin.Index{Plugins: entries, Revoked: revoked}, "", "  ")
			if err != nil {
				return err
			}
			data = append(data, '\n')
			if err := os.WriteFile(out, data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s: %d plugin(s)\n", out, len(entries))
			if keyFile == "" {
				return nil
			}
			if validDays < 1 {
				return errors.New("--valid-days must be at least 1")
			}
			keyData, err := os.ReadFile(keyFile)
			if err != nil {
				return err
			}
			pw, err := signingPassword(false)
			if err != nil {
				return err
			}
			priv, err := plugin.LoadPrivateKey(keyData, pw)
			if err != nil {
				return fmt.Errorf("opening %s (wrong password?): %w", keyFile, err)
			}
			now := time.Now().UTC()
			note := plugin.IndexNote{Signed: now.Unix(), Expires: now.AddDate(0, 0, validDays).Unix()}
			sig, err := plugin.SignIndex(priv, data, note)
			if err != nil {
				return err
			}
			if err := os.WriteFile(out+".minisig", sig, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Signed %s.minisig, valid until %s\n", out, time.Unix(note.Expires, 0).UTC().Format(time.RFC3339))
			return nil
		},
	}
	cmd.Flags().StringVar(&baseURL, "base-url", "", "prefix for entry urls (default: file names, relative to the index)")
	cmd.Flags().StringVar(&out, "out", "", "output file (default <dir>/index.json)")
	cmd.Flags().StringVar(&keyFile, "key", "", "also sign the index with this private key (writes <out>.minisig)")
	cmd.Flags().IntVar(&validDays, "valid-days", 30, "how long a signed index stays valid")
	cmd.Flags().StringVar(&revokedFile, "revoked", "", "YAML list of revoked versions (name, version, reason)")
	return cmd
}

// readRevocations reads a --revoked file: a YAML list of {name, version,
// reason}. An empty path is no revocations.
func readRevocations(path string) ([]plugin.Revocation, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rs []plugin.Revocation
	if err := yaml.Unmarshal(data, &rs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, r := range rs {
		if r.Name == "" {
			return nil, fmt.Errorf("%s: entry %d has no name", path, i+1)
		}
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].Name != rs[j].Name {
			return rs[i].Name < rs[j].Name
		}
		return rs[i].Version < rs[j].Version
	})
	return rs, nil
}

func revokedEntry(rs []plugin.Revocation, e plugin.IndexEntry) bool {
	for _, r := range rs {
		if r.Matches(e.Name, e.Version) {
			return true
		}
	}
	return false
}

// indexEntry describes one archive, reading its sibling signature if any.
func indexEntry(cmd *cobra.Command, path, baseURL string) (plugin.IndexEntry, error) {
	archive, err := os.ReadFile(path)
	if err != nil {
		return plugin.IndexEntry{}, err
	}
	man, err := plugin.ArchiveManifest(archive)
	if err != nil {
		return plugin.IndexEntry{}, fmt.Errorf("%s: %w", path, err)
	}
	file := filepath.Base(path)
	e := plugin.IndexEntry{
		Name:        man.Name,
		Version:     man.Version,
		Title:       man.Title,
		Description: man.Description,
		Kinds:       kindsOf(man),
		URL:         file,
		SHA256:      plugin.Checksum(archive),
		Repository:  man.Homepage,
	}
	if baseURL != "" {
		e.URL = strings.TrimRight(baseURL, "/") + "/" + file
	}
	sig, err := os.ReadFile(path + ".minisig")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s has no .minisig; listing it unsigned\n", file)
	case err != nil:
		return plugin.IndexEntry{}, err
	default:
		note, err := plugin.SignatureNote(sig)
		if err != nil {
			return plugin.IndexEntry{}, fmt.Errorf("%s.minisig: %w", file, err)
		}
		if note.Name != man.Name || note.Version != man.Version {
			return plugin.IndexEntry{}, fmt.Errorf("%s.minisig is for %s %s, but the archive is %s %s (sign it again)", file, note.Name, note.Version, man.Name, man.Version)
		}
		e.Author = note.Author
		e.Signature = string(sig)
	}
	return e, nil
}

// kindsOf lists the kinds a manifest provides, once each, in manifest order.
func kindsOf(m *plugin.Manifest) []string {
	var kinds []string
	seen := map[string]bool{}
	for _, p := range m.Provides {
		if !seen[p.Kind] {
			seen[p.Kind] = true
			kinds = append(kinds, p.Kind)
		}
	}
	return kinds
}
