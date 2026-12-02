package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codeen15/pyro/pkg/engine/plugin"
)

// checkInstalled compares the installed plugins with their sources and
// records revocations. Source errors are printed as warnings.
func checkInstalled(ctx context.Context, m *plugin.Manager, stderr io.Writer) (plugin.CheckResult, error) {
	cat, err := catalog("")
	if err != nil {
		return plugin.CheckResult{}, err
	}
	if len(cat.Sources) == 0 {
		return plugin.CheckResult{}, errors.New(noCatalogue)
	}
	res := cat.Check(ctx, m.List())
	for _, e := range res.Errors {
		fmt.Fprintf(stderr, "warning: %s: %s\n", e.Source, e.Error)
	}
	if _, err := m.ApplyRevocations(res); err != nil {
		return res, err
	}
	return res, nil
}

func outdatedCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "outdated",
		Short: "Show installed plugins with a newer version, or a revoked one, in their source",
		Long: "Checks each installed plugin against the catalogue source it was installed from. Plugins\n" +
			"installed from a folder, or from a file no source lists, are not checked. A version its\n" +
			"source revoked stops running until it is updated or removed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := managerOrErr()
			if err != nil {
				return err
			}
			defer m.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			res, err := checkInstalled(ctx, m, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			n := 0
			for _, p := range res.Plugins {
				if p.Latest == "" && p.Revoked == nil {
					continue
				}
				n++
				note := ""
				if p.Revoked != nil {
					note = "REVOKED"
					if p.Revoked.Reason != "" {
						note += ": " + p.Revoked.Reason
					}
				}
				fmt.Fprintf(out, "%-14s %-9s -> %-9s %-10s %s\n", p.Name, p.Version, firstNonEmpty(p.Latest, "-"), p.Source, note)
			}
			if n == 0 {
				fmt.Fprintf(out, "All %d plugin(s) from catalogue sources are up to date.\n", len(res.Plugins))
				return nil
			}
			fmt.Fprintln(out, "Update with: pyro plugin update [name...]")
			return nil
		},
	}
}

func updateCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "update [name...]",
		Short: "Update installed plugins to the newest version in their source",
		Long: "Installs the newest version of each named plugin (default: every plugin with an update)\n" +
			"from the source it was installed from, so the signer stays the same. A plugin that asks\n" +
			"for new capabilities needs approval again.",
		Example: "  pyro plugin update\n  pyro plugin update tcp --yes",
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := managerOrErr()
			if err != nil {
				return err
			}
			defer m.Close()
			out, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			res, err := checkInstalled(ctx, m, stderr)
			if err != nil {
				return err
			}
			names := args
			if len(names) == 0 {
				for _, p := range res.Plugins {
					if p.Latest != "" {
						names = append(names, p.Name)
					}
				}
				if len(names) == 0 {
					fmt.Fprintln(out, "Everything is up to date.")
					return nil
				}
			}
			cat, err := catalog("")
			if err != nil {
				return err
			}
			var failed []string
			for _, name := range names {
				in, err := m.Get(name)
				if err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				u, ok := res.Update(name)
				if !ok {
					fmt.Fprintf(out, "%s %s is up to date (or its source was not checked).\n", name, in.Version)
					continue
				}
				info, err := installFromCatalog(ctx, m, cat, name+"@"+u.Latest, u.Source, false, stderr)
				if err != nil {
					fmt.Fprintf(stderr, "%s: %v\n", name, err)
					failed = append(failed, name)
					continue
				}
				fmt.Fprintf(out, "Updated %s %s -> %s (%s)\n", name, in.Version, info.Version, plugin.SignerLabel(info.Provenance))
				if !info.Approved {
					if err := approveFlow(out, m, info, yes); err != nil {
						return err
					}
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("not updated: %s", strings.Join(failed, ", "))
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "approve changed capabilities without asking")
	return cmd
}
