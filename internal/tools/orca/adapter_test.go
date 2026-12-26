package orca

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
	calls   int
	results map[string]execx.CmdResult
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) execx.CmdResult {
	f.calls++
	key := strings.TrimSpace(name + " " + strings.Join(args, " "))
	if res, ok := f.results[key]; ok {
		return res
	}
	return execx.CmdResult{}
}

func TestAdapterParsesLiveStatusJSON(t *testing.T) {
	t.Parallel()

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"orca status --json --environment local": {
				Stdout: `{"ok":true,"result":{"target":{"kind":"local"},"app":{"running":true},"runtime":{"state":"ready","reachable":true},"graph":{"state":"ready"}}}`,
			},
		},
	}
	a := Adapter{
		runner:     runner,
		configDirs: func() ([]string, error) { return nil, nil },
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}
	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["runtime_state"] != "ready" || cur["reachable"] != "yes" || cur["app_running"] != "yes" || cur["target"] != "local" || cur["graph_state"] != "ready" {
		t.Fatalf("unexpected current: %#v", cur)
	}
}

func TestAdapterFallsBackToLocalConfigWhenRuntimeStopped(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "orca-runtime.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"orca status --json --environment local": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "orca runtime is not running",
			},
		},
	}
	a := Adapter{
		runner:     runner,
		configDirs: func() ([]string, error) { return []string{dir}, nil },
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(errs) != 0 || len(warnings) != 1 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}
	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["runtime_state"] != "stopped" || cur["reachable"] != "no" || cur["config_dir"] != dir {
		t.Fatalf("unexpected current: %#v", cur)
	}
}

func TestAdapterOfflineSkipsRunnerAndUsesLocalConfigDir(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	dir := filepath.Join(home, ".orca")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "host-installation.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	a := Adapter{
		runner:      runner,
		configDirs:  func() ([]string, error) { return []string{dir}, nil },
		userHomeDir: func() (string, error) { return home, nil },
	}

	state, warnings, errs := a.OfflineConfigured()
	if state != model.ConfiguredYes || len(errs) != 0 || len(warnings) != 1 || warnings[0] != OfflineSkippedWarning {
		t.Fatalf("OfflineConfigured() = %q, %v, %v", state, warnings, errs)
	}
	cur, _, _ := a.OfflineCurrent()
	wantDir := filepath.Join("~", ".orca")
	if cur["config_dir"] != wantDir {
		t.Fatalf("OfflineCurrent() = %#v, want config_dir=%q", cur, wantDir)
	}
	if runner.calls != 0 {
		t.Fatalf("offline mode called runner %d times, want 0", runner.calls)
	}
	if got := a.CredentialStorage(); got != model.CredentialStorageFile {
		t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageFile)
	}
}

func TestAdapterHandlesEmptyAndTimeoutAndUnknownOffline(t *testing.T) {
	t.Parallel()

	a := Adapter{
		runner:     &fakeRunner{},
		configDirs: func() ([]string, error) { return []string{filepath.Join(t.TempDir(), "missing")}, nil },
	}
	ok, _, _, err := a.Configured(context.Background())
	if err != nil || ok {
		t.Fatalf("empty output Configured() = %v, %v; want false, nil", ok, err)
	}
	state, warnings, _ := a.OfflineConfigured()
	if state != model.ConfiguredUnknown || len(warnings) != 1 {
		t.Fatalf("OfflineConfigured() = %q, %v", state, warnings)
	}
	if got := a.CredentialStorage(); got != model.CredentialStorageUnknown {
		t.Fatalf("CredentialStorage() = %q, want unknown", got)
	}

	timeoutAdapter := Adapter{
		runner: &fakeRunner{results: map[string]execx.CmdResult{
			"orca status --json --environment local": {ExitCode: 1, Err: context.DeadlineExceeded},
		}},
		configDirs: func() ([]string, error) { return nil, nil },
	}
	_, _, _, err = timeoutAdapter.Configured(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want context.DeadlineExceeded", err)
	}
}
