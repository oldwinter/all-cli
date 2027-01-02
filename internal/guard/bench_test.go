package guard

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools"
)

func BenchmarkDiscoverConfigPathLeafNonGit(b *testing.B) {
	root := b.TempDir()
	leaf := filepath.Join(root, "a", "b", "c", "d", "e", "f", "g", "h")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		b.Fatal(err)
	}
	cfgPath := filepath.Join(leaf, ".all-cli.yaml")
	if err := os.WriteFile(cfgPath, []byte("version: 1\nrules:\n  docker:\n    require_installed: true\n"), 0o600); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got, err := DiscoverConfigPath("", leaf)
		if err != nil || got != cfgPath {
			b.Fatalf("DiscoverConfigPath = %q, %v", got, err)
		}
	}
}

func BenchmarkGuardEvaluateWildcards(b *testing.B) {
	cfg, err := Parse([]byte(`
version: 1
rules:
  gh:
    require_installed: true
    require_configured: true
    require:
      hostname: github.com
      user: "octo*"
    forbid:
      user: "*prod*"
  kubectl:
    require:
      context: "arn:aws:eks:*:cluster/dev-*"
      namespace: "app-?"
    forbid:
      context: "*prod*"
  docker:
    require:
      context: "colima"
  aws:
    require:
      profile: "dev-[a-z]*"
    forbid:
      profile: "*admin*"
  glab:
    require:
      effective_host: "gitlab.*.example.invalid"
`))
	if err != nil {
		b.Fatal(err)
	}

	fixtures := map[string]model.ToolSummary{
		"gh": {
			ID: "gh", Installed: true, Configured: true, ConfiguredState: model.ConfiguredYes,
			Current: map[string]string{"hostname": "github.com", "user": "octocat"},
		},
		"kubectl": {
			ID: "kubectl", Installed: true, Configured: true, ConfiguredState: model.ConfiguredYes,
			Current: map[string]string{"context": "arn:aws:eks:us-east-1:123456789012:cluster/dev-east", "namespace": "app-1"},
		},
		"docker": {
			ID: "docker", Installed: true, Configured: true, ConfiguredState: model.ConfiguredYes,
			Current: map[string]string{"context": "colima"},
		},
		"aws": {
			ID: "aws", Installed: true, Configured: true, ConfiguredState: model.ConfiguredYes,
			Current: map[string]string{"profile": "dev-sandbox"},
		},
		"glab": {
			ID: "glab", Installed: true, Configured: true, ConfiguredState: model.ConfiguredYes,
			Current: map[string]string{"effective_host": "gitlab.corp.example.invalid"},
		},
	}

	ctx := context.Background()
	evalFn := func(_ context.Context, def tools.ToolDefinition) model.ToolSummary {
		return fixtures[def.ID]
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rep := Evaluate(ctx, "/repo/.all-cli.yaml", cfg, evalFn)
		if !rep.OK {
			b.Fatalf("expected OK report, got %+v", rep)
		}
	}
}
