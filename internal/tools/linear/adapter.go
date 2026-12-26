// Package linear inspects Linear CLI authentication and workspace state in read-only mode.
package linear

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

const OfflineSkippedWarning = model.OfflineSkippedWarning

// Adapter inspects Linear CLI state without triggering interactive login or reading plaintext tokens.
type Adapter struct {
	runner           execx.Runner
	configCandidates func() ([]string, error)
	lookupEnv        func(string) (string, bool)
	userHomeDir      func() (string, error)
}

// New returns a Linear CLI adapter backed by runner and standard OS config paths.
func New(runner execx.Runner) Adapter {
	return Adapter{
		runner:           runner,
		configCandidates: ConfigCandidates,
		lookupEnv:        os.LookupEnv,
		userHomeDir:      os.UserHomeDir,
	}
}

// LocalState holds non-secret metadata inferred from local files and env presence.
type LocalState struct {
	HasEnvToken        bool
	HasFileCredentials bool
	ConfigPath         string
	Workspace          string
	Organization       string
	Team               string
	User               string
	Email              string
	Workspaces         []string
}

// Identity holds non-secret account/workspace metadata from CLI or local config.
type Identity struct {
	Authenticated bool
	Workspace     string
	Organization  string
	Team          string
	User          string
	Email         string
	ConfigPath    string
}

// ConfigCandidates returns cross-platform Linear CLI configuration and credential file paths.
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
	addDir := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		for _, name := range []string{"credentials.toml", "linear.toml", "config.toml", "config.json"} {
			add(filepath.Join(dir, "linear", name))
		}
	}

	if explicit, ok := lookupEnv("LINEAR_CONFIG_PATH"); ok {
		add(explicit)
	}
	if xdg, ok := lookupEnv("XDG_CONFIG_HOME"); ok {
		addDir(xdg)
	}
	if cfgDir, err := userConfigDir(); err == nil {
		addDir(cfgDir)
	}
	home, err := userHomeDir()
	if err != nil {
		if len(out) > 0 {
			return out, nil
		}
		return nil, err
	}
	addDir(filepath.Join(home, ".config"))
	add(filepath.Join(home, ".linear.toml"))
	add(filepath.Join(home, ".linear.json"))
	return out, nil
}

// Configured reports whether Linear CLI is authenticated or locally configured.
func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	id, warnings, errs, err := a.Status(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return id.Authenticated, warnings, errs, nil
}

// Current returns non-secret active Linear workspace, organization, team, and user fields.
func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	id, warnings, errs, err := a.Status(ctx)
	if err != nil {
		return nil, warnings, errs, err
	}
	return identityMap(id), warnings, errs, nil
}

// OfflineConfigured infers Linear configuration from local config and env presence without shelling out.
func (a Adapter) OfflineConfigured() (model.ConfiguredState, []string, []string) {
	local := a.InspectLocal()
	warnings := []string{OfflineSkippedWarning}
	if local.HasEnvToken || local.HasFileCredentials {
		return model.ConfiguredYes, warnings, nil
	}
	return model.ConfiguredUnknown, warnings, nil
}

// OfflineCurrent returns non-secret local Linear metadata without shelling out.
func (a Adapter) OfflineCurrent() (map[string]string, []string, []string) {
	local := a.InspectLocal()
	warnings := []string{OfflineSkippedWarning}
	cur := localMetadataMap(local)
	if len(cur) == 0 {
		return nil, warnings, nil
	}
	return cur, warnings, nil
}

// CredentialStorage detects how Linear credentials are supplied without reading secret values.
func (a Adapter) CredentialStorage() model.CredentialStorageKind {
	local := a.InspectLocal()
	if local.HasEnvToken {
		return model.CredentialStorageEnv
	}
	if local.HasFileCredentials {
		return model.CredentialStorageFile
	}
	return model.CredentialStorageUnknown
}

