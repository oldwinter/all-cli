package tools

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/model"
)

// evalScope memoizes the external commands and per-evaluation local probes
// issued during a single Evaluate call (or a single status batch).
//
// Most adapter-backed tools derive Configured from the very same fetch Current
// uses: vercel and railway both call Whoami, wrangler calls Whoami on both
// sides, gh calls Status on both sides, kargo calls ViewConfig on both sides,
// and so on. Evaluate runs both callbacks unconditionally, so without a shared
// memo the second callback re-runs the first callback's subprocess verbatim and
// a status run spends much of its subprocess budget on repeats.
//
// A scope lives for at most one Evaluate call or one status batch. Recorded
// results therefore never leak into a later evaluation that uses a different
// runner, a different timeout, or a changed environment, and concurrent
// evaluations cannot observe each other's commands.
type evalScope struct {
	mu     sync.Mutex
	runs   map[runKey]*runCell
	values map[string]*valueCell
}

// runKey identifies one external command invocation. Arguments are joined with
// a NUL byte, which cannot occur inside an exec argument, so two distinct
// argument vectors can never collapse into the same key. Timeout is included so
// cross-tool batch scopes never mix results across distinct runner timeouts.
type runKey struct {
	timeout time.Duration
	name    string
	args    string
}

func newRunKey(timeout time.Duration, name string, args []string) runKey {
	return runKey{timeout: timeout, name: name, args: strings.Join(args, "\x00")}
}

// runCell holds one command result. sync.Once gives single-flight semantics, so
// concurrent callers share one execution instead of racing.
type runCell struct {
	once sync.Once
	res  execx.CmdResult
}

type valueCell struct {
	once sync.Once
	val  any
}

func newEvalScope() *evalScope {
	return &evalScope{
		runs:   make(map[runKey]*runCell),
		values: make(map[string]*valueCell),
	}
}

func runnerTimeout(r execx.Runner) time.Duration {
	if tr, ok := r.(execx.TimeoutRunner); ok {
		return tr.Timeout
	}
	return 0
}

// run executes one command per scope and replays the recorded result afterwards.
func (s *evalScope) run(ctx context.Context, runner execx.Runner, name string, args ...string) execx.CmdResult {
	key := newRunKey(runnerTimeout(runner), name, args)

	s.mu.Lock()
	cell, ok := s.runs[key]
	if !ok {
		cell = &runCell{}
		s.runs[key] = cell
	}
	s.mu.Unlock()

	cell.once.Do(func() {
		cell.res = runner.Run(ctx, name, args...)
	})
	return cell.res
}

func scopeMemo[T any](s *evalScope, key string, fn func() T) T {
	if s == nil {
		return fn()
	}
	s.mu.Lock()
	cell, ok := s.values[key]
	if !ok {
		cell = &valueCell{}
		s.values[key] = cell
	}
	s.mu.Unlock()

	cell.once.Do(func() {
		cell.val = fn()
	})
	return cell.val.(T)
}

type evalScopeContextKey struct{}

func contextWithEvalScope(ctx context.Context, s *evalScope) context.Context {
	return context.WithValue(ctx, evalScopeContextKey{}, s)
}

func evalScopeFromContext(ctx context.Context) *evalScope {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(evalScopeContextKey{}).(*evalScope)
	return s
}

type lookPathEntry struct {
	once sync.Once
	path string
	err  error
}

type lookPathCache struct {
	mu      sync.Mutex
	entries map[string]*lookPathEntry
}

func newLookPathCache() *lookPathCache {
	return &lookPathCache{entries: make(map[string]*lookPathEntry)}
}

func (c *lookPathCache) lookup(binary string) (string, error) {
	c.mu.Lock()
	entry, ok := c.entries[binary]
	if !ok {
		entry = &lookPathEntry{}
		c.entries[binary] = entry
	}
	c.mu.Unlock()

	entry.once.Do(func() {
		entry.path, entry.err = execx.LookPath(binary)
	})
	return entry.path, entry.err
}

