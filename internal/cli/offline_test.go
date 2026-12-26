package cli

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools"
)

type panicOnRunRunner struct {
	mu    sync.Mutex
	calls []string
}

func (r *panicOnRunRunner) Run(_ context.Context, name string, args ...string) execx.CmdResult {
	r.mu.Lock()
	r.calls = append(r.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	r.mu.Unlock()
	return execx.CmdResult{}
}

func (r *panicOnRunRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func TestOfflineEnvAndExplicitFlagPrecedence(t *testing.T) {
	t.Run("env enables offline by default", func(t *testing.T) {
		t.Setenv("ALL_CLI_OFFLINE", "1")

		cmd := NewRootCommand()
		stdout, _, err := executeTestCommand(t, cmd, "--json", "options")
		if err != nil {
			t.Fatalf("options: %v", err)
		}
		var got optionsReport
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("decode options JSON: %v", err)
		}
		if !got.Offline {
			t.Fatalf("expected offline=true when ALL_CLI_OFFLINE=1, got %#v", got)
		}
	})

	t.Run("explicit --offline=false overrides ALL_CLI_OFFLINE=1", func(t *testing.T) {
		t.Setenv("ALL_CLI_OFFLINE", "1")

		cmd := NewRootCommand()
		stdout, _, err := executeTestCommand(t, cmd, "--json", "--offline=false", "options")
		if err != nil {
			t.Fatalf("options: %v", err)
		}
		var got optionsReport
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("decode options JSON: %v", err)
		}
		if got.Offline {
			t.Fatalf("expected --offline=false to override env, got %#v", got)
		}
	})

	t.Run("explicit --offline enables offline when env is unset", func(t *testing.T) {
		t.Setenv("ALL_CLI_OFFLINE", "")

		cmd := NewRootCommand()
		stdout, _, err := executeTestCommand(t, cmd, "--json", "--offline", "options")
		if err != nil {
			t.Fatalf("options: %v", err)
		}
		var got optionsReport
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("decode options JSON: %v", err)
		}
		if !got.Offline {
			t.Fatalf("expected --offline to enable offline, got %#v", got)
		}
	})
}

func TestStatusOfflineMakesZeroNetworkCallsAcrossSixNetworkTools(t *testing.T) {
	t.Setenv("ALL_CLI_OFFLINE", "")

	var defs []tools.ToolDefinition
	for _, id := range []string{"gh", "glab", "wrangler", "vercel", "railway", "netlify"} {
		def, ok := tools.FindByID(id)
		if !ok {
			t.Fatalf("%s missing from registry", id)
		}
		def.Binary = "go"
		defs = append(defs, def)
	}
	stubStatusRegistry(t, defs)
	stubShowStatusSpinner(t, false)

	runner := &panicOnRunRunner{}
	opts := &rootOptions{JSON: true, Offline: true, OfflineExplicit: true, Timeout: time.Second}
	stdout, _, err := executeTestCommand(t, newStatusCommand(opts, runner))
	if err != nil {
		t.Fatalf("status --offline: %v", err)
	}
	if runner.count() != 0 {
		t.Fatalf("offline status invoked external commands %d times: %#v", runner.count(), runner.calls)
	}

	var report model.StatusReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decode status JSON: %v\n%s", err, stdout)
	}
	if len(report.Tools) != 6 {
		t.Fatalf("tools len = %d, want 6", len(report.Tools))
	}
	for _, tool := range report.Tools {
		if !slices.Contains(tool.Warnings, tools.OfflineSkippedWarning) {
			t.Errorf("%s missing offline warning, got %#v", tool.ID, tool.Warnings)
		}
	}
}

func TestOfflinePropagatesToSingleToolStatusAndReportCommands(t *testing.T) {
	t.Setenv("ALL_CLI_OFFLINE", "")

	var observedOffline bool
	oldEvalOpts := evaluateToolSummaryWithOptions
	evaluateToolSummaryWithOptions = func(_ context.Context, def tools.ToolDefinition, _ execx.Runner, opts tools.EvalOptions) model.ToolSummary {
		observedOffline = opts.Offline
		return model.ToolSummary{
			ID:                def.ID,
			DisplayName:       def.DisplayName,
			Category:          def.Category,
			Installed:         true,
			ConfiguredState:   model.ConfiguredUnknown,
			CredentialStorage: model.CredentialStorageUnknown,
			Capabilities:      def.Capabilities,
			Warnings:          []string{tools.OfflineSkippedWarning},
		}
	}
	t.Cleanup(func() { evaluateToolSummaryWithOptions = oldEvalOpts })

	opts := &rootOptions{JSON: true, Offline: true, OfflineExplicit: true, Timeout: time.Second}
	stdout, _, err := executeTestCommand(t, newWranglerCommand(opts, cliFakeRunner{}), "status")
	if err != nil {
		t.Fatalf("wrangler status --offline: %v", err)
	}
	if !observedOffline {
		t.Fatal("expected single-tool wrangler status to pass Offline=true")
	}
	summary := decodeSingleToolStatus(t, stdout)
	if !slices.Contains(summary.Warnings, tools.OfflineSkippedWarning) {
		t.Fatalf("warnings = %#v", summary.Warnings)
	}

	// Verify per-tool current/status subcommands for network tools make 0 runner calls offline.
	zeroRunner := &panicOnRunRunner{}
	if _, _, err := executeTestCommand(t, newGHCommand(opts, zeroRunner), "current"); err != nil {
		t.Fatalf("gh current --offline: %v", err)
	}
	if _, _, err := executeTestCommand(t, newGLabCommand(opts, zeroRunner), "status"); err != nil {
		t.Fatalf("glab status --offline: %v", err)
	}
	if _, _, err := executeTestCommand(t, newWranglerCommand(opts, zeroRunner), "current"); err != nil {
		t.Fatalf("wrangler current --offline: %v", err)
	}
	if zeroRunner.count() != 0 {
		t.Fatalf("offline per-tool commands invoked runner %d times: %#v", zeroRunner.count(), zeroRunner.calls)
	}

	observedOffline = false
	stubStatusRegistry(t, []tools.ToolDefinition{{ID: "gh", DisplayName: "gh", Category: "code", Binary: "gh", Capabilities: model.Capability{HasContexts: true}}})
	stubShowStatusSpinner(t, false)
	if _, _, err := executeTestCommand(t, newReportCommand(opts, cliFakeRunner{})); err != nil {
		t.Fatalf("report --offline: %v", err)
	}
	if !observedOffline {
		t.Fatal("expected report to pass Offline=true")
	}

	observedOffline = false
	if _, _, err := executeTestCommand(t, newCurrentCommand(opts, cliFakeRunner{})); err != nil {
		t.Fatalf("current --offline: %v", err)
	}
	if !observedOffline {
		t.Fatal("expected current to pass Offline=true")
	}

	observedOffline = false
	if _, _, err := executeTestCommand(t, newDiagnoseCommand(opts, cliFakeRunner{})); err != nil {
		t.Fatalf("diagnose --offline: %v", err)
	}
	if !observedOffline {
		t.Fatal("expected diagnose to pass Offline=true")
	}

	observedOffline = false
	if _, _, err := executeTestCommand(t, newSnapshotCommand(opts, cliFakeRunner{})); err != nil {
		t.Fatalf("snapshot --offline: %v", err)
	}
	if !observedOffline {
		t.Fatal("expected snapshot to pass Offline=true")
	}
}
