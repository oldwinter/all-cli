package tools

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

type staticRunner struct {
	stdout string
	calls  int
}

func (r *staticRunner) Run(_ context.Context, _ string, _ ...string) execx.CmdResult {
	r.calls++
	return execx.CmdResult{Stdout: r.stdout}
}

func TestGHCredentialStorageOnlineAndOffline(t *testing.T) {
	t.Parallel()

	emptyEnv := testProbeEnv(t, nil, t.TempDir(), t.TempDir())

	t.Run("online keyring tokenSource", func(t *testing.T) {
		t.Parallel()
		r := &staticRunner{stdout: `{"hosts":{"github.com":[{"login":"alice","active":true,"state":"success","tokenSource":"keyring"}]}}`}
		got := ghCredentialStorage(context.Background(), r, false, emptyEnv)
		if got != model.CredentialStorageKeychain {
			t.Fatalf("got %q, want keychain", got)
		}
	})

	t.Run("online GH_TOKEN tokenSource", func(t *testing.T) {
		t.Parallel()
		r := &staticRunner{stdout: `{"hosts":{"github.com":[{"login":"alice","active":true,"state":"success","tokenSource":"GH_TOKEN"}]}}`}
		got := ghCredentialStorage(context.Background(), r, false, emptyEnv)
		if got != model.CredentialStorageEnv {
			t.Fatalf("got %q, want env", got)
		}
	})

	t.Run("online hosts.yml tokenSource", func(t *testing.T) {
		t.Parallel()
		r := &staticRunner{stdout: `{"hosts":{"github.com":[{"login":"alice","active":true,"state":"success","tokenSource":"/Users/a/.config/gh/hosts.yml"}]}}`}
		got := ghCredentialStorage(context.Background(), r, false, emptyEnv)
		if got != model.CredentialStorageFile {
			t.Fatalf("got %q, want file", got)
		}
	})

	t.Run("offline hosts.yml with oauth_token returns file without running gh", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "hosts.yml"), "github.com:\n  user: alice\n  oauth_token: gho_secret\n")
		env := testProbeEnv(t, map[string]string{"GH_CONFIG_DIR": dir}, dir, dir)
		r := &staticRunner{}
		got := ghCredentialStorage(context.Background(), r, true, env)
		if got != model.CredentialStorageFile || r.calls != 0 {
			t.Fatalf("got %q calls=%d; want file, 0", got, r.calls)
		}
	})

	t.Run("offline hosts.yml without oauth_token infers keychain", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "hosts.yml"), "github.com:\n  user: alice\n  git_protocol: ssh\n")
		env := testProbeEnv(t, map[string]string{"GH_CONFIG_DIR": dir}, dir, dir)
		got := ghCredentialStorage(context.Background(), nil, true, env)
		if got != model.CredentialStorageKeychain {
			t.Fatalf("got %q, want keychain", got)
		}
	})

	t.Run("offline env token returns env", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, map[string]string{"GITHUB_TOKEN": "ghp_x"}, dir, dir)
		got := ghCredentialStorage(context.Background(), nil, true, env)
		if got != model.CredentialStorageEnv {
			t.Fatalf("got %q, want env", got)
		}
	})

	t.Run("offline hosts.yml with null or comment oauth_token infers keychain", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "hosts.yml"), "github.com:\n  user: alice\n  oauth_token: # stored in keyring\n")
		env := testProbeEnv(t, map[string]string{"GH_CONFIG_DIR": dir}, dir, dir)
		if got := ghCredentialStorage(context.Background(), nil, true, env); got != model.CredentialStorageKeychain {
			t.Fatalf("comment oauth_token got %q, want keychain", got)
		}
		writeTestFile(t, filepath.Join(dir, "hosts.yml"), "github.com:\n  user: alice\n  oauth_token: null\n")
		if got := ghCredentialStorage(context.Background(), nil, true, env); got != model.CredentialStorageKeychain {
			t.Fatalf("null oauth_token got %q, want keychain", got)
		}
	})

	t.Run("offline enterprise env token returns env", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, map[string]string{"GH_ENTERPRISE_TOKEN": "ghp_ent"}, dir, dir)
		if got := ghCredentialStorage(context.Background(), nil, true, env); got != model.CredentialStorageEnv {
			t.Fatalf("got %q, want env", got)
		}
	})
}

