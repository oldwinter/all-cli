package tools

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools/aliyun"
	"github.com/oldwinter/all-cli/internal/tools/argocd"
	"github.com/oldwinter/all-cli/internal/tools/aws"
	"github.com/oldwinter/all-cli/internal/tools/docker"
	"github.com/oldwinter/all-cli/internal/tools/gh"
	"github.com/oldwinter/all-cli/internal/tools/glab"
	"github.com/oldwinter/all-cli/internal/tools/herdr"
	"github.com/oldwinter/all-cli/internal/tools/k9s"
	"github.com/oldwinter/all-cli/internal/tools/kargo"
	"github.com/oldwinter/all-cli/internal/tools/kubectl"
	"github.com/oldwinter/all-cli/internal/tools/linear"
	"github.com/oldwinter/all-cli/internal/tools/magpie"
	"github.com/oldwinter/all-cli/internal/tools/mise"
	"github.com/oldwinter/all-cli/internal/tools/netlify"
	"github.com/oldwinter/all-cli/internal/tools/obsidian"
	"github.com/oldwinter/all-cli/internal/tools/opencli"
	"github.com/oldwinter/all-cli/internal/tools/orca"
	"github.com/oldwinter/all-cli/internal/tools/railway"
	"github.com/oldwinter/all-cli/internal/tools/rclone"
	"github.com/oldwinter/all-cli/internal/tools/vercel"
	"github.com/oldwinter/all-cli/internal/tools/wrangler"
)

// ToolAdapter is the standard interface implemented by tool-specific adapters
// that expose both a Configured check and a Current context snapshot.
type ToolAdapter interface {
	Configured(ctx context.Context) (bool, []string, []string, error)
	Current(ctx context.Context) (map[string]string, []string, []string, error)
}

// toolFromAdapter generates a ToolDefinition from a ToolAdapter factory.
//
// Each callback builds its adapter from the runner it is handed rather than
// sharing one lazily-initialized instance captured when the definition was
// created. The shared instance was wrong twice over: DefaultRegistry returns
// struct copies that still close over the same variable, so a second evaluation
// with a different runner silently kept using the first runner and issued zero
// new commands; and the `adapter == nil` check-then-write was an unsynchronized
// read-modify-write, i.e. a data race under the Go memory model, even though the
// status command evaluates tools concurrently.
//
// Building per callback is cheap: every adapter is a stateless struct that only
// stores its runner. It also does not reintroduce the duplicate external command
// that Configured and Current both need, because Evaluate installs a memoizing
// runner for the duration of one evaluation (see evaluate.go), so the second
// callback replays the first callback's result instead of re-running the tool.
func toolFromAdapter(id, displayName, category, binary string, caps model.Capability, factory func(execx.Runner) ToolAdapter) ToolDefinition {
	return ToolDefinition{
		ID:           id,
		DisplayName:  displayName,
		Category:     category,
		Binary:       binary,
		Capabilities: caps,
		ConfigCheck: func(ctx context.Context, runner execx.Runner, installed bool) (model.ConfiguredState, []string, []string) {
			if !installed {
				return model.ConfiguredUnknown, nil, nil
			}
			ok, warnings, errs, err := factory(runner).Configured(ctx)
			if err != nil {
				errs = append(errs, err.Error())
				return model.ConfiguredUnknown, warnings, errs
			}
			if ok {
				return model.ConfiguredYes, warnings, errs
			}
			return model.ConfiguredNo, warnings, errs
		},
		Current: func(ctx context.Context, runner execx.Runner, installed bool) (map[string]string, []string, []string) {
			if !installed {
				return nil, nil, nil
			}
			cur, warnings, errs, err := factory(runner).Current(ctx)
			if err != nil {
				errs = append(errs, err.Error())
			}
			return cur, warnings, errs
		},
	}
}

