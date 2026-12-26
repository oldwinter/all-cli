// Package profile loads, validates, plans, and applies named multi-tool
// context profiles.
package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// SupportedVersion is the only accepted schema version for profiles.yaml.
	SupportedVersion = 1
	// EnvProfilesPath overrides the default profiles.yaml path when --config is unset.
	EnvProfilesPath = "ALL_CLI_PROFILES_PATH"
)

// CanonicalToolOrder defines the deterministic execution order for profile steps.
var CanonicalToolOrder = []string{"kubectl", "docker", "gh", "glab", "argocd", "kargo"}

// Config represents the top-level profiles YAML document.
type Config struct {
	Version  int                `yaml:"version" json:"version"`
	Profiles map[string]Profile `yaml:"profiles" json:"profiles"`
}

// Profile declares target contexts for a subset of switchable CLI tools.
type Profile struct {
	Description string         `yaml:"description,omitempty" json:"description,omitempty"`
	Kubectl     *KubectlTarget `yaml:"kubectl,omitempty" json:"kubectl,omitempty"`
	Docker      *DockerTarget  `yaml:"docker,omitempty" json:"docker,omitempty"`
	GH          *GHTarget      `yaml:"gh,omitempty" json:"gh,omitempty"`
	GLab        *GLabTarget    `yaml:"glab,omitempty" json:"glab,omitempty"`
	ArgoCD      *ArgoCDTarget  `yaml:"argocd,omitempty" json:"argocd,omitempty"`
	Kargo       *KargoTarget   `yaml:"kargo,omitempty" json:"kargo,omitempty"`
}

// KubectlTarget switches the kubectl context and/or default namespace.
type KubectlTarget struct {
	Context   string `yaml:"context,omitempty" json:"context,omitempty"`
	Namespace string `yaml:"namespace,omitempty" json:"namespace,omitempty"`
}

// DockerTarget switches the active Docker context.
type DockerTarget struct {
	Context string `yaml:"context" json:"context"`
}

// GHTarget switches the active GitHub CLI account for a host.
type GHTarget struct {
	Hostname string `yaml:"hostname" json:"hostname"`
	User     string `yaml:"user" json:"user"`
}

// GLabTarget sets the global default GitLab host.
type GLabTarget struct {
	Host string `yaml:"host" json:"host"`
}

// ArgoCDTarget switches the active Argo CD context.
type ArgoCDTarget struct {
	Context string `yaml:"context" json:"context"`
}

// KargoTarget sets or unsets the default Kargo project.
type KargoTarget struct {
	Project string `yaml:"project,omitempty" json:"project,omitempty"`
	Unset   bool   `yaml:"unset,omitempty" json:"unset,omitempty"`
}

// PathEnv injects OS environment and directory lookups for deterministic testing.
type PathEnv struct {
	Getenv        func(string) string
	UserConfigDir func() (string, error)
	UserHomeDir   func() (string, error)
	Stat          func(string) (os.FileInfo, error)
}

func (e PathEnv) withDefaults() PathEnv {
	if e.Getenv == nil {
		e.Getenv = os.Getenv
	}
	if e.UserConfigDir == nil {
		e.UserConfigDir = os.UserConfigDir
	}
	if e.UserHomeDir == nil {
		e.UserHomeDir = os.UserHomeDir
	}
	if e.Stat == nil {
		e.Stat = os.Stat
	}
	return e
}

// ConfigNotFoundError is returned when no default profiles.yaml file exists.
type ConfigNotFoundError struct {
	SearchedPaths []string
}

func (e *ConfigNotFoundError) Error() string {
	if len(e.SearchedPaths) == 0 {
		return "profiles config not found; specify --config <path> or set ALL_CLI_PROFILES_PATH"
	}
	return fmt.Sprintf(
		"profiles config not found (searched: %s); create one, pass --config <path>, or set %s",
		strings.Join(e.SearchedPaths, ", "),
		EnvProfilesPath,
	)
}

// ResolveConfigPath resolves the profiles YAML path using the documented priority:
// --config > ALL_CLI_PROFILES_PATH > $XDG_CONFIG_HOME/all-cli/profiles.yaml >
// os.UserConfigDir()/all-cli/profiles.yaml > ~/.config/all-cli/profiles.yaml.
func ResolveConfigPath(explicitPath string, env PathEnv) (string, error) {
	env = env.withDefaults()

	if p := strings.TrimSpace(explicitPath); p != "" {
		return filepath.Clean(p), nil
	}
	if p := strings.TrimSpace(env.Getenv(EnvProfilesPath)); p != "" {
		return filepath.Clean(p), nil
	}

	candidates := defaultConfigCandidates(env)
	for _, candidate := range candidates {
		info, err := env.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", &ConfigNotFoundError{SearchedPaths: candidates}
}

func defaultConfigCandidates(env PathEnv) []string {
	var candidates []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		path := filepath.Clean(filepath.Join(dir, "all-cli", "profiles.yaml"))
		for _, existing := range candidates {
			if existing == path {
				return
			}
		}
		candidates = append(candidates, path)
	}

	add(env.Getenv("XDG_CONFIG_HOME"))
	if cfgDir, err := env.UserConfigDir(); err == nil {
		add(cfgDir)
	}
	if homeDir, err := env.UserHomeDir(); err == nil && strings.TrimSpace(homeDir) != "" {
		add(filepath.Join(homeDir, ".config"))
	}
	return candidates
}

// LoadFile reads, parses, and strictly validates a profiles YAML file.
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read profiles config %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("invalid profiles config %s: %w", path, err)
	}
	return cfg, nil
}

