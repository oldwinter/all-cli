package cli

import (
	"fmt"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/tools"
	"github.com/spf13/cobra"
)

var (
	// injected via -ldflags
	version = "dev"
	commit  = ""
	date    = ""
)

type rootOptions struct {
	JSON            bool
	NoProgress      bool
	Offline         bool
	OfflineExplicit bool
	Timeout         time.Duration
	// TimeoutExplicit records whether the user passed --timeout on the command
	// line. An explicit value must win over a tool definition's own default
	// timeout; otherwise `status --timeout 100ms` is silently rewritten to 10s
	// for the tools that declare a default.
	TimeoutExplicit bool
}

// timeoutSetting carries the effective --timeout together with whether the
// user set it explicitly, so callers can tell a default from a decision.
type timeoutSetting struct {
	Value    time.Duration
	Explicit bool
}

// timeouts returns the current --timeout setting for runner construction.
func (o *rootOptions) timeouts() timeoutSetting {
	if o == nil {
		return timeoutSetting{}
	}
	return timeoutSetting{Value: o.Timeout, Explicit: o.TimeoutExplicit}
}

// offline reports whether offline evaluation is active. An explicit --offline
// flag takes precedence over ALL_CLI_OFFLINE.
func (o *rootOptions) offline() bool {
	if o == nil {
		return false
	}
	if o.OfflineExplicit {
		return o.Offline
	}
	return o.Offline || allCliOfflineEnvSet()
}

func (o *rootOptions) evalOptions() tools.EvalOptions {
	return tools.EvalOptions{Offline: o.offline()}
}

