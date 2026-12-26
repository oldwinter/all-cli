package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/profile"
)

func writeTestProfilesFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "profiles.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestProfileListPlainAndJSON(t *testing.T) {
	t.Parallel()

	cfgPath := writeTestProfilesFile(t, `
version: 1
profiles:
  work:
    description: Work dev stack
    kubectl: { context: dev-k8s, namespace: app }
    docker: { context: colima }
  personal:
    gh: { hostname: github.com, user: oldwinter }
`)

	opts := &rootOptions{Timeout: time.Second}
	stdout, stderr, err := executeTestCommand(t, newProfileCommand(opts, cliFakeRunner{}), "list", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile list plain: %v", err)
	}
	if stderr != "" {
		t.Fatalf("unexpected stderr: %q", stderr)
	}
	for _, want := range []string{"PROFILE", "TOOLS", "DESCRIPTION", "personal", "gh", "work", "kubectl,docker", "Work dev stack"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, stdout)
		}
	}
	if strings.Index(stdout, "personal") > strings.Index(stdout, "work") {
		t.Fatalf("profiles not sorted alphabetically:\n%s", stdout)
	}

	optsJSON := &rootOptions{JSON: true, Timeout: time.Second}
	stdout, _, err = executeTestCommand(t, newProfileCommand(optsJSON, cliFakeRunner{}), "list", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile list --json: %v", err)
	}
	var payload struct {
		ConfigPath string `json:"config_path"`
		Profiles   []struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Tools       []string `json:"tools"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if payload.ConfigPath != cfgPath || len(payload.Profiles) != 2 || payload.Profiles[0].Name != "personal" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
}

func TestProfileListEmpty(t *testing.T) {
	t.Parallel()

	cfgPath := writeTestProfilesFile(t, "version: 1\nprofiles: {}\n")
	stdout, _, err := executeTestCommand(t, newProfileCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "list", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile list empty: %v", err)
	}
	if !strings.Contains(stdout, "No profiles defined") {
		t.Fatalf("unexpected stdout: %q", stdout)
	}
}

func TestProfileShowPlainAndJSON(t *testing.T) {
	t.Parallel()

	cfgPath := writeTestProfilesFile(t, `
version: 1
profiles:
  work:
    description: Work env
    kubectl: { context: dev-k8s, namespace: dev }
    docker: { context: colima }
`)

	opts := &rootOptions{Timeout: time.Second}
	stdout, _, err := executeTestCommand(t, newProfileCommand(opts, cliFakeRunner{}), "show", "work", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile show plain: %v", err)
	}
	for _, want := range []string{"Profile: work", "Description: Work env", "kubectl: context=dev-k8s namespace=dev", "docker: context=colima"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, stdout)
		}
	}

	optsJSON := &rootOptions{JSON: true, Timeout: time.Second}
	stdout, _, err = executeTestCommand(t, newProfileCommand(optsJSON, cliFakeRunner{}), "show", "work", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile show --json: %v", err)
	}
	var payload struct {
		Name    string          `json:"name"`
		Tools   []string        `json:"tools"`
		Profile profile.Profile `json:"profile"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if payload.Name != "work" || payload.Profile.Kubectl == nil || payload.Profile.Kubectl.Context != "dev-k8s" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
}

func TestProfileUseDryRunAndApply(t *testing.T) {
	t.Parallel()

	cfgPath := writeTestProfilesFile(t, `
version: 1
profiles:
  work:
    kubectl: { context: dev-k8s, namespace: dev }
    docker: { context: colima }
    gh: { hostname: github.com, user: oldwinter }
    glab: { host: gitlab.company.com }
    argocd: { context: argocd-dev }
    kargo: { project: demo }
`)

	// Dry-run must NOT call runner at all (cliFakeRunner returns errors for any unknown call).
	opts := &rootOptions{Timeout: time.Second}
	stdout, _, err := executeTestCommand(t, newProfileCommand(opts, cliFakeRunner{}), "use", "work", "--dry-run", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile use --dry-run: %v", err)
	}
	for _, want := range []string{
		"Profile work plan (dry-run): 6 step(s)",
		"[planned] kubectl",
		"[planned] docker",
		"[planned] gh",
		"[planned] glab",
		"[planned] argocd",
		"[planned] kargo",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, stdout)
		}
	}

	// Verify all planned step commands resolve in the real root command tree.
	optsJSON := &rootOptions{JSON: true, Timeout: time.Second}
	stdout, _, err = executeTestCommand(t, newProfileCommand(optsJSON, cliFakeRunner{}), "use", "work", "--dry-run", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile use --dry-run --json: %v", err)
	}
	var plan profile.RunResult
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatalf("decode dry-run JSON: %v", err)
	}
	resolver := newCommandResolver()
	for _, step := range plan.Steps {
		if err := resolver.resolves(step.Command); err != nil {
			t.Fatalf("step %s command %v does not resolve: %v", step.Tool, step.Command, err)
		}
	}

	// Live apply with stubbed runner succeeds.
	runner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"kubectl config use-context -- dev-k8s":                 {},
			"kubectl config set-context --namespace dev -- dev-k8s": {},
			"docker context use -- colima":                          {},
			"gh auth switch --hostname github.com --user oldwinter": {},
			"glab config set -- host gitlab.company.com":            {},
			"glab config get host":                                  {Stdout: "gitlab.company.com\n"},
			"argocd context -- argocd-dev":                          {},
			"kargo config set-project -- demo":                      {},
		},
	}
	stdout, _, err = executeTestCommand(t, newProfileCommand(opts, runner), "use", "work", "--config", cfgPath)
	if err != nil {
		t.Fatalf("profile use apply: %v", err)
	}
	if !strings.Contains(stdout, "Profile work: applied=6 failed=0 total=6") {
		t.Fatalf("unexpected apply stdout:\n%s", stdout)
	}
}