// Parse strictly decodes and validates YAML bytes into a Config.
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

	if err := normalizeAndValidateConfig(&cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func normalizeAndValidateConfig(cfg *Config) error {
	if cfg.Version != SupportedVersion {
		return fmt.Errorf("unsupported version %d (expected %d)", cfg.Version, SupportedVersion)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}

	names := cfg.Names()
	for _, name := range names {
		if err := validateScalar("profile name", name); err != nil {
			return err
		}
		p := cfg.Profiles[name]
		if err := normalizeAndValidateProfile(name, &p); err != nil {
			return err
		}
		cfg.Profiles[name] = p
	}
	return nil
}

func normalizeAndValidateProfile(name string, p *Profile) error {
	p.Description = strings.TrimSpace(p.Description)

	if err := validateKubectlTarget(name, p.Kubectl); err != nil {
		return err
	}
	if err := validateDockerTarget(name, p.Docker); err != nil {
		return err
	}
	if err := validateGHTarget(name, p.GH); err != nil {
		return err
	}
	if err := validateGLabTarget(name, p.GLab); err != nil {
		return err
	}
	if err := validateArgoCDTarget(name, p.ArgoCD); err != nil {
		return err
	}
	if err := validateKargoTarget(name, p.Kargo); err != nil {
		return err
	}
	if len(p.Tools()) == 0 {
		return fmt.Errorf("profile %q must configure at least one tool", name)
	}
	return nil
}

func validateKubectlTarget(profileName string, target *KubectlTarget) error {
	if target == nil {
		return nil
	}
	target.Context = strings.TrimSpace(target.Context)
	target.Namespace = strings.TrimSpace(target.Namespace)
	if target.Context == "" && target.Namespace == "" {
		return fmt.Errorf("profile %q: kubectl requires context or namespace", profileName)
	}
	if target.Context != "" {
		if err := validateScalar(fmt.Sprintf("profile %q kubectl.context", profileName), target.Context); err != nil {
			return err
		}
	}
	if target.Namespace != "" {
		if err := validateScalar(fmt.Sprintf("profile %q kubectl.namespace", profileName), target.Namespace); err != nil {
			return err
		}
	}
	return nil
}

func validateDockerTarget(profileName string, target *DockerTarget) error {
	if target == nil {
		return nil
	}
	target.Context = strings.TrimSpace(target.Context)
	return validateScalar(fmt.Sprintf("profile %q docker.context", profileName), target.Context)
}

func validateGHTarget(profileName string, target *GHTarget) error {
	if target == nil {
		return nil
	}
	target.Hostname = strings.TrimSpace(target.Hostname)
	target.User = strings.TrimSpace(target.User)
	if err := validateScalar(fmt.Sprintf("profile %q gh.hostname", profileName), target.Hostname); err != nil {
		return err
	}
	return validateScalar(fmt.Sprintf("profile %q gh.user", profileName), target.User)
}

func validateGLabTarget(profileName string, target *GLabTarget) error {
	if target == nil {
		return nil
	}
	target.Host = strings.TrimSpace(target.Host)
	return validateScalar(fmt.Sprintf("profile %q glab.host", profileName), target.Host)
}

func validateArgoCDTarget(profileName string, target *ArgoCDTarget) error {
	if target == nil {
		return nil
	}
	target.Context = strings.TrimSpace(target.Context)
	return validateScalar(fmt.Sprintf("profile %q argocd.context", profileName), target.Context)
}

func validateKargoTarget(profileName string, target *KargoTarget) error {
	if target == nil {
		return nil
	}
	target.Project = strings.TrimSpace(target.Project)
	if target.Unset && target.Project != "" {
		return fmt.Errorf("profile %q: kargo cannot set both project and unset: true", profileName)
	}
	if !target.Unset && target.Project == "" {
		return fmt.Errorf("profile %q: kargo requires project or unset: true", profileName)
	}
	if target.Project != "" {
		return validateScalar(fmt.Sprintf("profile %q kargo.project", profileName), target.Project)
	}
	return nil
}

func validateScalar(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", label)
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return fmt.Errorf("%s contains control characters", label)
	}
	return nil
}

// Names returns all configured profile names in sorted order.
func (c Config) Names() []string {
	names := make([]string, 0, len(c.Profiles))
	for name := range c.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Lookup returns the named profile or a descriptive error listing available names.
func (c Config) Lookup(name string) (Profile, error) {
	if p, ok := c.Profiles[name]; ok {
		return p, nil
	}
	names := c.Names()
	if len(names) == 0 {
		return Profile{}, fmt.Errorf("profile %q not found (no profiles defined)", name)
	}
	return Profile{}, fmt.Errorf("profile %q not found (available: %s)", name, strings.Join(names, ", "))
}

// Tools returns the tool IDs configured by this profile in canonical order.
func (p Profile) Tools() []string {
	toolsList := make([]string, 0, len(CanonicalToolOrder))
	if p.Kubectl != nil {
		toolsList = append(toolsList, "kubectl")
	}
	if p.Docker != nil {
		toolsList = append(toolsList, "docker")
	}
	if p.GH != nil {
		toolsList = append(toolsList, "gh")
	}
	if p.GLab != nil {
		toolsList = append(toolsList, "glab")
	}
	if p.ArgoCD != nil {
		toolsList = append(toolsList, "argocd")
	}
	if p.Kargo != nil {
		toolsList = append(toolsList, "kargo")
	}
	return toolsList
}
