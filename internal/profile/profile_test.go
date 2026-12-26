package profile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
)

type recordingRunner struct {
	calls   []string
	results map[string]execx.CmdResult
}

func (r *recordingRunner) Run(_ context.Context, name string, args ...string) execx.CmdResult {
	key := name
	if len(args) > 0 {
		key += " " + strings.Join(args, " ")
	}
	r.calls = append(r.calls, key)
	if res, ok := r.results[key]; ok {
		return res
	}
	return execx.CmdResult{}
}

func TestResolveConfigPathPriority(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	xdgDir := filepath.Join(tmp, "xdg")
	userCfgDir := filepath.Join(tmp, "usercfg")
	homeDir := filepath.Join(tmp, "home")

	xdgFile := filepath.Join(xdgDir, "all-cli", "profiles.yaml")
	userCfgFile := filepath.Join(userCfgDir, "all-cli", "profiles.yaml")
	homeFile := filepath.Join(homeDir, ".config", "all-cli", "profiles.yaml")

	writeTempFile := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte("version: 1\nprofiles: {}\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	// 1. Explicit flag wins over everything.
	env := PathEnv{
		Getenv: func(key string) string {
			switch key {
			case EnvProfilesPath:
				return filepath.Join(tmp, "from-env.yaml")
			case "XDG_CONFIG_HOME":
				return xdgDir
			default:
				return ""
			}
		},
		UserConfigDir: func() (string, error) { return userCfgDir, nil },
		UserHomeDir:   func() (string, error) { return homeDir, nil },
	}
	got, err := ResolveConfigPath(filepath.Join(tmp, "explicit.yaml"), env)
	if err != nil {
		t.Fatalf("explicit path: %v", err)
	}
	if got != filepath.Join(tmp, "explicit.yaml") {
		t.Fatalf("got %q, want explicit path", got)
	}

	// 2. ALL_CLI_PROFILES_PATH beats XDG/UserConfigDir/Home.
	got, err = ResolveConfigPath("", env)
	if err != nil {
		t.Fatalf("env path: %v", err)
	}
	if got != filepath.Join(tmp, "from-env.yaml") {
		t.Fatalf("got %q, want env path", got)
	}

	// 3. Fallback when none exist returns ConfigNotFoundError with deduped paths.
	envNoOverride := PathEnv{
		Getenv: func(key string) string {
			if key == "XDG_CONFIG_HOME" {
				return xdgDir
			}
			return ""
		},
		UserConfigDir: func() (string, error) { return userCfgDir, nil },
		UserHomeDir:   func() (string, error) { return homeDir, nil },
	}
	_, err = ResolveConfigPath("", envNoOverride)
	var notFound *ConfigNotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("expected ConfigNotFoundError, got %v", err)
	}
	wantSearched := []string{xdgFile, userCfgFile, homeFile}
	if !reflect.DeepEqual(notFound.SearchedPaths, wantSearched) {
		t.Fatalf("SearchedPaths = %#v, want %#v", notFound.SearchedPaths, wantSearched)
	}
	if !strings.Contains(notFound.Error(), EnvProfilesPath) {
		t.Fatalf("error message missing env hint: %s", notFound.Error())
	}

	// 4. Home ~/.config fallback works when higher-priority files do not exist.
	writeTempFile(homeFile)
	got, err = ResolveConfigPath("", envNoOverride)
	if err != nil {
		t.Fatalf("home fallback: %v", err)
	}
	if got != homeFile {
		t.Fatalf("got %q, want %q", got, homeFile)
	}

	// 5. UserConfigDir beats ~/.config fallback.
	writeTempFile(userCfgFile)
	got, err = ResolveConfigPath("", envNoOverride)
	if err != nil {
		t.Fatalf("user config dir: %v", err)
	}
	if got != userCfgFile {
		t.Fatalf("got %q, want %q", got, userCfgFile)
	}

	// 6. XDG_CONFIG_HOME beats UserConfigDir.
	writeTempFile(xdgFile)
	got, err = ResolveConfigPath("", envNoOverride)
	if err != nil {
		t.Fatalf("xdg dir: %v", err)
	}
	if got != xdgFile {
		t.Fatalf("got %q, want %q", got, xdgFile)
	}
}

func TestResolveConfigPathDeduplicatesMatchingDirs(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	shared := filepath.Join(tmp, ".config")
	env := PathEnv{
		Getenv: func(key string) string {
			if key == "XDG_CONFIG_HOME" {
				return shared
			}
			return ""
		},
		UserConfigDir: func() (string, error) { return shared, nil },
		UserHomeDir:   func() (string, error) { return tmp, nil },
	}

	_, err := ResolveConfigPath("", env)
	var notFound *ConfigNotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("expected ConfigNotFoundError, got %v", err)
	}
	if len(notFound.SearchedPaths) != 1 {
		t.Fatalf("expected 1 deduplicated path, got %#v", notFound.SearchedPaths)
	}
}

