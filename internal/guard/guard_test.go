package guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools"
)

func TestDiscoverConfigPathInsideGitRepo(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// Create .git file (like a git worktree) and nested subdir.
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /tmp/fake\n"), 0o644); err != nil {
		t.Fatalf("write .git: %v", err)
	}
	nested := filepath.Join(root, "services", "api")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	rootCfg := filepath.Join(root, ".all-cli.yaml")
	if err := os.WriteFile(rootCfg, []byte("version: 1\nrules:\n  docker:\n    require_installed: true\n"), 0o644); err != nil {
		t.Fatalf("write root config: %v", err)
	}

	got, err := DiscoverConfigPath("", nested)
	if err != nil {
		t.Fatalf("DiscoverConfigPath: %v", err)
	}
	if got != rootCfg {
		t.Fatalf("got %q, want %q", got, rootCfg)
	}

	// Closer .all-cli.yml in services/ overrides repo root.
	servicesYml := filepath.Join(root, "services", ".all-cli.yml")
	if err := os.WriteFile(servicesYml, []byte("version: 1\nrules:\n  docker:\n    require_installed: true\n"), 0o644); err != nil {
		t.Fatalf("write services yml: %v", err)
	}
	got, err = DiscoverConfigPath("", nested)
	if err != nil {
		t.Fatalf("DiscoverConfigPath closer yml: %v", err)
	}
	if got != servicesYml {
		t.Fatalf("got %q, want %q", got, servicesYml)
	}

	// .all-cli.yaml takes priority over .all-cli.yml in the same directory.
	servicesYaml := filepath.Join(root, "services", ".all-cli.yaml")
	if err := os.WriteFile(servicesYaml, []byte("version: 1\nrules:\n  docker:\n    require_installed: true\n"), 0o644); err != nil {
		t.Fatalf("write services yaml: %v", err)
	}
	got, err = DiscoverConfigPath("", nested)
	if err != nil {
		t.Fatalf("DiscoverConfigPath yaml over yml: %v", err)
	}
	if got != servicesYaml {
		t.Fatalf("got %q, want %q", got, servicesYaml)
	}
}

func TestDiscoverConfigPathStopsAtGitRootAndNonGitBoundary(t *testing.T) {
	t.Parallel()

	outer := t.TempDir()
	// Put a guard config outside the git repo.
	if err := os.WriteFile(filepath.Join(outer, ".all-cli.yaml"), []byte("version: 1\nrules:\n  docker:\n    require_installed: true\n"), 0o644); err != nil {
		t.Fatalf("write outer config: %v", err)
	}

	// Case 1: inner git repo without config must NOT traverse above git root.
	repo := filepath.Join(outer, "repo")
	sub := filepath.Join(repo, "pkg")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	_, err := DiscoverConfigPath("", sub)
	var notFound *ConfigNotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("expected ConfigNotFoundError inside git repo, got %v", err)
	}
	if notFound.GitRoot != repo {
		t.Fatalf("GitRoot = %q, want %q", notFound.GitRoot, repo)
	}

	// Case 2: non-git subdirectory must NOT traverse above itself.
	plainSub := filepath.Join(outer, "plain")
	if err := os.MkdirAll(plainSub, 0o755); err != nil {
		t.Fatalf("mkdir plain: %v", err)
	}
	_, err = DiscoverConfigPath("", plainSub)
	if !errors.As(err, &notFound) {
		t.Fatalf("expected ConfigNotFoundError in non-git dir, got %v", err)
	}

	// Case 3: explicit --config wins directly.
	explicit := filepath.Join(outer, ".all-cli.yaml")
	got, err := DiscoverConfigPath(explicit, plainSub)
	if err != nil || got != explicit {
		t.Fatalf("explicit config = %q, %v; want %q", got, err, explicit)
	}
}

func TestParseValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{name: "empty", yaml: "  \n", wantErr: "empty YAML document"},
		{name: "multi doc", yaml: "version: 1\nrules:\n  docker:\n    require_installed: true\n---\nversion: 1\n", wantErr: "multiple YAML documents"},
		{name: "wrong version", yaml: "version: 2\nrules:\n  docker:\n    require_installed: true\n", wantErr: "unsupported version 2"},
		{name: "empty rules", yaml: "version: 1\nrules: {}\n", wantErr: "at least one tool"},
		{name: "unknown top field", yaml: "version: 1\nextra: true\nrules:\n  docker:\n    require_installed: true\n", wantErr: "extra"},
		{name: "unknown rule field", yaml: "version: 1\nrules:\n  docker:\n    required_installed: true\n", wantErr: "required_installed"},
		{name: "empty tool rule", yaml: "version: 1\nrules:\n  docker: {}\n", wantErr: "must specify at least one condition"},
		{name: "empty require value", yaml: "version: 1\nrules:\n  docker:\n    require:\n      context: \"\"\n", wantErr: "must be a non-empty pattern"},
		{name: "bad glob pattern", yaml: "version: 1\nrules:\n  kubectl:\n    forbid:\n      context: \"[prod\"\n", wantErr: "invalid glob pattern"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tt.yaml))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Parse() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseReturnsUnknownToolsError(t *testing.T) {
	t.Parallel()

	_, err := Parse([]byte(`
version: 1
rules:
  kubctl:
    require_installed: true
  dockre:
    require_installed: true
`))
	var unknownErr *UnknownToolsError
	if !errors.As(err, &unknownErr) {
		t.Fatalf("expected UnknownToolsError, got %v", err)
	}
	if want := []string{"dockre", "kubctl"}; !reflect.DeepEqual(unknownErr.IDs, want) {
		t.Fatalf("unknown IDs = %v, want %v", unknownErr.IDs, want)
	}
}

