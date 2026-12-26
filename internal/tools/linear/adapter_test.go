package linear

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

func TestAdapterParsesWhoamiTextAndMergesLocalTeam(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	linearToml := filepath.Join(dir, "linear.toml")
	if err := os.WriteFile(linearToml, []byte("team = \"ENG\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"linear auth whoami": {
				Stdout: "Workspace: acme\nOrganization: Acme Corp\nUser: Alice\nEmail: alice@acme.dev\n",
			},
		},
	}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return []string{linearToml}, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}

	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["workspace"] != "acme" || cur["organization"] != "Acme Corp" || cur["team"] != "ENG" || cur["user"] != "Alice" || cur["email"] != "alice@acme.dev" {
		t.Fatalf("unexpected current: %#v", cur)
	}
}

func TestAdapterParsesWhoamiJSON(t *testing.T) {
	t.Parallel()

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"linear auth whoami": {
				Stdout: `{"workspace":"demo","organization":"Demo Org","viewer":{"name":"Bob","email":"bob@demo.dev"}}`,
			},
		},
	}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return nil, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
	}

	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["workspace"] != "demo" || cur["organization"] != "Demo Org" || cur["user"] != "Bob" || cur["email"] != "bob@demo.dev" {
		t.Fatalf("unexpected current: %#v", cur)
	}
}

func TestAdapterCredentialsTomlNeverLeaksAPIKeyAndSupportsOffline(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	credsPath := filepath.Join(dir, "credentials.toml")
	content := `# schpet/linear-cli credentials
default = "acme"
acme = "lin_api_SUPER_SECRET_KEY_12345"
other = "lin_api_ANOTHER_SECRET_67890"
`
	if err := os.WriteFile(credsPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return []string{credsPath}, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
	}

	state, warnings, errs := a.OfflineConfigured()
	if state != model.ConfiguredYes || len(errs) != 0 {
		t.Fatalf("OfflineConfigured() = %q, %v, %v", state, warnings, errs)
	}
	if len(warnings) != 1 || warnings[0] != OfflineSkippedWarning {
		t.Fatalf("warnings = %#v", warnings)
	}

	cur, warnings, errs := a.OfflineCurrent()
	if len(errs) != 0 || len(warnings) != 1 {
		t.Fatalf("OfflineCurrent() warnings=%v errs=%v", warnings, errs)
	}
	if cur["workspace"] != "acme" || cur["config_path"] != credsPath {
		t.Fatalf("OfflineCurrent() = %#v", cur)
	}
	for k, v := range cur {
		if strings.Contains(k, "lin_api_") || strings.Contains(v, "lin_api_") {
			t.Fatalf("API key leaked into current: %s=%s", k, v)
		}
	}
	if runner.calls != 0 {
		t.Fatalf("offline mode called runner %d times, want 0", runner.calls)
	}
	if got := a.CredentialStorage(); got != model.CredentialStorageFile {
		t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageFile)
	}
}

func TestAdapterJSONConfigAndEnvToken(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"workspace":"json-ws","team":"CORE","api_key":"lin_api_SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{
		runner:           &fakeRunner{},
		configCandidates: func() ([]string, error) { return []string{cfgPath}, nil },
		lookupEnv: func(key string) (string, bool) {
			if key == "LINEAR_API_KEY" {
				return "lin_api_ENV_SECRET", true
			}
			return "", false
		},
	}

	if got := a.CredentialStorage(); got != model.CredentialStorageEnv {
		t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageEnv)
	}
	cur, _, _ := a.OfflineCurrent()
	if cur["workspace"] != "json-ws" || cur["team"] != "CORE" {
		t.Fatalf("OfflineCurrent() = %#v", cur)
	}
	for _, v := range cur {
		if strings.Contains(v, "SECRET") {
			t.Fatalf("secret leaked: %#v", cur)
		}
	}
}

func TestAdapterUnauthenticatedAndOfflineUnknown(t *testing.T) {
	t.Parallel()

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"linear auth whoami": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "Not logged in. Run `linear auth login`.",
			},
		},
	}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return nil, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
	}

	ok, _, errs, err := a.Configured(context.Background())
	if err != nil || ok || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v; want false, nil, nil", ok, errs, err)
	}

	state, warnings, _ := a.OfflineConfigured()
	if state != model.ConfiguredUnknown || len(warnings) != 1 {
		t.Fatalf("OfflineConfigured() = %q, %#v; want unknown + warning", state, warnings)
	}
	if got := a.CredentialStorage(); got != model.CredentialStorageUnknown {
		t.Fatalf("CredentialStorage() = %q, want unknown", got)
	}
}

func TestAdapterPropagatesContextTimeout(t *testing.T) {
	t.Parallel()

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"linear auth whoami": {
				ExitCode: 1,
				Err:      context.DeadlineExceeded,
			},
		},
	}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return nil, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
	}

	_, _, _, err := a.Configured(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
}
