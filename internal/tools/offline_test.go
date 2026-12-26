package tools

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

func testProbeEnv(t *testing.T, vars map[string]string, cfgDir, homeDir string) localProbeEnv {
	t.Helper()
	return localProbeEnv{
		lookupEnv: func(key string) (string, bool) {
			v, ok := vars[key]
			return v, ok
		},
		userConfigDir: func() (string, error) { return cfgDir, nil },
		userHomeDir:   func() (string, error) { return homeDir, nil },
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestOfflineModeIssuesZeroExternalNetworkCalls proves that in --offline mode
// none of the network-backed tools invoke execx.Runner.
func TestOfflineModeIssuesZeroExternalNetworkCalls(t *testing.T) {
	t.Parallel()

	networkIDs := []string{
		"gh",
		"glab",
		"wrangler",
		"vercel",
		"railway",
		"netlify",
		"linear",
		"orca",
		"magpie",
		"herdr",
	}

	for _, id := range networkIDs {
		t.Run(id, func(t *testing.T) {
			t.Parallel()

			def, ok := FindByID(id)
			if !ok {
				t.Fatalf("%s missing from registry", id)
			}
			if !def.NeedsNetwork {
				t.Fatalf("%s must declare NeedsNetwork=true", id)
			}
			// Use "go" as Binary so execx.LookPath treats the tool as installed
			// regardless of whether the real CLI is installed on the CI runner.
			def.Binary = "go"

			runner := &countingRunner{}
			summary := EvaluateWithOptions(context.Background(), def, runner, EvalOptions{Offline: true})

			if !summary.Installed {
				t.Fatalf("expected installed=true for go binary")
			}
			if got := runner.count(); got != 0 {
				t.Fatalf("%s invoked runner %d time(s) in --offline mode: %#v", id, got, runner.snapshot())
			}
			if !slices.Contains(summary.Warnings, OfflineSkippedWarning) {
				t.Fatalf("%s offline warnings = %#v, want %q", id, summary.Warnings, OfflineSkippedWarning)
			}
		})
	}
}

func TestEvaluateWithOptionsOfflineFallbackAndUninstalled(t *testing.T) {
	t.Parallel()

	t.Run("network tool without offline hooks returns unknown with warning and zero calls", func(t *testing.T) {
		t.Parallel()

		runner := &countingRunner{}
		def := ToolDefinition{
			ID:           "custom-net",
			DisplayName:  "Custom Net",
			Category:     "cloud",
			Binary:       "go",
			NeedsNetwork: true,
			ConfigCheck: func(ctx context.Context, r execx.Runner, _ bool) (model.ConfiguredState, []string, []string) {
				r.Run(ctx, "custom-net", "whoami")
				return model.ConfiguredYes, nil, nil
			},
			Current: func(ctx context.Context, r execx.Runner, _ bool) (map[string]string, []string, []string) {
				r.Run(ctx, "custom-net", "current")
				return map[string]string{"user": "alice"}, nil, nil
			},
		}

		summary := EvaluateWithOptions(context.Background(), def, runner, EvalOptions{Offline: true})
		if runner.count() != 0 {
			t.Fatalf("runner calls = %d, want 0", runner.count())
		}
		if summary.ConfiguredState != model.ConfiguredUnknown || summary.Configured {
			t.Fatalf("ConfiguredState = %q, Configured = %v; want unknown, false", summary.ConfiguredState, summary.Configured)
		}
		if !slices.Contains(summary.Warnings, OfflineSkippedWarning) {
			t.Fatalf("warnings = %#v, want %q", summary.Warnings, OfflineSkippedWarning)
		}
	})

	t.Run("uninstalled network tool in offline mode stays unknown with no warnings", func(t *testing.T) {
		t.Parallel()

		def, ok := FindByID("gh")
		if !ok {
			t.Fatal("gh missing")
		}
		def.Binary = "definitely-not-installed-all-cli-offline-test-binary"
		runner := &countingRunner{}

		summary := EvaluateWithOptions(context.Background(), def, runner, EvalOptions{Offline: true})
		if summary.Installed {
			t.Fatalf("expected missing binary")
		}
		if runner.count() != 0 {
			t.Fatalf("runner calls = %d, want 0", runner.count())
		}
		if summary.ConfiguredState != model.ConfiguredUnknown || len(summary.Warnings) != 0 {
			t.Fatalf("unexpected summary for uninstalled tool: %#v", summary)
		}
		if summary.CredentialStorage != "" {
			t.Fatalf("uninstalled tool should omit credential_storage, got %q", summary.CredentialStorage)
		}
	})
}

func TestGHOfflineLocalInference(t *testing.T) {
	t.Parallel()

	t.Run("reads hosts.yml host and user without exposing oauth_token", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		hostsPath := filepath.Join(dir, "hosts.yml")
		writeTestFile(t, hostsPath, `github.com:
    user: octocat
    oauth_token: gho_SUPER_SECRET_DO_NOT_EXPOSE
    git_protocol: ssh
ghe.example.com:
    users:
        enterprise-bot:
`)
		env := testProbeEnv(t, map[string]string{"GH_CONFIG_DIR": dir}, dir, dir)

		state, warnings, errs := ghOfflineConfigured(env)
		if state != model.ConfiguredYes || len(errs) != 0 || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("ghOfflineConfigured = %q, %v, %v", state, warnings, errs)
		}
		cur, warnings, errs := ghOfflineCurrent(env)
		if len(errs) != 0 || cur["hostname"] != "github.com" || cur["user"] != "octocat" {
			t.Fatalf("ghOfflineCurrent = %#v, %v, %v", cur, warnings, errs)
		}
		for _, v := range cur {
			if strings.Contains(v, "SUPER_SECRET") {
				t.Fatalf("secret leaked in current: %#v", cur)
			}
		}
	})

	t.Run("env token alone infers configured", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, map[string]string{"GH_TOKEN": "ghp_SECRET"}, dir, dir)
		state, warnings, _ := ghOfflineConfigured(env)
		if state != model.ConfiguredYes || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := ghOfflineCurrent(env)
		if cur["hostname"] != "github.com" {
			t.Fatalf("cur = %#v", cur)
		}
	})

	t.Run("no local evidence returns unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, nil, dir, dir)
		state, warnings, _ := ghOfflineConfigured(env)
		if state != model.ConfiguredUnknown || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := ghOfflineCurrent(env)
		if cur != nil {
			t.Fatalf("expected nil current, got %#v", cur)
		}
	})
}