// toolWithCurrent generates a ToolDefinition for tools that only expose a
// Current context snapshot (config check is always n/a).
func toolWithCurrent(id, displayName, category, binary string, caps model.Capability, currentFn func(ctx context.Context, runner execx.Runner) (map[string]string, []string, []string, error)) ToolDefinition {
	return ToolDefinition{
		ID:           id,
		DisplayName:  displayName,
		Category:     category,
		Binary:       binary,
		Capabilities: caps,
		ConfigCheck: func(_ context.Context, _ execx.Runner, installed bool) (model.ConfiguredState, []string, []string) {
			if installed {
				return model.ConfiguredNA, nil, nil
			}
			return model.ConfiguredUnknown, nil, nil
		},
		Current: func(ctx context.Context, runner execx.Runner, installed bool) (map[string]string, []string, []string) {
			if !installed {
				return nil, nil, nil
			}
			cur, warnings, errs, err := currentFn(ctx, runner)
			if err != nil {
				errs = append(errs, err.Error())
			}
			return cur, warnings, errs
		},
	}
}

// ToolDefinition describes a CLI tool: its binary, capabilities, and how to
// check its configuration and current context.
type ToolDefinition struct {
	ID          string
	DisplayName string
	Category    string
	Binary      string

	// Timeout is a DEFAULT per-command timeout for this tool, used only when the
	// user did not pass an explicit --timeout. A tool sets it when its checks are
	// known to need longer than the global default (wrangler and the cloud
	// whoami tools allow 10s). A user-supplied --timeout always wins, so this
	// field can never silently stretch a timeout the caller asked for; see
	// cli.runnerForTool, which is the only consumer.
	//
	// Zero means "no tool-specific default": the global --timeout applies.
	Timeout time.Duration

	// NeedsNetwork marks tools whose standard ConfigCheck or Current command
	// performs network I/O (or remote IPC). In --offline mode EvaluateWithOptions
	// never invokes ConfigCheck/Current for these tools and uses
	// OfflineConfigCheck/OfflineCurrent instead.
	NeedsNetwork bool

	Capabilities model.Capability

	ConfigCheck         func(ctx context.Context, runner execx.Runner, installed bool) (model.ConfiguredState, []string, []string)
	Current             func(ctx context.Context, runner execx.Runner, installed bool) (map[string]string, []string, []string)
	OfflineConfigCheck  func(ctx context.Context, installed bool) (model.ConfiguredState, []string, []string)
	OfflineCurrent      func(ctx context.Context, installed bool) (map[string]string, []string, []string)
	CredentialStorage   func(ctx context.Context, runner execx.Runner, installed bool, offline bool) model.CredentialStorageKind
	concurrentCallbacks bool
}

func buildDefaultRegistrySlice() []ToolDefinition {
	return []ToolDefinition{
		toolNA("fd", "fd", "navigation", "fd"),
		toolNA("rg", "ripgrep", "navigation", "rg"),
		toolNA("fzf", "fzf", "navigation", "fzf"),
		toolNA("zoxide", "zoxide", "navigation", "zoxide"),

		toolNA("eza", "eza", "shell", "eza"),
		toolNA("bat", "bat", "shell", "bat"),
		toolNA("yq", "yq", "shell", "yq"),

		toolNA("brew", "Homebrew", "env", "brew"),
		miseTool(),
		toolNA("uv", "uv", "env", "uv"),
		toolNA("just", "just", "env", "just"),

		obsidianTool(),

		toolNA("yazi", "Yazi", "tui", "yazi"),
		k9sTool(),
		toolNA("lazydocker", "lazydocker", "tui", "lazydocker"),

		awsTool(),
		aliyunTool(),
		wranglerTool(),
		vercelTool(),
		railwayTool(),
		netlifyTool(),

		toolNA("eksctl", "eksctl", "k8s", "eksctl"),
		kubectlTool(),
		toolNA("kubectx", "kubectx", "k8s", "kubectx"),
		toolNA("kubens", "kubens", "k8s", "kubens"),
		toolNA("kubecolor", "kubecolor", "k8s", "kubecolor"),
		toolNA("krew", "krew", "k8s", "kubectl-krew"),
		toolNA("kubefwd", "kubefwd", "k8s", "kubefwd"),
		toolNA("kubeshark", "kubeshark", "k8s", "kubeshark"),

		dockerTool(),

		ghTool(),
		glabTool(),
		linearTool(),

		toolNA("claude", "Claude Code", "ai", "claude"),
		toolNA("codex", "Codex CLI", "ai", "codex"),
		toolNA("openclaw", "openclaw", "ai", "openclaw"),
		toolNA("opencode", "opencode", "ai", "opencode"),
		toolNA("gemini", "Gemini CLI", "ai", "gemini"),
		toolNA("grok", "Grok CLI", "ai", "grok"),
		toolNA("ccusage", "ccusage", "ai", "ccusage"),
		toolNA("litellm-proxy", "LiteLLM Proxy", "ai", "litellm-proxy"),
		orcaTool(),
		magpieTool(),
		herdrTool(),
		opencliTool(),

		toolNA("simplex-cli", "simplex-cli", "internal", "simplex-cli"),

		rcloneTool(),
		kargoTool(),
		argocdTool(),

		toolNA("opensearch", "OpenSearch CLI", "search", "opensearch-cli"),
	}
}