// memoRunner is the runner Evaluate hands to a definition. It replays commands
// already issued during the same evaluation, which collapses the duplicate
// Configured/Current fetch without changing a single adapter.
type memoRunner struct {
	scope *evalScope
	inner execx.Runner
}

func (m memoRunner) Run(ctx context.Context, name string, args ...string) execx.CmdResult {
	return m.scope.run(ctx, m.inner, name, args...)
}

type batchContextKey struct{}

type batchState struct {
	scope    *evalScope
	lookPath *lookPathCache
}

// WithBatchContext attaches a request-scoped command deduplication scope and
// LookPath cache to ctx for evaluating multiple tools in one snapshot (for
// example sharing kubectl lookups between kubectl and k9s).
func WithBatchContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, batchContextKey{}, &batchState{
		scope:    newEvalScope(),
		lookPath: newLookPathCache(),
	})
}

func batchFromContext(ctx context.Context) (*evalScope, *lookPathCache) {
	if ctx == nil {
		return nil, nil
	}
	state, _ := ctx.Value(batchContextKey{}).(*batchState)
	if state == nil {
		return nil, nil
	}
	return state.scope, state.lookPath
}

// EvalOptions controls how EvaluateWithOptions inspects a tool.
type EvalOptions struct {
	Offline bool
}

// Evaluate checks whether a tool is installed and configured, returning a ToolSummary.
func Evaluate(ctx context.Context, def ToolDefinition, runner execx.Runner) model.ToolSummary {
	return EvaluateWithOptions(ctx, def, runner, EvalOptions{})
}

// EvaluateWithOptions checks whether a tool is installed and configured using opts.
func EvaluateWithOptions(ctx context.Context, def ToolDefinition, runner execx.Runner, opts EvalOptions) model.ToolSummary {
	cmdScope, lpCache := batchFromContext(ctx)
	if cmdScope == nil {
		cmdScope = newEvalScope()
	}
	runner = memoRunner{scope: cmdScope, inner: runner}
	localScope := newEvalScope()
	evalCtx := contextWithEvalScope(ctx, localScope)

	var (
		installPath string
		err         error
	)
	if lpCache != nil {
		installPath, err = lpCache.lookup(def.Binary)
	} else {
		installPath, err = execx.LookPath(def.Binary)
	}
	installed := err == nil

	summary := model.ToolSummary{
		ID:          def.ID,
		DisplayName: def.DisplayName,
		Category:    def.Category,
		Installed:   installed,
		Capabilities: model.Capability{
			HasContexts: def.Capabilities.HasContexts,
			CanSwitch:   def.Capabilities.CanSwitch,
		},
		ConfiguredState: model.ConfiguredUnknown,
		Configured:      false,
		Metadata:        MetadataForTool(def.ID),
	}
	if installed {
		summary.InstallPath = installPath
	}

	offlineSkip := opts.Offline && def.NeedsNetwork
	hasParallelWork := installed && def.concurrentCallbacks && !offlineSkip && (def.Current != nil || def.CredentialStorage != nil)
	if hasParallelWork {
		evaluateInstalledConcurrently(&summary, evalCtx, def, runner, opts.Offline, offlineSkip)
	} else {
		evaluateConfig(&summary, evalCtx, def, runner, installed, offlineSkip)
		evaluateCurrent(&summary, evalCtx, def, runner, installed, offlineSkip)
		evaluateCredentialStorage(&summary, evalCtx, def, runner, installed, opts.Offline, offlineSkip)
	}

	summary.Warnings = dedupeStrings(summary.Warnings)
	summary.Errors = dedupeStrings(summary.Errors)

	return summary
}

