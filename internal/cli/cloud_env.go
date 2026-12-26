package cli

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/output"
	toolaliyun "github.com/oldwinter/all-cli/internal/tools/aliyun"
	toolaws "github.com/oldwinter/all-cli/internal/tools/aws"
	"github.com/spf13/cobra"
)

const (
	awsProfileEnvVar          = "AWS_PROFILE"
	awsDefaultProfileEnvVar   = "AWS_DEFAULT_PROFILE"
	aliyunProfileEnvVar       = toolaliyun.EnvProfile
	aliyunShadowProfileEnvVar = "ALIBABACLOUD_PROFILE"
	aliyunLegacyProfileEnvVar = "ALICLOUD_PROFILE"
)

var (
	cloudEnvGetenv = os.Getenv
	cloudEnvGOOS   = runtime.GOOS
)

type cloudEnvSpec struct {
	ToolID        string
	DisplayName   string
	EnvVar        string
	UnsetEnvVars  []string
	ShadowEnvVars []string
	ListCommand   string
	ListProfiles  func(ctx context.Context, runner execx.Runner) ([]string, error)
}

type cloudEnvResult struct {
	ToolID   string   `json:"tool_id"`
	Shell    string   `json:"shell"`
	EnvVar   string   `json:"env_var"`
	EnvVars  []string `json:"env_vars,omitempty"`
	Action   string   `json:"action"`
	Value    string   `json:"value,omitempty"`
	Verified bool     `json:"verified"`
	Command  string   `json:"command"`
}

func newAWSEnvCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	return newCloudEnvCommand(opts, runner, cloudEnvSpec{
		ToolID:       "aws",
		DisplayName:  "AWS CLI",
		EnvVar:       awsProfileEnvVar,
		UnsetEnvVars: []string{awsProfileEnvVar, awsDefaultProfileEnvVar},
		ListCommand:  "all-cli aws list",
		ListProfiles: func(ctx context.Context, r execx.Runner) ([]string, error) {
			profiles, _, _, err := toolaws.New(r).ListProfiles(ctx)
			return profiles, err
		},
	})
}

func newAliyunEnvCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	return newCloudEnvCommand(opts, runner, cloudEnvSpec{
		ToolID:        "aliyun",
		DisplayName:   "Aliyun CLI",
		EnvVar:        aliyunProfileEnvVar,
		UnsetEnvVars:  []string{aliyunProfileEnvVar, aliyunShadowProfileEnvVar, aliyunLegacyProfileEnvVar},
		ShadowEnvVars: []string{aliyunShadowProfileEnvVar},
		ListCommand:   "all-cli aliyun list",
		ListProfiles: func(ctx context.Context, r execx.Runner) ([]string, error) {
			profiles, _, _, err := toolaliyun.New(r).ListProfiles(ctx)
			if err != nil {
				return nil, err
			}
			names := make([]string, 0, len(profiles))
			for _, p := range profiles {
				if strings.TrimSpace(p.Name) != "" {
					names = append(names, p.Name)
				}
			}
			return names, nil
		},
	})
}