func toolNA(id, displayName, category, binary string) ToolDefinition {
	return ToolDefinition{
		ID:          id,
		DisplayName: displayName,
		Category:    category,
		Binary:      binary,
		Capabilities: model.Capability{
			HasContexts: false,
			CanSwitch:   false,
		},
		ConfigCheck: func(_ context.Context, _ execx.Runner, installed bool) (model.ConfiguredState, []string, []string) {
			if installed {
				return model.ConfiguredNA, nil, nil
			}
			return model.ConfiguredUnknown, nil, nil
		},
	}
}

func opencliTool() ToolDefinition {
	return toolFromAdapter(
		"opencli",
		"OpenCLI",
		"web",
		"opencli",
		model.Capability{HasContexts: false, CanSwitch: false},
		func(runner execx.Runner) ToolAdapter {
			return opencli.New(runner)
		},
	)
}

func toolFileConfigured(id, displayName, category, binary string, fn func() (bool, []string, []string)) ToolDefinition {
	return ToolDefinition{
		ID:          id,
		DisplayName: displayName,
		Category:    category,
		Binary:      binary,
		Capabilities: model.Capability{
			HasContexts: false,
			CanSwitch:   false,
		},
		ConfigCheck: func(_ context.Context, _ execx.Runner, installed bool) (model.ConfiguredState, []string, []string) {
			if !installed {
				return model.ConfiguredUnknown, nil, nil
			}
			ok, warnings, errs := fn()
			if ok {
				return model.ConfiguredYes, warnings, errs
			}
			return model.ConfiguredNo, warnings, errs
		},
	}
}

func kubectlTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("kubectl", "kubectl", "k8s", "kubectl",
			model.Capability{HasContexts: true, CanSwitch: true},
			func(r execx.Runner) ToolAdapter { return kubectl.New(r) },
		),
		func() model.CredentialStorageKind { return kubectlCredentialStorage(defaultLocalProbeEnv()) },
	)
}

func miseTool() ToolDefinition {
	return toolWithCurrent("mise", "Mise", "env", "mise",
		model.Capability{HasContexts: true},
		func(ctx context.Context, runner execx.Runner) (map[string]string, []string, []string, error) {
			return mise.New(runner).Current(ctx)
		},
	)
}

func k9sTool() ToolDefinition {
	return toolWithCurrent("k9s", "k9s", "tui", "k9s",
		model.Capability{HasContexts: true},
		func(ctx context.Context, runner execx.Runner) (map[string]string, []string, []string, error) {
			return k9s.New(runner).Current(ctx)
		},
	)
}

