package execx

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"testing"
)

func TestErrMessage(t *testing.T) {
	tests := []struct {
		name string
		res  CmdResult
		want string
	}{
		{name: "prefers stderr", res: CmdResult{Stderr: "bad", Err: errors.New("fail")}, want: "bad"},
		{name: "falls back to err", res: CmdResult{Stderr: "", Err: errors.New("fail")}, want: "fail"},
		{name: "empty when no error", res: CmdResult{}, want: ""},
		{name: "whitespace stderr falls back", res: CmdResult{Stderr: "  \n", Err: errors.New("fail")}, want: "fail"},
	}
	for _, tt := range tests {
		got := ErrMessage(tt.res)
		if got != tt.want {
			t.Errorf("%s: ErrMessage = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestStdoutOrStderr(t *testing.T) {
	tests := []struct {
		name string
		res  CmdResult
		want string
	}{
		{name: "prefers stdout", res: CmdResult{Stdout: "out", Stderr: "err"}, want: "out"},
		{name: "falls back to stderr", res: CmdResult{Stdout: "", Stderr: "err"}, want: "err"},
		{name: "whitespace stdout falls back", res: CmdResult{Stdout: "  \n", Stderr: "err"}, want: "err"},
		{name: "both empty", res: CmdResult{}, want: ""},
	}
	for _, tt := range tests {
		got := StdoutOrStderr(tt.res)
		if got != tt.want {
			t.Errorf("%s: StdoutOrStderr = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestFirstNonEmpty(t *testing.T) {
	tests := []struct {
		name string
		vals []string
		want string
	}{
		{name: "first non-empty", vals: []string{"", "  ", "hello"}, want: "hello"},
		{name: "all empty", vals: []string{"", "  "}, want: ""},
		{name: "first wins", vals: []string{"a", "b"}, want: "a"},
		{name: "no vals", vals: nil, want: ""},
	}
	for _, tt := range tests {
		got := FirstNonEmpty(tt.vals...)
		if got != tt.want {
			t.Errorf("%s: FirstNonEmpty = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestAbbreviateHomeDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		home string
		want string
	}{
		{name: "posix subpath", path: "/Users/alice/.config/herdr/config.toml", home: "/Users/alice", want: "~/.config/herdr/config.toml"},
		{name: "posix trailing slash home", path: "/Users/alice/.orca", home: "/Users/alice/", want: "~/.orca"},
		{name: "exact home", path: "/Users/alice", home: "/Users/alice", want: "~"},
		{name: "non-boundary prefix unchanged", path: "/Users/alice-two/.orca", home: "/Users/alice", want: "/Users/alice-two/.orca"},
		{name: "outside home unchanged", path: "/tmp/work/rclone.conf", home: "/Users/alice", want: "/tmp/work/rclone.conf"},
		{name: "windows subpath", path: `C:\Users\alice\AppData\Roaming\rclone\rclone.conf`, home: `C:\Users\alice`, want: `~\AppData\Roaming\rclone\rclone.conf`},
		{name: "empty path", path: "", home: "/Users/alice", want: ""},
		{name: "empty home", path: "/Users/alice/.orca", home: "", want: "/Users/alice/.orca"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := AbbreviateHomeDir(tt.path, tt.home); got != tt.want {
				t.Fatalf("AbbreviateHomeDir(%q, %q) = %q, want %q", tt.path, tt.home, got, tt.want)
			}
		})
	}
}

func TestValidateArgAndRequiredArg(t *testing.T) {
	if err := ValidateArg("project", ""); err != nil {
		t.Fatalf("ValidateArg empty should pass: %v", err)
	}
	if err := ValidateArg("context", "arn:aws:eks:us-east-1:123456789012:cluster/dev"); err != nil {
		t.Fatalf("ValidateArg valid ARN should pass: %v", err)
	}
	for _, bad := range []string{"--delete=prod", "-f", " --help", "bad\x1b[31m", "bad\x00", "bad\nline", "bad\tcol", "bad\x7f"} {
		if err := ValidateArg("arg", bad); err == nil {
			t.Errorf("ValidateArg(%q) = nil, want error", bad)
		}
		if err := ValidateRequiredArg("arg", bad); err == nil {
			t.Errorf("ValidateRequiredArg(%q) = nil, want error", bad)
		}
	}
	if err := ValidateRequiredArg("host", "   "); err == nil {
		t.Fatal("ValidateRequiredArg blank should fail")
	}
}

func TestIsFatalExecErr(t *testing.T) {
	t.Parallel()

	if IsFatalExecErr(nil) {
		t.Fatal("nil must not be fatal")
	}
	if IsFatalExecErr(errors.New("exit status 1")) {
		t.Fatal("ordinary exit error must not be fatal")
	}
	for _, err := range []error{
		context.DeadlineExceeded,
		context.Canceled,
		exec.ErrNotFound,
		fmt.Errorf("wrapped: %w", exec.ErrNotFound),
	} {
		if !IsFatalExecErr(err) {
			t.Errorf("IsFatalExecErr(%v) = false, want true", err)
		}
	}
}

func TestHasJSONValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw     string
		want    bool
		wantErr bool
	}{
		{raw: `null`, want: false},
		{raw: `false`, want: false},
		{raw: `true`, want: true},
		{raw: `""`, want: false},
		{raw: `"   "`, want: false},
		{raw: `"tok"`, want: true},
		{raw: `0`, want: false},
		{raw: `1`, want: true},
		{raw: `[]`, want: false},
		{raw: `[null, "", false, 0]`, want: false},
		{raw: `["", "ok"]`, want: true},
		{raw: `{}`, want: false},
		{raw: `{"auth": ""}`, want: false},
		{raw: `{"auth": "ok"}`, want: true},
		{raw: `{bad`, wantErr: true},
	}

	for _, tt := range tests {
		got, err := HasJSONValue([]byte(tt.raw))
		if tt.wantErr {
			if err == nil {
				t.Errorf("HasJSONValue(%s) error = nil, want error", tt.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("HasJSONValue(%s) unexpected error: %v", tt.raw, err)
			continue
		}
		if got != tt.want {
			t.Errorf("HasJSONValue(%s) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}
