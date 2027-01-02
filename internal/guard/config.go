// Package guard discovers, validates, and evaluates directory-scoped CLI
// context guardrail rules declared in .all-cli.yaml.
package guard

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/tools"
	"gopkg.in/yaml.v3"
)

const (
	// SupportedVersion is the only accepted schema version for .all-cli.yaml.
	SupportedVersion = 1
)

// ConfigFileNames lists the filenames discovered in priority order per directory.
var ConfigFileNames = []string{".all-cli.yaml", ".all-cli.yml"}

// Config represents a declarative guardrail file (.all-cli.yaml).
type Config struct {
	Version int                 `yaml:"version" json:"version"`
	Rules   map[string]ToolRule `yaml:"rules" json:"rules"`
}

// ToolRule defines required and forbidden context conditions for a single tool.
type ToolRule struct {
	RequireInstalled  bool              `yaml:"require_installed,omitempty" json:"require_installed,omitempty"`
	RequireConfigured bool              `yaml:"require_configured,omitempty" json:"require_configured,omitempty"`
	Require           map[string]string `yaml:"require,omitempty" json:"require,omitempty"`
	Forbid            map[string]string `yaml:"forbid,omitempty" json:"forbid,omitempty"`
}

// UnknownToolsError reports tool IDs in rules that are not in tools.DefaultRegistry().
type UnknownToolsError struct {
	IDs []string
}

func (e *UnknownToolsError) Error() string {
	quoted := make([]string, 0, len(e.IDs))
	for _, id := range e.IDs {
		quoted = append(quoted, fmt.Sprintf("%q", id))
	}
	if len(quoted) == 1 {
		return fmt.Sprintf("unknown tool ID %s", quoted[0])
	}
	return fmt.Sprintf("unknown tool IDs: %s", strings.Join(quoted, ", "))
}

// ConfigNotFoundError is returned when no .all-cli.yaml or .all-cli.yml is discovered.
type ConfigNotFoundError struct {
	StartDir     string
	GitRoot      string
	SearchedDirs []string
}

func (e *ConfigNotFoundError) Error() string {
	scope := EscapeControlChars(e.StartDir)
	if e.GitRoot != "" && e.GitRoot != e.StartDir {
		scope = fmt.Sprintf("%s up to git root %s", EscapeControlChars(e.StartDir), EscapeControlChars(e.GitRoot))
	}
	return fmt.Sprintf(
		"guard config (.all-cli.yaml or .all-cli.yml) not found in %s; create .all-cli.yaml or pass --config <path>",
		scope,
	)
}

// DiscoverConfigPath resolves the guard config file path.
// If explicitPath is set, it is returned directly. Otherwise discovery starts
// from dir (or the current working directory if dir is empty), walking upward
// up to the enclosing git root when inside a git repository, or checking only
// dir when outside a git repository.
func DiscoverConfigPath(explicitPath, dir string) (string, error) {
	if p := strings.TrimSpace(explicitPath); p != "" {
		return filepath.Clean(p), nil
	}

	startDir := strings.TrimSpace(dir)
	if startDir == "" {
		var err error
		startDir, err = os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve working directory: %w", err)
		}
	}
	absStart, err := filepath.Abs(startDir)
	if err != nil {
		return "", fmt.Errorf("resolve directory %s: %w", startDir, err)
	}
	info, err := os.Stat(absStart)
	if err != nil {
		return "", fmt.Errorf("inspect directory %s: %w", absStart, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("guard --dir %s is not a directory", absStart)
	}

	if found := findGuardConfigInDir(absStart); found != "" {
		return found, nil
	}

	gitRoot := findGitRoot(absStart)
	searched := make([]string, 0, 4)
	searched = append(searched, absStart)
	if gitRoot != "" && gitRoot != absStart {
		cur := filepath.Dir(absStart)
		for {
			searched = append(searched, cur)
			if found := findGuardConfigInDir(cur); found != "" {
				return found, nil
			}
			if cur == gitRoot {
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}

	return "", &ConfigNotFoundError{
		StartDir:     absStart,
		GitRoot:      gitRoot,
		SearchedDirs: searched,
	}
}

func findGuardConfigInDir(dir string) string {
	for _, name := range ConfigFileNames {
		candidate := filepath.Join(dir, name)
		stat, statErr := os.Stat(candidate)
		if statErr == nil && !stat.IsDir() {
			return candidate
		}
	}
	return ""
}

func findGitRoot(startDir string) string {
	cur := startDir
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

// LoadFile reads, parses, and strictly validates a guard config file.
func LoadFile(filePath string) (Config, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return Config{}, fmt.Errorf("read guard config %s: %w", EscapeControlChars(filePath), err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("invalid guard config %s: %w", EscapeControlChars(filePath), err)
	}
	return cfg, nil
}

// Parse strictly decodes and validates YAML bytes into a guard Config.
func Parse(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, fmt.Errorf("empty YAML document")
	}

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, fmt.Errorf("empty YAML document")
		}
		return Config{}, fmt.Errorf("parse YAML: %w", err)
	}

	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Config{}, fmt.Errorf("multiple YAML documents are not supported")
	}

	if err := validateConfig(&cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validateConfig(cfg *Config) error {
	if cfg.Version != SupportedVersion {
		return fmt.Errorf("unsupported version %d (expected %d)", cfg.Version, SupportedVersion)
	}
	if len(cfg.Rules) == 0 {
		return fmt.Errorf("rules must define at least one tool")
	}

	unknown := make([]string, 0)
	ids := cfg.ToolIDs()
	for _, id := range ids {
		if _, ok := tools.FindByID(id); !ok {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return &UnknownToolsError{IDs: unknown}
	}

	for _, id := range ids {
		rule := cfg.Rules[id]
		if err := normalizeAndValidateRule(id, &rule); err != nil {
			return err
		}
		cfg.Rules[id] = rule
	}
	return nil
}

func normalizeAndValidateRule(toolID string, rule *ToolRule) error {
	if !rule.RequireInstalled && !rule.RequireConfigured && len(rule.Require) == 0 && len(rule.Forbid) == 0 {
		return fmt.Errorf("rule for %q must specify at least one condition", toolID)
	}
	req, err := normalizePatternMap(toolID, "require", rule.Require)
	if err != nil {
		return err
	}
	forbid, err := normalizePatternMap(toolID, "forbid", rule.Forbid)
	if err != nil {
		return err
	}
	rule.Require = req
	rule.Forbid = forbid
	return nil
}

func normalizePatternMap(toolID, section string, raw map[string]string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(map[string]string, len(raw))
	for _, rawKey := range keys {
		key := strings.TrimSpace(rawKey)
		val := strings.TrimSpace(raw[rawKey])
		if key == "" || strings.ContainsAny(key, "\r\n\x00") {
			return nil, fmt.Errorf("rule %q %s contains invalid field name %q", toolID, section, rawKey)
		}
		if val == "" || strings.ContainsAny(val, "\r\n\x00") {
			return nil, fmt.Errorf("rule %q %s.%s must be a non-empty pattern", toolID, section, key)
		}
		if err := validateWildcard(val); err != nil {
			return nil, fmt.Errorf("rule %q %s.%s has invalid glob pattern %q: %w", toolID, section, EscapeControlChars(key), val, err)
		}
		out[key] = val
	}
	return out, nil
}

// ToolIDs returns all tool IDs declared in cfg.Rules in sorted order.
func (c Config) ToolIDs() []string {
	ids := make([]string, 0, len(c.Rules))
	for id := range c.Rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