func withNetworkOffline(
	def ToolDefinition,
	offlineCfg func(context.Context) (model.ConfiguredState, []string, []string),
	offlineCur func(context.Context) (map[string]string, []string, []string),
	credStorage func(context.Context, execx.Runner, bool) model.CredentialStorageKind,
) ToolDefinition {
	def.NeedsNetwork = true
	if offlineCfg != nil {
		def.OfflineConfigCheck = func(ctx context.Context, installed bool) (model.ConfiguredState, []string, []string) {
			if !installed {
				return model.ConfiguredUnknown, nil, nil
			}
			return offlineCfg(ctx)
		}
	}
	if offlineCur != nil {
		def.OfflineCurrent = func(ctx context.Context, installed bool) (map[string]string, []string, []string) {
			if !installed {
				return nil, nil, nil
			}
			return offlineCur(ctx)
		}
	}
	if credStorage != nil {
		def.CredentialStorage = func(ctx context.Context, runner execx.Runner, _ bool, offline bool) model.CredentialStorageKind {
			return credStorage(ctx, runner, offline)
		}
	}
	return def
}

func withLocalCredentialStorage(def ToolDefinition, fn func() model.CredentialStorageKind) ToolDefinition {
	def.CredentialStorage = func(_ context.Context, _ execx.Runner, _ bool, _ bool) model.CredentialStorageKind {
		return fn()
	}
	return def
}

func dockerTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("docker", "docker", "containers", "docker",
			model.Capability{HasContexts: true, CanSwitch: true},
			func(r execx.Runner) ToolAdapter { return docker.New(r) },
		),
		func() model.CredentialStorageKind { return dockerCredentialStorage(defaultLocalProbeEnv()) },
	)
}

func ghTool() ToolDefinition {
	return withNetworkOffline(
		toolFromAdapter("gh", "gh", "code", "gh",
			model.Capability{HasContexts: true, CanSwitch: true},
			func(r execx.Runner) ToolAdapter { return gh.New(r) },
		),
		func(ctx context.Context) (model.ConfiguredState, []string, []string) {
			return ghOfflineConfigured(localProbeEnvFor(ctx))
		},
		func(ctx context.Context) (map[string]string, []string, []string) {
			return ghOfflineCurrent(localProbeEnvFor(ctx))
		},
		func(ctx context.Context, runner execx.Runner, offline bool) model.CredentialStorageKind {
			return ghCredentialStorage(ctx, runner, offline, localProbeEnvFor(ctx))
		},
	)
}

func glabTool() ToolDefinition {
	return withNetworkOffline(
		toolFromAdapter("glab", "glab", "code", "glab",
			model.Capability{HasContexts: true, CanSwitch: true},
			func(r execx.Runner) ToolAdapter { return glab.New(r) },
		),
		func(ctx context.Context) (model.ConfiguredState, []string, []string) {
			return glabOfflineConfigured(localProbeEnvFor(ctx))
		},
		func(ctx context.Context) (map[string]string, []string, []string) {
			return glabOfflineCurrent(localProbeEnvFor(ctx))
		},
		func(ctx context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return glabCredentialStorage(localProbeEnvFor(ctx))
		},
	)
}

func linearTool() ToolDefinition {
	return withNetworkOffline(
		toolFromAdapter("linear", "Linear CLI", "code", "linear",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return linear.New(r) },
		),
		func(_ context.Context) (model.ConfiguredState, []string, []string) {
			return linear.New(nil).OfflineConfigured()
		},
		func(_ context.Context) (map[string]string, []string, []string) {
			return linear.New(nil).OfflineCurrent()
		},
		func(_ context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return linear.New(nil).CredentialStorage()
		},
	)
}

func obsidianTool() ToolDefinition {
	return toolFromAdapter("obsidian", "Obsidian", "notes", "obsidian",
		model.Capability{HasContexts: true},
		func(_ execx.Runner) ToolAdapter { return obsidian.New() },
	)
}

func rcloneTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("rclone", "rclone", "transfer", "rclone",
			model.Capability{HasContexts: true},
			func(_ execx.Runner) ToolAdapter { return rclone.New() },
		),
		func() model.CredentialStorageKind { return rclone.New().CredentialStorage() },
	)
}

