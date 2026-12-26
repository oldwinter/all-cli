package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools/gh"
)

func ghCredentialStorage(ctx context.Context, runner execx.Runner, offline bool, env localProbeEnv) model.CredentialStorageKind {
	if !offline && runner != nil {
		if st, _, _, err := gh.New(runner).Status(ctx); err == nil {
			if kind := credentialStorageFromGHStatus(st); kind != "" {
				return kind
			}
		}
	}
	local := inspectGHLocal(env)
	if local.HasEnvToken {
		return model.CredentialStorageEnv
	}
	if local.HasFileOAuthToken {
		return model.CredentialStorageFile
	}
	if local.HasHostsFile && len(local.Hosts) > 0 {
		return model.CredentialStorageKeychain
	}
	return model.CredentialStorageUnknown
}

func credentialStorageFromGHStatus(st gh.Status) model.CredentialStorageKind {
	for _, host := range st.Hosts {
		for _, acc := range host.Accounts {
			if !acc.Active && len(host.Accounts) > 1 {
				continue
			}
			if kind := classifyGHTokenSource(acc.TokenSource); kind != "" {
				return kind
			}
		}
	}
	for _, host := range st.Hosts {
		for _, acc := range host.Accounts {
			if kind := classifyGHTokenSource(acc.TokenSource); kind != "" {
				return kind
			}
		}
	}
	return ""
}

func classifyGHTokenSource(source string) model.CredentialStorageKind {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "keyring"), strings.Contains(lower, "keychain"):
		return model.CredentialStorageKeychain
	case trimmed == "GH_TOKEN",
		trimmed == "GITHUB_TOKEN",
		trimmed == "GH_ENTERPRISE_TOKEN",
		trimmed == "GITHUB_ENTERPRISE_TOKEN",
		strings.Contains(lower, "env"):
		return model.CredentialStorageEnv
	case strings.Contains(lower, "hosts.yml"),
		strings.Contains(lower, "hosts.yaml"),
		strings.Contains(lower, "oauth"),
		strings.HasSuffix(lower, ".yml"),
		strings.HasSuffix(lower, ".yaml"):
		return model.CredentialStorageFile
	default:
		return ""
	}
}

type dockerConfigMeta struct {
	CredsStore  string              `json:"credsStore"`
	CredHelpers map[string]string   `json:"credHelpers"`
	Auths       map[string]struct{} `json:"auths"`
}

func dockerCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	var configPath string
	if dir := env.envValue("DOCKER_CONFIG"); dir != "" {
		configPath = filepath.Join(dir, "config.json")
	} else if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		configPath = filepath.Join(home, ".docker", "config.json")
	}
	if !fileExists(configPath) {
		return model.CredentialStorageUnknown
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return model.CredentialStorageUnknown
	}
	var cfg dockerConfigMeta
	if err := json.Unmarshal(data, &cfg); err != nil {
		return model.CredentialStorageUnknown
	}
	if isKeychainDockerStore(cfg.CredsStore) {
		return model.CredentialStorageKeychain
	}
	for _, helper := range cfg.CredHelpers {
		if isKeychainDockerStore(helper) {
			return model.CredentialStorageKeychain
		}
	}
	if strings.TrimSpace(cfg.CredsStore) != "" || len(cfg.CredHelpers) > 0 {
		return model.CredentialStorageUnknown
	}
	if len(cfg.Auths) > 0 {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

func isKeychainDockerStore(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "osxkeychain", "desktop", "wincred", "secretservice", "pass", "keychain":
		return true
	default:
		return strings.Contains(lower, "keychain")
	}
}

func awsCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	if env.hasAnyNonEmptyEnv("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_WEB_IDENTITY_TOKEN_FILE") {
		return model.CredentialStorageEnv
	}
	var paths []string
	if credFile := env.envValue("AWS_SHARED_CREDENTIALS_FILE"); credFile != "" {
		paths = append(paths, credFile)
	}
	if cfgFile := env.envValue("AWS_CONFIG_FILE"); cfgFile != "" {
		paths = append(paths, cfgFile)
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		paths = append(paths,
			filepath.Join(home, ".aws", "credentials"),
			filepath.Join(home, ".aws", "config"),
		)
	}
	for _, p := range paths {
		if fileExists(p) {
			return model.CredentialStorageFile
		}
	}
	if env.hasAnyNonEmptyEnv("AWS_PROFILE", "AWS_DEFAULT_PROFILE") {
		return model.CredentialStorageEnv
	}
	return model.CredentialStorageUnknown
}

func glabCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	info := inspectGLabLocal(env)
	if info.HasEnvToken {
		return model.CredentialStorageEnv
	}
	for _, entry := range info.Hosts {
		if entry.HasToken {
			return model.CredentialStorageFile
		}
	}
	return model.CredentialStorageUnknown
}

func argocdCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	if env.hasAnyNonEmptyEnv("ARGOCD_AUTH_TOKEN") {
		return model.CredentialStorageEnv
	}
	var paths []string
	if xdg := env.envValue("XDG_CONFIG_HOME"); xdg != "" {
		paths = append(paths, filepath.Join(xdg, "argocd", "config"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		paths = append(paths, filepath.Join(cfgDir, "argocd", "config"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		paths = append(paths,
			filepath.Join(home, ".config", "argocd", "config"),
			filepath.Join(home, ".argocd", "config"),
		)
	}
	for _, p := range paths {
		if fileExists(p) {
			return model.CredentialStorageFile
		}
	}
	return model.CredentialStorageUnknown
}

func kargoCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	var paths []string
	if explicit := env.envValue("KARGO_CONFIG"); explicit != "" {
		paths = append(paths, explicit)
	}
	if xdg := env.envValue("XDG_CONFIG_HOME"); xdg != "" {
		paths = append(paths, filepath.Join(xdg, "kargo", "config.yaml"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		paths = append(paths, filepath.Join(cfgDir, "kargo", "config.yaml"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		paths = append(paths,
			filepath.Join(home, ".config", "kargo", "config.yaml"),
			filepath.Join(home, ".kargo", "config.yaml"),
		)
	}
	for _, p := range paths {
		if fileExists(p) {
			return model.CredentialStorageFile
		}
	}
	return model.CredentialStorageUnknown
}

func aliyunCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	if env.hasAnyNonEmptyEnv("ALIBABA_CLOUD_ACCESS_KEY_ID", "ALICLOUD_ACCESS_KEY", "ALIBABA_CLOUD_SECURITY_TOKEN") {
		return model.CredentialStorageEnv
	}
	var paths []string
	if dir := env.envValue("ALIBABA_CLOUD_CONFIG_DIR"); dir != "" {
		paths = append(paths, filepath.Join(dir, "config.json"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		paths = append(paths, filepath.Join(home, ".aliyun", "config.json"))
	}
	for _, p := range paths {
		if fileExists(p) {
			return model.CredentialStorageFile
		}
	}
	return model.CredentialStorageUnknown
}

func wranglerCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	info := inspectWranglerLocal(env)
	if info.HasEnvToken {
		return model.CredentialStorageEnv
	}
	if info.HasAuthFile {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

func vercelCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	info := inspectVercelLocal(env)
	if info.HasEnvToken {
		return model.CredentialStorageEnv
	}
	if info.HasAuthFile {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

func railwayCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	info := inspectRailwayLocal(env)
	if info.HasEnvToken {
		return model.CredentialStorageEnv
	}
	if info.HasFileToken || info.Email != "" {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

func netlifyCredentialStorage(env localProbeEnv) model.CredentialStorageKind {
	info := inspectNetlifyLocal(env)
	if info.HasEnvToken {
		return model.CredentialStorageEnv
	}
	if info.HasFileToken || info.UserID != "" {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}
