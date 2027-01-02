package repopolicy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditGuardrailsHygieneRules(t *testing.T) {
	conflict := strings.Repeat("<", 7) + " HEAD\nfoo\n=======\nbar\n" + strings.Repeat(">", 7) + " branch\n"
	root := newPlainDir(t, map[string]string{
		"justfile":                  conflict,
		".github/workflows/qa.yml":  "jobs:\n  qa:\n    steps:\n      - name: run\n        continue-on-error: true\n",
		"scripts/check-coverage.sh": "#!/usr/bin/env bash\ngo test -coverprofile=coverage.out ./...\n",
	})

	violations, err := AuditGuardrails(root)
	if err != nil {
		t.Fatalf("AuditGuardrails() error = %v", err)
	}
	wantRules := map[string]bool{
		"merge-conflict-marker":   true,
		"ci-no-continue-on-error": true,
		"coverage-coverpkg":       true,
	}
	assertRulesPresent(t, violations, wantRules)

	clean := newPlainDir(t, map[string]string{
		"justfile":                  "ci:\n\tgo test ./...\n",
		".github/workflows/qa.yml":  "jobs:\n  qa:\n    steps:\n      - name: run\n        run: go test ./...\n",
		"scripts/check-coverage.sh": "#!/usr/bin/env bash\ngo test -coverpkg=./... -coverprofile=coverage.out ./...\n",
	})
	cleanViolations, err := AuditGuardrails(clean)
	if err != nil {
		t.Fatalf("AuditGuardrails(clean) error = %v", err)
	}
	if len(cleanViolations) != 0 {
		t.Fatalf("expected 0 violations on clean tree, got %#v", cleanViolations)
	}
}

func TestAuditGuardrailsCoreASTRules(t *testing.T) {
	bad := newPlainDir(t, map[string]string{
		"internal/cli/bad.go": `package cli

import (
	"fmt"
	"os/exec"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func badCmd() *cobra.Command {
	_ = exec.Command("ls")
	_ = tabwriter.NewWriter(nil, 0, 4, 2, ' ', 0)
	return &cobra.Command{
		Use: "bad",
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", "a", "b")
			fmt.Fprintf(cmd.OutOrStdout(), "%-10s %s\n", "a", "b")
			_ = map[string]any{"warnings": []string(nil), "errors": errs}
			return nil
		},
	}
}
`,
		"internal/diagnose/bad.go": `package diagnose

import "reflect"

func diff(before, after struct{ Current map[string]string }) bool {
	return reflect.DeepEqual(before.Current, after.Current)
}
`,
		"internal/tools/sample/adapter.go": `package sample

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
)

type presentBool bool

func (p *presentBool) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	*p = trimmed != "null" && trimmed != ""
	return nil
}

func parse(stdout string) {
	_ = bufio.NewScanner(strings.NewReader(stdout))
}

func run(ctx context.Context, runner interface{ Run(context.Context, string, ...string) struct{ Err error; Stderr string } }, target string) error {
	res := runner.Run(ctx, "tool", "use", target)
	if res.Err != nil {
		if errors.Is(res.Err, context.DeadlineExceeded) || errors.Is(res.Err, context.Canceled) {
			return res.Err
		}
		return fmt.Errorf("failed: %s", strings.TrimSpace(res.Stderr))
	}
	return nil
}
`,
	})

	violations, err := AuditGuardrails(bad)
	if err != nil {
		t.Fatalf("AuditGuardrails(bad) error = %v", err)
	}
	assertRulesPresent(t, violations, map[string]bool{
		"no-raw-os-exec":               true,
		"no-raw-tabwriter":             true,
		"cobra-explicit-args":          true,
		"json-no-nil-slice-literal":    true,
		"no-deepequal-snapshot-diff":   true,
		"no-scanner-on-string":         true,
		"no-raw-stderr-on-err":         true,
		"fatal-exec-err-not-found":     true,
		"no-naive-json-presence-check": true,
		"cli-arg-validation":           true,
	})
}