func orcaTool() ToolDefinition {
	return withNetworkOffline(
		toolFromAdapter("orca", "Orca", "ai", "orca",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return orca.New(r) },
		),
		func(_ context.Context) (model.ConfiguredState, []string, []string) {
			return orca.New(nil).OfflineConfigured()
		},
		func(_ context.Context) (map[string]string, []string, []string) { return orca.New(nil).OfflineCurrent() },
		func(_ context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return orca.New(nil).CredentialStorage()
		},
	)
}

func magpieTool() ToolDefinition {
	return withNetworkOffline(
		toolFromAdapter("magpie", "Magpie", "ai", "magpie",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return magpie.New(r) },
		),
		func(_ context.Context) (model.ConfiguredState, []string, []string) {
			return magpie.New(nil).OfflineConfigured()
		},
		func(_ context.Context) (map[string]string, []string, []string) {
			return magpie.New(nil).OfflineCurrent()
		},
		func(_ context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return magpie.New(nil).CredentialStorage()
		},
	)
}

func herdrTool() ToolDefinition {
	return withNetworkOffline(
		toolFromAdapter("herdr", "Herdr", "ai", "herdr",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return herdr.New(r) },
		),
		func(_ context.Context) (model.ConfiguredState, []string, []string) {
			return herdr.New(nil).OfflineConfigured()
		},
		func(_ context.Context) (map[string]string, []string, []string) {
			return herdr.New(nil).OfflineCurrent()
		},
		nil,
	)
}

func rcloneConfigCandidates() ([]string, error) {
	return rclone.ConfigCandidates()
}

func rcloneConfiguredIn(candidates []string) (bool, []string, []string) {
	return rclone.ConfiguredIn(candidates)
}

func awsTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("aws", "AWS CLI", "cloud", "aws",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return aws.New(r) },
		),
		func() model.CredentialStorageKind { return awsCredentialStorage(defaultLocalProbeEnv()) },
	)
}

func aliyunTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("aliyun", "Aliyun CLI", "cloud", "aliyun",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return aliyun.New(r) },
		),
		func() model.CredentialStorageKind { return aliyunCredentialStorage(defaultLocalProbeEnv()) },
	)
}

func wranglerTool() ToolDefinition {
	def := withNetworkOffline(
		toolFromAdapter("wrangler", "wrangler", "cloud", "wrangler",
			model.Capability{HasContexts: true},
			func(r execx.Runner) ToolAdapter { return wrangler.New(r) },
		),
		func(ctx context.Context) (model.ConfiguredState, []string, []string) {
			return wranglerOfflineConfigured(localProbeEnvFor(ctx))
		},
		func(ctx context.Context) (map[string]string, []string, []string) {
			return wranglerOfflineCurrent(localProbeEnvFor(ctx))
		},
		func(ctx context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return wranglerCredentialStorage(localProbeEnvFor(ctx))
		},
	)
	def.Timeout = 10 * time.Second
	return def
}

func vercelTool() ToolDefinition {
	return withNetworkOffline(
		cloudWhoamiTool(
			"vercel",
			"Vercel CLI",
			func(ctx context.Context, runner execx.Runner) (vercel.Whoami, []string, []string, error) {
				return vercel.New(runner).Whoami(ctx)
			},
			func(who vercel.Whoami) bool {
				return strings.TrimSpace(who.Username) != "" || strings.TrimSpace(who.Email) != ""
			},
			func(ctx context.Context, runner execx.Runner) (map[string]string, []string, []string, error) {
				return vercel.New(runner).Current(ctx)
			},
		),
		func(ctx context.Context) (model.ConfiguredState, []string, []string) {
			return vercelOfflineConfigured(localProbeEnvFor(ctx))
		},
		func(ctx context.Context) (map[string]string, []string, []string) {
			return vercelOfflineCurrent(localProbeEnvFor(ctx))
		},
		func(ctx context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return vercelCredentialStorage(localProbeEnvFor(ctx))
		},
	)
}

