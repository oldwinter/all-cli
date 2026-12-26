package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/output"
	"github.com/oldwinter/all-cli/internal/profile"
	"github.com/spf13/cobra"
)

func newProfileCommand(opts *rootOptions, runner execx.Runner) *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Switch named multi-tool workflow profiles",
		Long: `Manage named workflow profiles that switch multiple CLI contexts together
in a deterministic order (kubectl, docker, gh, glab, argocd, kargo).

Config path resolution priority:
  1. --config <path>
  2. ALL_CLI_PROFILES_PATH environment variable
  3. $XDG_CONFIG_HOME/all-cli/profiles.yaml
  4. OS user config dir (os.UserConfigDir()/all-cli/profiles.yaml) or ~/.config/all-cli/profiles.yaml`,
	}

	cmd.PersistentFlags().StringVar(&configPath, "config", "", "Path to profiles YAML file")

	cmd.AddCommand(newProfileListCommand(opts, &configPath))
	cmd.AddCommand(newProfileShowCommand(opts, &configPath))
	cmd.AddCommand(newProfileUseCommand(opts, runner, &configPath))

	return cmd
}

func loadProfilesConfig(explicitPath string) (string, profile.Config, error) {
	resolvedPath, err := profile.ResolveConfigPath(explicitPath, profile.PathEnv{})
	if err != nil {
		return "", profile.Config{}, err
	}
	cfg, err := profile.LoadFile(resolvedPath)
	if err != nil {
		return "", profile.Config{}, err
	}
	return resolvedPath, cfg, nil
}

func completeProfileNames(configPath *string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		_, cfg, err := loadProfilesConfig(*configPath)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		candidates := make([]string, 0)
		for _, name := range cfg.Names() {
			if strings.HasPrefix(name, toComplete) {
				candidates = append(candidates, name)
			}
		}
		return candidates, cobra.ShellCompDirectiveNoFileComp
	}
}

func newProfileListCommand(opts *rootOptions, configPath *string) *cobra.Command {
	type listEntry struct {
		Name        string   `json:"name"`
		Description string   `json:"description,omitempty"`
		Tools       []string `json:"tools"`
	}

	return &cobra.Command{
		Use:   "list",
		Short: "List defined workflow profiles",
		Example: `  all-cli profile list
  all-cli profile list --config ./profiles.yaml --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolvedPath, cfg, err := loadProfilesConfig(*configPath)
			if err != nil {
				return err
			}

			names := cfg.Names()
			entries := make([]listEntry, 0, len(names))
			hasDescription := false
			for _, name := range names {
				p := cfg.Profiles[name]
				if p.Description != "" {
					hasDescription = true
				}
				entries = append(entries, listEntry{
					Name:        name,
					Description: p.Description,
					Tools:       p.Tools(),
				})
			}

			if opts.JSON {
				return output.PrintJSON(cmd.OutOrStdout(), map[string]any{
					"config_path": resolvedPath,
					"profiles":    entries,
				})
			}

			w := cmd.OutOrStdout()
			if len(entries) == 0 {
				fmt.Fprintf(w, "No profiles defined in %s\n", resolvedPath)
				return nil
			}
			tw := output.NewTabWriter(w)
			if hasDescription {
				fmt.Fprintln(tw, "PROFILE\tTOOLS\tDESCRIPTION")
				for _, entry := range entries {
					fmt.Fprintf(tw, "%s\t%s\t%s\n", entry.Name, strings.Join(entry.Tools, ","), entry.Description)
				}
			} else {
				fmt.Fprintln(tw, "PROFILE\tTOOLS")
				for _, entry := range entries {
					fmt.Fprintf(tw, "%s\t%s\n", entry.Name, strings.Join(entry.Tools, ","))
				}
			}
			return tw.Flush()
		},
	}
}

func newProfileShowCommand(opts *rootOptions, configPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show a workflow profile declaration",
		Example: `  all-cli profile show work
  all-cli profile show work --json`,
		Args: requireContextArg("profile show <name>", "list profiles: all-cli profile list"),
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedPath, cfg, err := loadProfilesConfig(*configPath)
			if err != nil {
				return err
			}
			name := args[0]
			p, err := cfg.Lookup(name)
			if err != nil {
				return err
			}

			if opts.JSON {
				return output.PrintJSON(cmd.OutOrStdout(), map[string]any{
					"config_path": resolvedPath,
					"name":        name,
					"tools":       p.Tools(),
					"profile":     p,
				})
			}

			printProfileDetails(cmd.OutOrStdout(), resolvedPath, name, p)
			return nil
		},
	}
	cmd.ValidArgsFunction = completeProfileNames(configPath)
	return cmd
}

func newProfileUseCommand(opts *rootOptions, runner execx.Runner, configPath *string) *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "use <name>",
		Short: "Apply a workflow profile (or preview with --dry-run)",
		Example: `  all-cli profile use work --dry-run
  all-cli profile use work
  all-cli profile use work --json`,
		Args: requireContextArg("profile use <name>", "list profiles: all-cli profile list"),
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedPath, cfg, err := loadProfilesConfig(*configPath)
			if err != nil {
				return err
			}
			name := args[0]
			p, err := cfg.Lookup(name)
			if err != nil {
				return err
			}

			var result profile.RunResult
			if dryRun {
				result = profile.DryRun(resolvedPath, name, p)
			} else {
				timeoutRunner := execx.TimeoutRunner{Runner: runner, Timeout: opts.Timeout}
				result = profile.Apply(cmd.Context(), timeoutRunner, resolvedPath, name, p)
			}

			if opts.JSON {
				if err := output.PrintJSON(cmd.OutOrStdout(), result); err != nil {
					return err
				}
			} else {
				printProfileRunResult(cmd.OutOrStdout(), result)
			}

			if !result.OK {
				cmd.Root().SilenceErrors = true
				return fmt.Errorf("profile %q failed (%d/%d steps failed)", name, result.Summary.Failed, result.Summary.Total)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview switch steps without running commands or mutating CLI config")
	cmd.ValidArgsFunction = completeProfileNames(configPath)
	return cmd
}

func printProfileDetails(w io.Writer, configPath, name string, p profile.Profile) {
	fmt.Fprintf(w, "Profile: %s\n", name)
	fmt.Fprintf(w, "Config: %s\n", configPath)
	if p.Description != "" {
		fmt.Fprintf(w, "Description: %s\n", p.Description)
	}
	fmt.Fprintln(w, "Tools:")
	for _, step := range profile.BuildPlan(p) {
		fmt.Fprintf(w, "  %s: %s\n", step.Tool, formatStepTarget(step.Target))
	}
}

func printProfileRunResult(w io.Writer, result profile.RunResult) {
	if result.DryRun {
		fmt.Fprintf(w, "Profile %s plan (dry-run): %d step(s)\n", result.Profile, result.Summary.Total)
	} else {
		fmt.Fprintf(w, "Profile %s: applied=%d failed=%d total=%d\n",
			result.Profile,
			result.Summary.Applied,
			result.Summary.Failed,
			result.Summary.Total,
		)
	}
	for _, step := range result.Steps {
		line := fmt.Sprintf("- [%s] %s: %s (%s)",
			step.Status,
			step.Tool,
			formatStepTarget(step.Target),
			strings.Join(step.Command, " "),
		)
		if step.Error != "" {
			line += fmt.Sprintf(" error=%s", step.Error)
		}
		fmt.Fprintln(w, line)
	}
}

func formatStepTarget(target map[string]string) string {
	keys := make([]string, 0, len(target))
	for k := range target {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, target[k]))
	}
	return strings.Join(parts, " ")
}
