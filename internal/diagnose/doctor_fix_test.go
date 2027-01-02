package diagnose

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

func TestDoctorCommandFailureFallsBackToStdoutAndExitCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		res  execx.CmdResult
		want string
	}{
		{name: "stdout", res: execx.CmdResult{ExitCode: 1, Stdout: "  Error:\n  formula not found  "}, want: "Error: formula not found"},
		{name: "exit code", res: execx.CmdResult{ExitCode: 7}, want: "command exited with code 7"},
		{name: "truncated", res: execx.CmdResult{ExitCode: 1, Stderr: strings.Repeat("x", 300)}, want: strings.Repeat("x", 237) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := doctorCommandFailure(tt.res); got != tt.want {
				t.Fatalf("doctorCommandFailure() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunDoctorFixesMemoizesLookPathAcrossTools(t *testing.T) {
	t.Parallel()

	diags := make([]model.DiagnosticItem, 0, len(doctorInstallCommandsByTool))
	for toolID := range doctorInstallCommandsByTool {
		diags = append(diags, model.DiagnosticItem{
			RelatedTool:      toolID,
			SuggestedActions: []model.SuggestedAction{{ID: "install_tool"}},
		})
	}

	calls := map[string]int{}
	lookPath := func(name string) (string, error) {
		calls[name]++
		return "", errors.New("missing: " + name)
	}
	runner := execx.RunnerFunc(func(context.Context, string, ...string) execx.CmdResult {
		t.Fatal("dry-run must not execute runner")
		return execx.CmdResult{}
	})

	run := RunDoctorFixes(context.Background(), runner, model.DiagnosticReport{Diagnostics: diags}, DoctorFixOptions{
		DryRun:    true,
		Installer: DoctorInstallerAuto,
	}, lookPath)

	if run.Summary.Total != len(diags) {
		t.Fatalf("total = %d, want %d", run.Summary.Total, len(diags))
	}
	for bin, n := range calls {
		if n != 1 {
			t.Errorf("lookPath(%q) called %d times, want 1", bin, n)
		}
	}
	if len(calls) > 4 {
		t.Fatalf("expected at most 4 distinct installer lookups, got %v", calls)
	}
}