func railwayTool() ToolDefinition {
	return withNetworkOffline(
		cloudWhoamiTool(
			"railway",
			"Railway CLI",
			func(ctx context.Context, runner execx.Runner) (railway.Whoami, []string, []string, error) {
				return railway.New(runner).Whoami(ctx)
			},
			func(who railway.Whoami) bool {
				return strings.TrimSpace(who.Email) != ""
			},
			func(ctx context.Context, runner execx.Runner) (map[string]string, []string, []string, error) {
				return railway.New(runner).Current(ctx)
			},
		),
		func(ctx context.Context) (model.ConfiguredState, []string, []string) {
			return railwayOfflineConfigured(localProbeEnvFor(ctx))
		},
		func(ctx context.Context) (map[string]string, []string, []string) {
			return railwayOfflineCurrent(localProbeEnvFor(ctx))
		},
		func(ctx context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return railwayCredentialStorage(localProbeEnvFor(ctx))
		},
	)
}

func netlifyTool() ToolDefinition {
	return withNetworkOffline(
		cloudWhoamiTool(
			"netlify",
			"Netlify CLI",
			func(ctx context.Context, runner execx.Runner) (netlify.CurrentUser, []string, []string, error) {
				return netlify.New(runner).CurrentUser(ctx)
			},
			func(user netlify.CurrentUser) bool {
				return strings.TrimSpace(user.ID) != "" || strings.TrimSpace(user.Email) != ""
			},
			func(ctx context.Context, runner execx.Runner) (map[string]string, []string, []string, error) {
				return netlify.New(runner).Current(ctx)
			},
		),
		func(ctx context.Context) (model.ConfiguredState, []string, []string) {
			return netlifyOfflineConfigured(localProbeEnvFor(ctx))
		},
		func(ctx context.Context) (map[string]string, []string, []string) {
			return netlifyOfflineCurrent(localProbeEnvFor(ctx))
		},
		func(ctx context.Context, _ execx.Runner, _ bool) model.CredentialStorageKind {
			return netlifyCredentialStorage(localProbeEnvFor(ctx))
		},
	)
}

func kargoTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("kargo", "kargo", "cicd", "kargo",
			model.Capability{HasContexts: true, CanSwitch: true},
			func(r execx.Runner) ToolAdapter { return kargo.New(r) },
		),
		func() model.CredentialStorageKind { return kargoCredentialStorage(defaultLocalProbeEnv()) },
	)
}

func argocdTool() ToolDefinition {
	return withLocalCredentialStorage(
		toolFromAdapter("argocd", "Argo CD", "cicd", "argocd",
			model.Capability{HasContexts: true, CanSwitch: true},
			func(r execx.Runner) ToolAdapter { return argocd.New(r) },
		),
		func() model.CredentialStorageKind { return argocdCredentialStorage(defaultLocalProbeEnv()) },
	)
}

var (
	defaultRegistryOnce sync.Once
	defaultRegistryList []ToolDefinition
	defaultRegistryByID map[string]ToolDefinition
)

func initBuiltInRegistry() {
	defaultRegistryList = buildDefaultRegistrySlice()
	defaultRegistryByID = make(map[string]ToolDefinition, len(defaultRegistryList))
	for i := range defaultRegistryList {
		defaultRegistryList[i].concurrentCallbacks = true
		def := defaultRegistryList[i]
		if _, exists := defaultRegistryByID[def.ID]; exists {
			panic("tools: duplicate registry id " + def.ID)
		}
		defaultRegistryByID[def.ID] = def
	}
}

// DefaultRegistry returns a copy of the built-in list of tracked CLI tools.
func DefaultRegistry() []ToolDefinition {
	defaultRegistryOnce.Do(initBuiltInRegistry)
	out := make([]ToolDefinition, len(defaultRegistryList))
	copy(out, defaultRegistryList)
	return out
}

// FindByID looks up a tool definition by its unique ID.
func FindByID(id string) (ToolDefinition, bool) {
	defaultRegistryOnce.Do(initBuiltInRegistry)
	def, ok := defaultRegistryByID[id]
	return def, ok
}
