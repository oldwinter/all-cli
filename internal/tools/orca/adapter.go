// Package orca inspects local Orca CLI configuration and runtime readiness in read-only mode.
package orca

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

// Adapter inspects local Orca CLI state without modifying workspaces or sessions.
type Adapter struct {
	runner      execx.Runner
	configDirs  func() ([]string, error)
	userHomeDir func() (string, error)
}

// New returns an Orca adapter using runner and standard local config directories.
func New(runner execx.Runner) Adapter {
	return Adapter{
		runner:      runner,
		configDirs:  ConfigDirs,
		userHomeDir: os.UserHomeDir,
	}
}

// Info holds non-sensitive Orca runtime and local configuration metadata.
type Info struct {
	Configured   bool
	Target       string
	AppRunning   bool
	Reachable    bool
	RuntimeState string
	GraphState   string
	ConfigDir    string
}

type statusEnvelope struct {
	OK     bool `json:"ok"`
	Result struct {
		Target struct {
			Kind string `json:"kind"`
		} `json:"target"`
		App struct {
			Running bool `json:"running"`
		} `json:"app"`
		Runtime struct {
			State     string `json:"state"`
			Reachable bool   `json:"reachable"`
		} `json:"runtime"`
		Graph struct {
			State string `json:"state"`
		} `json:"graph"`
	} `json:"result"`
}

// ConfigDirs returns standard directories where Orca stores local state.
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
	if envDir, ok := lookupEnv("ORCA_HOME"); ok {
		add(envDir)
	}
	if home, err := userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".orca"))
	}
	if cfgDir, err := userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "orca"))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("could not resolve orca config directories")
	}
	return out, nil
}

// Configured reports whether local Orca runtime or configuration is ready.
func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	info, warnings, errs, err := a.Status(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return info.Configured, warnings, errs, nil
}

// Current returns non-sensitive Orca runtime and configuration fields.
func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	info, warnings, errs, err := a.Status(ctx)
	if err != nil {
		return nil, warnings, errs, err
	}
	return infoToMap(info), warnings, errs, nil
}

// OfflineConfigured checks only local Orca config directory presence without shelling out.
func (a Adapter) OfflineConfigured() (model.ConfiguredState, []string, []string) {
	warnings := []string{OfflineSkippedWarning}
	if a.findLocalConfigDir() != "" {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

// OfflineCurrent returns local Orca config directory metadata without shelling out.
func (a Adapter) OfflineCurrent() (map[string]string, []string, []string) {
	warnings := []string{OfflineSkippedWarning}
	if dir := a.findLocalConfigDir(); dir != "" {
		return map[string]string{"config_dir": a.abbreviateHome(dir)}, warnings, nil
	}
	return nil, warnings, nil
}

// CredentialStorage reports Orca's local credential storage kind without reading secret files.
func (a Adapter) CredentialStorage() model.CredentialStorageKind {
	if a.findLocalConfigDir() != "" {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

// Status runs `orca status --json --environment local` via runner.
func (a Adapter) Status(ctx context.Context) (Info, []string, []string, error) {
	res := a.runner.Run(ctx, "orca", "status", "--json", "--environment", "local")
	if errors.Is(res.Err, context.DeadlineExceeded) || errors.Is(res.Err, context.Canceled) {
		return Info{}, nil, []string{execx.ErrMessage(res)}, res.Err
	}

	if res.Err == nil {
		trimmed := strings.TrimSpace(res.Stdout)
		if trimmed == "" {
			return Info{}, nil, nil, nil
		}
		var env statusEnvelope
		if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
			msg := fmt.Sprintf("failed to parse orca status JSON: %v", err)
			return Info{}, nil, []string{msg}, fmt.Errorf("%s", msg)
		}
		info := Info{
			Configured:   env.OK || env.Result.Runtime.Reachable || env.Result.App.Running,
			Target:       strings.TrimSpace(env.Result.Target.Kind),
			AppRunning:   env.Result.App.Running,
			Reachable:    env.Result.Runtime.Reachable,
			RuntimeState: strings.TrimSpace(env.Result.Runtime.State),
			GraphState:   strings.TrimSpace(env.Result.Graph.State),
		}
		return info, nil, nil, nil
	}

	if dir := a.findLocalConfigDir(); dir != "" {
		return Info{
			Configured:   true,
			RuntimeState: "stopped",
			Reachable:    false,
			ConfigDir:    a.abbreviateHome(dir),
		}, []string{"orca runtime is not reachable; local config detected"}, nil, nil
	}

	msg := execx.ErrMessage(res)
	if looksLikeStoppedRuntime(msg) {
		return Info{RuntimeState: "stopped"}, []string{msg}, nil, nil
	}
	return Info{}, nil, []string{msg}, fmt.Errorf("orca status failed (exit=%d)", res.ExitCode)
}

func (a Adapter) findLocalConfigDir() string {
	dirsFn := a.configDirs
	if dirsFn == nil {
		dirsFn = ConfigDirs
	}
	dirs, err := dirsFn()
	if err != nil {
		return ""
	}
	markers := []string{"orca-runtime.json", "host-installation.json", "profiles"}
	for _, dir := range dirs {
		for _, marker := range markers {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
	}
	return ""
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

func infoToMap(info Info) map[string]string {
	cur := map[string]string{}
	if info.RuntimeState != "" {
		cur["runtime_state"] = info.RuntimeState
	}
	if info.Target != "" {
		cur["target"] = info.Target
	}
	if info.GraphState != "" {
		cur["graph_state"] = info.GraphState
	}
	if info.RuntimeState != "" || info.Reachable || info.AppRunning {
		cur["reachable"] = yesNo(info.Reachable)
		cur["app_running"] = yesNo(info.AppRunning)
	}
	if info.ConfigDir != "" {
		cur["config_dir"] = info.ConfigDir
	}
	if len(cur) == 0 {
		return nil
	}
	return cur
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func looksLikeStoppedRuntime(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "not running") ||
		strings.Contains(lower, "not reachable") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "no such file")
}
