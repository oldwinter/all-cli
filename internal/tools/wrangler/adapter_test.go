package wrangler

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
)

type fakeRunner struct {
	results map[string]execx.CmdResult
}

func (f fakeRunner) Run(_ context.Context, name string, args ...string) execx.CmdResult {
	key := name
	if len(args) > 0 {
		key += " " + strings.Join(args, " ")
	}
	if res, ok := f.results[key]; ok {
		return res
	}
	return execx.CmdResult{ExitCode: 1, Err: errors.New("unexpected command")}
}

func TestWhoamiParsesJSONOutput(t *testing.T) {
	t.Parallel()

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				Stdout: `{"loggedIn":true,"accounts":[{"id":"3ba1294bcdfb7a6f8c113ebc120411df"},{"id":"2371c3163e63aba96bd280648d9ffffc"},{"id":"0ed12f90b68226a08b1a38f0010e99f2"}]}`,
			},
		},
	})

	got, warnings, errs, err := a.Whoami(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %#v", warnings)
	}
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %#v", errs)
	}
	if !got.LoggedIn {
		t.Fatalf("expected logged in, got %#v", got)
	}
	if len(got.AccountIDs) != 3 {
		t.Fatalf("expected 3 account ids, got %#v", got.AccountIDs)
	}
}

func TestWhoamiFallsBackToTextOutput(t *testing.T) {
	t.Parallel()

	text := `
Getting User settings...
👋 You are logged in with an OAuth Token, associated with the email (redacted).
┌──────────────┬──────────────────────────────────┐
│ Account Name │ Account ID                       │
├──────────────┼──────────────────────────────────┤
│ (redacted)   │ 3ba1294bcdfb7a6f8c113ebc120411df │
│ (redacted)   │ 2371c3163e63aba96bd280648d9ffffc │
│ (redacted)   │ 0ed12f90b68226a08b1a38f0010e99f2 │
└──────────────┴──────────────────────────────────┘
`

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "unknown option: --json",
			},
			"wrangler whoami": {
				Stdout: text,
			},
		},
	})

	got, warnings, errs, err := a.Whoami(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %#v", warnings)
	}
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %#v", errs)
	}
	if !got.LoggedIn {
		t.Fatalf("expected logged in, got %#v", got)
	}
	if len(got.AccountIDs) != 3 {
		t.Fatalf("expected 3 ids, got %d: %#v", len(got.AccountIDs), got.AccountIDs)
	}
}

func TestCurrentWarnsOnMultipleAccounts(t *testing.T) {
	t.Parallel()

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				Stdout: `{"loggedIn":true,"accounts":[{"id":"3ba1294bcdfb7a6f8c113ebc120411df"},{"id":"2371c3163e63aba96bd280648d9ffffc"}]}`,
			},
		},
	})

	cur, warnings, errs, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %#v", errs)
	}
	if cur["logged_in"] != "yes" || cur["accounts_count"] != "2" {
		t.Fatalf("unexpected current: %#v", cur)
	}
	if _, ok := cur["account_id"]; ok {
		t.Fatalf("did not expect single account_id when multiple accounts exist: %#v", cur)
	}
	if len(warnings) != 1 || warnings[0] != "multiple wrangler accounts detected; no single global default" {
		t.Fatalf("unexpected warnings: %#v", warnings)
	}
}

func TestWhoamiPropagatesTimeout(t *testing.T) {
	t.Parallel()

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				ExitCode: 1,
				Err:      context.DeadlineExceeded,
			},
		},
	})

	_, warnings, errs, err := a.Whoami(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
	if len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("unexpected diagnostics: %#v %#v", warnings, errs)
	}
}

func TestWhoamiMissingBinaryIsError(t *testing.T) {
	t.Parallel()

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				ExitCode: 1,
				Err:      exec.ErrNotFound,
			},
		},
	})

	got, warnings, errs, err := a.Whoami(context.Background())
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("expected exec.ErrNotFound, got %v", err)
	}
	if got.LoggedIn {
		t.Fatalf("missing binary must not look logged in: %#v", got)
	}
	if len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("unexpected diagnostics: %#v %#v", warnings, errs)
	}
}

func TestCurrentMissingBinaryDoesNotReportLoggedOut(t *testing.T) {
	t.Parallel()

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				ExitCode: 1,
				Err:      exec.ErrNotFound,
			},
		},
	})

	cur, _, _, err := a.Current(context.Background())
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("expected exec.ErrNotFound, got %v", err)
	}
	if _, ok := cur["logged_in"]; ok {
		t.Fatalf("missing binary must not set logged_in: %#v", cur)
	}
}

func TestCurrentNotLoggedInWhenWhoamiFails(t *testing.T) {
	t.Parallel()

	calls := 0
	runner := execx.RunnerFunc(func(_ context.Context, name string, args ...string) execx.CmdResult {
		calls++
		key := name + " " + strings.Join(args, " ")
		if key == "wrangler whoami --json" {
			return execx.CmdResult{
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "Not logged in",
			}
		}
		return execx.CmdResult{
			ExitCode: 1,
			Err:      errors.New("exit status 1"),
			Stderr:   "You are not logged in",
		}
	})

	a := New(runner)
	cur, warnings, errs, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cur["logged_in"] != "no" {
		t.Fatalf("expected logged_in=no, got %#v", cur)
	}
	if len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("unexpected diagnostics: %#v %#v", warnings, errs)
	}
	if calls != 1 {
		t.Fatalf("runner calls = %d, want 1 (should not spawn fallback when --json reports not logged in)", calls)
	}
}

func TestWhoamiParsesJSONWithLeadingBanner(t *testing.T) {
	t.Parallel()

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"wrangler whoami --json": {
				Stdout: "⛅️ wrangler 4.0.0\n{\"loggedIn\":true,\"accounts\":[{\"id\":\"3ba1294bcdfb7a6f8c113ebc120411df\"}]}\n",
			},
		},
	})

	got, _, _, err := a.Whoami(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.LoggedIn || len(got.AccountIDs) != 1 {
		t.Fatalf("unexpected whoami: %#v", got)
	}
}
