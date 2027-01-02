package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

func TestEvaluate_FileConfiguredToolRequiresInstalledBinary(t *testing.T) {
	def := toolFileConfigured(
		"fake",
		"Fake Tool",
		"test",
		"definitely-not-installed-all-cli-test-binary",
		func() (bool, []string, []string) {
			return true, nil, nil
		},
	)

	summary := Evaluate(context.Background(), def, execx.DefaultRunner{})

	if summary.Installed {
		t.Fatalf("expected binary to be missing, got installed summary %#v", summary)
	}
	if summary.ConfiguredState != model.ConfiguredUnknown {
		t.Fatalf("expected configured state to stay unknown when binary is missing, got %#v", summary.ConfiguredState)
	}
	if summary.Configured {
		t.Fatalf("expected configured=false when binary is missing, got %#v", summary)
	}
}

func TestEvaluate_FileConfiguredToolKeepsConfiguredWhenInstalled(t *testing.T) {
	def := toolFileConfigured(
		"fake",
		"Fake Tool",
		"test",
		"go",
		func() (bool, []string, []string) {
			return true, []string{"dup", "dup"}, []string{"err", "err"}
		},
	)
	def.Current = func(_ context.Context, _ execx.Runner, installed bool) (map[string]string, []string, []string) {
		if !installed {
			t.Fatalf("expected installed binary for current callback")
		}
		return map[string]string{"profile": "dev"}, []string{"dup"}, []string{"err"}
	}

	summary := Evaluate(context.Background(), def, execx.DefaultRunner{})

	if !summary.Installed {
		t.Fatalf("expected go binary to be installed, got %#v", summary)
	}
	if summary.ConfiguredState != model.ConfiguredYes || !summary.Configured {
		t.Fatalf("expected configured yes for installed binary, got %#v", summary)
	}
	if len(summary.Warnings) != 1 || summary.Warnings[0] != "dup" {
		t.Fatalf("expected deduped warnings, got %#v", summary.Warnings)
	}
	if len(summary.Errors) != 1 || summary.Errors[0] != "err" {
		t.Fatalf("expected deduped errors, got %#v", summary.Errors)
	}
	if summary.Current["profile"] != "dev" {
		t.Fatalf("expected current context to be preserved, got %#v", summary.Current)
	}
}

func TestEvaluateWithOptionsOfflinePassesNilRunnerToCredentialStorage(t *testing.T) {
	t.Parallel()

	var observedRunner execx.Runner
	called := false
	def := ToolDefinition{
		ID:           "offline-cred",
		DisplayName:  "OfflineCred",
		Category:     "cloud",
		Binary:       "go",
		NeedsNetwork: true,
		CredentialStorage: func(_ context.Context, r execx.Runner, _ bool, offline bool) model.CredentialStorageKind {
			called = true
			observedRunner = r
			if !offline {
				t.Errorf("expected offline=true")
			}
			return model.CredentialStorageFile
		},
	}

	runner := execx.RunnerFunc(func(_ context.Context, _ string, _ ...string) execx.CmdResult {
		t.Fatal("offline evaluation must never invoke live runner")
		return execx.CmdResult{}
	})

	summary := EvaluateWithOptions(context.Background(), def, runner, EvalOptions{Offline: true})
	if !called {
		t.Fatal("expected CredentialStorage callback to be invoked")
	}
	if observedRunner != nil {
		t.Fatalf("expected nil runner when offlineSkip=true, got %T", observedRunner)
	}
	if summary.CredentialStorage != model.CredentialStorageFile {
		t.Fatalf("CredentialStorage = %q, want file", summary.CredentialStorage)
	}
}

func TestEvalScopeDoesNotCollideDistinctArgBoundaries(t *testing.T) {
	t.Parallel()

	scope := newEvalScope()
	calls := 0
	runner := execx.RunnerFunc(func(_ context.Context, name string, args ...string) execx.CmdResult {
		calls++
		return execx.CmdResult{Stdout: name + ":" + strings.Join(args, "|")}
	})

	r1 := scope.run(context.Background(), runner, "tool", "a", "bc")
	r2 := scope.run(context.Background(), runner, "tool", "ab", "c")
	r3 := scope.run(context.Background(), runner, "tool", "a", "bc")

	if r1.Stdout != "tool:a|bc" || r2.Stdout != "tool:ab|c" || r3.Stdout != "tool:a|bc" {
		t.Fatalf("unexpected memo results: r1=%q r2=%q r3=%q", r1.Stdout, r2.Stdout, r3.Stdout)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 distinct invocations", calls)
	}
}

func TestContextScopeAndBatchNilSafety(t *testing.T) {
	t.Parallel()

	var nilCtx context.Context
	if evalScopeFromContext(nilCtx) != nil {
		t.Fatal("evalScopeFromContext(nil) must be nil")
	}
	if s, lp := batchFromContext(nilCtx); s != nil || lp != nil {
		t.Fatalf("batchFromContext(nil) = %v, %v; want nil, nil", s, lp)
	}
	ctx := WithBatchContext(nilCtx)
	if s, lp := batchFromContext(ctx); s == nil || lp == nil {
		t.Fatalf("WithBatchContext(nil) did not attach batch state: %v, %v", s, lp)
	}
}
