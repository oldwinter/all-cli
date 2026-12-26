package tools

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/model"
)

// OfflineSkippedWarning is attached when --offline skips network verification.
const OfflineSkippedWarning = "offline mode: skipped network verification"

type localProbeEnv struct {
	lookupEnv     func(string) (string, bool)
	userConfigDir func() (string, error)
	userHomeDir   func() (string, error)
}

func defaultLocalProbeEnv() localProbeEnv {
	return localProbeEnv{
		lookupEnv:     os.LookupEnv,
		userConfigDir: os.UserConfigDir,
		userHomeDir:   os.UserHomeDir,
	}
}

func (e localProbeEnv) hasAnyNonEmptyEnv(keys ...string) bool {
	for _, key := range keys {
		if v, ok := e.lookupEnv(key); ok && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func (e localProbeEnv) envValue(key string) string {
	if v, ok := e.lookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func nonEmptyFileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

type presentBool bool

func (p *presentBool) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	*p = len(trimmed) > 0 && trimmed != "null" && trimmed != `""` && trimmed != "{}"
	return nil
}

// --- gh local inspection ---

type ghLocalInfo struct {
	HasEnvToken       bool
	HasFileOAuthToken bool
	HasHostsFile      bool
	Hosts             map[string]string // host -> user (may be empty)
}

func inspectGHLocal(env localProbeEnv) ghLocalInfo {
	info := ghLocalInfo{
		HasEnvToken: env.hasAnyNonEmptyEnv("GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"),
		Hosts:       map[string]string{},
	}

	for _, path := range ghHostsCandidates(env) {
		if !fileExists(path) {
			continue
		}
		info.HasHostsFile = true
		parseGHHostsFile(path, &info)
		break
	}
	return info
}

func ghHostsCandidates(env localProbeEnv) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if dir := env.envValue("GH_CONFIG_DIR"); dir != "" {
		add(filepath.Join(dir, "hosts.yml"))
	}
	if xdg := env.envValue("XDG_CONFIG_HOME"); xdg != "" {
		add(filepath.Join(xdg, "gh", "hosts.yml"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".config", "gh", "hosts.yml"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "gh", "hosts.yml"))
		add(filepath.Join(cfgDir, "GitHub CLI", "hosts.yml"))
	}
	return paths
}

// parseGHHostsFile extracts only hostnames, usernames, and whether an oauth_token
// key exists. It never stores or returns any token value.
func parseGHHostsFile(path string, info *ghLocalInfo) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	var currentHost string
	inUsersBlock := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		raw := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingSpaces(raw)
		if indent == 0 {
			inUsersBlock = false
			currentHost = parseYAMLSectionKey(trimmed)
			if currentHost != "" {
				if _, ok := info.Hosts[currentHost]; !ok {
					info.Hosts[currentHost] = ""
				}
			}
			continue
		}
		if currentHost != "" {
			inUsersBlock = applyGHHostLine(info, currentHost, trimmed, indent, inUsersBlock)
		}
	}
}

func parseYAMLSectionKey(trimmed string) string {
	if !strings.HasSuffix(trimmed, ":") {
		return ""
	}
	return strings.Trim(strings.TrimSuffix(trimmed, ":"), `"'`)
}

func applyGHHostLine(info *ghLocalInfo, host, trimmed string, indent int, inUsersBlock bool) bool {
	key, val, ok := strings.Cut(trimmed, ":")
	if !ok {
		return inUsersBlock
	}
	key = strings.Trim(strings.TrimSpace(key), `"'`)
	val = strings.Trim(strings.TrimSpace(val), `"'`)
	switch {
	case key == "users" && val == "":
		return true
	case key == "oauth_token":
		if val != "" {
			info.HasFileOAuthToken = true
		}
	case key == "user" && val != "":
		info.Hosts[host] = val
		return false
	case inUsersBlock && indent >= 4 && strings.HasSuffix(trimmed, ":") && key != "":
		if info.Hosts[host] == "" {
			info.Hosts[host] = key
		}
	}
	return inUsersBlock
}

func leadingSpaces(line string) int {
	n := 0
	for _, r := range line {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 2
		default:
			return n
		}
	}
	return n
}