// Status checks Linear auth status using non-interactive read-only CLI output and local config.
func (a Adapter) Status(ctx context.Context) (Identity, []string, []string, error) {
	local := a.InspectLocal()
	res := a.runner.Run(ctx, "linear", "auth", "whoami")
	if isContextError(res.Err) {
		return Identity{}, nil, []string{execx.ErrMessage(res)}, res.Err
	}

	text := execx.StdoutOrStderr(res)
	if res.Err == nil && strings.TrimSpace(text) != "" {
		if id, ok := parseWhoamiOutput(text); ok {
			mergeLocal(&id, local)
			return id, nil, nil, nil
		}
	}

	if isUnauthenticatedText(text) {
		var warnings []string
		if local.HasEnvToken || local.HasFileCredentials {
			warnings = append(warnings, "linear auth whoami reported unauthenticated; local credentials may be invalid or expired")
		}
		return Identity{Authenticated: false}, warnings, nil, nil
	}

	if local.HasEnvToken || local.HasFileCredentials {
		id := identityFromLocal(local)
		var warnings []string
		if res.Err != nil {
			warnings = append(warnings, "linear auth whoami unavailable; inferred from local configuration")
		}
		return id, warnings, nil, nil
	}

	if res.Err != nil && !looksLikeUnsupportedSubcommand(text) {
		msg := execx.ErrMessage(res)
		return Identity{}, nil, []string{msg}, res.Err
	}
	return Identity{}, nil, nil, nil
}

// InspectLocal checks environment variable presence and local config files without reading secrets.
func (a Adapter) InspectLocal() LocalState {
	lookupEnv := a.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	state := LocalState{}
	for _, key := range []string{"LINEAR_API_KEY", "LINEAR_TOKEN"} {
		if v, ok := lookupEnv(key); ok && strings.TrimSpace(v) != "" {
			state.HasEnvToken = true
			break
		}
	}

	candidatesFn := a.configCandidates
	if candidatesFn == nil {
		candidatesFn = ConfigCandidates
	}
	candidates, err := candidatesFn()
	if err != nil {
		return state
	}

	wsSet := map[string]bool{}
	for _, path := range candidates {
		stat, err := os.Stat(path)
		if err != nil || stat.IsDir() {
			continue
		}
		if state.ConfigPath == "" {
			state.ConfigPath = a.abbreviateHome(path)
		}
		parseLocalConfigFile(path, &state, wsSet)
	}
	for ws := range wsSet {
		state.Workspaces = append(state.Workspaces, ws)
	}
	sort.Strings(state.Workspaces)
	if state.Workspace == "" && len(state.Workspaces) == 1 {
		state.Workspace = state.Workspaces[0]
	}
	return state
}

type presentFlag bool

func (p *presentFlag) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	*p = len(trimmed) > 0 && trimmed != "null" && trimmed != `""`
	return nil
}

type localJSONConfig struct {
	Workspace        string      `json:"workspace"`
	DefaultWorkspace string      `json:"default_workspace"`
	Organization     string      `json:"organization"`
	Org              string      `json:"org"`
	Team             string      `json:"team"`
	TeamKey          string      `json:"team_key"`
	User             string      `json:"user"`
	Email            string      `json:"email"`
	APIKey           presentFlag `json:"api_key"`
	APIKeyCamel      presentFlag `json:"apiKey"`
	Token            presentFlag `json:"token"`
	AccessToken      presentFlag `json:"access_token"`
}

func parseLocalConfigFile(path string, state *LocalState, wsSet map[string]bool) {
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		var cfg localJSONConfig
		if err := json.Unmarshal(data, &cfg); err != nil {
			return
		}
		if cfg.APIKey || cfg.APIKeyCamel || cfg.Token || cfg.AccessToken {
			state.HasFileCredentials = true
		}
		state.Workspace = execx.FirstNonEmpty(state.Workspace, sanitizeNonSecretValue(cfg.Workspace), sanitizeNonSecretValue(cfg.DefaultWorkspace))
		state.Organization = execx.FirstNonEmpty(state.Organization, sanitizeNonSecretValue(cfg.Organization), sanitizeNonSecretValue(cfg.Org))
		state.Team = execx.FirstNonEmpty(state.Team, sanitizeNonSecretValue(cfg.Team), sanitizeNonSecretValue(cfg.TeamKey))
		state.User = execx.FirstNonEmpty(state.User, sanitizeNonSecretValue(cfg.User))
		state.Email = execx.FirstNonEmpty(state.Email, sanitizeNonSecretValue(cfg.Email))
		return
	}

	isCredentialsFile := strings.EqualFold(filepath.Base(path), "credentials.toml")
	parseLocalTOMLFile(path, isCredentialsFile, state, wsSet)
}