func TestGLabOfflineLocalInference(t *testing.T) {
	t.Parallel()

	t.Run("reads config.yml host and user without exposing token", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "config.yml"), `host: gitlab.example.com
hosts:
  gitlab.example.com:
    user: alice
    token: glpat-SUPER-SECRET
`)
		env := testProbeEnv(t, map[string]string{"GLAB_CONFIG_DIR": dir}, dir, dir)

		state, warnings, _ := glabOfflineConfigured(env)
		if state != model.ConfiguredYes || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := glabOfflineCurrent(env)
		if cur["effective_host"] != "gitlab.example.com" || cur["global_host"] != "gitlab.example.com" || cur["user"] != "alice" {
			t.Fatalf("cur = %#v", cur)
		}
		for _, v := range cur {
			if strings.Contains(v, "SUPER-SECRET") {
				t.Fatalf("secret leaked: %#v", cur)
			}
		}
	})

	t.Run("no local evidence returns unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, nil, dir, dir)
		state, warnings, _ := glabOfflineConfigured(env)
		if state != model.ConfiguredUnknown || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
	})
}

func TestWranglerAndVercelOfflineLocalInference(t *testing.T) {
	t.Parallel()

	t.Run("wrangler file and account env", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, ".wrangler", "config", "default.toml"), "oauth_token = \"SECRET\"\n")
		env := testProbeEnv(t, map[string]string{"CLOUDFLARE_ACCOUNT_ID": "abc123"}, dir, dir)

		state, warnings, _ := wranglerOfflineConfigured(env)
		if state != model.ConfiguredYes || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := wranglerOfflineCurrent(env)
		if cur["logged_in"] != "yes" || cur["account_id"] != "abc123" {
			t.Fatalf("cur = %#v", cur)
		}
		emptyEnv := testProbeEnv(t, nil, t.TempDir(), t.TempDir())
		if s, _, _ := wranglerOfflineConfigured(emptyEnv); s != model.ConfiguredUnknown {
			t.Fatalf("empty wrangler offline state = %q, want unknown", s)
		}
	})

	t.Run("vercel auth.json and currentTeam", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "com.vercel.cli", "auth.json"), `{"token":"SECRET"}`)
		writeTestFile(t, filepath.Join(dir, "com.vercel.cli", "config.json"), `{"currentTeam":"acme"}`)
		env := testProbeEnv(t, nil, dir, dir)

		state, warnings, _ := vercelOfflineConfigured(env)
		if state != model.ConfiguredYes || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := vercelOfflineCurrent(env)
		if cur["scope"] != "acme" {
			t.Fatalf("cur = %#v", cur)
		}
		emptyEnv := testProbeEnv(t, nil, t.TempDir(), t.TempDir())
		if s, _, _ := vercelOfflineConfigured(emptyEnv); s != model.ConfiguredUnknown {
			t.Fatalf("empty vercel offline state = %q, want unknown", s)
		}
	})
}

