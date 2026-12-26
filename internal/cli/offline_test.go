package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestStatusOfflineMakesZeroNetworkCallsAcrossNetworkAndDaemonTools(t *testing.T) {
	t.Setenv("ALL_CLI_OFFLINE", "")

	ids := []string{"gh", "glab", "wrangler", "vercel", "railway", "netlify", "linear", "orca", "magpie", "herdr"}
	var defs []tools.ToolDefinition
	for _, id := range ids {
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
	if len(report.Tools) != len(ids) {
		t.Fatalf("tools len = %d, want %d", len(report.Tools), len(ids))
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

func TestGHStatusAndListOfflineMakeZeroRunnerCalls(t *testing.T) {
	ghDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ghDir, "hosts.yml"), []byte("github.com:\n  git_protocol: ssh\n  user: octocat\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", ghDir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	runner := &panicOnRunRunner{}
	jsonOpts := &rootOptions{JSON: true, Offline: true, OfflineExplicit: true, Timeout: time.Second}
	textOpts := &rootOptions{JSON: false, Offline: true, OfflineExplicit: true, Timeout: time.Second}

	for _, sub := range []string{"status", "list"} {
		stdout, _, err := executeTestCommand(t, newGHCommand(jsonOpts, runner), sub)
		if err != nil {
			t.Fatalf("gh %s --offline --json: %v", sub, err)
		}
		var got ghStatusOutput
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("decode gh %s json: %v\n%s", sub, err, stdout)
		}
		if len(got.Hosts) != 1 || got.Hosts[0].Hostname != "github.com" || !slices.Contains(got.Warnings, tools.OfflineSkippedWarning) {
			t.Fatalf("unexpected gh %s offline output: %#v", sub, got)
		}
		plainOut, plainErr, err := executeTestCommand(t, newGHCommand(textOpts, runner), sub)
		if err != nil {
			t.Fatalf("gh %s --offline plain: %v", sub, err)
		}
		if !strings.Contains(plainOut, "github.com") || !strings.Contains(plainErr, tools.OfflineSkippedWarning) {
			t.Fatalf("gh %s plain out=%q err=%q", sub, plainOut, plainErr)
		}
	}

	if runner.count() != 0 {
		t.Fatalf("offline gh status/list invoked runner %d times: %#v", runner.count(), runner.calls)
	}
}

func TestGLabListOfflineMakesZeroRunnerCalls(t *testing.T) {
	glabDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(glabDir, "config.yml"), []byte("host: gitlab.example.com\nhosts:\n  gitlab.example.com:\n    user: alice\n    token: glpat-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLAB_CONFIG_DIR", glabDir)
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("GITLAB_ACCESS_TOKEN", "")
	t.Setenv("OAUTH_TOKEN", "")

	runner := &panicOnRunRunner{}
	jsonOpts := &rootOptions{JSON: true, Offline: true, OfflineExplicit: true, Timeout: time.Second}
	textOpts := &rootOptions{JSON: false, Offline: true, OfflineExplicit: true, Timeout: time.Second}

	glabOut, _, err := executeTestCommand(t, newGLabCommand(jsonOpts, runner), "list")
	if err != nil {
		t.Fatalf("glab list --offline --json: %v", err)
	}
	var gotGLab struct {
		Instances []map[string]any `json:"instances"`
		Warnings  []string         `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(glabOut), &gotGLab); err != nil {
		t.Fatalf("decode glab list json: %v\n%s", err, glabOut)
	}
	if len(gotGLab.Instances) != 1 || gotGLab.Instances[0]["host"] != "gitlab.example.com" || !slices.Contains(gotGLab.Warnings, tools.OfflineSkippedWarning) {
		t.Fatalf("unexpected glab list offline json: %#v", gotGLab)
	}
	plainGLab, plainGLabErr, err := executeTestCommand(t, newGLabCommand(textOpts, runner), "list")
	if err != nil {
		t.Fatalf("glab list --offline plain: %v", err)
	}
	if !strings.Contains(plainGLab, "gitlab.example.com") || !strings.Contains(plainGLabErr, tools.OfflineSkippedWarning) {
		t.Fatalf("glab list plain out=%q err=%q", plainGLab, plainGLabErr)
	}

	if runner.count() != 0 {
		t.Fatalf("offline glab list invoked runner %d times: %#v", runner.count(), runner.calls)
	}
}

func TestToolNeedsAttentionOfflineSemantics(t *testing.T) {
	tests := []struct {
		name string
		tool model.ToolSummary
		want bool
	}{
		{
			name: "configured yes with only offline skipped warning is healthy",
			tool: model.ToolSummary{
				ID: "gh", Installed: true, ConfiguredState: model.ConfiguredYes, Configured: true,
				Warnings: []string{tools.OfflineSkippedWarning},
			},
			want: false,
		},
		{
			name: "configured unknown with offline skipped warning needs attention",
			tool: model.ToolSummary{
				ID: "vercel", Installed: true, ConfiguredState: model.ConfiguredUnknown,
				Warnings: []string{tools.OfflineSkippedWarning},
			},
			want: true,
		},
		{
			name: "configured no with offline skipped warning needs attention",
			tool: model.ToolSummary{
				ID: "gh", Installed: true, ConfiguredState: model.ConfiguredNo,
				Warnings: []string{tools.OfflineSkippedWarning},
			},
			want: true,
		},
		{
			name: "configured yes with additional real warning needs attention",
			tool: model.ToolSummary{
				ID: "gh", Installed: true, ConfiguredState: model.ConfiguredYes, Configured: true,
				Warnings: []string{tools.OfflineSkippedWarning, "multiple gh hosts configured; showing github.com"},
			},
			want: true,
		},
		{
			name: "configured yes with offline warning and error needs attention",
			tool: model.ToolSummary{
				ID: "gh", Installed: true, ConfiguredState: model.ConfiguredYes, Configured: true,
				Warnings: []string{tools.OfflineSkippedWarning},
				Errors:   []string{"read failed"},
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolNeedsAttention(tt.tool); got != tt.want {
				t.Fatalf("toolNeedsAttention(%s) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestStatusOfflineHealthyOnlyKeepsConfiguredNetworkToolsAndRetainsWarningInJSON(t *testing.T) {
	t.Setenv("ALL_CLI_OFFLINE", "")

	stubStatusRegistry(t, []tools.ToolDefinition{
		{ID: "gh", DisplayName: "gh", Category: "code", Binary: "gh"},
		{ID: "vercel", DisplayName: "Vercel CLI", Category: "cloud", Binary: "vercel"},
		{ID: "fd", DisplayName: "fd", Category: "navigation", Binary: "fd"},
	})
	oldEvalOpts := evaluateToolSummaryWithOptions
	evaluateToolSummaryWithOptions = func(_ context.Context, def tools.ToolDefinition, _ execx.Runner, _ tools.EvalOptions) model.ToolSummary {
		switch def.ID {
		case "gh":
			return model.ToolSummary{
				ID: "gh", DisplayName: "gh", Category: "code",
				Installed: true, ConfiguredState: model.ConfiguredYes, Configured: true,
				Warnings: []string{tools.OfflineSkippedWarning},
			}
		case "vercel":
			return model.ToolSummary{
				ID: "vercel", DisplayName: "Vercel CLI", Category: "cloud",
				Installed: true, ConfiguredState: model.ConfiguredUnknown,
				Warnings: []string{tools.OfflineSkippedWarning},
			}
		default:
			return model.ToolSummary{
				ID: "fd", DisplayName: "fd", Category: "navigation",
				Installed: true, ConfiguredState: model.ConfiguredNA, Configured: true,
			}
		}
	}
	t.Cleanup(func() { evaluateToolSummaryWithOptions = oldEvalOpts })
	stubShowStatusSpinner(t, false)

	opts := &rootOptions{JSON: true, Offline: true, OfflineExplicit: true, Timeout: time.Second}
	stdout, _, err := executeTestCommand(t, newStatusCommand(opts, cliFakeRunner{}), "--healthy-only")
	if err != nil {
		t.Fatalf("status --offline --healthy-only --json: %v", err)
	}
	var report model.StatusReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decode json: %v\n%s", err, stdout)
	}
	if len(report.Tools) != 2 || report.Tools[0].ID != "fd" || report.Tools[1].ID != "gh" {
		t.Fatalf("healthy-only offline tools = %#v, want [fd, gh]", report.Tools)
	}
	if !slices.Contains(report.Tools[1].Warnings, tools.OfflineSkippedWarning) {
		t.Fatalf("gh JSON must retain OfflineSkippedWarning for transparency, got %#v", report.Tools[1].Warnings)
	}

	quietOut, _, err := executeTestCommand(t, newStatusCommand(opts, cliFakeRunner{}), "--quiet")
	if err != nil {
		t.Fatalf("status --offline --quiet --json: %v", err)
	}
	var quietReport model.StatusReport
	if err := json.Unmarshal([]byte(quietOut), &quietReport); err != nil {
		t.Fatalf("decode quiet json: %v", err)
	}
	if len(quietReport.Tools) != 1 || quietReport.Tools[0].ID != "vercel" {
		t.Fatalf("quiet offline tools = %#v, want only [vercel]", quietReport.Tools)
	}
}
