// Package obsidian inspects Obsidian vault configuration in read-only mode.
package obsidian

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Info describes non-sensitive vault metadata discovered from obsidian.json.
type Info struct {
	Found      bool
	VaultCount int
	VaultNames []string
	OpenVault  string
	OpenCount  int
}

// Adapter inspects Obsidian's local obsidian.json without launching the desktop app.
type Adapter struct {
	configCandidates func() ([]string, error)
}

// New returns an Obsidian adapter using the standard cross-platform config paths.
func New() Adapter {
	return Adapter{
		configCandidates: ConfigCandidates,
	}
}

// ConfigCandidates returns cross-platform paths where Obsidian stores obsidian.json.
func ConfigCandidates() ([]string, error) {
	return configCandidatesForOS(runtime.GOOS, os.LookupEnv, os.UserConfigDir, os.UserHomeDir)
}

func configCandidatesForOS(
	goos string,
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

	if goos == "linux" {
		if xdg, ok := lookupEnv("XDG_CONFIG_HOME"); ok && strings.TrimSpace(xdg) != "" {
			add(filepath.Join(strings.TrimSpace(xdg), "obsidian", "obsidian.json"))
		}
	}
	if configDir, err := userConfigDir(); err == nil && strings.TrimSpace(configDir) != "" {
		add(filepath.Join(configDir, "obsidian", "obsidian.json"))
	}
	if goos == "windows" {
		if appData, ok := lookupEnv("APPDATA"); ok && strings.TrimSpace(appData) != "" {
			add(filepath.Join(strings.TrimSpace(appData), "obsidian", "obsidian.json"))
		}
	}
	if xdg, ok := lookupEnv("XDG_CONFIG_HOME"); ok && strings.TrimSpace(xdg) != "" {
		add(filepath.Join(strings.TrimSpace(xdg), "obsidian", "obsidian.json"))
	}

	home, err := userHomeDir()
	if err != nil {
		if len(candidates) > 0 {
			return candidates, nil
		}
		return nil, err
	}
	if goos == "darwin" {
		add(filepath.Join(home, "Library", "Application Support", "obsidian", "obsidian.json"))
	}
	add(filepath.Join(home, ".config", "obsidian", "obsidian.json"))
	return candidates, nil
}

type configFile struct {
	Vaults map[string]vaultEntry `json:"vaults"`
}

type vaultEntry struct {
	Path string `json:"path"`
	TS   int64  `json:"ts"`
	Open bool   `json:"open"`
}

// Inspect reads the first existing obsidian.json and extracts only vault names and counts.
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

// InspectIn locates obsidian.json among candidates and extracts vault names and counts.
func InspectIn(candidates []string) (Info, []string, []string, error) {
	for _, p := range candidates {
		stat, err := os.Stat(p)
		if err != nil || stat.IsDir() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return Info{Found: true}, nil, []string{err.Error()}, err
		}
		return parseObsidianJSON(data)
	}
	return Info{}, nil, nil, nil
}

func parseObsidianJSON(data []byte) (Info, []string, []string, error) {
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		msg := fmt.Sprintf("failed to parse obsidian.json: %v", err)
		return Info{Found: true}, nil, []string{msg}, fmt.Errorf("%s", msg)
	}

	info := Info{
		Found:      true,
		VaultCount: len(cfg.Vaults),
	}
	if len(cfg.Vaults) == 0 {
		return info, nil, nil, nil
	}

	nameSet := map[string]bool{}
	var openVaults []struct {
		name string
		ts   int64
	}
	for _, v := range cfg.Vaults {
		name := vaultBaseName(v.Path)
		if name == "" {
			continue
		}
		if !nameSet[name] {
			nameSet[name] = true
			info.VaultNames = append(info.VaultNames, name)
		}
		if v.Open {
			openVaults = append(openVaults, struct {
				name string
				ts   int64
			}{name: name, ts: v.TS})
		}
	}
	sort.Strings(info.VaultNames)

	var warnings []string
	info.OpenCount = len(openVaults)
	if len(openVaults) > 0 {
		sort.Slice(openVaults, func(i, j int) bool {
			if openVaults[i].ts != openVaults[j].ts {
				return openVaults[i].ts > openVaults[j].ts
			}
			return openVaults[i].name < openVaults[j].name
		})
		info.OpenVault = openVaults[0].name
		if len(openVaults) > 1 {
			warnings = append(warnings, "multiple obsidian vaults are open; showing most recent")
		}
	}
	return info, warnings, nil, nil
}

// Configured reports whether obsidian.json exists and registers at least one vault.
// When obsidian.json is missing, it falls back safely without launching the desktop binary.
func (a Adapter) Configured(_ context.Context) (bool, []string, []string, error) {
	info, warnings, errs, err := a.Inspect()
	if err != nil {
		return false, warnings, errs, err
	}
	if !info.Found {
		return false, []string{"obsidian.json not found in standard config locations"}, nil, nil
	}
	return info.VaultCount > 0, warnings, errs, nil
}

// Current exposes non-sensitive Obsidian vault counts and names.
func (a Adapter) Current(_ context.Context) (map[string]string, []string, []string, error) {
	info, warnings, errs, err := a.Inspect()
	if err != nil {
		return nil, warnings, errs, err
	}
	if !info.Found {
		return nil, warnings, errs, nil
	}
	cur := map[string]string{
		"vault_count": strconv.Itoa(info.VaultCount),
	}
	if len(info.VaultNames) > 0 {
		cur["vaults"] = strings.Join(info.VaultNames, ",")
	}
	if info.OpenVault != "" {
		cur["open_vault"] = info.OpenVault
	}
	return cur, warnings, errs, nil
}

func vaultBaseName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimRight(trimmed, `/\`)
	if trimmed == "" {
		return ""
	}
	idx := strings.LastIndexAny(trimmed, `/\`)
	if idx >= 0 {
		return strings.TrimSpace(trimmed[idx+1:])
	}
	return trimmed
}