func newCloudEnvCommand(opts *rootOptions, runner execx.Runner, spec cloudEnvSpec) *cobra.Command {
	var shellFlag string
	var noVerify bool
	var unset bool

	cmd := &cobra.Command{
		Use:   "env [profile]",
		Short: fmt.Sprintf("Print shell commands to set or unset %s", spec.EnvVar),
		Long: fmt.Sprintf(`Outputs a shell-safe command to export or unset %s for %s.
By default, all-cli verifies that the requested profile exists locally before
emitting shell output. Pass --no-verify to skip local verification.`, spec.EnvVar, spec.DisplayName),
		Example: fmt.Sprintf(`  eval "$(all-cli %s env <profile>)"
  all-cli %s env <profile> --shell fish | source
  all-cli %s env <profile> --shell powershell | Invoke-Expression
  eval "$(all-cli %s env --unset)"`, spec.ToolID, spec.ToolID, spec.ToolID, spec.ToolID),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCloudEnvCommand(cmd, opts, runner, spec, args, shellFlag, noVerify, unset)
		},
	}

	cmd.Flags().StringVar(&shellFlag, "shell", "auto", "Target shell: auto|sh|bash|zsh|fish|powershell")
	cmd.Flags().BoolVar(&noVerify, "no-verify", false, "Skip verifying that the profile exists locally")
	cmd.Flags().BoolVar(&unset, "unset", false, fmt.Sprintf("Emit command to unset %s", spec.EnvVar))
	_ = cmd.RegisterFlagCompletionFunc("shell", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		options := []string{"auto", "sh", "bash", "zsh", "fish", "powershell"}
		matches := make([]string, 0, len(options))
		for _, opt := range options {
			if strings.HasPrefix(opt, toComplete) {
				matches = append(matches, opt)
			}
		}
		return matches, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func runCloudEnvCommand(
	cmd *cobra.Command,
	opts *rootOptions,
	runner execx.Runner,
	spec cloudEnvSpec,
	args []string,
	shellFlag string,
	noVerify bool,
	unset bool,
) error {
	if unset && len(args) > 0 {
		return fmt.Errorf("use either --unset or a profile name, not both")
	}
	if !unset && len(args) == 0 {
		return fmt.Errorf("profile name is required (or use --unset; list profiles: %s)", spec.ListCommand)
	}

	shell, err := resolveCloudEnvShell(shellFlag, cloudEnvGetenv, cloudEnvGOOS)
	if err != nil {
		return err
	}

	profileName := ""
	verified := false
	action := "unset"
	if !unset {
		action = "set"
		profileName = args[0]
		if err := validateCloudProfileName(spec.ToolID, profileName); err != nil {
			return err
		}
		if !noVerify {
			timeoutRunner := execx.TimeoutRunner{Runner: runner, Timeout: opts.Timeout}
			if err := verifyCloudProfile(cmd.Context(), timeoutRunner, spec, profileName); err != nil {
				return err
			}
			verified = true
		}
	}

	targetVars := resolveCloudEnvTargetVars(spec, profileName, unset, cloudEnvGetenv)
	snippet, err := formatCloudEnvSnippet(shell, targetVars, profileName, unset)
	if err != nil {
		return err
	}

	if opts.JSON {
		return output.PrintJSON(cmd.OutOrStdout(), cloudEnvResult{
			ToolID:   spec.ToolID,
			Shell:    shell,
			EnvVar:   spec.EnvVar,
			EnvVars:  targetVars,
			Action:   action,
			Value:    profileName,
			Verified: verified,
			Command:  snippet,
		})
	}
	fmt.Fprintln(cmd.OutOrStdout(), snippet)
	return nil
}

func resolveCloudEnvTargetVars(spec cloudEnvSpec, profileName string, unset bool, getenv func(string) string) []string {
	if unset {
		if len(spec.UnsetEnvVars) > 0 {
			return append([]string(nil), spec.UnsetEnvVars...)
		}
		return []string{spec.EnvVar}
	}
	vars := []string{spec.EnvVar}
	if getenv == nil {
		return vars
	}
	for _, alias := range spec.ShadowEnvVars {
		if current := strings.TrimSpace(getenv(alias)); current != "" && current != profileName {
			vars = append(vars, alias)
		}
	}
	return vars
}

func verifyCloudProfile(ctx context.Context, runner execx.Runner, spec cloudEnvSpec, target string) error {
	profiles, err := spec.ListProfiles(ctx, runner)
	if err != nil {
		return fmt.Errorf("verify %s profile %q: %w (pass --no-verify to skip verification)", spec.ToolID, target, err)
	}
	seen := make(map[string]bool, len(profiles))
	available := make([]string, 0, len(profiles))
	for _, p := range profiles {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		available = append(available, p)
	}
	if seen[target] {
		return nil
	}
	sort.Strings(available)
	if len(available) == 0 {
		return fmt.Errorf("%s profile %q not found (no local profiles configured); pass --no-verify to skip verification", spec.ToolID, target)
	}
	return fmt.Errorf("%s profile %q not found (available: %s); pass --no-verify to skip verification", spec.ToolID, target, strings.Join(available, ", "))
}

func validateCloudProfileName(toolID, name string) error {
	if name == "" {
		return fmt.Errorf("invalid %s profile name %q: must not be empty", toolID, name)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid %s profile name %q: must not start with '-'", toolID, name)
	}
	for _, r := range name {
		if !isSafeProfileRune(r) {
			return fmt.Errorf("invalid %s profile name %q: contains unsafe character %q (allowed: letters, digits, . _ - : @ / +)", toolID, name, r)
		}
	}
	return nil
}

func isSafeProfileRune(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
		return true
	}
	switch r {
	case '.', '_', '-', ':', '@', '/', '+':
		return true
	default:
		return false
	}
}

