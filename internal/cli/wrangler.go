package cli

import (
	"fmt"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/output"
	toolwrangler "github.com/oldwinter/all-cli/internal/tools/wrangler"
	"github.com/spf13/cobra"
)

func newWranglerCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wrangler",
		Short: "Inspect Wrangler login and account context",
	}

	cmd.AddCommand(newWranglerStatusCommand(opts, runner))
	cmd.AddCommand(newWranglerCurrentCommand(opts, runner))

	return cmd
}

func newWranglerStatusCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show Wrangler status and current account context",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSingleToolStatusCommand(cmd, opts, runner, "wrangler")
		},
	}
}

func newWranglerCurrentCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	return &cobra.Command{
		Use:   "current",
		Short: "Show Wrangler login state and account summary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			var cur map[string]string
			var warnings, errs []string
			if opts.offline() {
				if def, ok := findToolByID("wrangler"); ok && def.OfflineCurrent != nil {
					cur, warnings, errs = def.OfflineCurrent(ctx, true)
				}
			} else {
				a := toolwrangler.New(execx.TimeoutRunner{Runner: runner, Timeout: opts.Timeout})
				var err error
				cur, warnings, errs, err = a.Current(ctx)
				if err != nil {
					errs = append(errs, err.Error())
				}
			}

			if opts.JSON {
				return output.PrintJSON(cmd.OutOrStdout(), map[string]any{
					"current":  cur,
					"warnings": dedupeMessages(warnings),
					"errors":   dedupeMessages(errs),
				})
			}

			printDiagnostics(cmd.ErrOrStderr(), warnings, errs)
			printed := false
			for _, key := range []string{"logged_in", "accounts_count", "account_id"} {
				if value := strings.TrimSpace(cur[key]); value != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", key, value)
					printed = true
				}
			}
			if len(errs) == 0 && (!printed || cur["logged_in"] == "no") {
				fmt.Fprintln(cmd.OutOrStdout(), "See install and login status: all-cli wrangler status")
			}
			return nil
		},
	}
}
