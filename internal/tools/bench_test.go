package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/tools/wrangler"
)

func buildLargeKubeconfigFixture(b *testing.B, clusters int) string {
	b.Helper()
	dir := b.TempDir()
	path := filepath.Join(dir, "kubeconfig")
	blob := strings.Repeat("A", 4096)

	var sb strings.Builder
	sb.Grow(clusters * 13000)
	sb.WriteString("apiVersion: v1\nkind: Config\ncurrent-context: ")
	fmt.Fprintf(&sb, "ctx-%d\n", clusters-1)
	sb.WriteString("clusters:\n")
	for i := range clusters {
		fmt.Fprintf(&sb, "- name: cluster-%d\n  cluster:\n    server: https://k8s-%d.example.invalid:6443\n    certificate-authority-data: %s\n", i, i, blob)
	}
	sb.WriteString("contexts:\n")
	for i := range clusters {
		fmt.Fprintf(&sb, "- name: ctx-%d\n  context:\n    cluster: cluster-%d\n    user: user-%d\n    namespace: ns-%d\n", i, i, i, i)
	}
	sb.WriteString("users:\n")
	for i := range clusters {
		fmt.Fprintf(&sb, "- name: user-%d\n  user:\n    client-certificate-data: %s\n    client-key-data: %s\n", i, blob, blob)
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	return path
}

func BenchmarkKubectlCredentialStorageLargeKubeconfig(b *testing.B) {
	kubePath := buildLargeKubeconfigFixture(b, 300)
	env := localProbeEnv{
		lookupEnv: func(k string) (string, bool) {
			if k == "KUBECONFIG" {
				return kubePath, true
			}
			return "", false
		},
		userConfigDir: func() (string, error) { return b.TempDir(), nil },
		userHomeDir:   func() (string, error) { return b.TempDir(), nil },
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := kubectlCredentialStorage(env)
		if got == "" {
			b.Fatal("unexpected empty storage kind")
		}
	}
}

func BenchmarkOfflineInspectLargeGHAndGLab(b *testing.B) {
	dir := b.TempDir()
	ghDir := filepath.Join(dir, "gh")
	glabDir := filepath.Join(dir, "glab")
	if err := os.MkdirAll(ghDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(glabDir, 0o755); err != nil {
		b.Fatal(err)
	}

	var ghBuf strings.Builder
	for i := range 200 {
		fmt.Fprintf(&ghBuf, "ghe-%d.example.invalid:\n    user: dev-%d\n    git_protocol: ssh\n    users:\n        dev-%d:\n", i, i, i)
	}
	ghBuf.WriteString("github.com:\n    user: octocat\n    git_protocol: ssh\n    users:\n        octocat:\n")
	if err := os.WriteFile(filepath.Join(ghDir, "hosts.yml"), []byte(ghBuf.String()), 0o600); err != nil {
		b.Fatal(err)
	}

	var glabBuf strings.Builder
	glabBuf.WriteString("host: gitlab.example.invalid\nhosts:\n")
	for i := range 200 {
		fmt.Fprintf(&glabBuf, "  gl-%d.example.invalid:\n    user: alice-%d\n    git_protocol: ssh\n    api_protocol: https\n", i, i)
	}
	glabBuf.WriteString("  gitlab.example.invalid:\n    user: alice\n    git_protocol: ssh\n    api_protocol: https\n")
	if err := os.WriteFile(filepath.Join(glabDir, "config.yml"), []byte(glabBuf.String()), 0o600); err != nil {
		b.Fatal(err)
	}

	// Wire via real env for EvaluateWithOptions offline path.
	b.Setenv("GH_CONFIG_DIR", ghDir)
	b.Setenv("GLAB_CONFIG_DIR", glabDir)
	b.Setenv("GH_TOKEN", "")
	b.Setenv("GITHUB_TOKEN", "")
	b.Setenv("GITLAB_TOKEN", "")

	ghDef, _ := FindByID("gh")
	glabDef, _ := FindByID("glab")
	ghDef.Binary = "go"
	glabDef.Binary = "go"
	ctx := context.Background()
	runner := execx.RunnerFunc(func(context.Context, string, ...string) execx.CmdResult {
		b.Fatal("offline bench must not invoke runner")
		return execx.CmdResult{}
	})

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s1 := EvaluateWithOptions(ctx, ghDef, runner, EvalOptions{Offline: true})
		s2 := EvaluateWithOptions(ctx, glabDef, runner, EvalOptions{Offline: true})
		if !s1.Configured || !s2.Configured {
			b.Fatalf("expected configured gh=%v glab=%v", s1.Configured, s2.Configured)
		}
	}
}

func BenchmarkOfflineInspectLargeDockerConfig(b *testing.B) {
	dir := b.TempDir()
	auths := make(map[string]map[string]string, 300)
	for i := range 300 {
		auths[fmt.Sprintf("registry-%d.example.invalid", i)] = map[string]string{"auth": fmt.Sprintf("placeholder-%d", i)}
	}
	raw, err := json.Marshal(map[string]any{"auths": auths})
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		b.Fatal(err)
	}
	env := localProbeEnv{
		lookupEnv: func(k string) (string, bool) {
			if k == "DOCKER_CONFIG" {
				return dir, true
			}
			return "", false
		},
		userConfigDir: func() (string, error) { return dir, nil },
		userHomeDir:   func() (string, error) { return dir, nil },
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if got := dockerCredentialStorage(env); got == "" {
			b.Fatal("unexpected empty storage kind")
		}
	}
}