func TestRailwayAndNetlifyOfflineLocalInference(t *testing.T) {
	t.Parallel()

	t.Run("railway config.json discards token", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, ".railway", "config.json"), `{"user":{"token":"RAILWAY_SECRET","email":"dev@example.com","name":"Dev"}}`)
		env := testProbeEnv(t, nil, dir, dir)

		state, warnings, _ := railwayOfflineConfigured(env)
		if state != model.ConfiguredYes || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := railwayOfflineCurrent(env)
		if cur["email"] != "dev@example.com" || cur["name"] != "Dev" {
			t.Fatalf("cur = %#v", cur)
		}
		for _, v := range cur {
			if strings.Contains(v, "RAILWAY_SECRET") {
				t.Fatalf("secret leaked: %#v", cur)
			}
		}
		emptyEnv := testProbeEnv(t, nil, t.TempDir(), t.TempDir())
		if s, _, _ := railwayOfflineConfigured(emptyEnv); s != model.ConfiguredUnknown {
			t.Fatalf("empty railway offline state = %q, want unknown", s)
		}
	})

	t.Run("netlify config.json discards auth token", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "netlify", "config.json"), `{"userId":"u1","users":{"u1":{"name":"Net User","email":"net@example.com","auth":{"token":"NETLIFY_SECRET"}}}}`)
		env := testProbeEnv(t, nil, dir, dir)

		state, warnings, _ := netlifyOfflineConfigured(env)
		if state != model.ConfiguredYes || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("state=%q warnings=%v", state, warnings)
		}
		cur, _, _ := netlifyOfflineCurrent(env)
		if cur["user_id"] != "u1" || cur["name"] != "Net User" || cur["email"] != "net@example.com" {
			t.Fatalf("cur = %#v", cur)
		}
		for _, v := range cur {
			if strings.Contains(v, "NETLIFY_SECRET") {
				t.Fatalf("secret leaked: %#v", cur)
			}
		}
		emptyEnv := testProbeEnv(t, nil, t.TempDir(), t.TempDir())
		if s, _, _ := netlifyOfflineConfigured(emptyEnv); s != model.ConfiguredUnknown {
			t.Fatalf("empty netlify offline state = %q, want unknown", s)
		}
	})
}

