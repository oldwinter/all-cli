package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools"
)

func TestWatchCommandRefreshesAndReportsChangedContexts(t *testing.T) {
	stubStatusRegistry(t, []tools.ToolDefinition{
		{ID: "aws", Category: "cloud", Binary: "aws", Capabilities: model.Capability{HasContexts: true}},
		{ID: "fd", Category: "navigation", Binary: "fd"},
	})
	var calls atomic.Int32
	stubEvaluateToolSummary(t, func(_ context.Context, def tools.ToolDefinition, _ execx.Runner) model.ToolSummary {
		if def.ID != "aws" {
			t.Fatalf("unexpected tool evaluation: %s", def.ID)
		}
		profile := "dev"
		if calls.Add(1) > 1 {
			profile = "prod"
		}
		return model.ToolSummary{
			ID:           def.ID,
			Installed:    true,
			Capabilities: def.Capabilities,
			Current:      map[string]string{"profile": profile},
		}
	})

	stdout, stderr, err := executeTestCommand(
		t,
		newWatchCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}),
		"--tools", "aws",
		"--interval", "100ms",
		"--frames", "2",
		"--no-clear",
	)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected empty stderr, got %q", stderr)
	}
	if got := strings.Count(stdout, "all-cli watch"); got != 2 {
		t.Fatalf("expected two watch frames, got %d:\n%s", got, stdout)
	}
	if !strings.Contains(stdout, "profile=dev") || !strings.Contains(stdout, "profile=prod") {
		t.Fatalf("expected both context values, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Changed: aws\n") {
		t.Fatalf("expected changed context line, got:\n%s", stdout)
	}
	if strings.Contains(stdout, "fd") {
		t.Fatalf("expected non-context tool to be skipped, got:\n%s", stdout)
	}
}

func TestWatchCommandFirstFrameHasNoChangedLine(t *testing.T) {
	stubStatusRegistry(t, []tools.ToolDefinition{
		{ID: "aws", Category: "cloud", Binary: "aws", Capabilities: model.Capability{HasContexts: true}},
	})
	stubEvaluateToolSummary(t, func(_ context.Context, def tools.ToolDefinition, _ execx.Runner) model.ToolSummary {
		return model.ToolSummary{
			ID:           def.ID,
			Installed:    true,
			Capabilities: def.Capabilities,
			Current:      map[string]string{"profile": "work"},
		}
	})

	stdout, _, err := executeTestCommand(
		t,
		newWatchCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}),
		"--frames", "1",
		"--no-clear",
	)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if strings.Contains(stdout, "Changed:") {
		t.Fatalf("first frame should not report changes, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Current: 1 tools, 1 with a readable context\n") {
		t.Fatalf("expected current summary, got:\n%s", stdout)
	}
}

func TestWatchCommandRejectsJSONOutput(t *testing.T) {
	_, _, err := executeTestCommand(
		t,
		newWatchCommand(&rootOptions{JSON: true, Timeout: time.Second}, cliFakeRunner{}),
		"--frames", "1",
	)
	if err == nil || !strings.Contains(err.Error(), "all-cli current --json") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWatchCommandRejectsInvalidIntervalAndFrames(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "interval", args: []string{"--interval", "10ms"}, want: "must be at least 100ms"},
		{name: "frames", args: []string{"--frames", "-1"}, want: "must be zero or greater"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := executeTestCommand(
				t,
				newWatchCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}),
				tt.args...,
			)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestChangedContextToolIDs(t *testing.T) {
	previous := map[string]map[string]string{
		"aws":    {"profile": "dev"},
		"docker": {"context": "desktop-linux"},
		"gh":     {},
	}
	current := map[string]map[string]string{
		"aws":     {"profile": "prod"},
		"gh":      {},
		"kubectl": {"context": "staging"},
	}

	got := strings.Join(changedContextToolIDs(previous, current), ",")
	want := "aws,docker (removed),kubectl (new)"
	if got != want {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}

func TestContextValuesByToolIgnoresBlankValues(t *testing.T) {
	values := contextValuesByTool([]model.ToolSummary{
		{ID: "aws", Current: map[string]string{"profile": " work ", "region": "  "}},
		{ID: "docker"},
	})
	if got := values["aws"]["profile"]; got != "work" {
		t.Fatalf("profile = %q, want work", got)
	}
	if _, exists := values["aws"]["region"]; exists {
		t.Fatal("blank current value should be omitted")
	}
	if len(values["docker"]) != 0 {
		t.Fatalf("missing current map should stay empty, got %#v", values["docker"])
	}
}

func TestWatchCommandSkipsANSIClearOnNonTTYBuffer(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")

	stubStatusRegistry(t, []tools.ToolDefinition{
		{ID: "aws", Category: "cloud", Binary: "aws", Capabilities: model.Capability{HasContexts: true}},
	})
	stubEvaluateToolSummary(t, func(_ context.Context, def tools.ToolDefinition, _ execx.Runner) model.ToolSummary {
		return model.ToolSummary{
			ID:           def.ID,
			Installed:    true,
			Capabilities: def.Capabilities,
			Current:      map[string]string{"profile": "work"},
		}
	})

	// Omit --no-clear; writing to a non-TTY buffer must still avoid ANSI clear escapes.
	stdout, stderr, err := executeTestCommand(
		t,
		newWatchCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}),
		"--frames", "2",
		"--interval", "100ms",
	)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected empty stderr, got %q", stderr)
	}
	if strings.Contains(stdout, "\033[") {
		t.Fatalf("expected no ANSI escape sequence on non-TTY buffer, got %q", stdout)
	}
	if got := strings.Count(stdout, "all-cli watch"); got != 2 {
		t.Fatalf("expected two watch frames, got %d:\n%s", got, stdout)
	}
}