func BenchmarkEvaluateMultiCmdSimulatedLatency(b *testing.B) {
	const delay = 5 * time.Millisecond
	runner := execx.RunnerFunc(func(_ context.Context, name string, args ...string) execx.CmdResult {
		time.Sleep(delay)
		key := name + " " + strings.Join(args, " ")
		switch key {
		case "kubectl config get-contexts -o name":
			return execx.CmdResult{Stdout: "prod\nstaging\n"}
		case "kubectl config current-context":
			return execx.CmdResult{Stdout: "prod\n"}
		case `kubectl config view --minify --output jsonpath={..namespace}{"\n"}`:
			return execx.CmdResult{Stdout: "payments\n"}
		case "k9s info":
			return execx.CmdResult{Stdout: "Config: /tmp/k9s.yaml\n"}
		case "aws configure list-profiles":
			return execx.CmdResult{Stdout: "default\n"}
		case "aws configure get region --profile default":
			return execx.CmdResult{Stdout: "us-east-1\n"}
		case "aws configure get output --profile default":
			return execx.CmdResult{Stdout: "json\n"}
		case "glab auth status --all", "glab auth status":
			return execx.CmdResult{Stdout: "gitlab.example.invalid\n  Logged in to gitlab.example.invalid as alice\n  Token found: ****\n"}
		case "glab config get host":
			return execx.CmdResult{Stdout: "gitlab.example.invalid\n"}
		case "docker context ls --format {{json .}}":
			return execx.CmdResult{Stdout: `{"Current":true,"Name":"default","Description":"","Error":""}` + "\n"}
		case "docker context show":
			return execx.CmdResult{Stdout: "default\n"}
		default:
			return execx.CmdResult{}
		}
	})

	b.Setenv("KUBECONFIG", filepath.Join(b.TempDir(), "missing-kubeconfig"))
	b.Setenv("AWS_PROFILE", "default")
	b.Setenv("AWS_REGION", "")
	b.Setenv("AWS_DEFAULT_REGION", "")
	b.Setenv("AWS_DEFAULT_OUTPUT", "")

	for _, id := range []string{"kubectl", "aws", "glab", "docker", "k9s"} {
		def, ok := FindByID(id)
		if !ok {
			b.Fatalf("missing %s", id)
		}
		def.Binary = "go"
		b.Run(id, func(b *testing.B) {
			ctx := context.Background()
			b.ResetTimer()
			for range b.N {
				_ = Evaluate(ctx, def, runner)
			}
		})
	}
}

func BenchmarkWranglerLoggedOut(b *testing.B) {
	const delay = 5 * time.Millisecond
	runner := execx.RunnerFunc(func(_ context.Context, _ string, _ ...string) execx.CmdResult {
		time.Sleep(delay)
		return execx.CmdResult{
			ExitCode: 1,
			Err:      errors.New("exit status 1"),
			Stderr:   "You are not logged in",
		}
	})
	adapter := wrangler.New(runner)
	ctx := context.Background()
	b.ResetTimer()
	for range b.N {
		w, _, _, err := adapter.Whoami(ctx)
		if err != nil || w.LoggedIn {
			b.Fatalf("unexpected whoami: %+v err=%v", w, err)
		}
	}
}
