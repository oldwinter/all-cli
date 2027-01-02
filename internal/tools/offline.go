package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools/gh"
	"github.com/oldwinter/all-cli/internal/tools/glab"
)

// OfflineSkippedWarning is attached when --offline skips network verification.
const OfflineSkippedWarning = model.OfflineSkippedWarning

const maxConfigScanLineBytes = 1 << 20

type localProbeEnv struct {
	lookupEnv     func(string) (string, bool)
	userConfigDir func() (string, error)
	userHomeDir   func() (string, error)
	scope         *evalScope
}

func defaultLocalProbeEnv() localProbeEnv {
	return localProbeEnv{
		lookupEnv:     os.LookupEnv,
		userConfigDir: os.UserConfigDir,
		userHomeDir:   os.UserHomeDir,
	}
}

func localProbeEnvFor(ctx context.Context) localProbeEnv {
	env := defaultLocalProbeEnv()
	env.scope = evalScopeFromContext(ctx)
	return env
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
	present, err := execx.HasJSONValue(data)
	if err != nil {
		*p = false
		return err
	}
	*p = presentBool(present)
	return nil
}

// parseYAMLScalarValue normalizes a simple YAML scalar value, stripping
// unquoted inline comments, matching outer quotes, and treating unquoted null/~
// as empty. Callers inspecting token keys must only test for non-emptiness and
// never retain the returned string.
func parseYAMLScalarValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if quote := trimmed[0]; quote == '"' || quote == '\'' {
		if end := findClosingYAMLQuote(trimmed, quote); end > 0 {
			return strings.TrimSpace(trimmed[1:end])
		}
		return strings.TrimSpace(strings.Trim(trimmed, `"'`))
	}
	uncommented := stripUnquotedYAMLComment(trimmed)
	switch strings.ToLower(uncommented) {
	case "", "null", "~":
		return ""
	default:
		return uncommented
	}
}

func findClosingYAMLQuote(s string, quote byte) int {
	for i := 1; i < len(s); i++ {
		if quote == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] == quote {
			if quote == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i
		}
	}
	return -1
}

