package cli

import (
	"io"
	"strings"
	"testing"
)

// TestZeroArgCommandsRejectExtraArgs locks in the argument-validation rule.
//
// Before this was enforced, cobra's default ArbitraryArgs silently accepted a
// typo'd positional argument: `all-cli status extra` printed a full report and
// exited 0. For a tool whose README markets it to scripts and agents, a silent
// success on a mistyped command is worse than an error.
func TestZeroArgCommandsRejectExtraArgs(t *testing.T) {
	t.Parallel()

	paths := [][]string{
		{"status"},
		{"diagnose"},
		{"doctor"},
		{"snapshot"},
		{"version"},
		{"options"},
		{"surprise"},
		{"schema"},
		{"docker", "status"},
		{"docker", "current"},
		{"docker", "list"},
		{"docker", "update"},
		{"kubectl", "status"},
		{"kubectl", "current"},
		{"kubectl", "list"},
		{"gh", "status"},
		{"gh", "list"},
		{"glab", "status"},
		{"glab", "list"},
		{"argocd", "status"},
		{"argocd", "list"},
		{"kargo", "status"},
		{"kargo", "current"},
		{"aws", "status"},
		{"aws", "list"},
		{"aliyun", "status"},
		{"aliyun", "list"},
		{"mise", "status"},
		{"mise", "current"},
		{"k9s", "status"},
		{"k9s", "current"},
		{"wrangler", "status"},
		{"wrangler", "current"},
	}

	for _, path := range paths {
		path := path
		t.Run(strings.Join(path, "_"), func(t *testing.T) {
			t.Parallel()

			args := append(append([]string{}, path...), "unexpected-positional-arg")
			err := executeForArgsTest(args)
			if err == nil {
				t.Fatalf("%v: expected an error for an unexpected positional argument, got nil", path)
			}
		})
	}
}

// TestCommandsWithOptionalArgsStillAcceptThem guards the other side of the
// change: commands that legitimately take a positional argument must keep
// working without invoking real host CLIs during tests.
func TestCommandsWithOptionalArgsStillAcceptThem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path []string
		args []string
	}{
		{path: []string{"catalog"}, args: []string{"kubernetes"}},
		{path: []string{"describe"}, args: []string{"kubectl"}},
		{path: []string{"kubectl", "use"}, args: []string{"some-context"}},
		{path: []string{"docker", "use"}, args: []string{"some-context"}},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(strings.Join(append(append([]string{}, tt.path...), tt.args...), "_"), func(t *testing.T) {
			t.Parallel()

			root := NewRootCommand()
			cmd, _, err := root.Find(tt.path)
			if err != nil {
				t.Fatalf("Find(%v): %v", tt.path, err)
			}
			if cmd.Args == nil {
				t.Fatalf("%v: expected explicit Args validator", tt.path)
			}
			if err := cmd.Args(cmd, tt.args); err != nil {
				t.Fatalf("%v with args %v: unexpected argument-validation error: %v", tt.path, tt.args, err)
			}
		})
	}
}

// executeForArgsTest runs the root command with output discarded.
func executeForArgsTest(args []string) error {
	root := NewRootCommand()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SilenceErrors = true
	root.SilenceUsage = true
	return root.Execute()
}