func ghOfflineConfigured(env localProbeEnv) (model.ConfiguredState, []string, []string) {
	info := inspectGHLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.HasEnvToken || len(info.Hosts) > 0 {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

func ghOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectGHLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if len(info.Hosts) == 0 {
		if env.hasAnyNonEmptyEnv("GH_TOKEN", "GITHUB_TOKEN") {
			return map[string]string{"hostname": "github.com"}, warnings, nil
		}
		return nil, warnings, nil
	}
	host := pickPrimaryHostname(info.Hosts)
	cur := map[string]string{"hostname": host}
	if user := info.Hosts[host]; user != "" {
		cur["user"] = user
	}
	if len(info.Hosts) > 1 {
		warnings = append(warnings, "multiple gh hosts configured; showing "+host)
	}
	return cur, warnings, nil
}

func pickPrimaryHostname(hosts map[string]string) string {
	if _, ok := hosts["github.com"]; ok {
		return "github.com"
	}
	names := make([]string, 0, len(hosts))
	for h := range hosts {
		names = append(names, h)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// --- glab local inspection ---

type glabLocalInfo struct {
	HasEnvToken   bool
	HasConfigFile bool
	GlobalHost    string
	EnvHost       string
	Hosts         map[string]glabHostEntry
}

type glabHostEntry struct {
	User     string
	HasToken bool
}

func inspectGLabLocal(env localProbeEnv) glabLocalInfo {
	info := glabLocalInfo{
		HasEnvToken: env.hasAnyNonEmptyEnv("GITLAB_TOKEN", "GITLAB_ACCESS_TOKEN", "OAUTH_TOKEN"),
		EnvHost:     env.envValue("GITLAB_HOST"),
		Hosts:       map[string]glabHostEntry{},
	}
	for _, path := range glabConfigCandidates(env) {
		if !fileExists(path) {
			continue
		}
		info.HasConfigFile = true
		parseGLabConfigFile(path, &info)
		break
	}
	return info
}

func glabConfigCandidates(env localProbeEnv) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if dir := env.envValue("GLAB_CONFIG_DIR"); dir != "" {
		add(filepath.Join(dir, "config.yml"))
	}
	if xdg := env.envValue("XDG_CONFIG_HOME"); xdg != "" {
		add(filepath.Join(xdg, "glab-cli", "config.yml"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".config", "glab-cli", "config.yml"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "glab-cli", "config.yml"))
	}
	return paths
}

// parseGLabConfigFile reads only global host, hostnames, usernames, and whether
// a token entry is non-empty. Plaintext token values are never retained.
func parseGLabConfigFile(path string, info *glabLocalInfo) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	inHosts := false
	hostIndent := -1
	var currentHost string

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		raw := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingSpaces(raw)
		if indent == 0 {
			inHosts = applyGLabTopLevelLine(info, trimmed)
			currentHost = ""
			hostIndent = -1
			continue
		}
		if !inHosts {
			continue
		}
		if hostIndent == -1 || indent == hostIndent {
			if host := parseYAMLSectionKey(trimmed); host != "" {
				hostIndent = indent
				currentHost = host
				if _, ok := info.Hosts[currentHost]; !ok {
					info.Hosts[currentHost] = glabHostEntry{}
				}
			}
			continue
		}
		if currentHost != "" {
			applyGLabHostField(info, currentHost, trimmed)
		}
	}
}

func applyGLabTopLevelLine(info *glabLocalInfo, trimmed string) bool {
	key, val, ok := strings.Cut(trimmed, ":")
	if !ok {
		return false
	}
	key = strings.TrimSpace(key)
	val = strings.Trim(strings.TrimSpace(val), `"'`)
	if key == "host" && val != "" {
		info.GlobalHost = val
		return false
	}
	return key == "hosts"
}

func applyGLabHostField(info *glabLocalInfo, host, trimmed string) {
	key, val, ok := strings.Cut(trimmed, ":")
	if !ok {
		return
	}
	key = strings.TrimSpace(key)
	val = strings.Trim(strings.TrimSpace(val), `"'`)
	entry := info.Hosts[host]
	switch key {
	case "user":
		entry.User = val
	case "token", "oauth2_refresh_token":
		if val != "" {
			entry.HasToken = true
		}
	}
	info.Hosts[host] = entry
}

func glabOfflineConfigured(env localProbeEnv) (model.ConfiguredState, []string, []string) {
	info := inspectGLabLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.HasEnvToken {
		return model.ConfiguredYes, warnings, nil
	}
	for _, entry := range info.Hosts {
		if entry.HasToken || entry.User != "" {
			return model.ConfiguredYes, warnings, nil
		}
	}
	return model.ConfiguredUnknown, warnings, nil
}

func glabOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectGLabLocal(env)
	warnings := []string{OfflineSkippedWarning}
	effective := info.EnvHost
	if effective == "" {
		effective = info.GlobalHost
	}
	if effective == "" && len(info.Hosts) > 0 {
		names := make([]string, 0, len(info.Hosts))
		for h := range info.Hosts {
			names = append(names, h)
		}
		sort.Strings(names)
		effective = names[0]
	}

	cur := map[string]string{}
	if effective != "" {
		cur["effective_host"] = effective
	}
	if info.GlobalHost != "" {
		cur["global_host"] = info.GlobalHost
	}
	if entry, ok := info.Hosts[effective]; ok && entry.User != "" {
		cur["user"] = entry.User
	}
	if len(cur) == 0 {
		return nil, warnings, nil
	}
	return cur, warnings, nil
}

// --- wrangler local inspection ---

type wranglerLocalInfo struct {
	HasEnvToken  bool
	HasAuthFile  bool
	AccountIDEnv string
}

func inspectWranglerLocal(env localProbeEnv) wranglerLocalInfo {
	hasEnv := env.hasAnyNonEmptyEnv("CLOUDFLARE_API_TOKEN") ||
		(env.hasAnyNonEmptyEnv("CLOUDFLARE_API_KEY") && env.hasAnyNonEmptyEnv("CLOUDFLARE_EMAIL"))
	info := wranglerLocalInfo{
		HasEnvToken:  hasEnv,
		AccountIDEnv: env.envValue("CLOUDFLARE_ACCOUNT_ID"),
	}
	for _, path := range wranglerConfigCandidates(env) {
		if nonEmptyFileExists(path) {
			info.HasAuthFile = true
			break
		}
	}
	return info
}

func wranglerConfigCandidates(env localProbeEnv) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if xdg := env.envValue("XDG_CONFIG_HOME"); xdg != "" {
		add(filepath.Join(xdg, ".wrangler", "config", "default.toml"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, ".wrangler", "config", "default.toml"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, "Library", "Preferences", ".wrangler", "config", "default.toml"))
		add(filepath.Join(home, ".wrangler", "config", "default.toml"))
		add(filepath.Join(home, ".config", ".wrangler", "config", "default.toml"))
	}
	return paths
}

func wranglerOfflineConfigured(env localProbeEnv) (model.ConfiguredState, []string, []string) {
	info := inspectWranglerLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.HasEnvToken || info.HasAuthFile {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

func wranglerOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectWranglerLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if !info.HasEnvToken && !info.HasAuthFile {
		return nil, warnings, nil
	}
	cur := map[string]string{"logged_in": "yes"}
	if info.AccountIDEnv != "" {
		cur["account_id"] = info.AccountIDEnv
	}
	return cur, warnings, nil
}

// --- vercel local inspection ---

type vercelLocalInfo struct {
	HasEnvToken bool
	HasAuthFile bool
	Scope       string
}

func inspectVercelLocal(env localProbeEnv) vercelLocalInfo {
	info := vercelLocalInfo{
		HasEnvToken: env.hasAnyNonEmptyEnv("VERCEL_TOKEN"),
	}
	for _, dir := range vercelConfigDirs(env) {
		if !info.HasAuthFile && nonEmptyFileExists(filepath.Join(dir, "auth.json")) {
			info.HasAuthFile = true
		}
		if info.Scope == "" {
			if data, err := os.ReadFile(filepath.Join(dir, "config.json")); err == nil {
				var cfg struct {
					CurrentTeam string `json:"currentTeam"`
				}
				if json.Unmarshal(data, &cfg) == nil {
					info.Scope = strings.TrimSpace(cfg.CurrentTeam)
				}
			}
		}
	}
	return info
}

func vercelConfigDirs(env localProbeEnv) []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		dirs = append(dirs, p)
	}
	if xdgData := env.envValue("XDG_DATA_HOME"); xdgData != "" {
		add(filepath.Join(xdgData, "com.vercel.cli"))
	}
	if xdgCfg := env.envValue("XDG_CONFIG_HOME"); xdgCfg != "" {
		add(filepath.Join(xdgCfg, "com.vercel.cli"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "com.vercel.cli"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".local", "share", "com.vercel.cli"))
		add(filepath.Join(home, ".config", "com.vercel.cli"))
	}
	return dirs
}

