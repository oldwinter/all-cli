package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/oldwinter/all-cli/internal/featureflags"
	"github.com/oldwinter/all-cli/internal/telemetry"
	"github.com/spf13/cobra"
)

func Execute(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	getenv func(string) string,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}

	flags, err := featureflags.Parse(getenv("ALL_CLI_FEATURES"))
	if err != nil {
		printStartupError(stderr, err)
		return err
	}
	ctx = featureflags.WithContext(ctx, flags)

	root := NewRootCommand()
	root.SetContext(ctx)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	if !featureflags.Enabled(ctx, featureflags.TelemetryV1) {
		return root.Execute()
	}

	// Offline mode must not emit outbound network traffic, so suppress remote
	// Sentry and PostHog sinks while keeping local file sinks working.
	offline := isOfflineExecution(args, getenv)
	sentryDSN := getenv("SENTRY_DSN")
	postHogKey := getenv("POSTHOG_API_KEY")
	postHogHost := getenv("POSTHOG_HOST")
	if offline {
		sentryDSN = ""
		postHogKey = ""
		postHogHost = ""
	}

	recorder, err := telemetry.New(telemetry.Config{
		LogPath:            getenv("ALL_CLI_LOG_PATH"),
		MetricsPath:        getenv("ALL_CLI_METRICS_PATH"),
		SentryDSN:          sentryDSN,
		SentryEnvironment:  getenv("SENTRY_ENVIRONMENT"),
		PostHogKey:         postHogKey,
		PostHogHost:        postHogHost,
		InstallationIDPath: getenv("ALL_CLI_INSTALLATION_ID_PATH"),
		Release:            VersionString(),
		TraceParent:        getenv("ALL_CLI_TRACEPARENT"),
	})
	if err != nil {
		// Telemetry must never make the CLI unusable: report the problem and
		// continue without it, keeping the command's output and exit status.
		printStartupError(stderr, fmt.Errorf("telemetry disabled: %w", err))
		return root.Execute()
	}
	for _, warning := range recorder.Warnings() {
		if stderr != nil {
			fmt.Fprintf(stderr, "warning: %s\n", warning)
		}
	}
	ctx, span := recorder.Start(ctx)
	root.SetContext(ctx)
	command := telemetryCommand(root, args)
	commandErr := root.Execute()
	recorder.Finish(ctx, span, command, commandErr)
	return commandErr
}

// isOfflineExecution resolves effective --offline intent from CLI args and
// ALL_CLI_OFFLINE before root.Execute runs, mirroring rootOptions.offline():
// an explicit --offline / --offline=<bool> flag overrides ALL_CLI_OFFLINE.
func isOfflineExecution(args []string, getenv func(string) string) bool {
	explicit := false
	offline := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--offline" {
			explicit = true
			offline = true
			continue
		}
		if raw, ok := strings.CutPrefix(arg, "--offline="); ok {
			if parsed, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil {
				explicit = true
				offline = parsed
			}
		}
	}
	if explicit {
		return offline
	}
	return parseEnvBool(getenv("ALL_CLI_OFFLINE"))
}

func printStartupError(stderr io.Writer, err error) {
	if stderr != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
	}
}

func telemetryCommand(root *cobra.Command, args []string) string {
	for _, arg := range args {
		if arg == "--version" || arg == "-v" {
			return "version"
		}
	}
	command, _, err := root.Find(args)
	if err != nil || command == root {
		return "unknown"
	}
	return strings.TrimPrefix(command.CommandPath(), root.Name()+" ")
}