func TestProfileUsePartialFailureReturnsErrorAndJSON(t *testing.T) {
	t.Parallel()

	cfgPath := writeTestProfilesFile(t, `
version: 1
profiles:
  work:
    kubectl: { context: dev-k8s }
    docker: { context: missing }
`)
	runner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"kubectl config use-context -- dev-k8s": {},
			"docker context use -- missing": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   `context "missing": context not found`,
			},
		},
	}

	optsJSON := &rootOptions{JSON: true, Timeout: time.Second}
	stdout, _, err := executeTestCommand(t, newProfileCommand(optsJSON, runner), "use", "work", "--config", cfgPath)
	if err == nil {
		t.Fatal("expected non-nil error on partial failure")
	}

	var result profile.RunResult
	if jsonErr := json.Unmarshal([]byte(stdout), &result); jsonErr != nil {
		t.Fatalf("decode JSON: %v\nstdout=%s", jsonErr, stdout)
	}
	if result.OK || result.Summary.Applied != 1 || result.Summary.Failed != 1 {
		t.Fatalf("unexpected failure result: %#v", result)
	}

	// Plain output also prints failure details and returns non-nil error.
	stdout, _, err = executeTestCommand(t, newProfileCommand(&rootOptions{Timeout: time.Second}, runner), "use", "work", "--config", cfgPath)
	if err == nil {
		t.Fatal("expected non-nil error on plain partial failure")
	}
	for _, want := range []string{"Profile work: applied=1 failed=1 total=2", "[failed] docker", "error="} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("plain failure stdout missing %q:\n%s", want, stdout)
		}
	}
}

func TestProfileCommandEnvVarAndArgsValidation(t *testing.T) {
	cfgPath := writeTestProfilesFile(t, `
version: 1
profiles:
  dev:
    docker: { context: colima }
`)
	t.Setenv(profile.EnvProfilesPath, cfgPath)

	root := NewRootCommand()
	stdout, _, err := executeTestCommand(t, root, "profile", "list")
	if err != nil {
		t.Fatalf("root profile list via env: %v", err)
	}
	if !strings.Contains(stdout, "dev") {
		t.Fatalf("expected dev in output:\n%s", stdout)
	}

	// Missing arg hints.
	_, _, err = executeTestCommand(t, newProfileCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "use")
	if err == nil || !strings.Contains(err.Error(), "all-cli profile list") {
		t.Fatalf("unexpected missing-arg error: %v", err)
	}

	// Stray arg rejected on list.
	_, _, err = executeTestCommand(t, NewRootCommand(), "profile", "list", "bogus")
	if err == nil {
		t.Fatal("expected error for stray arg on profile list")
	}

	// Completion returns defined profile names.
	cmd := newProfileCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{})
	showCmd, _, findErr := cmd.Find([]string{"show"})
	if findErr != nil {
		t.Fatalf("find show: %v", findErr)
	}
	completions, _ := showCmd.ValidArgsFunction(showCmd, nil, "d")
	if len(completions) != 1 || completions[0] != "dev" {
		t.Fatalf("unexpected completions: %#v", completions)
	}
}

func TestProfileUseRejectsFlagInjectionWithZeroRunnerCalls(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		yaml string
	}{
		{name: "argocd", yaml: "version: 1\nprofiles:\n  evil:\n    argocd: { context: \"--delete=prod\" }\n"},
		{name: "kubectl", yaml: "version: 1\nprofiles:\n  evil:\n    kubectl: { context: \"--kubeconfig=/tmp/evil\" }\n"},
		{name: "docker", yaml: "version: 1\nprofiles:\n  evil:\n    docker: { context: \"--help\" }\n"},
		{name: "glab", yaml: "version: 1\nprofiles:\n  evil:\n    glab: { host: \"--token\" }\n"},
		{name: "kargo", yaml: "version: 1\nprofiles:\n  evil:\n    kargo: { project: \"--all\" }\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfgPath := writeTestProfilesFile(t, tc.yaml)
			called := 0
			runner := execx.RunnerFunc(func(_ context.Context, _ string, _ ...string) execx.CmdResult {
				called++
				return execx.CmdResult{}
			})
			_, _, err := executeTestCommand(t, newProfileCommand(&rootOptions{Timeout: time.Second}, runner), "use", "evil", "--config", cfgPath)
			if err == nil || !strings.Contains(err.Error(), "must not start with '-'") {
				t.Fatalf("expected leading-dash error, got %v", err)
			}
			if called != 0 {
				t.Fatalf("expected 0 runner calls, got %d", called)
			}
		})
	}
}
