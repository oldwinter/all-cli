package tools

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
	"gopkg.in/yaml.v3"
)

func TestParseKubeconfigMetaFastMatchesYAMLUnmarshal(t *testing.T) {
	t.Parallel()

	longBlob := strings.Repeat("B", 40000) // > 32 KiB line inside skipped clusters block
	tests := []struct {
		name         string
		raw          string
		wantFastPath bool
	}{
		{
			name: "block yaml with clusters, contexts, and exec/file users",
			raw: `---
apiVersion: v1
kind: Config
current-context: prod # active
clusters:
- name: prod-cluster
  cluster:
    server: https://k8s.example.invalid:6443
    certificate-authority-data: ` + longBlob + `
contexts:
- context:
    cluster: prod-cluster
    user: "prod-user" # quoted
    namespace: payments
  name: prod
- name: staging
  context: { cluster: stg, user: stg-user }
users:
- name: prod-user
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      args:
      - eks
      - get-token
      command: aws
- name: stg-user
  user:
    client-certificate-data: AAAA
    client-key-data: BBBB
    token: null
    password: false
- name: gke-user
  user:
    auth-provider:
      name: gcp
      config:
        access-token: 'placeholder-val'
        cmd-path: /usr/bin/gcloud
`,
			wantFastPath: true,
		},
		{
			name: "all file credential and auth-provider keys with CRLF and quoted keys",
			raw: "current-context: \"ctx-all\"\r\n" +
				"contexts:\r\n" +
				"  - name: 'ctx-all'\r\n" +
				"    context:\r\n" +
				"      user: u-all\r\n" +
				"users:\r\n" +
				"  - name: u-all\r\n" +
				"    user:\r\n" +
				"      \"token\": val1\r\n" +
				"      tokenFile: /tmp/tok\r\n" +
				"      client-certificate: /tmp/cert\r\n" +
				"      client-key: /tmp/key\r\n" +
				"      password: val2\r\n" +
				"      auth-provider:\r\n" +
				"        name: oidc\r\n" +
				"        config:\r\n" +
				"          id-token: val3\r\n" +
				"          refresh-token: val4\r\n" +
				"          client-secret: val5\r\n",
			wantFastPath: true,
		},
		{
			name:         "empty lists and null values",
			raw:          "current-context: ~\ncontexts: []\nusers: null\n",
			wantFastPath: true,
		},
		{
			name:         "empty user and auth-provider maps",
			raw:          "current-context: dev\ncontexts:\n  - name: dev\n    context: {}\nusers:\n  - name: u1\n    user: {}\n  - name: u2\n    user:\n      exec: {}\n      auth-provider:\n        config: {}\n",
			wantFastPath: true,
		},
		{
			name:         "json kubeconfig falls back to yaml",
			raw:          `{"current-context":"dev","contexts":[{"name":"dev","context":{"user":"u1"}}],"users":[{"name":"u1","user":{"token":"abc"}}]}`,
			wantFastPath: false,
		},
		{
			name:         "yaml anchor falls back to yaml",
			raw:          "current-context: &ctx dev\ncontexts:\n  - name: *ctx\n    context:\n      user: u1\n",
			wantFastPath: false,
		},
		{
			name:         "escaped double quote falls back to yaml",
			raw:          "current-context: \"dev\\nprod\"\n",
			wantFastPath: false,
		},
		{
			name:         "unclosed quote falls back to yaml",
			raw:          "current-context: \"dev\n",
			wantFastPath: false,
		},
		{
			name:         "nested flow context falls back to yaml",
			raw:          "contexts:\n  - name: dev\n    context: { user: { nested: 1 } }\n",
			wantFastPath: false,
		},
		{
			name:         "malformed bracket falls back to yaml",
			raw:          "current-context: [unclosed\n",
			wantFastPath: false,
		},
		{
			name:         "yaml directive falls back to yaml",
			raw:          "%YAML 1.2\ncurrent-context: dev\n",
			wantFastPath: false,
		},
		{
			name:         "multi-document separator falls back to yaml",
			raw:          "current-context: dev\n---\ncurrent-context: prod\n",
			wantFastPath: false,
		},
		{
			name:         "long line outside skipped section falls back to yaml",
			raw:          "current-context: dev\nusers:\n  - name: u1\n    user:\n      token: " + longBlob + "\n",
			wantFastPath: false,
		},
		{
			name:         "merge key and invalid root/context/user structures fall back cleanly",
			raw:          "contexts:\n  <<: *base\n",
			wantFastPath: false,
		},
		{
			name:         "mismatched context sequence indent falls back",
			raw:          "contexts:\n  - name: a\n    - name: b\n",
			wantFastPath: false,
		},
		{
			name:         "orphan context kv before sequence item falls back",
			raw:          "contexts:\n  name: a\n",
			wantFastPath: false,
		},
		{
			name:         "orphan user kv before sequence item falls back",
			raw:          "users:\n  name: u1\n",
			wantFastPath: false,
		},
		{
			name:         "trailing garbage after quoted scalar falls back",
			raw:          "current-context: \"dev\" extra\n",
			wantFastPath: false,
		},
		{
			name:         "invalid flow mapping entry falls back",
			raw:          "contexts:\n  - name: dev\n    context: { broken }\n",
			wantFastPath: false,
		},
		{
			name:         "non-empty scalar for contexts list falls back",
			raw:          "contexts: invalid\n",
			wantFastPath: false,
		},
		{
			name: "user block before name and unwinding auth-provider config back to user",
			raw: "current-context: rev\ncontexts:\n  - name: rev\n    context:\n      user: rev-user\nusers:\n  - user:\n      auth-provider:\n        name: oidc\n        config:\n          access-token: tok-a\n        other: ignored\n      exec:\n        command: aws\n      token: tok-b\n    name: rev-user\n",
			wantFastPath: true,
		},
		{
			name:         "empty item dashes and comments",
			raw:          "contexts:\n  -\n    name: dev\n    context: null\nusers:\n  -\n    name: u1\n    user: null\n",
			wantFastPath: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fastCfg, ok := parseKubeconfigMetaFast([]byte(tt.raw))
			if ok != tt.wantFastPath {
				t.Fatalf("parseKubeconfigMetaFast ok = %v, want %v", ok, tt.wantFastPath)
			}
			if !ok {
				return
			}

			var yamlCfg kubeconfigMeta
			if err := yaml.Unmarshal([]byte(tt.raw), &yamlCfg); err != nil {
				t.Fatalf("yaml.Unmarshal error = %v", err)
			}
			if !reflect.DeepEqual(normalizeKubeMetaForTest(fastCfg), normalizeKubeMetaForTest(yamlCfg)) {
				t.Fatalf("fast parser mismatch:\ngot:  %#v\nwant: %#v", fastCfg, yamlCfg)
			}
		})
	}
}

