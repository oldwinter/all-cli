// Package rclone inspects rclone configuration without reading credential values.
package rclone

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

// Info describes non-secret metadata discovered from an rclone config file.
type Info struct {
	Found      bool
	ConfigPath string
	Remotes    []string
	Encrypted  bool
}

// Adapter inspects local rclone configuration in read-only mode.
type Adapter struct {
	configCandidates func() ([]string, error)
	environ          func() []string
	userHomeDir      func() (string, error)
}

// New returns an rclone adapter using the standard OS config paths and environment.
func New() Adapter {
	return Adapter{
		configCandidates: ConfigCandidates,
		environ:          os.Environ,
		userHomeDir:      os.UserHomeDir,
	}
}

// ConfigCandidates returns the config paths rclone checks, most specific first.
//
// RCLONE_CONFIG takes precedence when set; otherwise the OS config directory
// comes first so macOS (~/Library/Application Support/rclone/rclone.conf) and
// Windows (%APPDATA%\rclone\rclone.conf) match rclone's own resolution order.
func ConfigCandidates() ([]string, error) {
	return configCandidatesWith(os.LookupEnv, os.UserConfigDir, os.UserHomeDir)
}

func configCandidatesWith(
	lookupEnv func(string) (string, bool),
	userConfigDir func() (string, error),
	userHomeDir func() (string, error),
) ([]string, error) {
	var candidates []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		candidates = append(candidates, p)
	}

	if envPath, ok := lookupEnv("RCLONE_CONFIG"); ok {
		add(envPath)
	}
	if configDir, err := userConfigDir(); err == nil && strings.TrimSpace(configDir) != "" {
		add(filepath.Join(configDir, "rclone", "rclone.conf"))
	}

	home, err := userHomeDir()
	if err != nil {
		if len(candidates) > 0 {
			return candidates, nil
		}
		return nil, err
	}
	add(filepath.Join(home, ".rclone.conf"))
	add(filepath.Join(home, ".config", "rclone", "rclone.conf"))
	return candidates, nil
}

// ConfiguredIn reports whether any candidate path exists as a readable regular file.
func ConfiguredIn(candidates []string) (bool, []string, []string) {
	info, warnings, errs, err := InspectIn(candidates)
	if err != nil {
		errs = append(errs, err.Error())
	}
	return info.Found, warnings, errs
}

// InspectIn locates the first existing rclone config file in candidates and
// extracts only INI section headers (remote names), never reading key values.
func InspectIn(candidates []string) (Info, []string, []string, error) {
	for _, p := range candidates {
		stat, err := os.Stat(p)
		if err != nil || stat.IsDir() {
			continue
		}
		remotes, encrypted, err := parseRemoteNames(p)
		if err != nil {
			return Info{Found: true, ConfigPath: p}, nil, []string{err.Error()}, err
		}
		return Info{
			Found:      true,
			ConfigPath: p,
			Remotes:    remotes,
			Encrypted:  encrypted,
		}, nil, nil, nil
	}
	return Info{}, nil, nil, nil
}

// Inspect locates and parses the active rclone config file.
func (a Adapter) Inspect() (Info, []string, []string, error) {
	candidatesFn := a.configCandidates
	if candidatesFn == nil {
		candidatesFn = ConfigCandidates
	}
	candidates, err := candidatesFn()
	if err != nil {
		return Info{}, nil, []string{err.Error()}, err
	}
	return InspectIn(candidates)
}

// Configured reports whether a readable rclone config file or RCLONE_CONFIG_*_TYPE env remote exists.
func (a Adapter) Configured(_ context.Context) (bool, []string, []string, error) {
	info, warnings, errs, err := a.Inspect()
	if err != nil {
		return false, warnings, errs, err
	}
	return info.Found || len(a.envRemotes()) > 0, warnings, errs, nil
}

// Current returns non-secret rclone summary fields (config_path, remote_count, remotes).
func (a Adapter) Current(_ context.Context) (map[string]string, []string, []string, error) {
	info, warnings, errs, err := a.Inspect()
	if err != nil {
		return nil, warnings, errs, err
	}
	envRemotes := a.envRemotes()
	if !info.Found && len(envRemotes) == 0 {
		return nil, warnings, errs, nil
	}

	cur := map[string]string{}
	if info.Found {
		cur["config_path"] = a.abbreviateHome(info.ConfigPath)
	}
	if info.Encrypted {
		warnings = append(warnings, "rclone config is encrypted; remote names unavailable")
		if len(envRemotes) > 0 {
			cur["remote_count"] = strconv.Itoa(len(envRemotes))
			cur["remotes"] = strings.Join(envRemotes, ",")
		}
		return cur, warnings, errs, nil
	}

	remotes := mergeSortedUnique(info.Remotes, envRemotes)
	cur["remote_count"] = strconv.Itoa(len(remotes))
	if len(remotes) > 0 {
		cur["remotes"] = strings.Join(remotes, ",")
	} else {
		warnings = append(warnings, "rclone config file contains no remotes")
	}
	return cur, warnings, errs, nil
}

// CredentialStorage returns where rclone credentials are stored without reading values.
// Environment-configured remotes take precedence over config files, matching other adapters.
func (a Adapter) CredentialStorage() model.CredentialStorageKind {
	if len(a.envRemotes()) > 0 {
		return model.CredentialStorageEnv
	}
	candidatesFn := a.configCandidates
	if candidatesFn == nil {
		candidatesFn = ConfigCandidates
	}
	candidates, err := candidatesFn()
	if err != nil {
		return model.CredentialStorageUnknown
	}
	for _, p := range candidates {
		if stat, statErr := os.Stat(p); statErr == nil && !stat.IsDir() {
			return model.CredentialStorageFile
		}
	}
	return model.CredentialStorageUnknown
}

// envRemotes extracts remote names from RCLONE_CONFIG_<NAME>_TYPE env var names.
// Only checks that the _TYPE variable is non-empty; secret env vars are never inspected.
func (a Adapter) envRemotes() []string {
	environFn := a.environ
	if environFn == nil {
		environFn = os.Environ
	}
	seen := map[string]bool{}
	var out []string
	for _, entry := range environFn() {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		if !strings.HasPrefix(key, "RCLONE_CONFIG_") || !strings.HasSuffix(key, "_TYPE") {
			continue
		}
		name := strings.TrimPrefix(key, "RCLONE_CONFIG_")
		name = strings.TrimSuffix(name, "_TYPE")
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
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

func mergeSortedUnique(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, item := range group {
			item = strings.TrimSpace(item)
			if item == "" || seen[item] {
				continue
			}
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

// parseRemoteNames extracts only INI [section] headers from path.
// All key=value lines are skipped untouched so tokens, secrets, and passwords
// are never parsed or retained in memory.
func parseRemoteNames(path string) ([]string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()

	seen := map[string]bool{}
	var remotes []string
	encrypted := false

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			if strings.Contains(strings.ToLower(line), "encrypted rclone configuration") {
				encrypted = true
			}
			continue
		}
		if !strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]") {
			// Skip every key=value line without parsing its contents.
			continue
		}
		name := strings.TrimSpace(line[1 : len(line)-1])
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		remotes = append(remotes, name)
	}
	if err := scanner.Err(); err != nil {
		return nil, encrypted, err
	}
	sort.Strings(remotes)
	return remotes, encrypted, nil
}