func TestParseValidConfigAndLookup(t *testing.T) {
	t.Parallel()

	raw := `
version: 1
profiles:
  work:
    description: Work dev stack
    kubectl: { context: dev-cluster, namespace: app-dev }
    docker: { context: colima }
    gh: { hostname: github.com, user: oldwinter }
    glab: { host: gitlab.company.com }
    argocd: { context: argocd-dev }
    kargo: { project: demo }
  clean:
    kubectl: { namespace: sandbox }
    kargo: { unset: true }
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if got, want := cfg.Names(), []string{"clean", "work"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}

	work, err := cfg.Lookup("work")
	if err != nil {
		t.Fatalf("Lookup(work) = %v", err)
	}
	if got := work.Tools(); !reflect.DeepEqual(got, CanonicalToolOrder) {
		t.Fatalf("work.Tools() = %v, want %v", got, CanonicalToolOrder)
	}

	clean, err := cfg.Lookup("clean")
	if err != nil {
		t.Fatalf("Lookup(clean) = %v", err)
	}
	if got, want := clean.Tools(), []string{"kubectl", "kargo"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("clean.Tools() = %v, want %v", got, want)
	}

	_, err = cfg.Lookup("missing")
	if err == nil || !strings.Contains(err.Error(), "available: clean, work") {
		t.Fatalf("Lookup(missing) error = %v", err)
	}
}

func TestParseRejectsInvalidConfigs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{name: "empty", yaml: "   \n", wantErr: "empty YAML document"},
		{name: "comments only", yaml: "# just a comment\n", wantErr: "empty YAML document"},
		{name: "multi doc", yaml: "version: 1\nprofiles: {}\n---\nversion: 1\n", wantErr: "multiple YAML documents"},
		{name: "missing version", yaml: "profiles:\n  dev:\n    docker: { context: colima }\n", wantErr: "unsupported version 0"},
		{name: "wrong version", yaml: "version: 2\nprofiles: {}\n", wantErr: "unsupported version 2"},
		{name: "unknown tool field", yaml: "version: 1\nprofiles:\n  dev:\n    kubctl: { context: dev }\n", wantErr: "kubctl"},
		{name: "unknown nested field", yaml: "version: 1\nprofiles:\n  dev:\n    docker: { ctx: colima }\n", wantErr: "ctx"},
		{name: "empty profile", yaml: "version: 1\nprofiles:\n  dev: {}\n", wantErr: "must configure at least one tool"},
		{name: "empty kubectl", yaml: "version: 1\nprofiles:\n  dev:\n    kubectl: {}\n", wantErr: "kubectl requires context or namespace"},
		{name: "empty docker context", yaml: "version: 1\nprofiles:\n  dev:\n    docker: { context: \"  \" }\n", wantErr: "docker.context is required"},
		{name: "gh missing user", yaml: "version: 1\nprofiles:\n  dev:\n    gh: { hostname: github.com }\n", wantErr: "gh.user is required"},
		{name: "gh missing hostname", yaml: "version: 1\nprofiles:\n  dev:\n    gh: { user: alice }\n", wantErr: "gh.hostname is required"},
		{name: "empty glab host", yaml: "version: 1\nprofiles:\n  dev:\n    glab: { host: \"\" }\n", wantErr: "glab.host is required"},
		{name: "empty argocd context", yaml: "version: 1\nprofiles:\n  dev:\n    argocd: { context: \"\" }\n", wantErr: "argocd.context is required"},
		{name: "kargo empty", yaml: "version: 1\nprofiles:\n  dev:\n    kargo: {}\n", wantErr: "kargo requires project or unset: true"},
		{name: "kargo both project and unset", yaml: "version: 1\nprofiles:\n  dev:\n    kargo: { project: demo, unset: true }\n", wantErr: "cannot set both project and unset: true"},
		{name: "control char in value", yaml: "version: 1\nprofiles:\n  dev:\n    docker:\n      context: \"bad\\nctx\"\n", wantErr: "control characters"},
		{name: "ansi escape control char", yaml: "version: 1\nprofiles:\n  dev:\n    docker:\n      context: \"bad\\x1b[31m\"\n", wantErr: "control characters"},
		{name: "del control char", yaml: "version: 1\nprofiles:\n  dev:\n    docker:\n      context: \"bad\\x7f\"\n", wantErr: "control characters"},
		{name: "argocd leading dash injection", yaml: "version: 1\nprofiles:\n  dev:\n    argocd: { context: \"--delete=prod\" }\n", wantErr: "must not start with '-'"},
		{name: "kubectl leading dash injection", yaml: "version: 1\nprofiles:\n  dev:\n    kubectl: { context: \"--kubeconfig=/tmp/evil\" }\n", wantErr: "must not start with '-'"},
		{name: "docker leading dash injection", yaml: "version: 1\nprofiles:\n  dev:\n    docker: { context: \"--help\" }\n", wantErr: "must not start with '-'"},
		{name: "glab leading dash injection", yaml: "version: 1\nprofiles:\n  dev:\n    glab: { host: \"--token\" }\n", wantErr: "must not start with '-'"},
		{name: "kargo leading dash injection", yaml: "version: 1\nprofiles:\n  dev:\n    kargo: { project: \"--all\" }\n", wantErr: "must not start with '-'"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Parse([]byte(tt.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestDryRunDoesNotExecuteCommands(t *testing.T) {
	t.Parallel()

	p := Profile{
		Kubectl: &KubectlTarget{Context: "dev-cluster", Namespace: "app-dev"},
		Docker:  &DockerTarget{Context: "colima"},
		Kargo:   &KargoTarget{Unset: true},
	}

	res := DryRun("/tmp/profiles.yaml", "dev", p)
	if !res.DryRun || !res.OK {
		t.Fatalf("unexpected result flags: %#v", res)
	}
	if res.Summary.Total != 3 || res.Summary.Planned != 3 || res.Summary.Applied != 0 || res.Summary.Failed != 0 {
		t.Fatalf("unexpected summary: %#v", res.Summary)
	}
	if got := res.Steps[0].Command; !reflect.DeepEqual(got, []string{"all-cli", "kubectl", "use", "dev-cluster", "--namespace", "app-dev"}) {
		t.Fatalf("kubectl command = %v", got)
	}
	if got := res.Steps[2].Command; !reflect.DeepEqual(got, []string{"all-cli", "kargo", "use", "--unset"}) {
		t.Fatalf("kargo command = %v", got)
	}
}

func TestApplyExecutesInCanonicalOrder(t *testing.T) {
	t.Parallel()

	runner := &recordingRunner{
		results: map[string]execx.CmdResult{
			"glab config get host": {Stdout: "gitlab.company.com\n"},
		},
	}
	p := Profile{
		Kargo:   &KargoTarget{Project: "demo"},
		ArgoCD:  &ArgoCDTarget{Context: "argocd-dev"},
		GLab:    &GLabTarget{Host: "gitlab.company.com"},
		GH:      &GHTarget{Hostname: "github.com", User: "oldwinter"},
		Docker:  &DockerTarget{Context: "colima"},
		Kubectl: &KubectlTarget{Context: "dev-cluster", Namespace: "app-dev"},
	}

	res := Apply(context.Background(), runner, "/tmp/profiles.yaml", "work", p)
	if !res.OK || res.DryRun {
		t.Fatalf("unexpected result: %#v", res)
	}
	if res.Summary.Total != 6 || res.Summary.Applied != 6 || res.Summary.Failed != 0 {
		t.Fatalf("unexpected summary: %#v", res.Summary)
	}

	wantCalls := []string{
		"kubectl config use-context -- dev-cluster",
		"kubectl config set-context --namespace app-dev -- dev-cluster",
		"docker context use -- colima",
		"gh auth switch --hostname github.com --user oldwinter",
		"glab config set -- host gitlab.company.com",
		"glab config get host",
		"argocd context -- argocd-dev",
		"kargo config set-project -- demo",
	}
	if !reflect.DeepEqual(runner.calls, wantCalls) {
		t.Fatalf("calls =\n%v\nwant:\n%v", runner.calls, wantCalls)
	}
}

func TestApplyNamespaceOnlyAndKargoUnset(t *testing.T) {
	t.Parallel()

	runner := &recordingRunner{}
	p := Profile{
		Kubectl: &KubectlTarget{Namespace: "staging"},
		Kargo:   &KargoTarget{Unset: true},
	}

	res := Apply(context.Background(), runner, "/tmp/profiles.yaml", "ns", p)
	if !res.OK || res.Summary.Applied != 2 {
		t.Fatalf("unexpected result: %#v", res)
	}
	wantCalls := []string{
		"kubectl config set-context --current --namespace staging",
		"kargo config set-project -- ",
	}
	if !reflect.DeepEqual(runner.calls, wantCalls) {
		t.Fatalf("calls = %q, want %q", runner.calls, wantCalls)
	}
}

func TestApplyCollectsPartialFailuresAndContinues(t *testing.T) {
	t.Parallel()

	runner := &recordingRunner{
		results: map[string]execx.CmdResult{
			"kubectl config use-context -- missing-ctx": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "no context exists with the name missing-ctx",
			},
			"gh auth switch --hostname github.com --user ghost": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "no account found",
			},
		},
	}
	p := Profile{
		Kubectl: &KubectlTarget{Context: "missing-ctx", Namespace: "dev"},
		Docker:  &DockerTarget{Context: "colima"},
		GH:      &GHTarget{Hostname: "github.com", User: "ghost"},
	}

	res := Apply(context.Background(), runner, "/tmp/profiles.yaml", "mixed", p)
	if res.OK {
		t.Fatalf("expected failed RunResult, got %#v", res)
	}
	if res.Summary.Total != 3 || res.Summary.Applied != 1 || res.Summary.Failed != 2 {
		t.Fatalf("unexpected summary: %#v", res.Summary)
	}
	if res.Steps[0].Status != StepStatusFailed || !strings.Contains(res.Steps[0].Error, "missing-ctx") {
		t.Fatalf("unexpected kubectl step: %#v", res.Steps[0])
	}
	if res.Steps[1].Status != StepStatusApplied {
		t.Fatalf("expected docker step to succeed despite kubectl failure: %#v", res.Steps[1])
	}
	if res.Steps[2].Status != StepStatusFailed || !strings.Contains(res.Steps[2].Error, "no account found") {
		t.Fatalf("unexpected gh step: %#v", res.Steps[2])
	}

	// Verify kubectl did NOT attempt set-context --namespace after use-context failed.
	for _, call := range runner.calls {
		if strings.Contains(call, "set-context") {
			t.Fatalf("should not call set-context after use-context failed; calls=%v", runner.calls)
		}
	}
}

func TestLoadFileReadsFromDisk(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	path := filepath.Join(tmp, "profiles.yaml")
	content := "version: 1\nprofiles:\n  dev:\n    docker:\n      context: colima\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if _, ok := cfg.Profiles["dev"]; !ok {
		t.Fatalf("expected dev profile in %#v", cfg)
	}

	if _, err := LoadFile(filepath.Join(tmp, "missing.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestApplyRejectsLeadingDashAtAdapterLayerWithZeroRunnerCalls(t *testing.T) {
	t.Parallel()

	runner := &recordingRunner{}
	p := Profile{
		Kubectl: &KubectlTarget{Context: "--kubeconfig=/tmp/evil"},
		Docker:  &DockerTarget{Context: "--help"},
		GLab:    &GLabTarget{Host: "--token"},
		ArgoCD:  &ArgoCDTarget{Context: "--delete=prod"},
		Kargo:   &KargoTarget{Project: "--all"},
	}

	res := Apply(context.Background(), runner, "/tmp/profiles.yaml", "evil", p)
	if res.OK || res.Summary.Failed != 5 || res.Summary.Applied != 0 {
		t.Fatalf("expected all 5 injected steps to fail, got %#v", res)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 runner calls when adapter rejects flag injection, got %v", runner.calls)
	}
}

func TestApplyAbortsEarlyWhenContextCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	var calls []string
	runner := execx.RunnerFunc(func(_ context.Context, name string, args ...string) execx.CmdResult {
		calls = append(calls, name+" "+strings.Join(args, " "))
		// Cancel context after the first step completes.
		cancel()
		return execx.CmdResult{}
	})

	p := Profile{
		Kubectl: &KubectlTarget{Context: "dev-cluster"},
		Docker:  &DockerTarget{Context: "colima"},
		ArgoCD:  &ArgoCDTarget{Context: "argocd-dev"},
	}

	res := Apply(ctx, runner, "/tmp/profiles.yaml", "dev", p)
	if res.OK {
		t.Fatalf("expected cancelled Apply to fail, got %#v", res)
	}
	if res.Summary.Applied != 1 || res.Summary.Failed != 2 || res.Summary.Total != 3 {
		t.Fatalf("unexpected summary: %#v", res.Summary)
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 runner call before aborting, got %v", calls)
	}
	if !strings.Contains(res.Steps[1].Error, "context canceled") || !strings.Contains(res.Steps[2].Error, "context canceled") {
		t.Fatalf("expected cancellation errors on remaining steps: %#v", res.Steps)
	}
}

func TestApplyKubectlNamespaceFailureExplainsContextAlreadySwitched(t *testing.T) {
	t.Parallel()

	runner := &recordingRunner{
		results: map[string]execx.CmdResult{
			"kubectl config use-context -- dev-cluster": {},
			"kubectl config set-context --namespace app-dev -- dev-cluster": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "permission denied",
			},
		},
	}
	p := Profile{
		Kubectl: &KubectlTarget{Context: "dev-cluster", Namespace: "app-dev"},
	}

	res := Apply(context.Background(), runner, "/tmp/profiles.yaml", "dev", p)
	if res.OK || res.Summary.Failed != 1 {
		t.Fatalf("expected failed step, got %#v", res)
	}
	msg := res.Steps[0].Error
	for _, want := range []string{`switched kubectl context to "dev-cluster"`, `setting namespace "app-dev" failed`, "permission denied"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("step error = %q, want substring %q", msg, want)
		}
	}
}