func TestEvaluateOnlyInspectsRuleNamedTools(t *testing.T) {
	t.Parallel()

	cfg, err := Parse([]byte(`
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
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	var mu sync.Mutex
	evaluated := make([]string, 0)
	report := Evaluate(context.Background(), "/repo/.all-cli.yaml", cfg, func(_ context.Context, def tools.ToolDefinition) model.ToolSummary {
		mu.Lock()
		evaluated = append(evaluated, def.ID)
		mu.Unlock()
		switch def.ID {
		case "gh":
			return model.ToolSummary{
				ID:              "gh",
				Installed:       true,
				Configured:      true,
				ConfiguredState: model.ConfiguredYes,
				Current:         map[string]string{"hostname": "github.com", "user": "oldwinter"},
			}
		case "docker":
			return model.ToolSummary{
				ID:              "docker",
				Installed:       true,
				Configured:      true,
				ConfiguredState: model.ConfiguredYes,
				Current:         map[string]string{"context": "colima"},
			}
		default:
			t.Errorf("unexpected tool evaluated: %s", def.ID)
			return model.ToolSummary{ID: def.ID}
		}
	})

	sort.Strings(evaluated)
	if want := []string{"docker", "gh"}; !reflect.DeepEqual(evaluated, want) {
		t.Fatalf("evaluated tools = %v, want ONLY %v", evaluated, want)
	}
	if !report.OK || report.Summary.ToolsChecked != 2 || report.Summary.Passed != 2 || report.Summary.Violations != 0 {
		t.Fatalf("unexpected passing report: %#v", report)
	}
}

func TestEvaluateViolationsGlobsAndSuggestions(t *testing.T) {
	t.Parallel()

	cfg, err := Parse([]byte(`
version: 1
rules:
  gh:
    require_installed: true
    require_configured: true
    require:
      user: oldwinter
  kubectl:
    forbid:
      context: "prod-*"
    require:
      namespace: dev
  docker:
    require:
      context: colima
  aws:
    require:
      profile: dev-aws
  aliyun:
    forbid:
      profile: "prod-*"
  glab:
    require:
      global_host: gitlab.company.com
  argocd:
    require:
      context: "dev-*"
  kargo:
    require:
      project: demo
  vercel:
    require_installed: true
    require_configured: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	fixtures := map[string]model.ToolSummary{
		"gh": {
			ID:              "gh",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"hostname": "github.com", "user": "other-user"},
		},
		"kubectl": {
			ID:              "kubectl",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"context": "prod-us-east-1"},
		},
		"docker": {
			ID:              "docker",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"context": "desktop-linux"},
		},
		"aws": {
			ID:              "aws",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"profile": "prod"},
		},
		"aliyun": {
			ID:              "aliyun",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"profile": "prod-cn"},
		},
		"glab": {
			ID:              "glab",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"global_host": "gitlab.com"},
		},
		"argocd": {
			ID:              "argocd",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{"context": "staging"},
		},
		"kargo": {
			ID:              "kargo",
			Installed:       true,
			Configured:      true,
			ConfiguredState: model.ConfiguredYes,
			Current:         map[string]string{},
		},
		"vercel": {
			ID:              "vercel",
			Installed:       false,
			Configured:      false,
			ConfiguredState: model.ConfiguredUnknown,
		},
	}

	report := Evaluate(context.Background(), "/repo/.all-cli.yaml", cfg, func(_ context.Context, def tools.ToolDefinition) model.ToolSummary {
		return fixtures[def.ID]
	})

	if report.OK {
		t.Fatalf("expected violations, got passing report: %#v", report)
	}
	if report.Summary.ToolsChecked != 9 || report.Summary.Failed != 9 {
		t.Fatalf("unexpected summary: %#v", report.Summary)
	}

	findSuggestion := func(toolID, rule, field string) string {
		for _, v := range report.Violations {
			if v.ToolID == toolID && v.Rule == rule && v.Field == field {
				return v.Suggestion
			}
		}
		t.Fatalf("missing violation for %s/%s/%s in %#v", toolID, rule, field, report.Violations)
		return ""
	}

	checks := []struct {
		toolID, rule, field, wantSuggestion string
	}{
		{"gh", RuleRequire, "user", "all-cli gh use --hostname github.com --user oldwinter"},
		{"kubectl", RuleForbid, "context", "all-cli kubectl use <context>"},
		{"kubectl", RuleRequire, "namespace", "all-cli kubectl namespace dev"},
		{"docker", RuleRequire, "context", "all-cli docker use colima"},
		{"aws", RuleRequire, "profile", `eval "$(all-cli aws env dev-aws)"`},
		{"aliyun", RuleForbid, "profile", "all-cli aliyun list"},
		{"glab", RuleRequire, "global_host", "all-cli glab use gitlab.company.com"},
		{"argocd", RuleRequire, "context", "all-cli argocd use <context>"},
		{"kargo", RuleRequire, "project", "all-cli kargo use demo"},
		{"vercel", RuleRequireInstalled, "", "all-cli doctor --fix --dry-run --tools vercel"},
		{"vercel", RuleRequireConfigured, "", "all-cli doctor --fix --dry-run --tools vercel"},
	}
	for _, c := range checks {
		if got := findSuggestion(c.toolID, c.rule, c.field); got != c.wantSuggestion {
			t.Errorf("%s/%s/%s suggestion = %q, want %q", c.toolID, c.rule, c.field, got, c.wantSuggestion)
		}
	}
}

func TestEvaluateRequireConfiguredUnknownAndNotInstalledForRequire(t *testing.T) {
	t.Parallel()

	cfg, err := Parse([]byte(`
version: 1
rules:
  gh:
    require_configured: true
  kubectl:
    require:
      context: dev
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	report := Evaluate(context.Background(), "/repo/.all-cli.yaml", cfg, func(_ context.Context, def tools.ToolDefinition) model.ToolSummary {
		if def.ID == "gh" {
			return model.ToolSummary{
				ID:              "gh",
				Installed:       true,
				Configured:      false,
				ConfiguredState: model.ConfiguredUnknown,
				Errors:          []string{"auth check timed out"},
			}
		}
		return model.ToolSummary{ID: "kubectl", Installed: false}
	})

	if report.OK || len(report.Violations) != 2 {
		t.Fatalf("unexpected report: %#v", report)
	}
	if !strings.Contains(report.Violations[0].Message, "auth check timed out") {
		t.Fatalf("expected error detail in gh violation: %#v", report.Violations[0])
	}
	if !strings.Contains(report.Violations[1].Message, "not installed") {
		t.Fatalf("expected not installed in kubectl violation: %#v", report.Violations[1])
	}
}