func TestAuditGuardrailsSafetyAndPortabilityRules(t *testing.T) {
	bad := newPlainDir(t, map[string]string{
		"internal/telemetry/bad.go": `package telemetry

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
)

func badMetrics(raw string) uint64 {
	v, _ := strconv.ParseFloat(raw, 64)
	return uint64(v)
}

func badURL(u *url.URL) string {
	return filepath.Base(u.Path)
}

func capture(err error, client *http.Client, req *http.Request) string {
	resp, e := client.Do(req)
	if e == nil {
		resp.Body.Close()
	}
	return err.Error()
}
`,
		"internal/tools/registry_bad.go": `package tools

import "sync"

func badTool() func() {
	var cached int
	var once sync.Once
	return func() {
		once.Do(func() { cached = 1 })
	}
}
`,
		"internal/cli/reslice.go": `package cli

func filter(items []string) []string {
	out := items[:0]
	return out
}
`,
		"internal/cli/env_test.go": `package cli

import (
	"os"
	"testing"
)

func TestBadEnv(t *testing.T) {
	_ = os.Setenv("FOO", "1")
	_ = "/dev/null"
}
`,
	})

	violations, err := AuditGuardrails(bad)
	if err != nil {
		t.Fatalf("AuditGuardrails(bad) error = %v", err)
	}
	assertRulesPresent(t, violations, map[string]bool{
		"no-lossy-float-to-uint":      true,
		"no-filepath-on-url-path":     true,
		"telemetry-no-raw-error-send": true,
		"telemetry-body-drain":        true,
		"registry-stateless-closures": true,
		"no-inplace-param-reslice":    true,
		"test-no-raw-os-setenv":       true,
		"no-hardcoded-devnull":        true,
	})
}

func TestAuditGuardrailsAcceptsValidPatterns(t *testing.T) {
	good := newPlainDir(t, map[string]string{
		"internal/tools/sample/adapter.go": `package sample

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
)

type presentBool bool

func (p *presentBool) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*p = v != nil
	return nil
}

func run(ctx context.Context, runner execx.Runner, target string) error {
	if err := execx.ValidateRequiredArg("target", target); err != nil {
		return err
	}
	res := runner.Run(ctx, "tool", "use", "--", target)
	if res.Err != nil {
		if execx.IsFatalExecErr(res.Err) {
			return res.Err
		}
		return fmt.Errorf("failed: %s", execx.ErrMessage(res))
	}
	_ = strings.Split(res.Stdout, "\n")
	return nil
}
`,
		"internal/telemetry/good.go": `package telemetry

import (
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
)

func goodMetrics(raw string) uint64 {
	v, _ := strconv.ParseUint(raw, 10, 64)
	return v
}

func goodURL(u *url.URL) string {
	return path.Base(u.Path)
}

func capture(client *http.Client, req *http.Request) {
	resp, err := client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}
`,
		"internal/cli/good_test.go": `package cli

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	_ = os.Unsetenv("ALL_CLI_OFFLINE")
	os.Exit(m.Run())
}

func TestGoodEnv(t *testing.T) {
	t.Setenv("FOO", "1")
	_ = os.DevNull
}
`,
	})

	violations, err := AuditGuardrails(good)
	if err != nil {
		t.Fatalf("AuditGuardrails(good) error = %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations on valid patterns, got %#v", violations)
	}
}

func newPlainDir(t *testing.T, files map[string]string) string {
	t.Helper()

	root := t.TempDir()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q): %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q): %v", full, err)
		}
	}
	return root
}

func assertRulesPresent(t *testing.T, violations []Violation, want map[string]bool) {
	t.Helper()

	got := map[string]bool{}
	for _, v := range violations {
		got[v.Rule] = true
	}
	for rule := range want {
		if !got[rule] {
			t.Errorf("expected violation for rule %q; got violations: %#v", rule, violations)
		}
	}
}