func NewRootCommand() *cobra.Command {
	opts := &rootOptions{
		Timeout: 5 * time.Second,
	}
	runner := execx.DefaultRunner{}

	cmd := &cobra.Command{
		Use:   "all-cli",
		Short: "Inspect and manage common CLI tool contexts",
		Long: `all-cli inspects locally installed CLI tools and reports configuration and
current context in one place. Use a broad status overview or per-tool subcommands
(for example kubectl, docker, gh) that mirror the same read-only checks you use in scripts.

Machine-readable output uses --json on the root command. External tool invocations
respect --timeout.

Environment:
  NO_COLOR            If set (any value), disable ANSI colors and escape sequences.
  TERM                If "dumb", ANSI output is disabled.
  CI                  If set, the status command skips the stderr progress spinner.
  ALL_CLI_NO_PROGRESS If 1, true, yes, or on, disable the status spinner (any environment).
  ALL_CLI_OFFLINE     If 1, true, yes, or on, skip network checks unless --offline is set explicitly.
  ALL_CLI_FEATURES    Comma-separated opt-in feature flags; telemetry-v1 enables telemetry.
  ALL_CLI_LOG_PATH    JSON structured event log path when telemetry-v1 is enabled.
  ALL_CLI_METRICS_PATH Prometheus textfile path when telemetry-v1 is enabled.
  ALL_CLI_TRACEPARENT W3C traceparent used to correlate this command.
  SENTRY_DSN          Optional Sentry error-tracking DSN.
  SENTRY_ENVIRONMENT  Optional Sentry environment name.
  POSTHOG_API_KEY     Optional PostHog project key for minimized command-use analytics.
  POSTHOG_HOST        Optional PostHog ingestion host.`,
		Example: `  # Browse the tracked tool catalog (no external commands run)
  all-cli catalog

  # Full overview as JSON (stable schema)
  all-cli status --json

  # Limit to specific tools
  all-cli status --tools kubectl,docker --group-by none

  # Per-tool context (same runner options as root)
  all-cli kubectl current
  all-cli docker list`,
		Version: VersionString(),
	}

	cmd.SetVersionTemplate("{{.Version}}\n")
	cmd.SilenceUsage = true
	cmd.CompletionOptions.DisableDefaultCmd = true
	cmd.SetHelpCommandGroupID("other")
	cmd.SetCompletionCommandGroupID("other")

	cmd.AddGroup(
		&cobra.Group{ID: "primary", Title: "Primary commands:"},
		&cobra.Group{ID: "cloud", Title: "Cloud platforms:"},
		&cobra.Group{ID: "tools", Title: "Tool integrations:"},
		&cobra.Group{ID: "other", Title: "Other commands:"},
	)

	cmd.PersistentFlags().BoolVar(&opts.JSON, "json", false, "Output JSON")
	cmd.PersistentFlags().BoolVar(&opts.NoProgress, "no-progress", false, "Disable progress indicators")
	cmd.PersistentFlags().BoolVar(&opts.Offline, "offline", false, "Skip network checks and infer status from local config only")
	cmd.PersistentFlags().DurationVar(&opts.Timeout, "timeout", opts.Timeout, "External command timeout (e.g. 3s)")

	cmd.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if opts.Timeout <= 0 {
			return fmt.Errorf("invalid --timeout: must be positive, got %s", opts.Timeout)
		}
		// Record whether --timeout / --offline were passed explicitly so
		// explicit flags always win over per-tool defaults and env vars.
		opts.TimeoutExplicit = cmd.Flags().Changed("timeout")
		opts.OfflineExplicit = cmd.Flags().Changed("offline")
		return nil
	}

	cmd.AddCommand(newStatusCommand(opts, runner))
	cmd.AddCommand(newReportCommand(opts, runner))
	cmd.AddCommand(newCurrentCommand(opts, runner))
	cmd.AddCommand(newWatchCommand(opts, runner))
	cmd.AddCommand(newCatalogCommand(opts))
	cmd.AddCommand(newDescribeCommand(opts))
	cmd.AddCommand(newDiagnoseCommand(opts, runner))
	cmd.AddCommand(newDoctorCommand(opts, runner))
	cmd.AddCommand(newFixCommand(opts, runner))
	cmd.AddCommand(newSnapshotCommand(opts, runner))
	cmd.AddCommand(newDiffCommand(opts))
	cmd.AddCommand(newProfileCommand(opts, runner))
	cmd.AddCommand(newGuardCommand(opts, runner))
	cmd.AddCommand(newSchemaCommand())
	cmd.AddCommand(newVersionCommand(opts))
	cmd.AddCommand(newOptionsCommand(opts))
	cmd.AddCommand(newSurpriseCommand())
	cmd.AddCommand(newCompletionCommand())

	cmd.AddCommand(newAWSCommand(opts, runner))
	cmd.AddCommand(newAliyunCommand(opts, runner))
	cmd.AddCommand(newWranglerCommand(opts, runner))
	cmd.AddCommand(newMiseCommand(opts, runner))
	cmd.AddCommand(newK9sCommand(opts, runner))
	cmd.AddCommand(newKubectlCommand(opts, runner))
	cmd.AddCommand(newDockerCommand(opts, runner))
	cmd.AddCommand(newGHCommand(opts, runner))
	cmd.AddCommand(newGLabCommand(opts, runner))
	cmd.AddCommand(newArgoCDCommand(opts, runner))
	cmd.AddCommand(newKargoCommand(opts, runner))

	setSubcommandGroups(cmd)
	registerToolFilterCompletions(cmd)
	registerCategoryFilterCompletions(cmd)

	return cmd
}

func setSubcommandGroups(root *cobra.Command) {
	for _, c := range root.Commands() {
		switch c.Name() {
		case "status", "report", "current", "watch", "catalog", "describe", "diagnose", "doctor", "fix", "snapshot", "diff", "profile", "guard", "schema":
			c.GroupID = "primary"
		case "aws", "aliyun", "wrangler":
			c.GroupID = "cloud"
		case "mise", "k9s", "kubectl", "docker", "gh", "glab", "argocd", "kargo":
			c.GroupID = "tools"
		case "version", "options", "surprise", "completion":
			c.GroupID = "other"
		}
	}
}
