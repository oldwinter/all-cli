package magpie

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

func TestAdapterDetectsConfigFilesWithoutReadingAPIKeys(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// Put intentionally sensitive-looking data in providers.json; adapter must only stat it.
	if err := os.WriteFile(filepath.Join(dir, "providers.json"), []byte(`{"apiKey":"sk-SUPER-SECRET-KEY"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"magpie data": {Stdout: "files: " + dir + "\ncache: /tmp/cache\n"},
			},
		},
		configDirs: func() ([]string, error) { return []string{dir}, nil },
		lookupEnv: func(key string) (string, bool) {
			if key == "MAGPIE_ADDR" {
				return "127.0.0.1:4141", true
			}
			return "", false
		},
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}

	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["config_dir"] != dir || cur["providers_configured"] != "yes" || cur["settings_present"] != "yes" || cur["gateway_addr"] != "127.0.0.1:4141" {
		t.Fatalf("unexpected current: %#v", cur)
	}
	for _, v := range cur {
		if strings.Contains(v, "SUPER-SECRET") {
			t.Fatalf("secret leaked: %#v", cur)
		}
	}
	if got := a.CredentialStorage(); got != model.CredentialStorageFile {
		t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageFile)
	}
}

func TestAdapterFallbackWhenMagpieDataFailsAndEmptyOutput(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	fallback := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"magpie data": {ExitCode: 1, Err: errors.New("exit status 1")},
			},
		},
		configDirs: func() ([]string, error) { return []string{dir}, nil },
		lookupEnv:  func(string) (string, bool) { return "", false },
	}
	ok, _, _, err := fallback.Configured(context.Background())
	if err != nil || !ok {
		t.Fatalf("fallback Configured() = %v, %v; want true, nil", ok, err)
	}
	if got := fallback.CredentialStorage(); got != model.CredentialStorageUnknown {
		t.Fatalf("without providers.json CredentialStorage() = %q, want unknown", got)
	}

	empty := Adapter{
		runner:     fakeRunner{},
		configDirs: func() ([]string, error) { return []string{dir}, nil },
		lookupEnv:  func(string) (string, bool) { return "", false },
	}
	ok, _, _, err = empty.Configured(context.Background())
	if err != nil || ok {
		t.Fatalf("empty stdout Configured() = %v, %v; want false, nil", ok, err)
	}

	timedOut := Adapter{
		runner: fakeRunner{
			results: map[string]execx.CmdResult{
				"magpie data": {ExitCode: 1, Err: context.DeadlineExceeded},
			},
		},
		configDirs: func() ([]string, error) { return nil, nil },
		lookupEnv:  func(string) (string, bool) { return "", false },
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
	dir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "providers.json"), []byte(`{"apiKey":"sk-SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &countingFakeRunner{}
	a := Adapter{
		runner:      runner,
		configDirs:  func() ([]string, error) { return []string{dir}, nil },
		lookupEnv:   func(string) (string, bool) { return "", false },
		userHomeDir: func() (string, error) { return home, nil },
	}

	state, warnings, errs := a.OfflineConfigured()
	if state != model.ConfiguredYes || len(errs) != 0 || len(warnings) != 1 || warnings[0] != OfflineSkippedWarning {
		t.Fatalf("OfflineConfigured() = %q, %v, %v", state, warnings, errs)
	}
	cur, warnings, errs := a.OfflineCurrent()
	if len(errs) != 0 || len(warnings) != 1 {
		t.Fatalf("OfflineCurrent() warnings=%v errs=%v", warnings, errs)
	}
	wantDir := filepath.Join("~", ".config", "magpie")
	if cur["config_dir"] != wantDir || cur["providers_configured"] != "yes" {
		t.Fatalf("OfflineCurrent() = %#v, want config_dir=%q", cur, wantDir)
	}
	if runner.calls != 0 {
		t.Fatalf("offline mode called runner %d times, want 0", runner.calls)
	}

	missing := Adapter{
		runner:     runner,
		configDirs: func() ([]string, error) { return []string{filepath.Join(home, "missing")}, nil },
		lookupEnv:  func(string) (string, bool) { return "", false },
	}
	if s, _, _ := missing.OfflineConfigured(); s != model.ConfiguredUnknown {
		t.Fatalf("missing OfflineConfigured() = %q, want unknown", s)
	}
}