func TestDockerCredentialStorage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    model.CredentialStorageKind
	}{
		{name: "osxkeychain credsStore", content: `{"credsStore":"osxkeychain","auths":{"https://index.docker.io/v1/":{}}}`, want: model.CredentialStorageKeychain},
		{name: "desktop credsStore", content: `{"credsStore":"desktop"}`, want: model.CredentialStorageKeychain},
		{name: "credHelpers wincred", content: `{"credHelpers":{"ghcr.io":"wincred"}}`, want: model.CredentialStorageKeychain},
		{name: "file auths only", content: `{"auths":{"https://index.docker.io/v1/":{"auth":"dXNlcjpwYXNz"}}}`, want: model.CredentialStorageFile},
		{name: "file identitytoken auths", content: `{"auths":{"https://index.docker.io/v1/":{"identitytoken":"tok"}}}`, want: model.CredentialStorageFile},
		{name: "empty auths placeholder", content: `{"auths":{"https://index.docker.io/v1/":{}}}`, want: model.CredentialStorageUnknown},
		{name: "blank auth value", content: `{"auths":{"https://index.docker.io/v1/":{"auth":"   "}}}`, want: model.CredentialStorageUnknown},
		{name: "empty config", content: `{}`, want: model.CredentialStorageUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "config.json"), tt.content)
			env := testProbeEnv(t, map[string]string{"DOCKER_CONFIG": dir}, dir, dir)
			if got := dockerCredentialStorage(env); got != tt.want {
				t.Fatalf("dockerCredentialStorage() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAWSCredentialStorage(t *testing.T) {
	t.Parallel()

	t.Run("env keys win", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, map[string]string{"AWS_ACCESS_KEY_ID": "AKIAEXAMPLE"}, dir, dir)
		if got := awsCredentialStorage(env); got != model.CredentialStorageEnv {
			t.Fatalf("got %q, want env", got)
		}
	})

	t.Run("credentials file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, ".aws", "credentials"), "[default]\n")
		env := testProbeEnv(t, nil, dir, dir)
		if got := awsCredentialStorage(env); got != model.CredentialStorageFile {
			t.Fatalf("got %q, want file", got)
		}
	})

	t.Run("profile env without files", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, map[string]string{"AWS_PROFILE": "dev"}, dir, dir)
		if got := awsCredentialStorage(env); got != model.CredentialStorageEnv {
			t.Fatalf("got %q, want env", got)
		}
	})

	t.Run("none returns unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		env := testProbeEnv(t, nil, dir, dir)
		if got := awsCredentialStorage(env); got != model.CredentialStorageUnknown {
			t.Fatalf("got %q, want unknown", got)
		}
	})
}

func TestGLabAndArgoCDCredentialStorage(t *testing.T) {
	t.Parallel()

	t.Run("glab env vs file vs unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got := glabCredentialStorage(testProbeEnv(t, map[string]string{"GITLAB_TOKEN": "x"}, dir, dir)); got != model.CredentialStorageEnv {
			t.Fatalf("glab env = %q", got)
		}
		// Empty or host-only config.yml without token must not misreport file.
		writeTestFile(t, filepath.Join(dir, "config.yml"), "host: gitlab.com\nhosts:\n  gitlab.com:\n    git_protocol: ssh\n    token: # keyring\n")
		if got := glabCredentialStorage(testProbeEnv(t, map[string]string{"GLAB_CONFIG_DIR": dir}, dir, dir)); got != model.CredentialStorageUnknown {
			t.Fatalf("glab comment token config.yml = %q, want unknown", got)
		}
		writeTestFile(t, filepath.Join(dir, "config.yml"), "host: gitlab.com\nhosts:\n  gitlab.com:\n    user: alice\n    token: null\n")
		if got := glabCredentialStorage(testProbeEnv(t, map[string]string{"GLAB_CONFIG_DIR": dir}, dir, dir)); got != model.CredentialStorageUnknown {
			t.Fatalf("glab null token config.yml = %q, want unknown", got)
		}
		writeTestFile(t, filepath.Join(dir, "config.yml"), "host: gitlab.com\nhosts:\n  gitlab.com:\n    user: alice\n    token: 'glpat-secret#1'\n")
		if got := glabCredentialStorage(testProbeEnv(t, map[string]string{"GLAB_CONFIG_DIR": dir}, dir, dir)); got != model.CredentialStorageFile {
			t.Fatalf("glab file = %q, want file", got)
		}
		if got := glabCredentialStorage(testProbeEnv(t, nil, t.TempDir(), t.TempDir())); got != model.CredentialStorageUnknown {
			t.Fatalf("glab unknown = %q", got)
		}
	})

	t.Run("argocd env vs file vs unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got := argocdCredentialStorage(testProbeEnv(t, map[string]string{"ARGOCD_AUTH_TOKEN": "x"}, dir, dir)); got != model.CredentialStorageEnv {
			t.Fatalf("argocd env = %q", got)
		}
		writeTestFile(t, filepath.Join(dir, ".config", "argocd", "config"), "contexts: []\n")
		if got := argocdCredentialStorage(testProbeEnv(t, nil, dir, dir)); got != model.CredentialStorageFile {
			t.Fatalf("argocd file = %q", got)
		}
		if got := argocdCredentialStorage(testProbeEnv(t, nil, t.TempDir(), t.TempDir())); got != model.CredentialStorageUnknown {
			t.Fatalf("argocd unknown = %q", got)
		}
	})
}

