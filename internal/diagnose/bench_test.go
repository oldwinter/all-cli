package diagnose

import (
	"context"
	"errors"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

func BenchmarkRunDoctorFixesDryRunLookPath(b *testing.B) {
	diags := make([]model.DiagnosticItem, 0, len(doctorInstallCommandsByTool))
	for toolID := range doctorInstallCommandsByTool {
		diags = append(diags, model.DiagnosticItem{
			RelatedTool: toolID,
			SuggestedActions: []model.SuggestedAction{
				{ID: "install_tool", Title: "Install " + toolID},
			},
		})
	}
	report := model.DiagnosticReport{Diagnostics: diags}
	ctx := context.Background()
	runner := execx.RunnerFunc(func(context.Context, string, ...string) execx.CmdResult {
		b.Fatal("dry-run must not execute runner")
		return execx.CmdResult{}
	})

	var lookPathCalls int64
	lookPath := func(name string) (string, error) {
		lookPathCalls++
		if name == "go" {
			return "/usr/local/bin/go", nil
		}
		return "", errors.New("not found: " + name)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		lookPathCalls = 0
		res := RunDoctorFixes(ctx, runner, report, DoctorFixOptions{DryRun: true, Installer: DoctorInstallerAuto}, lookPath)
		if res.Summary.Total != len(diags) {
			b.Fatalf("total = %d, want %d", res.Summary.Total, len(diags))
		}
	}
	b.ReportMetric(float64(lookPathCalls), "lookpath/op")
}
