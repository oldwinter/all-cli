package tools

import "github.com/oldwinter/all-cli/internal/model"

var naToolPurposes = map[string]string{
	"fd":            "Fast file finder for local filesystem search.",
	"rg":            "Fast text search tool for recursive code and file content search.",
	"fzf":           "Interactive fuzzy finder used to select items from terminal input.",
	"zoxide":        "Smart directory jumper that tracks and ranks frequently used paths.",
	"eza":           "Modern replacement for ls with richer file listing output.",
	"bat":           "File viewer with syntax highlighting and line numbers.",
	"yq":            "Command-line processor for YAML and structured data transformations.",
	"brew":          "Homebrew package manager for installing and updating local tooling.",
	"uv":            "Python-oriented package and tool runner used for fast environment and CLI workflows.",
	"just":          "Task runner for project automation recipes declared in a justfile.",
	"yazi":          "Terminal file manager for navigating and manipulating local files.",
	"lazydocker":    "Terminal dashboard for viewing and operating Docker resources.",
	"eksctl":        "CLI for managing Amazon EKS clusters and related resources.",
	"kubectx":       "Helper CLI for switching Kubernetes contexts quickly.",
	"kubens":        "Helper CLI for switching Kubernetes namespaces quickly.",
	"kubecolor":     "kubectl-compatible wrapper that adds colorized output.",
	"krew":          "Plugin manager for kubectl extensions.",
	"kubefwd":       "Utility for forwarding multiple Kubernetes services to localhost for local debugging.",
	"kubeshark":     "Kubernetes network inspection tool for observing in-cluster traffic.",
	"claude":        "Claude Code CLI for AI-assisted coding and terminal workflows.",
	"codex":         "Codex CLI for AI-assisted coding and terminal workflows.",
	"openclaw":      "AI coding CLI for terminal-based development workflows.",
	"opencode":      "AI coding CLI for interactive code and terminal workflows.",
	"gemini":        "Gemini CLI for AI-assisted terminal and content workflows.",
	"grok":          "Grok CLI for AI-assisted coding and terminal workflows.",
	"ccusage":       "CLI for inspecting Claude Code usage and related local usage data.",
	"litellm-proxy": "LiteLLM proxy CLI for local or staging model routing and smoke tests.",
	"simplex-cli":   "Internal operations CLI for Simplex product and account workflows.",
	"opensearch":    "OpenSearch CLI for OpenSearch cluster and index operations.",
}

// metadataSwitchIDs lists every tool ID handled by an explicit case in
// MetadataForTool's switch, in source order.
//
// It exists so the drift guard in metadata_test.go can assert the reverse
// direction (metadata -> registry) without parsing this file. A switch case that
// is not listed here would be invisible to that guard, so keep the two in sync:
// TestMetadataSwitchIDsMatchMetadataForTool enforces it by checking each entry
// actually resolves to a non-default metadata value and that the list has no
// duplicates.
var metadataSwitchIDs = []string{
	"obsidian",
	"k9s",
	"aws",
	"aliyun",
	"wrangler",
	"vercel",
	"railway",
	"netlify",
	"kubectl",
	"docker",
	"gh",
	"glab",
	"linear",
	"orca",
	"magpie",
	"herdr",
	"opencli",
	"rclone",
	"kargo",
	"argocd",
	"mise",
}

