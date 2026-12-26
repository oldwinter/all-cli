package obsidian

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdapterReadsVaultNamesAndOpenVaultWithoutLeakingFullPaths(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "obsidian.json")
	payload := `{
  "vaults": {
    "a1": {"path": "/Users/secret-user/Documents/WorkVault", "ts": 1700000100, "open": true},
    "b2": {"path": "C:\\Users\\secret-user\\Notes\\Personal", "ts": 1700000000, "open": false}
  }
}`
	if err := os.WriteFile(cfgPath, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{configCandidates: func() ([]string, error) { return []string{cfgPath}, nil }}
	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || !ok || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v", ok, warnings, errs, err)
	}

	cur, warnings, errs, err := a.Current(context.Background())
	if err != nil || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Current() = %v, %v, %v, %v", cur, warnings, errs, err)
	}
	if cur["vault_count"] != "2" {
		t.Fatalf("vault_count = %q, want 2", cur["vault_count"])
	}
	if cur["vaults"] != "Personal,WorkVault" {
		t.Fatalf("vaults = %q, want Personal,WorkVault", cur["vaults"])
	}
	if cur["open_vault"] != "WorkVault" {
		t.Fatalf("open_vault = %q, want WorkVault", cur["open_vault"])
	}
	for _, v := range cur {
		if strings.Contains(v, "secret-user") {
			t.Fatalf("full path leaked in current output: %#v", cur)
		}
	}
}

func TestAdapterMultipleOpenVaultsPicksMostRecentAndWarns(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "obsidian.json")
	payload := `{
  "vaults": {
    "a1": {"path": "/tmp/OlderVault", "ts": 100, "open": true},
    "b2": {"path": "/tmp/NewerVault", "ts": 200, "open": true}
  }
}`
	if err := os.WriteFile(cfgPath, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	a := Adapter{configCandidates: func() ([]string, error) { return []string{cfgPath}, nil }}
	cur, warnings, _, err := a.Current(context.Background())
	if err != nil {
		t.Fatalf("Current() err = %v", err)
	}
	if cur["open_vault"] != "NewerVault" {
		t.Fatalf("open_vault = %q, want NewerVault", cur["open_vault"])
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "multiple obsidian vaults") {
		t.Fatalf("warnings = %#v, want multiple open vaults warning", warnings)
	}
}

func TestAdapterMissingConfigFallsBackSafely(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	a := Adapter{configCandidates: func() ([]string, error) { return []string{filepath.Join(dir, "obsidian.json")}, nil }}

	ok, warnings, errs, err := a.Configured(context.Background())
	if err != nil || ok || len(errs) != 0 {
		t.Fatalf("Configured() = %v, %v, %v, %v; want false, warning, nil, nil", ok, warnings, errs, err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "obsidian.json not found") {
		t.Fatalf("warnings = %#v, want missing obsidian.json warning", warnings)
	}
	cur, _, _, err := a.Current(context.Background())
	if err != nil || cur != nil {
		t.Fatalf("Current() = %#v, %v; want nil, nil", cur, err)
	}
}

func TestAdapterHandlesEmptyVaultsAndMalformedJSON(t *testing.T) {
	t.Parallel()

	t.Run("empty vaults", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "obsidian.json")
		if err := os.WriteFile(cfgPath, []byte(`{"vaults":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		a := Adapter{configCandidates: func() ([]string, error) { return []string{cfgPath}, nil }}
		ok, _, _, err := a.Configured(context.Background())
		if err != nil || ok {
			t.Fatalf("Configured() = %v, %v; want false, nil", ok, err)
		}
		cur, _, _, err := a.Current(context.Background())
		if err != nil || cur["vault_count"] != "0" {
			t.Fatalf("Current() = %#v, %v; want vault_count=0", cur, err)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "obsidian.json")
		if err := os.WriteFile(cfgPath, []byte(`{bad`), 0o600); err != nil {
			t.Fatal(err)
		}
		a := Adapter{configCandidates: func() ([]string, error) { return []string{cfgPath}, nil }}
		_, _, errs, err := a.Configured(context.Background())
		if err == nil || len(errs) == 0 {
			t.Fatalf("expected parse error, got errs=%#v err=%v", errs, err)
		}
	})
}

func TestConfigCandidatesForOSCoversDarwinLinuxWindows(t *testing.T) {
	t.Parallel()

	darwin, err := configCandidatesForOS("darwin",
		func(string) (string, bool) { return "", false },
		func() (string, error) { return "/Users/u/Library/Application Support", nil },
		func() (string, error) { return "/Users/u", nil },
	)
	if err != nil || len(darwin) == 0 || !strings.HasSuffix(darwin[0], filepath.Join("Application Support", "obsidian", "obsidian.json")) {
		t.Fatalf("darwin candidates = %#v, err = %v", darwin, err)
	}

	linux, err := configCandidatesForOS("linux",
		func(k string) (string, bool) {
			if k == "XDG_CONFIG_HOME" {
				return "/xdg", true
			}
			return "", false
		},
		func() (string, error) { return "/home/u/.config", nil },
		func() (string, error) { return "/home/u", nil },
	)
	if err != nil || len(linux) == 0 || linux[0] != filepath.Join("/xdg", "obsidian", "obsidian.json") {
		t.Fatalf("linux candidates = %#v, err = %v", linux, err)
	}

	win, err := configCandidatesForOS("windows",
		func(k string) (string, bool) {
			if k == "APPDATA" {
				return `C:\Users\u\AppData\Roaming`, true
			}
			return "", false
		},
		func() (string, error) { return `C:\Users\u\AppData\Roaming`, nil },
		func() (string, error) { return `C:\Users\u`, nil },
	)
	if err != nil || len(win) == 0 || !strings.Contains(win[0], "obsidian.json") {
		t.Fatalf("windows candidates = %#v, err = %v", win, err)
	}
}