func TestWriterAnsiEnabledRejectsNonTTYWriters(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")

	if writerAnsiEnabled(&bytes.Buffer{}) {
		t.Fatal("expected buffer writer to disable ANSI clear")
	}
	var nilFile *os.File
	if writerAnsiEnabled(nilFile) {
		t.Fatal("expected typed nil *os.File to disable ANSI clear")
	}

	tmp, err := os.CreateTemp(t.TempDir(), "watch-out-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { _ = tmp.Close() })
	if writerAnsiEnabled(tmp) {
		t.Fatal("expected regular file to disable ANSI clear")
	}
}

type failAfterNWrites struct {
	allow int
	count int
	err   error
}

func (w *failAfterNWrites) Write(p []byte) (int, error) {
	w.count++
	if w.count > w.allow {
		return 0, w.err
	}
	return len(p), nil
}

func TestRunContextWatchStopsOnWriteError(t *testing.T) {
	wantErr := errors.New("broken pipe")
	fixedNow := func() time.Time { return time.Date(2026, time.November, 13, 14, 0, 0, 0, time.UTC) }

	t.Run("fails on first frame write", func(t *testing.T) {
		loads := 0
		err := runContextWatch(
			context.Background(),
			&failAfterNWrites{allow: 0, err: wantErr},
			time.Millisecond,
			false,
			0,
			func(context.Context) (model.StatusReport, error) {
				loads++
				return model.StatusReport{}, nil
			},
			fixedNow,
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}
		if loads != 1 {
			t.Fatalf("loads = %d, want 1", loads)
		}
	})

	t.Run("fails on second frame separator write", func(t *testing.T) {
		loads := 0
		err := runContextWatch(
			context.Background(),
			&failAfterNWrites{allow: 1, err: wantErr},
			time.Millisecond,
			false,
			0,
			func(context.Context) (model.StatusReport, error) {
				loads++
				return model.StatusReport{}, nil
			},
			fixedNow,
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}
		if loads != 2 {
			t.Fatalf("loads = %d, want 2", loads)
		}
	})
}

func TestRunContextWatchExitsCleanlyOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out bytes.Buffer
	loads := 0
	err := runContextWatch(
		ctx,
		&out,
		time.Hour,
		false,
		0,
		func(context.Context) (model.StatusReport, error) {
			loads++
			cancel()
			return model.StatusReport{}, nil
		},
		time.Now,
	)
	if err != nil {
		t.Fatalf("runContextWatch on cancelled context returned %v, want nil", err)
	}
	if loads != 1 {
		t.Fatalf("loads = %d, want 1", loads)
	}
}

func TestRootRegistersWatchAsPrimaryCommand(t *testing.T) {
	root := NewRootCommand()
	watch, _, err := root.Find([]string{"watch"})
	if err != nil {
		t.Fatalf("find watch command: %v", err)
	}
	if watch.Name() != "watch" || watch.GroupID != "primary" {
		t.Fatalf("unexpected watch registration: name=%q group=%q", watch.Name(), watch.GroupID)
	}
}

func TestWatchCommandOfflineMakesZeroNetworkCalls(t *testing.T) {
	ghDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ghDir, "hosts.yml"), []byte("github.com:\n  git_protocol: ssh\n  user: octocat\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	t.Setenv("GH_CONFIG_DIR", ghDir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	ghDef, ok := tools.FindByID("gh")
	if !ok {
		t.Fatal("gh definition missing")
	}
	ghDef.Binary = "go"
	stubStatusRegistry(t, []tools.ToolDefinition{ghDef})

	t.Run("explicit --offline flag", func(t *testing.T) {
		t.Setenv("ALL_CLI_OFFLINE", "")
		runner := &panicOnRunRunner{}
		opts := &rootOptions{Offline: true, OfflineExplicit: true, Timeout: time.Second}
		stdout, stderr, err := executeTestCommand(
			t,
			newWatchCommand(opts, runner),
			"--tools", "gh",
			"--frames", "1",
			"--no-clear",
		)
		if err != nil {
			t.Fatalf("watch --offline: %v", err)
		}
		if stderr != "" {
			t.Fatalf("expected empty stderr, got %q", stderr)
		}
		if runner.count() != 0 {
			t.Fatalf("watch --offline invoked external commands %d times: %#v", runner.count(), runner.calls)
		}
		if !strings.Contains(stdout, "gh") || !strings.Contains(stdout, "octocat") {
			t.Fatalf("expected local gh context in watch output, got:\n%s", stdout)
		}
	})

	t.Run("ALL_CLI_OFFLINE env", func(t *testing.T) {
		t.Setenv("ALL_CLI_OFFLINE", "1")
		runner := &panicOnRunRunner{}
		opts := &rootOptions{Timeout: time.Second}
		stdout, stderr, err := executeTestCommand(
			t,
			newWatchCommand(opts, runner),
			"--tools", "gh",
			"--frames", "1",
			"--no-clear",
		)
		if err != nil {
			t.Fatalf("watch with ALL_CLI_OFFLINE=1: %v", err)
		}
		if stderr != "" {
			t.Fatalf("expected empty stderr, got %q", stderr)
		}
		if runner.count() != 0 {
			t.Fatalf("watch with ALL_CLI_OFFLINE=1 invoked external commands %d times: %#v", runner.count(), runner.calls)
		}
		if !strings.Contains(stdout, "gh") || !strings.Contains(stdout, "octocat") {
			t.Fatalf("expected local gh context in watch output, got:\n%s", stdout)
		}
	})
}