func resolveCloudEnvShell(shellFlag string, getenv func(string) string, goos string) (string, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	switch raw := strings.ToLower(strings.TrimSpace(shellFlag)); raw {
	case "", "auto":
		return detectCloudEnvShell(getenv, goos)
	case "sh", "bash", "zsh", "fish", "powershell":
		return raw, nil
	case "pwsh":
		return "powershell", nil
	default:
		return "", fmt.Errorf("unsupported --shell value %q (allowed: auto, sh, bash, zsh, fish, powershell)", shellFlag)
	}
}

func detectCloudEnvShell(getenv func(string) string, goos string) (string, error) {
	shellPath := strings.TrimSpace(getenv("SHELL"))
	if shellPath != "" {
		base := shellExecutableBase(shellPath)
		switch base {
		case "sh", "bash", "zsh", "fish", "powershell":
			return base, nil
		case "pwsh":
			return "powershell", nil
		default:
			return "", fmt.Errorf("cannot detect supported shell from SHELL=%q; pass --shell sh|bash|zsh|fish|powershell", shellPath)
		}
	}
	if goos == "windows" || strings.TrimSpace(getenv("PSModulePath")) != "" {
		return "powershell", nil
	}
	return "sh", nil
}

func shellExecutableBase(shellPath string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(shellPath), "\\", "/")
	if idx := strings.LastIndex(normalized, "/"); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	return strings.TrimSuffix(strings.ToLower(normalized), ".exe")
}

func formatCloudEnvSnippet(shell string, envVars []string, value string, unset bool) (string, error) {
	switch shell {
	case "sh", "bash", "zsh":
		if unset {
			return fmt.Sprintf("unset %s", strings.Join(envVars, " ")), nil
		}
		lines := make([]string, 0, len(envVars))
		for _, envVar := range envVars {
			lines = append(lines, fmt.Sprintf("export %s='%s'", envVar, value))
		}
		return strings.Join(lines, "\n"), nil
	case "fish":
		if unset {
			return fmt.Sprintf("set -e %s", strings.Join(envVars, " ")), nil
		}
		lines := make([]string, 0, len(envVars))
		for _, envVar := range envVars {
			lines = append(lines, fmt.Sprintf("set -gx %s '%s'", envVar, value))
		}
		return strings.Join(lines, "\n"), nil
	case "powershell":
		lines := make([]string, 0, len(envVars))
		for _, envVar := range envVars {
			if unset {
				lines = append(lines, fmt.Sprintf("Remove-Item Env:%s -ErrorAction SilentlyContinue", envVar))
			} else {
				lines = append(lines, fmt.Sprintf("$env:%s = '%s'", envVar, value))
			}
		}
		return strings.Join(lines, "\n"), nil
	default:
		return "", fmt.Errorf("unsupported shell %q", shell)
	}
}
