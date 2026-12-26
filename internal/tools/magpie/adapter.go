// Package magpie inspects local Magpie gateway configuration presence without reading API keys.
package magpie

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

const OfflineSkippedWarning = model.OfflineSkippedWarning

// Adapter inspects Magpie's local data directory and file presence without ever reading key files.
type Adapter struct {
	runner      execx.Runner
	configDirs  func() ([]string, error)
	lookupEnv   func(string) (string, bool)
	userHomeDir func() (string, error)
}

// New returns a Magpie adapter backed by runner and standard OS config paths.
func New(runner execx.Runner) Adapter {
	return Adapter{
		runner:      runner,
		configDirs:  ConfigDirs,
		lookupEnv:   os.LookupEnv,
		userHomeDir: os.UserHomeDir,
	}
}

// Info holds non-secret Magpie configuration presence metadata.
type Info struct {
	Configured          bool
	ConfigDir           string
	ProvidersConfigured bool
	SettingsPresent     bool
	ProfilesPresent     bool
	GatewayAddr         string
}

// ConfigDirs returns candidate directories where Magpie stores its local files.
func ConfigDirs() ([]string, error) {
	return configDirsWith(os.LookupEnv, os.UserConfigDir, os.UserHomeDir)
}

func configDirsWith(
	lookupEnv func(string) (string, bool),
	userConfigDir func() (string, error),
	userHomeDir func() (string, error),
) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	if dir, ok := lookupEnv("MAGPIE_DATA_DIR"); ok {
		add(dir)
	}
	if xdg, ok := lookupEnv("XDG_CONFIG_HOME"); ok && strings.TrimSpace(xdg) != "" {
		add(filepath.Join(strings.TrimSpace(xdg), "magpie"))
	}
	if home, err := userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".config", "magpie"))
	}
	if cfgDir, err := userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "magpie"))
	}
	return out, nil
}

// Configured reports whether Magpie's local config directory contains gateway configuration files.
func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	info, warnings, errs, err := a.Inspect(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return info.Configured, warnings, errs, nil
}

// Current returns non-secret Magpie config presence metadata (never reads API keys or secrets).
func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	info, warnings, errs, err := a.Inspect(ctx)
	if err != nil {
		return nil, warnings, errs, err
	}
	return a.infoToMap(info), warnings, errs, nil
}

// OfflineConfigured checks only local Magpie config file presence without shelling out.
func (a Adapter) OfflineConfigured() (model.ConfiguredState, []string, []string) {
	warnings := []string{OfflineSkippedWarning}
	if a.inspectLocal().Configured {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

// OfflineCurrent returns local Magpie config metadata without shelling out or reading secrets.
func (a Adapter) OfflineCurrent() (map[string]string, []string, []string) {
	warnings := []string{OfflineSkippedWarning}
	return a.infoToMap(a.inspectLocal()), warnings, nil
}

func (a Adapter) infoToMap(info Info) map[string]string {
	if !info.Configured && info.ConfigDir == "" && info.GatewayAddr == "" {
		return nil
	}
	cur := map[string]string{}
	if info.ConfigDir != "" {
		cur["config_dir"] = a.abbreviateHome(info.ConfigDir)
		cur["providers_configured"] = yesNo(info.ProvidersConfigured)
		cur["settings_present"] = yesNo(info.SettingsPresent)
	}
	if info.GatewayAddr != "" {
		cur["gateway_addr"] = info.GatewayAddr
	}
	if len(cur) == 0 {
		return nil
	}
	return cur
}

func (a Adapter) inspectLocal() Info {
	return a.buildInfo(a.findConfigDir())
}

func (a Adapter) buildInfo(dir string) Info {
	info := Info{
		ConfigDir:   dir,
		GatewayAddr: a.gatewayAddrEnv(),
	}
	if dir != "" {
		info.ProvidersConfigured = fileExists(filepath.Join(dir, "providers.json"))
		info.SettingsPresent = fileExists(filepath.Join(dir, "settings.json"))
		info.ProfilesPresent = fileExists(filepath.Join(dir, "profiles.json"))
		info.Configured = info.ProvidersConfigured || info.SettingsPresent || info.ProfilesPresent
	}
	return info
}

func (a Adapter) abbreviateHome(path string) string {
	homeFn := a.userHomeDir
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	home, err := homeFn()
	if err != nil {
		return path
	}
	return execx.AbbreviateHomeDir(path, home)
}

// CredentialStorage detects whether Magpie stores provider credentials in a local file.
// Only checks file existence via os.Stat; never opens or reads providers.json.
func (a Adapter) CredentialStorage() model.CredentialStorageKind {
	if dir := a.findConfigDir(); dir != "" && fileExists(filepath.Join(dir, "providers.json")) {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

// Inspect discovers Magpie's data directory via `magpie data` (with standard path fallback)
// and checks only file existence via os.Stat — never reading any API key or secret file.
func (a Adapter) Inspect(ctx context.Context) (Info, []string, []string, error) {
	res := a.runner.Run(ctx, "magpie", "data")
	if errors.Is(res.Err, context.DeadlineExceeded) || errors.Is(res.Err, context.Canceled) {
		return Info{}, nil, []string{execx.ErrMessage(res)}, res.Err
	}

	var dir string
	if res.Err == nil {
		if strings.TrimSpace(res.Stdout) == "" {
			return Info{}, nil, nil, nil
		}
		dir = parseDataFilesDir(res.Stdout)
	}
	if dir == "" {
		dir = a.findConfigDir()
	}

	return a.buildInfo(dir), nil, nil, nil
}

func (a Adapter) findConfigDir() string {
	dirsFn := a.configDirs
	if dirsFn == nil {
		dirsFn = ConfigDirs
	}
	dirs, err := dirsFn()
	if err != nil {
		return ""
	}
	for _, dir := range dirs {
		if fileExists(filepath.Join(dir, "providers.json")) ||
			fileExists(filepath.Join(dir, "settings.json")) ||
			fileExists(filepath.Join(dir, "profiles.json")) {
			return dir
		}
	}
	return ""
}

func (a Adapter) gatewayAddrEnv() string {
	lookupEnv := a.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	if addr, ok := lookupEnv("MAGPIE_ADDR"); ok {
		return strings.TrimSpace(addr)
	}
	return ""
}

func parseDataFilesDir(stdout string) string {
	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(key), "files") {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
