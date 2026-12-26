package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

type fakeRunner struct {
	results map[string]execx.CmdResult
}

func (f fakeRunner) Run(_ context.Context, name string, args ...string) execx.CmdResult {
	key := strings.TrimSpace(name + " " + strings.Join(args, " "))
	if res, ok := f.results[key]; ok {
		return res
	}
	return execx.CmdResult{}
}

func TestAdapterParsesStatusJSONWithConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("channel = \"stable\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"herdr status --json": {
					Stdout: `{"client":{"version":"0.9.5","channel":"stable","session":null},"server":{"status":"running","running":true,"session":"main"}}`,
				},
			},
		},
		configCandidates: func() ([]string, error) { return []string{cfgPath}, nil },
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}

	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["server_status"] != "running" || cur["channel"] != "stable" || cur["version"] != "0.9.5" || cur["session"] != "main" || cur["config_path"] != cfgPath {
		t.Fatalf("unexpected current: %#v", cur)
	}
}

func TestAdapterServerNotRunningWithoutConfigReportsUnconfigured(t *testing.T) {
	t.Parallel()

	a := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"herdr status --json": {
					Stdout: `{"client":{"version":"0.9.5","channel":"stable"},"server":{"status":"not_running","running":false}}`,
				},
			},
		},
		configCandidates: func() ([]string, error) { return []string{filepath.Join(t.TempDir(), "missing.toml")}, nil },
	}

	ok, _, _, err := a.Configured(context.Background())
	if err != nil || ok {
		t.Fatalf("Configured() = %v, %v; want false, nil", ok, err)
	}
	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["server_status"] != "not_running" || cur["channel"] != "stable" {
		t.Fatalf("unexpected current: %#v", cur)
	}
}

func TestAdapterHandlesEmptyFallbackAndErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}

	empty := Adapter{
		runner:           fakeRunner{},
		configCandidates: func() ([]string, error) { return []string{cfgPath}, nil },
	}
	ok, _, _, err := empty.Configured(context.Background())
	if err != nil || ok {
		t.Fatalf("empty stdout Configured() = %v, %v; want false, nil", ok, err)
	}

	fallback := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"herdr status --json": {ExitCode: 1, Err: errors.New("exit status 1"), Stderr: "bad flag"},
			},
		},
		configCandidates: func() ([]string, error) { return []string{cfgPath}, nil },
	}
	ok, warnings, _, err := fallback.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 1 {
		t.Fatalf("fallback Configured() = %v, %v, %v; want true + warning", ok, warnings, err)
	}

	timedOut := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"herdr status --json": {ExitCode: 1, Err: context.DeadlineExceeded},
			},
		},
		configCandidates: func() ([]string, error) { return nil, nil },
	}
	_, _, _, err = timedOut.Configured(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want context.DeadlineExceeded", err)
	}
}

type countingFakeRunner struct {
	calls int
}

func (c *countingFakeRunner) Run(_ context.Context, _ string, _ ...string) execx.CmdResult {
	c.calls++
	return execx.CmdResult{}
}

func TestAdapterOfflineSkipsRunnerAndAbbreviatesHome(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	cfgPath := filepath.Join(home, ".config", "herdr", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("channel = \"stable\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &countingFakeRunner{}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return []string{cfgPath}, nil },
		userHomeDir:      func() (string, error) { return home, nil },
	}

	state, warnings, errs := a.OfflineConfigured()
	if state != model.ConfiguredYes || len(errs) != 0 || len(warnings) != 1 || warnings[0] != OfflineSkippedWarning {
		t.Fatalf("OfflineConfigured() = %q, %v, %v", state, warnings, errs)
	}
	cur, warnings, errs := a.OfflineCurrent()
	if len(errs) != 0 || len(warnings) != 1 {
		t.Fatalf("OfflineCurrent() warnings=%v errs=%v", warnings, errs)
	}
	wantPath := filepath.Join("~", ".config", "herdr", "config.toml")
	if cur["config_path"] != wantPath {
		t.Fatalf("OfflineCurrent() = %#v, want config_path=%q", cur, wantPath)
	}
	if runner.calls != 0 {
		t.Fatalf("offline mode called runner %d times, want 0", runner.calls)
	}

	missing := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return []string{filepath.Join(home, "missing.toml")}, nil },
	}
	if s, _, _ := missing.OfflineConfigured(); s != model.ConfiguredUnknown {
		t.Fatalf("missing OfflineConfigured() = %q, want unknown", s)
	}
}