func TestKargoAliyunAndCloudCredentialStorage(t *testing.T) {
	t.Parallel()

	t.Run("kargo file vs unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfg := filepath.Join(dir, "config.yaml")
		writeTestFile(t, cfg, "apiAddress: https://kargo.local\n")
		if got := kargoCredentialStorage(testProbeEnv(t, map[string]string{"KARGO_CONFIG": cfg}, dir, dir)); got != model.CredentialStorageFile {
			t.Fatalf("kargo file = %q", got)
		}
		if got := kargoCredentialStorage(testProbeEnv(t, nil, t.TempDir(), t.TempDir())); got != model.CredentialStorageUnknown {
			t.Fatalf("kargo unknown = %q", got)
		}
	})

	t.Run("aliyun env vs file vs unknown", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got := aliyunCredentialStorage(testProbeEnv(t, map[string]string{"ALIBABA_CLOUD_ACCESS_KEY_ID": "x"}, dir, dir)); got != model.CredentialStorageEnv {
			t.Fatalf("aliyun env = %q", got)
		}
		writeTestFile(t, filepath.Join(dir, ".aliyun", "config.json"), `{}`)
		if got := aliyunCredentialStorage(testProbeEnv(t, nil, dir, dir)); got != model.CredentialStorageFile {
			t.Fatalf("aliyun file = %q", got)
		}
		if got := aliyunCredentialStorage(testProbeEnv(t, nil, t.TempDir(), t.TempDir())); got != model.CredentialStorageUnknown {
			t.Fatalf("aliyun unknown = %q", got)
		}
	})

	t.Run("auth-free tool omits credential_storage", func(t *testing.T) {
		t.Parallel()
		def, ok := FindByID("fd")
		if !ok {
			t.Fatal("fd missing")
		}
		def.Binary = "go"
		summary := Evaluate(context.Background(), def, execx.DefaultRunner{})
		if summary.CredentialStorage != "" {
			t.Fatalf("fd CredentialStorage = %q, want empty", summary.CredentialStorage)
		}
	})
}

func TestCloudPlatformsCredentialStorage(t *testing.T) {
	t.Parallel()

	empty := testProbeEnv(t, nil, t.TempDir(), t.TempDir())
	cases := []struct {
		name   string
		envKey string
		fn     func(localProbeEnv) model.CredentialStorageKind
	}{
		{name: "wrangler", envKey: "CLOUDFLARE_API_TOKEN", fn: wranglerCredentialStorage},
		{name: "vercel", envKey: "VERCEL_TOKEN", fn: vercelCredentialStorage},
		{name: "railway", envKey: "RAILWAY_TOKEN", fn: railwayCredentialStorage},
		{name: "netlify", envKey: "NETLIFY_AUTH_TOKEN", fn: netlifyCredentialStorage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			envWithToken := testProbeEnv(t, map[string]string{tc.envKey: "x"}, t.TempDir(), t.TempDir())
			if got := tc.fn(envWithToken); got != model.CredentialStorageEnv {
				t.Fatalf("%s env = %q, want env", tc.name, got)
			}
			if got := tc.fn(empty); got != model.CredentialStorageUnknown {
				t.Fatalf("%s unknown = %q, want unknown", tc.name, got)
			}
		})
	}
}