func parseLocalTOMLFile(path string, isCredentialsFile bool, state *LocalState, wsSet map[string]bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := stripTOMLComment(scanner.Text())
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		rawKey, rawVal, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.Trim(strings.TrimSpace(rawKey), `"'`)
		val := strings.Trim(strings.TrimSpace(rawVal), `"'`)
		if key == "" || val == "" {
			continue
		}
		if isCredentialsFile {
			applyCredentialsTOMLEntry(key, val, state, wsSet)
			continue
		}
		applyTOMLEntry(key, val, state)
	}
}

// applyCredentialsTOMLEntry isolates credentials.toml from generic config keys
// so workspace slugs like "org" or "team" mapped to API keys can never copy
// credential values into metadata fields.
func applyCredentialsTOMLEntry(key, val string, state *LocalState, wsSet map[string]bool) {
	if key == "default" {
		if slug := sanitizeNonSecretValue(val); slug != "" {
			state.Workspace = execx.FirstNonEmpty(state.Workspace, slug)
		}
		return
	}
	// Every other key in credentials.toml maps a workspace slug to a secret key.
	// Record credential presence and the workspace slug (key) only; discard val.
	state.HasFileCredentials = true
	if slug := sanitizeNonSecretValue(key); slug != "" {
		wsSet[slug] = true
	}
}

func applyTOMLEntry(key, val string, state *LocalState) {
	lower := strings.ToLower(key)
	switch lower {
	case "api_key", "apikey", "token", "access_token", "secret":
		// Record presence only; never store or expose the value.
		state.HasFileCredentials = true
		return
	}
	safe := sanitizeNonSecretValue(val)
	if safe == "" {
		return
	}
	switch lower {
	case "default", "default_workspace", "workspace":
		state.Workspace = execx.FirstNonEmpty(state.Workspace, safe)
	case "organization", "org":
		state.Organization = execx.FirstNonEmpty(state.Organization, safe)
	case "team", "team_key", "team_id":
		state.Team = execx.FirstNonEmpty(state.Team, safe)
	case "user", "username":
		state.User = execx.FirstNonEmpty(state.User, safe)
	case "email":
		state.Email = execx.FirstNonEmpty(state.Email, safe)
	}
}

func looksLikeSecretToken(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "lin_api_") || strings.Contains(lower, "lin_oauth_") {
		return true
	}
	for _, prefix := range []string{"bearer ", "ghp_", "gho_", "ghu_", "ghs_", "glpat-", "sk-", "xoxb-", "xoxp-"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func sanitizeNonSecretValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || looksLikeSecretToken(trimmed) {
		return ""
	}
	return trimmed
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

func stripTOMLComment(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return ""
	}
	inQuote := byte(0)
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || trimmed[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == '#' {
			return strings.TrimSpace(trimmed[:i])
		}
	}
	return trimmed
}

type whoamiJSON struct {
	Workspace    string `json:"workspace"`
	Organization string `json:"organization"`
	Org          string `json:"org"`
	Team         string `json:"team"`
	User         string `json:"user"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	Viewer       *struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"viewer"`
}

func parseWhoamiOutput(text string) (Identity, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || isUnauthenticatedText(trimmed) || looksLikeUnsupportedSubcommand(trimmed) {
		return Identity{}, false
	}
	if strings.HasPrefix(trimmed, "{") {
		if id, ok := parseWhoamiJSON(trimmed); ok {
			return id, true
		}
	}

	id := Identity{}
	for _, rawLine := range strings.Split(trimmed, "\n") {
		applyWhoamiLine(&id, strings.TrimSpace(rawLine))
	}
	if hasIdentityFields(id) {
		id.Authenticated = true
		return id, true
	}
	return Identity{}, false
}