var toolMetadataBuilders = map[string]func() model.ToolMetadata{
	"obsidian": func() model.ToolMetadata {
		return currentMetadata(
			"Obsidian knowledge base desktop application and CLI for local markdown vaults.",
			"An obsidian.json configuration file exists with at least one registered vault.",
			map[string]string{
				"vault_count": "Number of Obsidian vaults registered in obsidian.json.",
				"vaults":      "Comma-separated names of registered Obsidian vaults.",
				"open_vault":  "Name of the currently open Obsidian vault, if any.",
			},
			[]string{"inspect_status", "show_current"},
			"Reads only vault names and counts from obsidian.json; never launches the desktop application or inspects vault contents.",
		)
	},
	"k9s": func() model.ToolMetadata {
		return currentMetadata(
			"Terminal dashboard for inspecting Kubernetes resources through the current kubeconfig context.",
			"Configuration is not evaluated directly; current reports the k9s config file and resolved Kubernetes context when available.",
			map[string]string{
				"config":    "Path to the k9s configuration file in use.",
				"context":   "The Kubernetes context k9s resolves for the current session.",
				"namespace": "The namespace k9s would open by default, if explicitly configured.",
			},
			[]string{"inspect_status", "show_current"},
			"Missing namespace is often a normal state because kubeconfig may not pin a default namespace.",
		)
	},
	"aws": func() model.ToolMetadata {
		return currentMetadata(
			"Amazon Web Services CLI for account, infrastructure, and service operations.",
			"At least one AWS profile is discoverable through local AWS CLI configuration.",
			map[string]string{
				"profile": "The active AWS profile resolved from environment variables or local config.",
				"region":  "The active AWS region resolved from environment variables or local config.",
				"output":  "The default AWS CLI output format, if configured.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
	"aliyun": func() model.ToolMetadata {
		return currentMetadata(
			"Alibaba Cloud CLI for account and infrastructure operations.",
			"At least one Aliyun profile is available in local CLI configuration.",
			map[string]string{
				"profile":  "The current or preferred Aliyun profile name.",
				"region":   "The default region associated with the selected profile.",
				"language": "The CLI language preference for the selected profile.",
				"valid":    "Validation status reported by the Aliyun CLI for the selected profile.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
	"wrangler": func() model.ToolMetadata {
		return currentMetadata(
			"Cloudflare Wrangler CLI for Workers, Pages, and related Cloudflare resources.",
			"The current user is authenticated with Wrangler.",
			map[string]string{
				"logged_in":      "Whether Wrangler reports an authenticated user session.",
				"accounts_count": "How many Cloudflare accounts are visible to the authenticated user.",
				"account_id":     "The single visible account ID when exactly one account is available.",
			},
			[]string{"inspect_status", "show_current"},
			"Multiple accounts are not an error, but they mean there is no single globally implied target account.",
		)
	},
	"vercel": func() model.ToolMetadata {
		return currentMetadata(
			"Vercel CLI for deployments, projects, teams, and hosted application operations.",
			"The current Vercel CLI session can resolve the authenticated user.",
			map[string]string{
				"user":  "The authenticated Vercel username.",
				"email": "The email address of the authenticated Vercel user.",
				"scope": "The current Vercel team scope slug when the CLI reports one.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
	"railway": func() model.ToolMetadata {
		return currentMetadata(
			"Railway CLI for deployment, project, environment, and service operations.",
			"The Railway CLI can resolve the currently authenticated user.",
			map[string]string{
				"name":             "The display name of the authenticated Railway user, if available.",
				"email":            "The email address of the authenticated Railway user.",
				"workspaces_count": "How many Railway workspaces are visible to the authenticated user.",
				"workspace":        "The single visible workspace name when exactly one workspace is available.",
			},
			[]string{"inspect_status", "show_current"},
			"Multiple workspaces are not an error, but they mean there is no single globally implied Railway workspace.",
		)
	},
	"netlify": func() model.ToolMetadata {
		return currentMetadata(
			"Netlify CLI for site, deploy, environment, and account operations.",
			"The Netlify CLI can resolve the currently authenticated user through the Netlify API.",
			map[string]string{
				"user_id": "The Netlify user ID of the authenticated account.",
				"name":    "The display name of the authenticated Netlify user, if available.",
				"email":   "The email address of the authenticated Netlify user.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
	"kubectl": func() model.ToolMetadata {
		return currentMetadata(
			"Kubernetes CLI used to inspect and operate clusters through kubeconfig contexts.",
			"At least one kubeconfig context is available and readable.",
			map[string]string{
				"context":   "The active kubeconfig context name.",
				"namespace": "The default namespace bound to the active context, if one is set.",
			},
			[]string{"inspect_status", "show_current", "list_contexts", "switch_context", "switch_namespace"},
			"Missing namespace is not always an error because many kubeconfig contexts rely on the cluster default namespace.",
		)
	},
	"docker": func() model.ToolMetadata {
		return currentMetadata(
			"Docker CLI for containers, images, networks, and Docker contexts.",
			"At least one Docker context is available and the Docker CLI config is readable.",
			map[string]string{
				"context": "The active Docker context name.",
			},
			[]string{"inspect_status", "show_current", "list_contexts", "switch_context", "plan_fix", "plan_image_updates", "pull_image_updates"},
			"`docker update` in all-cli refreshes image tags with `docker pull`; it does not proxy Docker's container resource-limit update command.",
		)
	},
	"gh": func() model.ToolMetadata {
		return currentMetadata(
			"GitHub CLI for repository, issue, pull request, and workflow operations.",
			"At least one authenticated GitHub host/account is available to the CLI.",
			map[string]string{
				"hostname": "The GitHub hostname associated with the effective account selection.",
				"user":     "The login of the effective authenticated GitHub user.",
			},
			[]string{"inspect_status", "show_current", "list_accounts", "switch_account"},
		)
	},
	"glab": func() model.ToolMetadata {
		return currentMetadata(
			"GitLab CLI for repository, merge request, issue, and workflow operations.",
			"At least one usable GitLab instance is authenticated in local glab configuration.",
			map[string]string{
				"effective_host": "The GitLab host glab currently resolves for API operations in this environment.",
				"global_host":    "The global default GitLab host configured in glab.",
				"user":           "The effective authenticated GitLab user for the current host.",
			},
			[]string{"inspect_status", "show_current", "list_instances", "switch_host"},
			"`effective_host` and `global_host` may differ when repository or environment settings override the global default.",
		)
	},
	"linear": func() model.ToolMetadata {
		return currentMetadata(
			"Linear CLI for issue, project, and workflow management.",
			"An authenticated Linear session, LINEAR_API_KEY/LINEAR_TOKEN environment variable, or local Linear credentials file is detected.",
			map[string]string{
				"workspace":    "The active or default Linear workspace slug.",
				"organization": "The Linear organization name, if reported.",
				"team":         "The default Linear team key or identifier, if configured.",
				"user":         "The authenticated Linear user name, if reported.",
				"email":        "The authenticated Linear user email, if reported.",
				"config_path":  "Path to the detected local Linear configuration file.",
			},
			[]string{"inspect_status", "show_current"},
			"Never triggers interactive login or reads plaintext API keys.",
		)
	},
	"orca": func() model.ToolMetadata {
		return currentMetadata(
			"Orca CLI for multi-agent workspaces, worktrees, terminals, and local orchestration runtime.",
			"The local Orca runtime is reachable or local Orca configuration exists.",
			map[string]string{
				"runtime_state": "Readiness state reported by the local Orca runtime.",
				"reachable":     "Whether the local Orca runtime is reachable.",
				"app_running":   "Whether the Orca desktop app is currently running.",
				"target":        "Target runtime kind (local).",
				"graph_state":   "Readiness state of the Orca graph service.",
				"config_dir":    "Path to the local Orca configuration directory when inferred locally.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
	"magpie": func() model.ToolMetadata {
		return currentMetadata(
			"Magpie CLI and local model-routing gateway for AI coding agents.",
			"Magpie local configuration files exist in the active data directory.",
			map[string]string{
				"config_dir":           "Path to the local Magpie configuration directory.",
				"providers_configured": "Whether providers.json is present in the Magpie config directory (contents are never read).",
				"settings_present":     "Whether settings.json is present in the Magpie config directory.",
				"gateway_addr":         "Configured MAGPIE_ADDR local gateway address, if set.",
			},
			[]string{"inspect_status", "show_current"},
			"Checks only file existence; API keys and provider secrets are never read.",
		)
	},
	"herdr": func() model.ToolMetadata {
		return currentMetadata(
			"Herdr terminal workspace manager for AI coding agents.",
			"A local Herdr configuration file exists or the local Herdr server is running.",
			map[string]string{
				"server_status": "Current Herdr server status reported by `herdr status --json`.",
				"channel":       "Herdr update channel reported by the local client.",
				"version":       "Installed Herdr client version.",
				"session":       "Active Herdr persistent session name, if any.",
				"config_path":   "Path to the local Herdr config.toml file, if present.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
	"opencli": func() model.ToolMetadata {
		return currentMetadata(
			"CLI that turns supported websites into command-line interfaces by reusing Chrome browser sessions.",
			"The OpenCLI browser bridge is installed and `opencli` can detect the Playwright MCP extension token.",
			map[string]string{
				"bridge":  "Whether the Playwright MCP Bridge browser extension is installed.",
				"token":   "Whether `opencli doctor` detected the browser extension token.",
				"env":     "Whether PLAYWRIGHT_MCP_EXTENSION_TOKEN is exported in the current environment.",
				"targets": "Comma-separated client configs that already contain the Playwright extension token.",
			},
			[]string{"inspect_status", "show_current"},
			"`configured_state=yes` does not guarantee that target websites are logged in; it only verifies the local browser bridge prerequisites that OpenCLI reports.",
		)
	},
	"rclone": func() model.ToolMetadata {
		return currentMetadata(
			"File sync and transfer CLI for local and remote storage backends.",
			"A readable rclone config file exists on disk.",
			map[string]string{
				"config_path":  "Path to the active rclone configuration file.",
				"remote_count": "Number of configured remote sections found in the rclone config file.",
				"remotes":      "Comma-separated names of configured rclone remotes (credential values are never read).",
			},
			[]string{"inspect_status", "show_current"},
			"Parses only INI section headers; tokens, passwords, and secrets are never read.",
		)
	},
	"kargo": func() model.ToolMetadata {
		return currentMetadata(
			"Kargo CLI for GitOps delivery and default project selection.",
			"A non-empty Kargo API address is configured locally.",
			map[string]string{
				"api_address": "The Kargo API endpoint configured for the current CLI context.",
				"project":     "The default Kargo project selected for CLI commands, if one is set.",
			},
			[]string{"inspect_status", "show_current", "switch_project"},
		)
	},
	"argocd": func() model.ToolMetadata {
		return currentMetadata(
			"Argo CD CLI for GitOps application management and server context switching.",
			"At least one Argo CD context is configured locally.",
			map[string]string{
				"context": "The active Argo CD context name.",
				"server":  "The Argo CD server address associated with the active context.",
			},
			[]string{"inspect_status", "show_current", "list_contexts", "switch_context"},
		)
	},
	"mise": func() model.ToolMetadata {
		return currentMetadata(
			"Runtime manager that resolves active tool versions for the current shell and project.",
			"Configuration is not evaluated directly; current reports resolved runtime versions when available.",
			map[string]string{
				"*": "Each key is a runtime or tool name and each value is the resolved active version.",
			},
			[]string{"inspect_status", "show_current"},
		)
	},
}

func MetadataForTool(id string) model.ToolMetadata {
	if purpose, ok := naToolPurposes[id]; ok {
		return naMetadata(purpose)
	}
	if build, ok := toolMetadataBuilders[id]; ok {
		return build()
	}
	return defaultToolMetadata()
}

func defaultToolMetadata() model.ToolMetadata {
	return model.ToolMetadata{
		Purpose:        "Command-line tool tracked by all-cli.",
		ConfiguredWhen: "Configuration semantics are tool-specific and may not be available in this build.",
		AgentActions:   []string{"inspect_status"},
	}
}

func naMetadata(purpose string, notes ...string) model.ToolMetadata {
	return model.ToolMetadata{
		Purpose:        purpose,
		ConfiguredWhen: "all-cli does not evaluate configuration for this tool; configured_state is reported as n/a when the binary is installed.",
		AgentActions:   []string{"inspect_status"},
		Notes:          notes,
	}
}

func currentMetadata(purpose, configuredWhen string, fields map[string]string, actions []string, notes ...string) model.ToolMetadata {
	return model.ToolMetadata{
		Purpose:                  purpose,
		ConfiguredWhen:           configuredWhen,
		CurrentFieldDescriptions: fields,
		AgentActions:             actions,
		Notes:                    notes,
	}
}