func TestKubectlCredentialStorage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		config string
		want   model.CredentialStorageKind
	}{
		{
			name: "exec credential helper reports keychain",
			config: `current-context: prod
contexts:
  - name: prod
    context: { user: prod-user }
users:
  - name: prod-user
    user:
      exec:
        command: aws
`,
			want: model.CredentialStorageKeychain,
		},
		{
			name: "inline token reports file",
			config: `current-context: dev
contexts:
  - name: dev
    context: { user: dev-user }
users:
  - name: dev-user
    user:
      token: SECRET_TOKEN
`,
			want: model.CredentialStorageFile,
		},
		{
			name: "client cert and key data report file",
			config: `current-context: kind
contexts:
  - name: kind
    context: { user: kind-user }
users:
  - name: kind-user
    user:
      client-certificate-data: CERT_DATA
      client-key-data: KEY_DATA
`,
			want: model.CredentialStorageFile,
		},
		{
			name: "auth-provider with access-token reports file",
			config: `current-context: gke
contexts:
  - name: gke
    context: { user: gke-user }
users:
  - name: gke-user
    user:
      auth-provider:
        name: gcp
        config:
          access-token: ACCESS_SECRET
`,
			want: model.CredentialStorageFile,
		},
		{
			name: "auth-provider without inline token reports unknown",
			config: `current-context: gke
contexts:
  - name: gke
    context: { user: gke-user }
users:
  - name: gke-user
    user:
      auth-provider:
        name: gcp
        config:
          cmd-path: /usr/bin/gcloud
`,
			want: model.CredentialStorageUnknown,
		},
		{
			name: "unset current-context does not guess from inactive user",
			config: `contexts:
  - name: dev
    context: { user: dev-user }
users:
  - name: dev-user
    user:
      token: SECRET_TOKEN
`,
			want: model.CredentialStorageUnknown,
		},
		{
			name: "missing target user reports unknown",
			config: `current-context: dev
contexts:
  - name: dev
    context: { user: missing-user }
users: []
`,
			want: model.CredentialStorageUnknown,
		},
		{
			name: "blank exec command and null token report unknown",
			config: `current-context: dev
contexts:
  - name: dev
    context: { user: dev-user }
users:
  - name: dev-user
    user:
      exec:
        command: "   "
      token: null
      password: false
`,
			want: model.CredentialStorageUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cfg := filepath.Join(dir, ".kube", "config")
			writeTestFile(t, cfg, tt.config)
			env := testProbeEnv(t, nil, dir, dir)
			if got := kubectlCredentialStorage(env); got != tt.want {
				t.Fatalf("kubectlCredentialStorage() = %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("merges multi-file KUBECONFIG and skips invalid YAML", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		badFile := filepath.Join(dir, "bad.yaml")
		ctxFile := filepath.Join(dir, "ctx.yaml")
		userFile := filepath.Join(dir, "user.yaml")
		writeTestFile(t, badFile, "current-context: [unclosed")
		writeTestFile(t, ctxFile, `current-context: prod
contexts:
  - name: prod
    context: { user: prod-user }
`)
		writeTestFile(t, userFile, `users:
  - name: prod-user
    user:
      exec:
        command: gke-gcloud-auth-plugin
`)
		kubeconfig := badFile + string(filepath.ListSeparator) + ctxFile + string(filepath.ListSeparator) + userFile
		env := testProbeEnv(t, map[string]string{"KUBECONFIG": kubeconfig}, dir, dir)
		if got := kubectlCredentialStorage(env); got != model.CredentialStorageKeychain {
			t.Fatalf("merged KUBECONFIG got %q, want keychain", got)
		}
	})

	t.Run("KUBECONFIG first file wins on colliding context name", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		firstFile := filepath.Join(dir, "first.yaml")
		secondFile := filepath.Join(dir, "second.yaml")
		writeTestFile(t, firstFile, `current-context: shared
contexts:
  - name: shared
    context: { user: exec-user }
users:
  - name: exec-user
    user:
      exec:
        command: aws-iam-authenticator
`)
		writeTestFile(t, secondFile, `contexts:
  - name: shared
    context: { user: file-user }
users:
  - name: file-user
    user:
      token: PLAINTEXT_FALLBACK
`)
		kubeconfig := firstFile + string(filepath.ListSeparator) + secondFile
		env := testProbeEnv(t, map[string]string{"KUBECONFIG": kubeconfig}, dir, dir)
		if got := kubectlCredentialStorage(env); got != model.CredentialStorageKeychain {
			t.Fatalf("colliding KUBECONFIG got %q, want keychain from first file", got)
		}
	})
}

func TestKubectlRegistryCredentialStorageOffline(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "kubeconfig")
	writeTestFile(t, cfg, `current-context: dev
contexts:
  - name: dev
    context: { user: dev-user }
users:
  - name: dev-user
    user:
      token: SECRET
`)
	t.Setenv("KUBECONFIG", cfg)
	def, ok := FindByID("kubectl")
	if !ok {
		t.Fatal("kubectl missing from registry")
	}
	if def.CredentialStorage == nil {
		t.Fatal("kubectl missing CredentialStorage callback")
	}
	def.Binary = "go"
	runner := &staticRunner{}
	got := def.CredentialStorage(context.Background(), runner, true, true)
	if got != model.CredentialStorageFile || runner.calls != 0 {
		t.Fatalf("got %q calls=%d; want file, 0", got, runner.calls)
	}
}
