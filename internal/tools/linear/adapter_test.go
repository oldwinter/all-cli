package linear

import (
	"context"
	"encoding/json"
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

// TestCredentialsTomlCollidingKeysNeverLeakAPIKey is the P0-1 regression test:
// workspace slugs named "org", "team", "workspace", "user", or "email" in
// credentials.toml must never copy their lin_api_* values into Current,
// OfflineCurrent, or serialized JSON output.
func TestCredentialsTomlCollidingKeysNeverLeakAPIKey(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	credsPath := filepath.Join(home, ".config", "linear", "credentials.toml")
	if err := os.MkdirAll(filepath.Dir(credsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `org = "lin_api_super_secret_123"
team = "lin_api_secret_456"
workspace = "lin_api_secret_789"
user = "lin_api_secret_user"
email = "lin_api_secret_email"
`
	if err := os.WriteFile(credsPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{
		runner:           &fakeRunner{},
		configCandidates: func() ([]string, error) { return []string{credsPath}, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
		userHomeDir:      func() (string, error) { return home, nil },
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}

	cur, curWarnings, curErrs, err := a.Current(context.Background())
	if err != nil || len(curErrs) != 0 {
		t.Fatalf("Current() = %#v, %v, %v, %v", cur, curWarnings, curErrs, err)
	}
	offlineCur, offlineWarnings, offlineErrs := a.OfflineCurrent()
	if len(offlineErrs) != 0 {
		t.Fatalf("OfflineCurrent() errs = %v", offlineErrs)
	}

	wantPath := filepath.Join("~", ".config", "linear", "credentials.toml")
	if cur["config_path"] != wantPath || offlineCur["config_path"] != wantPath {
		t.Fatalf("config_path not abbreviated: cur=%q offline=%q want=%q", cur["config_path"], offlineCur["config_path"], wantPath)
	}
	for _, field := range []string{"organization", "team", "workspace", "user", "email"} {
		if cur[field] != "" {
			t.Fatalf("Current()[%q] = %q, want empty", field, cur[field])
		}
		if offlineCur[field] != "" {
			t.Fatalf("OfflineCurrent()[%q] = %q, want empty", field, offlineCur[field])
		}
	}

	payload, err := json.Marshal(map[string]any{
		"configured":       ok,
		"current":          cur,
		"offline_current":  offlineCur,
		"warnings":         warnings,
		"cur_warnings":     curWarnings,
		"offline_warnings": offlineWarnings,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "lin_api_") || strings.Contains(string(payload), "secret_") {
		t.Fatalf("plaintext API key leaked into JSON output: %s", string(payload))
	}
}

func TestDefensiveTokenFilterRejectsTokensAcrossConfigFormats(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	credsPath := filepath.Join(dir, "credentials.toml")
	if err := os.WriteFile(credsPath, []byte("default = \"lin_api_bad_default\"\nacme = \"lin_api_secret\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(jsonPath, []byte(`{"organization":"lin_api_bad_org","team":"Bearer secret","workspace":"safe-ws"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{
		runner:           &fakeRunner{},
		configCandidates: func() ([]string, error) { return []string{credsPath, jsonPath}, nil },
		lookupEnv:        func(string) (string, bool) { return "", false },
	}
	cur, _, _ := a.OfflineCurrent()
	if cur["workspace"] != "acme" && cur["workspace"] != "safe-ws" {
		t.Fatalf("workspace = %q, want non-secret slug", cur["workspace"])
	}
	if cur["organization"] != "" || cur["team"] != "" {
		t.Fatalf("expected token-like fields to be stripped, got %#v", cur)
	}
	for k, v := range cur {
		if strings.Contains(v, "lin_api_") || strings.Contains(strings.ToLower(v), "bearer ") {
			t.Fatalf("secret leaked in %s=%q", k, v)
		}
	}
}

// TestOnlineUnauthorizedOverridesLocalCredentials is the P1-5 regression test:
// when `linear auth whoami` explicitly reports Unauthorized/Not logged in,
// Configured must report false even if local credentials or env vars exist.
func TestOnlineUnauthorizedOverridesLocalCredentials(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	credsPath := filepath.Join(dir, "credentials.toml")
	if err := os.WriteFile(credsPath, []byte("default = \"acme\"\nacme = \"lin_api_stale\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		results: map[string]execx.CmdResult{
			"linear auth whoami": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "Error: 401 Unauthorized - invalid API key",
			},
		},
	}
	a := Adapter{
		runner:           runner,
		configCandidates: func() ([]string, error) { return []string{credsPath}, nil },
		lookupEnv: func(key string) (string, bool) {
			if key == "LINEAR_API_KEY" {
				return "lin_api_stale_env", true
			}
			return "", false
		},
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || len(errs) != 0 {
		t.Fatalf("Configured() err=%v errs=%v", err, errs)
	}
	if ok {
		t.Fatalf("Configured() = true, want false when online whoami returns Unauthorized")
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "unauthenticated") {
		t.Fatalf("expected unauthenticated warning, got %#v", warnings)
	}

	cur, _, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur != nil {
		t.Fatalf("Current() = %#v, want nil when online whoami is Unauthorized", cur)
	}
}

func TestAdapterJSONConfigRejectsEmptyAndFalsySecretPlaceholders(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
	}{
		{name: "boolean false", raw: `{"api_key": false}`},
		{name: "whitespace string", raw: `{"api_key": "   "}`},
		{name: "empty object", raw: `{"api_key": {}}`},
		{name: "empty array", raw: `{"api_key": []}`},
		{name: "zero number", raw: `{"api_key": 0}`},
		{name: "nested blank object", raw: `{"token": {"value": ""}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.json")
			if err := os.WriteFile(cfgPath, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			a := Adapter{
				runner:           &fakeRunner{},
				configCandidates: func() ([]string, error) { return []string{cfgPath}, nil },
				lookupEnv:        func(string) (string, bool) { return "", false },
			}
			local := a.InspectLocal()
			if local.HasFileCredentials {
				t.Fatalf("InspectLocal(%s) HasFileCredentials = true, want false", tc.raw)
			}
			if got := a.CredentialStorage(); got != model.CredentialStorageUnknown {
				t.Fatalf("CredentialStorage(%s) = %q, want unknown", tc.raw, got)
			}
		})
	}
}
