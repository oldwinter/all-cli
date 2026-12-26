package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/guard"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools"
)

func stubGuardToolSummaries(t *testing.T, summaries map[string]model.ToolSummary) func() []string {
	t.Helper()

	var mu sync.Mutex
	called := make([]string, 0)
	oldEval := evaluateToolSummary
	evaluateToolSummary = func(_ context.Context, def tools.ToolDefinition, _ execx.Runner) model.ToolSummary {
		mu.Lock()
		called = append(called, def.ID)
		mu.Unlock()
		if summary, ok := summaries[def.ID]; ok {
			return summary
		}
		return model.ToolSummary{ID: def.ID}
	}
	t.Cleanup(func() {
		evaluateToolSummary = oldEval
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, len(called))
		copy(out, called)
		return out
	}
}

func TestGuardCommandPassesPlainAndJSON(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".all-cli.yaml")
	if err := os.WriteFile(cfgPath, []byte(`
version: 1
rules:
  gh:
    require_installed: true
    require_configured: true
    require:
      user: oldwinter
  docker:
    require:
      context: colima
`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	called := stubGuardToolSummaries(t, map[string]model.ToolSummary{
		"gh": {
			ID:              "gh",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"hostname": "github.com", "user": "oldwinter"},
		},
		"docker": {
			ID:              "docker",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"context": "colima"},
		},
	})

	stdout, stderr, err := executeTestCommand(t, newGuardCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "--dir", dir)
	if err != nil {
		t.Fatalf("guard plain pass: %v", err)
	}
	if stderr != "" {
		t.Fatalf("unexpected stderr: %q", stderr)
	}
	if !strings.Contains(stdout, "Guard passed: checked=2 passed=2 violations=0") {
		t.Fatalf("unexpected stdout:\n%s", stdout)
	}
	if gotCalled := called(); len(gotCalled) != 2 {
		t.Fatalf("expected only 2 tools evaluated, got %v", gotCalled)
	}

	stdout, _, err = executeTestCommand(t, newGuardCommand(&rootOptions{JSON: true, Timeout: time.Second}, cliFakeRunner{}), "--config", cfgPath)
	if err != nil {
		t.Fatalf("guard json pass: %v", err)
	}
	var report guard.Report
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if !report.OK || report.Summary.ToolsChecked != 2 || len(report.Violations) != 0 {
		t.Fatalf("unexpected JSON report: %#v", report)
	}
}

func TestGuardCommandReportsViolationsAndExitsNonZero(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".all-cli.yaml")
	if err := os.WriteFile(cfgPath, []byte(`
version: 1
rules:
  kubectl:
    forbid:
      context: "prod-*"
    require:
      namespace: dev
  gh:
    require:
      user: oldwinter
`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stubGuardToolSummaries(t, map[string]model.ToolSummary{
		"kubectl": {
			ID:              "kubectl",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"context": "prod-eu", "namespace": "default"},
		},
		"gh": {
			ID:              "gh",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"hostname": "github.com", "user": "wrong"},
		},
	})

	stdout, _, err := executeTestCommand(t, newGuardCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "--config", cfgPath)
	if err == nil {
		t.Fatal("expected non-nil error when guard finds violations")
	}
	for _, want := range []string{
		"Guard failed:",
		"prod-eu",
		"all-cli kubectl use <context>",
		"all-cli kubectl namespace dev",
		"all-cli gh use --hostname github.com --user oldwinter",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, stdout)
		}
	}

	stdout, _, err = executeTestCommand(t, newGuardCommand(&rootOptions{JSON: true, Timeout: time.Second}, cliFakeRunner{}), "--config", cfgPath)
	if err == nil {
		t.Fatal("expected non-nil error for JSON violations")
	}
	var report guard.Report
	if jsonErr := json.Unmarshal([]byte(stdout), &report); jsonErr != nil {
		t.Fatalf("decode JSON: %v\nstdout=%s", jsonErr, stdout)
	}
	if report.OK || report.Summary.Violations != 3 {
		t.Fatalf("unexpected violation JSON report: %#v", report)
	}
}

func TestGuardCommandReusesToolSpellingSuggestions(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".all-cli.yaml")
	if err := os.WriteFile(cfgPath, []byte(`
version: 1
rules:
  kubctl:
    require_installed: true
`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	_, _, err := executeTestCommand(t, newGuardCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "--config", cfgPath)
	if err == nil {
		t.Fatal("expected unknown tool error")
	}
	if !strings.Contains(err.Error(), `unknown tool ID "kubctl"; did you mean "kubectl"?`) {
		t.Fatalf("expected spelling suggestion from tool_suggestions.go, got: %v", err)
	}
}

func TestGuardCommandMissingConfigAndStrayArgs(t *testing.T) {
	t.Parallel()

	emptyDir := t.TempDir()
	_, _, err := executeTestCommand(t, newGuardCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "--dir", emptyDir)
	if err == nil || !strings.Contains(err.Error(), ".all-cli.yaml") {
		t.Fatalf("expected missing config error, got: %v", err)
	}

	_, _, err = executeTestCommand(t, NewRootCommand(), "guard", "extra-arg")
	if err == nil {
		t.Fatal("expected error for stray positional arg")
	}
}