func vercelOfflineConfigured(env localProbeEnv) (model.ConfiguredState, []string, []string) {
	info := inspectVercelLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.HasEnvToken || info.HasAuthFile {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

func vercelOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectVercelLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.Scope == "" {
		return nil, warnings, nil
	}
	return map[string]string{"scope": info.Scope}, warnings, nil
}

// --- railway local inspection ---

type railwayLocalInfo struct {
	HasEnvToken  bool
	HasFileToken bool
	Email        string
	Name         string
}

func inspectRailwayLocal(env localProbeEnv) railwayLocalInfo {
	info := railwayLocalInfo{
		HasEnvToken: env.hasAnyNonEmptyEnv("RAILWAY_TOKEN", "RAILWAY_API_TOKEN"),
	}
	for _, path := range railwayConfigCandidates(env) {
		if !fileExists(path) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var cfg struct {
			User *struct {
				Email string      `json:"email"`
				Name  string      `json:"name"`
				Token presentBool `json:"token"`
			} `json:"user"`
		}
		if json.Unmarshal(data, &cfg) == nil && cfg.User != nil {
			info.HasFileToken = bool(cfg.User.Token)
			info.Email = strings.TrimSpace(cfg.User.Email)
			info.Name = strings.TrimSpace(cfg.User.Name)
		}
		break
	}
	return info
}

func railwayConfigCandidates(env localProbeEnv) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if explicit := env.envValue("RAILWAY_CONFIG_FILE"); explicit != "" {
		add(explicit)
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".railway", "config.json"))
	}
	return paths
}

func railwayOfflineConfigured(env localProbeEnv) (model.ConfiguredState, []string, []string) {
	info := inspectRailwayLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.HasEnvToken || info.HasFileToken || info.Email != "" {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

func railwayOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectRailwayLocal(env)
	warnings := []string{OfflineSkippedWarning}
	cur := map[string]string{}
	if info.Email != "" {
		cur["email"] = info.Email
	}
	if info.Name != "" {
		cur["name"] = info.Name
	}
	if len(cur) == 0 {
		return nil, warnings, nil
	}
	return cur, warnings, nil
}

// --- netlify local inspection ---

type netlifyLocalInfo struct {
	HasEnvToken  bool
	HasFileToken bool
	UserID       string
	Name         string
	Email        string
}

func inspectNetlifyLocal(env localProbeEnv) netlifyLocalInfo {
	info := netlifyLocalInfo{
		HasEnvToken: env.hasAnyNonEmptyEnv("NETLIFY_AUTH_TOKEN"),
	}
	for _, path := range netlifyConfigCandidates(env) {
		if !fileExists(path) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var cfg struct {
			UserID string `json:"userId"`
			Users  map[string]struct {
				Name  string      `json:"name"`
				Email string      `json:"email"`
				Auth  presentBool `json:"auth"`
			} `json:"users"`
		}
		if json.Unmarshal(data, &cfg) != nil {
			break
		}
		info.UserID = strings.TrimSpace(cfg.UserID)
		if info.UserID != "" {
			if user, ok := cfg.Users[info.UserID]; ok {
				info.Name = strings.TrimSpace(user.Name)
				info.Email = strings.TrimSpace(user.Email)
				info.HasFileToken = bool(user.Auth)
			}
		}
		if !info.HasFileToken {
			for uid, user := range cfg.Users {
				if user.Auth {
					info.HasFileToken = true
					if info.UserID == "" {
						info.UserID = uid
						info.Name = strings.TrimSpace(user.Name)
						info.Email = strings.TrimSpace(user.Email)
					}
					break
				}
			}
		}
		break
	}
	return info
}

func netlifyConfigCandidates(env localProbeEnv) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if xdg := env.envValue("XDG_CONFIG_HOME"); xdg != "" {
		add(filepath.Join(xdg, "netlify", "config.json"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "netlify", "config.json"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, "Library", "Preferences", "netlify", "config.json"))
		add(filepath.Join(home, ".config", "netlify", "config.json"))
		add(filepath.Join(home, ".netlify", "config.json"))
	}
	return paths
}

func netlifyOfflineConfigured(env localProbeEnv) (model.ConfiguredState, []string, []string) {
	info := inspectNetlifyLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if info.HasEnvToken || info.HasFileToken || info.UserID != "" {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

func netlifyOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectNetlifyLocal(env)
	warnings := []string{OfflineSkippedWarning}
	cur := map[string]string{}
	if info.UserID != "" {
		cur["user_id"] = info.UserID
	}
	if info.Name != "" {
		cur["name"] = info.Name
	}
	if info.Email != "" {
		cur["email"] = info.Email
	}
	if len(cur) == 0 {
		return nil, warnings, nil
	}
	return cur, warnings, nil
}
