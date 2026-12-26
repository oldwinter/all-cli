// Package herdr inspects local Herdr terminal manager status and configuration in read-only mode.
package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

const OfflineSkippedWarning = model.OfflineSkippedWarning

// Adapter inspects Herdr's local client/server status and config presence.
type Adapter struct {
	runner           execx.Runner
	configCandidates func() ([]string, error)
	userHomeDir      func() (string, error)
}

// New returns a Herdr adapter backed by runner and standard OS config paths.
func New(runner execx.Runner) Adapter {
	return Adapter{
		runner:           runner,
		configCandidates: ConfigCandidates,
		userHomeDir:      os.UserHomeDir,
	}
}

// Info holds non-sensitive Herdr status and configuration metadata.
type Info struct {
	Configured    bool
	Version       string
	Channel       string
	ServerStatus  string
	ServerRunning bool
	Session       string
	ConfigPath    string
}

type statusJSON struct {
	Client struct {
		Version string `json:"version"`
		Channel string `json:"channel"`
		Session string `json:"session"`
	} `json:"client"`
	Server struct {
		Status  string `json:"status"`
		Running bool   `json:"running"`
		Session string `json:"session"`
	} `json:"server"`
}

// ConfigCandidates returns cross-platform paths where Herdr stores config.toml.
func ConfigCandidates() ([]string, error) {
	return configCandidatesWith(os.LookupEnv, os.UserConfigDir, os.UserHomeDir)
}

func configCandidatesWith(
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
	if envPath, ok := lookupEnv("HERDR_CONFIG_PATH"); ok {
		add(envPath)
	}
	if xdg, ok := lookupEnv("XDG_CONFIG_HOME"); ok && strings.TrimSpace(xdg) != "" {
		add(filepath.Join(strings.TrimSpace(xdg), "herdr", "config.toml"))
	}
	if home, err := userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".config", "herdr", "config.toml"))
	}
	if cfgDir, err := userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "herdr", "config.toml"))
	}
	return out, nil
}

// Configured reports whether Herdr has a local config file or a running server.
func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	info, warnings, errs, err := a.Inspect(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return info.Configured, warnings, errs, nil
}

// Current returns non-sensitive Herdr status and configuration metadata.
func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	info, warnings, errs, err := a.Inspect(ctx)
	if err != nil {
		return nil, warnings, errs, err
	}
	cur := map[string]string{}
	if info.ServerStatus != "" {
		cur["server_status"] = info.ServerStatus
	}
	if info.Channel != "" {
		cur["channel"] = info.Channel
	}
	if info.Version != "" {
		cur["version"] = info.Version
	}
	if info.Session != "" {
		cur["session"] = info.Session
	}
	if info.ConfigPath != "" {
		cur["config_path"] = a.abbreviateHome(info.ConfigPath)
	}
	if len(cur) == 0 {
		return nil, warnings, errs, nil
	}
	return cur, warnings, errs, nil
}

// OfflineConfigured checks only local config.toml existence without shelling out.
func (a Adapter) OfflineConfigured() (model.ConfiguredState, []string, []string) {
	warnings := []string{OfflineSkippedWarning}
	if a.findConfigPath() != "" {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

// OfflineCurrent returns local Herdr config_path metadata without shelling out.
func (a Adapter) OfflineCurrent() (map[string]string, []string, []string) {
	warnings := []string{OfflineSkippedWarning}
	if path := a.findConfigPath(); path != "" {
		return map[string]string{"config_path": a.abbreviateHome(path)}, warnings, nil
	}
	return nil, warnings, nil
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

// Inspect queries `herdr status --json` and checks config.toml existence.
func (a Adapter) Inspect(ctx context.Context) (Info, []string, []string, error) {
	res := a.runner.Run(ctx, "herdr", "status", "--json")
	if errors.Is(res.Err, context.DeadlineExceeded) || errors.Is(res.Err, context.Canceled) {
		return Info{}, nil, []string{execx.ErrMessage(res)}, res.Err
	}

	if res.Err == nil && strings.TrimSpace(res.Stdout) == "" {
		return Info{}, nil, nil, nil
	}

	configPath := a.findConfigPath()
	info := Info{ConfigPath: configPath}

	if res.Err == nil {
		var payload statusJSON
		if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &payload); err != nil {
			msg := fmt.Sprintf("failed to parse herdr status JSON: %v", err)
			return Info{}, nil, []string{msg}, fmt.Errorf("%s", msg)
		}
		info.Version = strings.TrimSpace(payload.Client.Version)
		info.Channel = strings.TrimSpace(payload.Client.Channel)
		info.ServerStatus = strings.TrimSpace(payload.Server.Status)
		info.ServerRunning = payload.Server.Running
		info.Session = execx.FirstNonEmpty(payload.Server.Session, payload.Client.Session)
		info.Configured = info.ServerRunning || info.ConfigPath != ""
		return info, nil, nil, nil
	}

	if info.ConfigPath != "" {
		info.Configured = true
		return info, []string{"herdr status unavailable; local config detected"}, nil, nil
	}
	return Info{}, nil, []string{execx.ErrMessage(res)}, fmt.Errorf("herdr status failed (exit=%d)", res.ExitCode)
}

func (a Adapter) findConfigPath() string {
	candidatesFn := a.configCandidates
	if candidatesFn == nil {
		candidatesFn = ConfigCandidates
	}
	candidates, err := candidatesFn()
	if err != nil {
		return ""
	}
	for _, p := range candidates {
		if stat, err := os.Stat(p); err == nil && !stat.IsDir() {
			return p
		}
	}
	return ""
}