func evaluateInstalledConcurrently(
	summary *model.ToolSummary,
	ctx context.Context,
	def ToolDefinition,
	runner execx.Runner,
	offline, offlineSkip bool,
) {
	var (
		cfgPart  model.ToolSummary
		curPart  model.ToolSummary
		credPart model.ToolSummary
		wg       sync.WaitGroup
	)
	cfgPart.ConfiguredState = summary.ConfiguredState

	wg.Add(3)
	go func() {
		defer wg.Done()
		evaluateConfig(&cfgPart, ctx, def, runner, true, offlineSkip)
	}()
	go func() {
		defer wg.Done()
		evaluateCurrent(&curPart, ctx, def, runner, true, offlineSkip)
	}()
	go func() {
		defer wg.Done()
		evaluateCredentialStorage(&credPart, ctx, def, runner, true, offline, offlineSkip)
	}()
	wg.Wait()

	summary.ConfiguredState = cfgPart.ConfiguredState
	summary.Configured = cfgPart.Configured
	summary.Current = curPart.Current
	summary.CredentialStorage = credPart.CredentialStorage
	summary.Warnings = append(summary.Warnings, cfgPart.Warnings...)
	summary.Warnings = append(summary.Warnings, curPart.Warnings...)
	summary.Errors = append(summary.Errors, cfgPart.Errors...)
	summary.Errors = append(summary.Errors, curPart.Errors...)
}

func evaluateConfig(summary *model.ToolSummary, ctx context.Context, def ToolDefinition, runner execx.Runner, installed, offlineSkip bool) {
	if offlineSkip {
		if !installed {
			return
		}
		if def.OfflineConfigCheck != nil {
			state, warnings, errs := def.OfflineConfigCheck(ctx, installed)
			summary.ConfiguredState = state
			summary.Configured = state == model.ConfiguredYes || state == model.ConfiguredNA
			summary.Warnings = append(summary.Warnings, warnings...)
			summary.Errors = append(summary.Errors, errs...)
			return
		}
		summary.ConfiguredState = model.ConfiguredUnknown
		summary.Configured = false
		summary.Warnings = append(summary.Warnings, OfflineSkippedWarning)
		return
	}
	if def.ConfigCheck != nil {
		state, warnings, errs := def.ConfigCheck(ctx, runner, installed)
		summary.ConfiguredState = state
		summary.Configured = state == model.ConfiguredYes || state == model.ConfiguredNA
		summary.Warnings = append(summary.Warnings, warnings...)
		summary.Errors = append(summary.Errors, errs...)
	}
}

func evaluateCurrent(summary *model.ToolSummary, ctx context.Context, def ToolDefinition, runner execx.Runner, installed, offlineSkip bool) {
	if offlineSkip {
		if !installed {
			return
		}
		if def.OfflineCurrent != nil {
			cur, warnings, errs := def.OfflineCurrent(ctx, installed)
			if len(cur) > 0 {
				summary.Current = cur
			}
			summary.Warnings = append(summary.Warnings, warnings...)
			summary.Errors = append(summary.Errors, errs...)
			return
		}
		summary.Warnings = append(summary.Warnings, OfflineSkippedWarning)
		return
	}
	if def.Current != nil {
		cur, warnings, errs := def.Current(ctx, runner, installed)
		if len(cur) > 0 {
			summary.Current = cur
		}
		summary.Warnings = append(summary.Warnings, warnings...)
		summary.Errors = append(summary.Errors, errs...)
	}
}

func evaluateCredentialStorage(summary *model.ToolSummary, ctx context.Context, def ToolDefinition, runner execx.Runner, installed, offline, offlineSkip bool) {
	if !installed || def.CredentialStorage == nil {
		return
	}
	credRunner := runner
	if offlineSkip {
		credRunner = nil
	}
	summary.CredentialStorage = def.CredentialStorage(ctx, credRunner, installed, offline)
}

// dedupeStrings drops blank and repeated diagnostic messages.
//
// This body is intentionally identical to cli.dedupeMessages
// (internal/cli/cloud_helpers.go). The two live in separate packages, and
// exporting one for the other is a cross-package API decision tracked
// separately. Keep them byte-for-byte identical until that decision lands; do
// not let one drift from the other.
func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