func normalizeKubeMetaForTest(cfg kubeconfigMeta) kubeconfigMeta {
	if len(cfg.Contexts) == 0 {
		cfg.Contexts = nil
	}
	if len(cfg.Users) == 0 {
		cfg.Users = nil
	}
	for i := range cfg.Users {
		if cfg.Users[i].User.Exec != nil && !bool(cfg.Users[i].User.Exec.Command) {
			cfg.Users[i].User.Exec = nil
		}
		if cfg.Users[i].User.AuthProvider != nil {
			ac := cfg.Users[i].User.AuthProvider.Config
			if !bool(ac.AccessToken || ac.IDToken || ac.RefreshToken || ac.ClientSecret) {
				cfg.Users[i].User.AuthProvider = nil
			}
		}
	}
	return cfg
}

func TestLoadKubeconfigMetaSkipsRemainingFilesOnceResolved(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	first := filepath.Join(dir, "first.yaml")
	second := filepath.Join(dir, "second.yaml")
	writeTestFile(t, first, `current-context: prod
contexts:
  - name: prod
    context:
      user: prod-user
users:
  - name: prod-user
    user:
      exec:
        command: aws
`)
	writeTestFile(t, second, `current-context: fallback
contexts:
  - name: fallback
    context:
      user: fallback-user
users:
  - name: fallback-user
    user:
      token: dummy-val
`)

	env := testProbeEnv(t, map[string]string{
		"KUBECONFIG": first + string(filepath.ListSeparator) + second,
	}, dir, dir)
	if got := kubectlCredentialStorage(env); got != model.CredentialStorageKeychain {
		t.Fatalf("got %q, want keychain", got)
	}
}

func TestWithBatchContextSharesCommandsAcrossTools(t *testing.T) {
	t.Parallel()

	kubeDef, ok := FindByID("kubectl")
	if !ok {
		t.Fatal("kubectl missing")
	}
	k9sDef, ok := FindByID("k9s")
	if !ok {
		t.Fatal("k9s missing")
	}
	kubeDef.Binary = "go"
	k9sDef.Binary = "go"

	var mu sync.Mutex
	counts := map[string]int{}
	runner := execx.RunnerFunc(func(_ context.Context, name string, args ...string) execx.CmdResult {
		key := name + " " + strings.Join(args, " ")
		mu.Lock()
		counts[key]++
		mu.Unlock()
		switch key {
		case "kubectl config get-contexts -o name":
			return execx.CmdResult{Stdout: "prod\n"}
		case "kubectl config current-context":
			return execx.CmdResult{Stdout: "prod\n"}
		case `kubectl config view --minify --output jsonpath={..namespace}{"\n"}`:
			return execx.CmdResult{Stdout: "payments\n"}
		case "k9s info":
			return execx.CmdResult{Stdout: "Config: /tmp/k9s.yaml\n"}
		default:
			return execx.CmdResult{}
		}
	})

	batchCtx := WithBatchContext(context.Background())
	timed := execx.TimeoutRunner{Runner: runner, Timeout: 5 * time.Second}

	var wg sync.WaitGroup
	var kubeSummary, k9sSummary model.ToolSummary
	wg.Add(2)
	go func() {
		defer wg.Done()
		kubeSummary = EvaluateWithOptions(batchCtx, kubeDef, timed, EvalOptions{})
	}()
	go func() {
		defer wg.Done()
		k9sSummary = EvaluateWithOptions(batchCtx, k9sDef, timed, EvalOptions{})
	}()
	wg.Wait()

	if kubeSummary.Current["context"] != "prod" || k9sSummary.Current["context"] != "prod" {
		t.Fatalf("unexpected contexts: kubectl=%#v k9s=%#v", kubeSummary.Current, k9sSummary.Current)
	}
	if k9sSummary.Current["config"] != "/tmp/k9s.yaml" {
		t.Fatalf("unexpected k9s config: %#v", k9sSummary.Current)
	}
	for cmd, n := range counts {
		if n != 1 {
			t.Errorf("command %q executed %d times in shared batch, want 1", cmd, n)
		}
	}
}
