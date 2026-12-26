package rclone

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/model"
)

func TestAdapterParsesRemotesWithoutExposingSecrets(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	confPath := filepath.Join(dir, "rclone.conf")
	content := `# comment
[oss]
type = s3
access_key_id = SUPER_SECRET_ACCESS_KEY
secret_access_key = SUPER_SECRET_KEY_VALUE

[gdrive]
type = drive
client_secret = SUPER_SECRET_CLIENT
token = {"access_token":"SUPER_SECRET_TOKEN"}
password = SUPER_SECRET_PASSWORD
`
	if err := os.WriteFile(confPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{
		configCandidates: func() ([]string, error) { return []string{confPath}, nil },
		environ:          func() []string { return nil },
	}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}

	cur, warnings, errs, err := a.Current(context.Background())
	if err != nil || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Current() = %v, %v, %v, %v", cur, warnings, errs, err)
	}
	if cur["remotes"] != "gdrive,oss" {
		t.Fatalf("remotes = %q, want %q", cur["remotes"], "gdrive,oss")
	}
	if cur["remote_count"] != "2" {
		t.Fatalf("remote_count = %q, want %q", cur["remote_count"], "2")
	}
	if cur["config_path"] != confPath {
		t.Fatalf("config_path = %q, want %q", cur["config_path"], confPath)
	}
	for k, v := range cur {
		if strings.Contains(v, "SUPER_SECRET") || strings.Contains(k, "SUPER_SECRET") {
			t.Fatalf("secret leaked into current map: %s=%s", k, v)
		}
	}
	if got := a.CredentialStorage(); got != model.CredentialStorageFile {
		t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageFile)
	}
}

func TestAdapterHandlesEncryptedAndEmptyConfigs(t *testing.T) {
	t.Parallel()

	t.Run("encrypted config", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		confPath := filepath.Join(dir, "rclone.conf")
		if err := os.WriteFile(confPath, []byte("# Encrypted rclone configuration File\nRCLONE_ENCRYPT_V0:abcdef\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		a := Adapter{configCandidates: func() ([]string, error) { return []string{confPath}, nil }}
		ok, _, _, err := a.Configured(context.Background())
		if err != nil || !ok {
			t.Fatalf("Configured() = %v, %v; want true, nil", ok, err)
		}
		cur, warnings, _, err := a.Current(context.Background())
		if err != nil {
			t.Fatalf("Current() err = %v", err)
		}
		if cur["config_path"] != confPath {
			t.Fatalf("config_path = %q, want %q", cur["config_path"], confPath)
		}
		if _, hasRemotes := cur["remotes"]; hasRemotes {
			t.Fatalf("encrypted config should not report remotes: %#v", cur)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "encrypted") {
			t.Fatalf("warnings = %#v, want encrypted warning", warnings)
		}
	})

	t.Run("empty config", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		confPath := filepath.Join(dir, "rclone.conf")
		if err := os.WriteFile(confPath, []byte("# empty\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		a := Adapter{configCandidates: func() ([]string, error) { return []string{confPath}, nil }}
		cur, warnings, _, err := a.Current(context.Background())
		if err != nil {
			t.Fatalf("Current() err = %v", err)
		}
		if cur["remote_count"] != "0" {
			t.Fatalf("remote_count = %q, want 0", cur["remote_count"])
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "no remotes") {
			t.Fatalf("warnings = %#v, want no-remotes warning", warnings)
		}
	})
}

func TestAdapterEnvRemotesPrecedenceAndHomeAbbreviation(t *testing.T) {
	t.Parallel()

	t.Run("missing config with env remote reports configured and env storage", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a := Adapter{
			configCandidates: func() ([]string, error) { return []string{filepath.Join(dir, "missing.conf")}, nil },
			environ: func() []string {
				return []string{
					"RCLONE_CONFIG_MYREMOTE_TYPE=s3",
					"RCLONE_CONFIG_MYREMOTE_SECRET_ACCESS_KEY=SUPER_SECRET_ENV_KEY",
				}
			},
		}
		ok, _, _, err := a.Configured(context.Background())
		if err != nil || !ok {
			t.Fatalf("Configured() = %v, %v; want true, nil", ok, err)
		}
		cur, _, _, err := a.Current(context.Background())
		if err != nil {
			t.Fatalf("Current() err = %v", err)
		}
		if cur["remote_count"] != "1" || cur["remotes"] != "myremote" {
			t.Fatalf("Current() = %#v, want remote_count=1 remotes=myremote", cur)
		}
		for _, v := range cur {
			if strings.Contains(v, "SUPER_SECRET") {
				t.Fatalf("secret leaked: %#v", cur)
			}
		}
		if got := a.CredentialStorage(); got != model.CredentialStorageEnv {
			t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageEnv)
		}
	})

	t.Run("env takes precedence over file in CredentialStorage and home is abbreviated", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		confPath := filepath.Join(home, ".config", "rclone", "rclone.conf")
		if err := os.MkdirAll(filepath.Dir(confPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(confPath, []byte("[gdrive]\ntype = drive\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		a := Adapter{
			configCandidates: func() ([]string, error) { return []string{confPath}, nil },
			environ:          func() []string { return []string{"RCLONE_CONFIG_S3ENV_TYPE=s3"} },
			userHomeDir:      func() (string, error) { return home, nil },
		}
		if got := a.CredentialStorage(); got != model.CredentialStorageEnv {
			t.Fatalf("CredentialStorage() = %q, want env precedence over file", got)
		}
		cur, _, _, err := a.Current(context.Background())
		if err != nil {
			t.Fatalf("Current() err = %v", err)
		}
		wantPath := filepath.Join("~", ".config", "rclone", "rclone.conf")
		if cur["config_path"] != wantPath {
			t.Fatalf("config_path = %q, want %q", cur["config_path"], wantPath)
		}
		if cur["remotes"] != "gdrive,s3env" || cur["remote_count"] != "2" {
			t.Fatalf("remotes = %#v, want gdrive,s3env count 2", cur)
		}
	})

	t.Run("missing config and no env returns unknown storage", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a := Adapter{
			configCandidates: func() ([]string, error) { return []string{filepath.Join(dir, "missing.conf")}, nil },
			environ:          func() []string { return nil },
		}
		if got := a.CredentialStorage(); got != model.CredentialStorageUnknown {
			t.Fatalf("CredentialStorage() = %q, want %q", got, model.CredentialStorageUnknown)
		}
	})
}

func TestConfigCandidatesWithEnvOverrideAndFallback(t *testing.T) {
	t.Parallel()

	envOverride := filepath.Join("/custom", "rclone.conf")
	got, err := configCandidatesWith(
		func(key string) (string, bool) {
			if key == "RCLONE_CONFIG" {
				return envOverride, true
			}
			return "", false
		},
		func() (string, error) { return "/cfg", nil },
		func() (string, error) { return "/home/u", nil },
	)
	if err != nil {
		t.Fatalf("configCandidatesWith: %v", err)
	}
	if len(got) < 3 || got[0] != envOverride {
		t.Fatalf("candidates = %#v, want %q first", got, envOverride)
	}
	wantSecond := filepath.Join("/cfg", "rclone", "rclone.conf")
	if got[1] != wantSecond {
		t.Fatalf("second candidate = %q, want %q", got[1], wantSecond)
	}

	_, err = configCandidatesWith(
		func(string) (string, bool) { return "", false },
		func() (string, error) { return "", errors.New("no config dir") },
		func() (string, error) { return "", errors.New("no home dir") },
	)
	if err == nil {
		t.Fatal("expected error when both config and home dirs fail")
	}
}