func parseWhoamiJSON(trimmed string) (Identity, bool) {
	var payload whoamiJSON
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return Identity{}, false
	}
	id := Identity{
		Workspace:    sanitizeNonSecretValue(payload.Workspace),
		Organization: execx.FirstNonEmpty(sanitizeNonSecretValue(payload.Organization), sanitizeNonSecretValue(payload.Org)),
		Team:         sanitizeNonSecretValue(payload.Team),
		User:         execx.FirstNonEmpty(sanitizeNonSecretValue(payload.User), sanitizeNonSecretValue(payload.Name)),
		Email:        sanitizeNonSecretValue(payload.Email),
	}
	if payload.Viewer != nil {
		id.User = execx.FirstNonEmpty(id.User, sanitizeNonSecretValue(payload.Viewer.Name))
		id.Email = execx.FirstNonEmpty(id.Email, sanitizeNonSecretValue(payload.Viewer.Email))
	}
	if !hasIdentityFields(id) {
		return Identity{}, false
	}
	id.Authenticated = true
	return id, true
}

func applyWhoamiLine(id *Identity, line string) {
	if line == "" {
		return
	}
	if key, val, ok := strings.Cut(line, ":"); ok {
		val = sanitizeNonSecretValue(val)
		if val == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "workspace":
			id.Workspace = execx.FirstNonEmpty(id.Workspace, val)
		case "organization", "org":
			id.Organization = execx.FirstNonEmpty(id.Organization, val)
		case "team", "default team":
			id.Team = execx.FirstNonEmpty(id.Team, val)
		case "user", "name", "logged in as", "authenticated as":
			id.User = execx.FirstNonEmpty(id.User, val)
		case "email":
			id.Email = execx.FirstNonEmpty(id.Email, val)
		}
		return
	}
	lower := strings.ToLower(line)
	for _, prefix := range []string{"logged in as ", "authenticated as "} {
		if strings.HasPrefix(lower, prefix) {
			val := sanitizeNonSecretValue(line[len(prefix):])
			if val == "" {
				continue
			}
			if strings.Contains(val, "@") {
				id.Email = execx.FirstNonEmpty(id.Email, val)
			} else {
				id.User = execx.FirstNonEmpty(id.User, val)
			}
		}
	}
}

func hasIdentityFields(id Identity) bool {
	return id.Workspace != "" || id.Organization != "" || id.Team != "" || id.User != "" || id.Email != ""
}

func mergeLocal(id *Identity, local LocalState) {
	id.Workspace = execx.FirstNonEmpty(id.Workspace, local.Workspace)
	id.Organization = execx.FirstNonEmpty(id.Organization, local.Organization)
	id.Team = execx.FirstNonEmpty(id.Team, local.Team)
	id.User = execx.FirstNonEmpty(id.User, local.User)
	id.Email = execx.FirstNonEmpty(id.Email, local.Email)
	id.ConfigPath = execx.FirstNonEmpty(id.ConfigPath, local.ConfigPath)
}

func identityFromLocal(local LocalState) Identity {
	return Identity{
		Authenticated: local.HasEnvToken || local.HasFileCredentials,
		Workspace:     local.Workspace,
		Organization:  local.Organization,
		Team:          local.Team,
		User:          local.User,
		Email:         local.Email,
		ConfigPath:    local.ConfigPath,
	}
}

func identityMap(id Identity) map[string]string {
	cur := map[string]string{}
	if id.Workspace != "" {
		cur["workspace"] = id.Workspace
	}
	if id.Organization != "" {
		cur["organization"] = id.Organization
	}
	if id.Team != "" {
		cur["team"] = id.Team
	}
	if id.User != "" {
		cur["user"] = id.User
	}
	if id.Email != "" {
		cur["email"] = id.Email
	}
	if id.ConfigPath != "" {
		cur["config_path"] = id.ConfigPath
	}
	if len(cur) == 0 {
		return nil
	}
	return cur
}

func localMetadataMap(local LocalState) map[string]string {
	return identityMap(identityFromLocal(local))
}

func isContextError(err error) bool {
	return err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
}

func isUnauthenticatedText(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	return strings.Contains(lower, "not logged in") ||
		strings.Contains(lower, "not authenticated") ||
		strings.Contains(lower, "unauthenticated") ||
		strings.Contains(lower, "no api key") ||
		strings.Contains(lower, "invalid api key") ||
		strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "run `linear auth login`") ||
		strings.Contains(lower, "linear auth login")
}

func looksLikeUnsupportedSubcommand(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "unknown command") ||
		strings.Contains(lower, "unrecognized subcommand") ||
		strings.Contains(lower, "usage:")
}
