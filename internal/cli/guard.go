package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/guard"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/output"
	"github.com/oldwinter/all-cli/internal/telemetry"
	"github.com/oldwinter/all-cli/internal/tools"
	"github.com/spf13/cobra"
)

var errGuardViolations = errors.New("guard check failed")

func newGuardCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	var configPath string
	var dir string

	cmd := &cobra.Command{
		Use:   "guard",
		Short: "Validate active CLI contexts against directory guardrail rules",
		Long: `Evaluates active CLI contexts against declarative rules in .all-cli.yaml (or
.all-cli.yml). Only tools referenced in the rules file are inspected.

By default, guard searches from --dir (or the current working directory) upward
to the enclosing git root when inside a git repository. Exits 0 when every rule
passes and 1 when one or more violations are detected.`,
		Example: `  all-cli guard
  all-cli guard --dir ./services/api
  all-cli guard --config ./.all-cli.yaml --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolvedPath, err := guard.DiscoverConfigPath(configPath, dir)
			if err != nil {
				return err
			}
			cfg, err := guard.LoadFile(resolvedPath)
			if err != nil {
				var unknownErr *guard.UnknownToolsError
				if errors.As(err, &unknownErr) {
					return fmt.Errorf("invalid guard config %s: %w", guard.EscapeControlChars(resolvedPath), unknownToolIDError(unknownErr.IDs))
				}
				return err
			}

			timeouts := opts.timeouts()
			evalOpts := opts.evalOptions()
			batchCtx := tools.WithBatchContext(cmd.Context())
			report := guard.Evaluate(batchCtx, resolvedPath, cfg, func(ctx context.Context, def tools.ToolDefinition) model.ToolSummary {
				return evalToolSummary(ctx, def, runnerForTool(runner, timeouts, def), evalOpts)
			})

			if opts.JSON {
				if err := output.PrintJSON(cmd.OutOrStdout(), report); err != nil {
					return err
				}
			} else {
				printGuardReport(cmd.OutOrStdout(), report)
			}

			if !report.OK {
				cmd.Root().SilenceErrors = true
				return telemetry.MarkBenignExit(errGuardViolations)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to guard YAML file (default: search .all-cli.yaml/.all-cli.yml)")
	cmd.Flags().StringVar(&dir, "dir", "", "Directory to start searching for .all-cli.yaml (default: current directory)")
	return cmd
}

func printGuardReport(w io.Writer, report guard.Report) {
	safeConfigPath := guard.EscapeControlChars(report.ConfigPath)
	if report.OK {
		fmt.Fprintf(w, "Guard passed: checked=%d passed=%d violations=0 (%s)\n",
			report.Summary.ToolsChecked,
			report.Summary.Passed,
			safeConfigPath,
		)
		return
	}

	fmt.Fprintf(w, "Guard failed: checked=%d passed=%d failed=%d violations=%d (%s)\n",
		report.Summary.ToolsChecked,
		report.Summary.Passed,
		report.Summary.Failed,
		report.Summary.Violations,
		safeConfigPath,
	)
	for _, v := range report.Violations {
		fmt.Fprintf(w, "- [%s] %s: %s\n",
			guard.EscapeControlChars(v.Rule),
			guard.EscapeControlChars(v.ToolID),
			guard.EscapeControlChars(v.Message),
		)
		if v.Suggestion != "" {
			fmt.Fprintf(w, "  fix: %s\n", guard.EscapeControlChars(v.Suggestion))
		}
	}
}