func stripUnquotedYAMLComment(s string) string {
	if strings.HasPrefix(s, "#") {
		return ""
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// --- gh local inspection ---

type ghLocalHost struct {
	ActiveUser  string
	Users       []string
	GitProtocol string
	HasToken    bool
}

type ghLocalInfo struct {
	HasEnvToken       bool
	HasPublicEnvToken bool
	HasFileOAuthToken bool
	EnvHost           string
	HasHostsFile      bool
	Hosts             map[string]ghLocalHost
}

func inspectGHLocal(env localProbeEnv) ghLocalInfo {
	return scopeMemo(env.scope, "gh-local", func() ghLocalInfo {
		return inspectGHLocalUncached(env)
	})
}

func inspectGHLocalUncached(env localProbeEnv) ghLocalInfo {
	hasPublic := env.hasAnyNonEmptyEnv("GH_TOKEN", "GITHUB_TOKEN")
	info := ghLocalInfo{
		HasPublicEnvToken: hasPublic,
		HasEnvToken:       hasPublic || env.hasAnyNonEmptyEnv("GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"),
		EnvHost:           env.envValue("GH_HOST"),
		Hosts:             map[string]ghLocalHost{},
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
	scanner.Buffer(make([]byte, 0, 4096), maxConfigScanLineBytes)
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
					info.Hosts[currentHost] = ghLocalHost{}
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

func appendUniqueUser(users []string, login string) []string {
	if login == "" {
		return users
	}
	for _, existing := range users {
		if existing == login {
			return users
		}
	}
	return append(users, login)
}

func applyGHHostLine(info *ghLocalInfo, host, trimmed string, indent int, inUsersBlock bool) bool {
	key, rawVal, ok := strings.Cut(trimmed, ":")
	if !ok {
		return inUsersBlock
	}
	key = strings.Trim(strings.TrimSpace(key), `"'`)
	val := parseYAMLScalarValue(rawVal)
	entry := info.Hosts[host]
	nextInUsers := inUsersBlock
	switch {
	case key == "users" && val == "":
		nextInUsers = true
	case key == "oauth_token":
		if val != "" {
			info.HasFileOAuthToken = true
			entry.HasToken = true
		}
	case key == "git_protocol" && val != "":
		entry.GitProtocol = val
	case key == "user" && val != "":
		entry.ActiveUser = val
		entry.Users = appendUniqueUser(entry.Users, val)
		nextInUsers = false
	case inUsersBlock && indent >= 4 && strings.HasSuffix(trimmed, ":") && key != "":
		entry.Users = appendUniqueUser(entry.Users, key)
		if entry.ActiveUser == "" {
			entry.ActiveUser = key
		}
	}
	info.Hosts[host] = entry
	return nextInUsers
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

func ghOfflineEnvHost(info ghLocalInfo) string {
	if !info.HasEnvToken {
		return ""
	}
	if info.EnvHost != "" {
		return info.EnvHost
	}
	if info.HasPublicEnvToken {
		return "github.com"
	}
	return ""
}

func ghOfflineCurrent(env localProbeEnv) (map[string]string, []string, []string) {
	info := inspectGHLocal(env)
	warnings := []string{OfflineSkippedWarning}
	if len(info.Hosts) == 0 {
		if host := ghOfflineEnvHost(info); host != "" {
			return map[string]string{"hostname": host}, warnings, nil
		}
		return nil, warnings, nil
	}
	host := pickPrimaryHostname(info.Hosts)
	explicitHost := false
	if info.EnvHost != "" {
		if _, ok := info.Hosts[info.EnvHost]; ok {
			host = info.EnvHost
			explicitHost = true
		}
	}
	cur := map[string]string{"hostname": host}
	if user := info.Hosts[host].ActiveUser; user != "" {
		cur["user"] = user
	}
	if len(info.Hosts) > 1 && !explicitHost {
		warnings = append(warnings, "multiple gh hosts configured; showing "+host)
	}
	return cur, warnings, nil
}

// GHOfflineStatus constructs a gh.Status snapshot purely from local config and env presence.
func GHOfflineStatus() (gh.Status, []string, []string) {
	return ghOfflineStatus(defaultLocalProbeEnv())
}

func ghOfflineStatus(env localProbeEnv) (gh.Status, []string, []string) {
	info := inspectGHLocal(env)
	warnings := []string{OfflineSkippedWarning}
	out := gh.Status{Hosts: []gh.Host{}}

	if len(info.Hosts) == 0 {
		if host := ghOfflineEnvHost(info); host != "" {
			out.Hosts = append(out.Hosts, gh.Host{
				Hostname: host,
				Accounts: []gh.Account{{
					Active:      true,
					State:       "unknown",
					TokenSource: "env",
				}},
			})
		}
		return out, warnings, nil
	}

	hostnames := make([]string, 0, len(info.Hosts))
	for h := range info.Hosts {
		hostnames = append(hostnames, h)
	}
	sort.Strings(hostnames)

	for _, hostname := range hostnames {
		entry := info.Hosts[hostname]
		out.Hosts = append(out.Hosts, gh.Host{
			Hostname: hostname,
			Accounts: buildOfflineGHAccounts(entry, info.HasEnvToken),
		})
	}
	return out, warnings, nil
}

func buildOfflineGHAccounts(entry ghLocalHost, hasEnvToken bool) []gh.Account {
	tokenSource := "keyring"
	if hasEnvToken {
		tokenSource = "env"
	} else if entry.HasToken {
		tokenSource = "hosts.yml"
	}
	if len(entry.Users) == 0 {
		return nil
	}
	users := append([]string(nil), entry.Users...)
	sort.Slice(users, func(i, j int) bool {
		iActive := users[i] == entry.ActiveUser
		jActive := users[j] == entry.ActiveUser
		if iActive != jActive {
			return iActive
		}
		return users[i] < users[j]
	})
	accounts := make([]gh.Account, 0, len(users))
	for _, login := range users {
		accounts = append(accounts, gh.Account{
			Login:       login,
			Active:      login == entry.ActiveUser,
			State:       "unknown",
			GitProtocol: entry.GitProtocol,
			TokenSource: tokenSource,
		})
	}
	return accounts
}

func pickPrimaryHostname(hosts map[string]ghLocalHost) string {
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
	User        string
	HasToken    bool
	GitProtocol string
	APIProtocol string
}

func inspectGLabLocal(env localProbeEnv) glabLocalInfo {
	return scopeMemo(env.scope, "glab-local", func() glabLocalInfo {
		return inspectGLabLocalUncached(env)
	})
}

func inspectGLabLocalUncached(env localProbeEnv) glabLocalInfo {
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
	scanner.Buffer(make([]byte, 0, 4096), maxConfigScanLineBytes)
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
	key, rawVal, ok := strings.Cut(trimmed, ":")
	if !ok {
		return false
	}
	key = strings.TrimSpace(key)
	val := parseYAMLScalarValue(rawVal)
	if key == "host" && val != "" {
		info.GlobalHost = val
		return false
	}
	return key == "hosts"
}

func applyGLabHostField(info *glabLocalInfo, host, trimmed string) {
	key, rawVal, ok := strings.Cut(trimmed, ":")
	if !ok {
		return
	}
	key = strings.TrimSpace(key)
	val := parseYAMLScalarValue(rawVal)
	entry := info.Hosts[host]
	switch key {
	case "user":
		entry.User = val
	case "git_protocol":
		entry.GitProtocol = val
	case "api_protocol":
		entry.APIProtocol = val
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

// GLabOfflineList constructs a glab.List snapshot purely from local config and env presence.
func GLabOfflineList() (glab.List, []string, []string) {
	return glabOfflineList(defaultLocalProbeEnv())
}

func glabOfflineList(env localProbeEnv) (glab.List, []string, []string) {
	info := inspectGLabLocal(env)
	warnings := []string{OfflineSkippedWarning}
	instances := []glab.Instance{}

	if len(info.Hosts) == 0 {
		if info.HasEnvToken {
			host := execx.FirstNonEmpty(info.EnvHost, info.GlobalHost, "gitlab.com")
			instances = append(instances, glab.Instance{
				Host:     host,
				HasToken: true,
				OK:       false,
			})
		}
		return glab.List{Instances: instances}, warnings, nil
	}

	hosts := make([]string, 0, len(info.Hosts))
	for h := range info.Hosts {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	for _, host := range hosts {
		entry := info.Hosts[host]
		hasToken := entry.HasToken || (info.HasEnvToken && (info.EnvHost == "" || info.EnvHost == host))
		instances = append(instances, glab.Instance{
			Host:        host,
			User:        entry.User,
			GitProtocol: entry.GitProtocol,
			APIProtocol: entry.APIProtocol,
			HasToken:    hasToken,
			OK:          false,
		})
	}
	return glab.List{Instances: instances}, warnings, nil
}

// --- wrangler local inspection ---

type wranglerLocalInfo struct {
	HasEnvToken  bool
	HasAuthFile  bool
	AccountIDEnv string
}

func inspectWranglerLocal(env localProbeEnv) wranglerLocalInfo {
	return scopeMemo(env.scope, "wrangler-local", func() wranglerLocalInfo {
		return inspectWranglerLocalUncached(env)
	})
}

func inspectWranglerLocalUncached(env localProbeEnv) wranglerLocalInfo {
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
	if appData := env.envValue("APPDATA"); appData != "" {
		add(filepath.Join(appData, "xdg.config", ".wrangler", "config", "default.toml"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "xdg.config", ".wrangler", "config", "default.toml"))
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
	return scopeMemo(env.scope, "vercel-local", func() vercelLocalInfo {
		return inspectVercelLocalUncached(env)
	})
}

func inspectVercelLocalUncached(env localProbeEnv) vercelLocalInfo {
	info := vercelLocalInfo{
		HasEnvToken: env.hasAnyNonEmptyEnv("VERCEL_TOKEN"),
	}
	for _, authPath := range vercelAuthCandidates(env) {
		if nonEmptyFileExists(authPath) {
			info.HasAuthFile = true
			break
		}
	}
	for _, cfgPath := range vercelConfigCandidates(env) {
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		var cfg struct {
			CurrentTeam string `json:"currentTeam"`
		}
		if json.Unmarshal(data, &cfg) == nil && strings.TrimSpace(cfg.CurrentTeam) != "" {
			info.Scope = strings.TrimSpace(cfg.CurrentTeam)
			break
		}
	}
	return info
}

func vercelAuthCandidates(env localProbeEnv) []string {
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
	if xdgData := env.envValue("XDG_DATA_HOME"); xdgData != "" {
		add(filepath.Join(xdgData, "com.vercel.cli", "auth.json"))
	}
	if xdgCfg := env.envValue("XDG_CONFIG_HOME"); xdgCfg != "" {
		add(filepath.Join(xdgCfg, "com.vercel.cli", "auth.json"))
	}
	if appData := env.envValue("APPDATA"); appData != "" {
		add(filepath.Join(appData, "com.vercel.cli", "Data", "auth.json"))
		add(filepath.Join(appData, "com.vercel.cli", "auth.json"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "com.vercel.cli", "Data", "auth.json"))
		add(filepath.Join(cfgDir, "com.vercel.cli", "auth.json"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".local", "share", "com.vercel.cli", "auth.json"))
		add(filepath.Join(home, ".config", "com.vercel.cli", "auth.json"))
	}
	return paths
}

func vercelConfigCandidates(env localProbeEnv) []string {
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
	if xdgCfg := env.envValue("XDG_CONFIG_HOME"); xdgCfg != "" {
		add(filepath.Join(xdgCfg, "com.vercel.cli", "config.json"))
	}
	if xdgData := env.envValue("XDG_DATA_HOME"); xdgData != "" {
		add(filepath.Join(xdgData, "com.vercel.cli", "config.json"))
	}
	if appData := env.envValue("APPDATA"); appData != "" {
		add(filepath.Join(appData, "com.vercel.cli", "Config", "config.json"))
		add(filepath.Join(appData, "com.vercel.cli", "config.json"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "com.vercel.cli", "Config", "config.json"))
		add(filepath.Join(cfgDir, "com.vercel.cli", "config.json"))
	}
	if home, err := env.userHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".config", "com.vercel.cli", "config.json"))
		add(filepath.Join(home, ".local", "share", "com.vercel.cli", "config.json"))
	}
	return paths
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
	return scopeMemo(env.scope, "railway-local", func() railwayLocalInfo {
		return inspectRailwayLocalUncached(env)
	})
}

func inspectRailwayLocalUncached(env localProbeEnv) railwayLocalInfo {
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
	return scopeMemo(env.scope, "netlify-local", func() netlifyLocalInfo {
		return inspectNetlifyLocalUncached(env)
	})
}

func inspectNetlifyLocalUncached(env localProbeEnv) netlifyLocalInfo {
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
			uids := make([]string, 0, len(cfg.Users))
			for uid := range cfg.Users {
				uids = append(uids, uid)
			}
			sort.Strings(uids)
			for _, uid := range uids {
				user := cfg.Users[uid]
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
	if appData := env.envValue("APPDATA"); appData != "" {
		add(filepath.Join(appData, "netlify", "Config", "config.json"))
		add(filepath.Join(appData, "netlify", "config.json"))
	}
	if cfgDir, err := env.userConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		add(filepath.Join(cfgDir, "netlify", "Config", "config.json"))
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