func TestWindowsAppDataOfflineCandidates(t *testing.T) {
	t.Parallel()

	t.Run("wrangler APPDATA xdg.config path", func(t *testing.T) {
		t.Parallel()
		appData := t.TempDir()
		writeTestFile(t, filepath.Join(appData, "xdg.config", ".wrangler", "config", "default.toml"), "oauth_token = \"SECRET\"\n")
		env := testProbeEnv(t, map[string]string{"APPDATA": appData}, t.TempDir(), t.TempDir())
		if s, _, _ := wranglerOfflineConfigured(env); s != model.ConfiguredYes {
			t.Fatalf("wrangler APPDATA state = %q, want yes", s)
		}
	})

	t.Run("vercel APPDATA Data auth.json and Config config.json", func(t *testing.T) {
		t.Parallel()
		appData := t.TempDir()
		writeTestFile(t, filepath.Join(appData, "com.vercel.cli", "Data", "auth.json"), `{"token":"SECRET"}`)
		writeTestFile(t, filepath.Join(appData, "com.vercel.cli", "Config", "config.json"), `{"currentTeam":"win-team"}`)
		env := testProbeEnv(t, map[string]string{"APPDATA": appData}, t.TempDir(), t.TempDir())
		if s, _, _ := vercelOfflineConfigured(env); s != model.ConfiguredYes {
			t.Fatalf("vercel APPDATA state = %q, want yes", s)
		}
		cur, _, _ := vercelOfflineCurrent(env)
		if cur["scope"] != "win-team" {
			t.Fatalf("vercel APPDATA cur = %#v, want scope=win-team", cur)
		}
	})

	t.Run("netlify APPDATA Config config.json", func(t *testing.T) {
		t.Parallel()
		appData := t.TempDir()
		writeTestFile(t, filepath.Join(appData, "netlify", "Config", "config.json"), `{"userId":"win-u1","users":{"win-u1":{"email":"win@example.com","auth":{"token":"SECRET"}}}}`)
		env := testProbeEnv(t, map[string]string{"APPDATA": appData}, t.TempDir(), t.TempDir())
		if s, _, _ := netlifyOfflineConfigured(env); s != model.ConfiguredYes {
			t.Fatalf("netlify APPDATA state = %q, want yes", s)
		}
		cur, _, _ := netlifyOfflineCurrent(env)
		if cur["user_id"] != "win-u1" || cur["email"] != "win@example.com" {
			t.Fatalf("netlify APPDATA cur = %#v", cur)
		}
	})
}

func TestGHOfflineStatusAndGLabOfflineList(t *testing.T) {
	t.Parallel()

	t.Run("gh offline status builds hosts and accounts without tokens", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "hosts.yml"), `github.com:
    git_protocol: ssh
    users:
        alice:
        bob:
    user: bob
`)
		env := testProbeEnv(t, map[string]string{"GH_CONFIG_DIR": dir}, dir, dir)
		st, warnings, errs := ghOfflineStatus(env)
		if len(errs) != 0 || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("warnings=%v errs=%v", warnings, errs)
		}
		if len(st.Hosts) != 1 || st.Hosts[0].Hostname != "github.com" || len(st.Hosts[0].Accounts) != 2 {
			t.Fatalf("unexpected gh offline status: %#v", st)
		}
		first := st.Hosts[0].Accounts[0]
		if first.Login != "bob" || !first.Active || first.GitProtocol != "ssh" || first.TokenSource != "keyring" {
			t.Fatalf("unexpected primary offline account: %#v", first)
		}
	})

	t.Run("glab offline list builds instances without exposing tokens", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "config.yml"), `host: gitlab.example.com
hosts:
  gitlab.example.com:
    user: alice
    git_protocol: ssh
    api_protocol: https
    token: glpat-SUPER-SECRET
`)
		env := testProbeEnv(t, map[string]string{"GLAB_CONFIG_DIR": dir}, dir, dir)
		lst, warnings, errs := glabOfflineList(env)
		if len(errs) != 0 || !slices.Contains(warnings, OfflineSkippedWarning) {
			t.Fatalf("warnings=%v errs=%v", warnings, errs)
		}
		if len(lst.Instances) != 1 || lst.Instances[0].Host != "gitlab.example.com" || lst.Instances[0].User != "alice" || !lst.Instances[0].HasToken {
			t.Fatalf("unexpected glab offline list: %#v", lst)
		}
	})
}
