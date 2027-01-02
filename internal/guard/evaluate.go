package guard

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/oldwinter/all-cli/internal/model"
	"github.com/oldwinter/all-cli/internal/tools"
)

// RuleKind identifies which guardrail clause triggered a violation.
const (
	RuleRequireInstalled  = "require_installed"
	RuleRequireConfigured = "require_configured"
	RuleRequire           = "require"
	RuleForbid            = "forbid"
)

// EvaluateFunc inspects a single tool definition and returns its ToolSummary.
type EvaluateFunc func(ctx context.Context, def tools.ToolDefinition) model.ToolSummary

// Report is the structured output of `all-cli guard`.
type Report struct {
	ConfigPath string           `json:"config_path"`
	OK         bool             `json:"ok"`
	Summary    Summary          `json:"summary"`
	Tools      []ToolEvaluation `json:"tools"`
	Violations []Violation      `json:"violations"`
}

// Summary aggregates pass/fail counts across checked tools.
type Summary struct {
	ToolsChecked int `json:"tools_checked"`
	Passed       int `json:"passed"`
	Failed       int `json:"failed"`
	Violations   int `json:"violations"`
}

// ToolEvaluation records the observed context and pass/fail state for one tool.
type ToolEvaluation struct {
	ToolID          string                `json:"tool_id"`
	Installed       bool                  `json:"installed"`
	ConfiguredState model.ConfiguredState `json:"configured_state"`
	Current         map[string]string     `json:"current,omitempty"`
	OK              bool                  `json:"ok"`
	Warnings        []string              `json:"warnings,omitempty"`
	Errors          []string              `json:"errors,omitempty"`
}

// Violation describes one unmet guardrail requirement or matched forbidden rule.
type Violation struct {
	ToolID     string `json:"tool_id"`
	Rule       string `json:"rule"`
	Field      string `json:"field,omitempty"`
	Expected   string `json:"expected,omitempty"`
	Forbidden  string `json:"forbidden,omitempty"`
	Actual     string `json:"actual,omitempty"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion,omitempty"`
}

// Evaluate inspects ONLY the tools declared in cfg.Rules in parallel and checks
// every declared condition.
func Evaluate(ctx context.Context, configPath string, cfg Config, evalFn EvaluateFunc) Report {
	ids := cfg.ToolIDs()
	summaries := make([]model.ToolSummary, len(ids))

	var wg sync.WaitGroup
	for i, id := range ids {
		def, ok := tools.FindByID(id)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(idx int, def tools.ToolDefinition) {
			defer wg.Done()
			summaries[idx] = evalFn(ctx, def)
		}(i, def)
	}
	wg.Wait()

	report := Report{
		ConfigPath: configPath,
		OK:         true,
		Summary:    Summary{ToolsChecked: len(ids)},
		Tools:      make([]ToolEvaluation, 0, len(ids)),
		Violations: make([]Violation, 0),
	}

	for i, id := range ids {
		summary := summaries[i]
		rule := cfg.Rules[id]
		violations := evaluateToolRule(id, rule, summary)
		passed := len(violations) == 0
		if passed {
			report.Summary.Passed++
		} else {
			report.Summary.Failed++
			report.OK = false
			report.Violations = append(report.Violations, violations...)
		}
		report.Tools = append(report.Tools, ToolEvaluation{
			ToolID:          id,
			Installed:       summary.Installed,
			ConfiguredState: summary.ConfiguredState,
			Current:         summary.Current,
			OK:              passed,
			Warnings:        summary.Warnings,
			Errors:          summary.Errors,
		})
	}
	report.Summary.Violations = len(report.Violations)
	return report
}

func evaluateToolRule(toolID string, rule ToolRule, summary model.ToolSummary) []Violation {
	var violations []Violation

	if rule.RequireInstalled && !summary.Installed {
		violations = append(violations, Violation{
			ToolID:     toolID,
			Rule:       RuleRequireInstalled,
			Message:    fmt.Sprintf("%s is not installed", toolID),
			Suggestion: fmt.Sprintf("all-cli doctor --fix --dry-run --tools %s", toolID),
		})
	}

	if rule.RequireConfigured {
		if v, failed := checkConfigured(toolID, summary); failed {
			violations = append(violations, v)
		}
	}

	violations = append(violations, checkRequiredFields(toolID, rule, summary)...)
	violations = append(violations, checkForbiddenFields(toolID, rule, summary)...)
	return violations
}

func checkConfigured(toolID string, summary model.ToolSummary) (Violation, bool) {
	if !summary.Installed {
		return Violation{
			ToolID:     toolID,
			Rule:       RuleRequireConfigured,
			Message:    fmt.Sprintf("%s is not installed (required to be configured)", toolID),
			Suggestion: fmt.Sprintf("all-cli doctor --fix --dry-run --tools %s", toolID),
		}, true
	}
	if summary.Configured {
		return Violation{}, false
	}
	msg := fmt.Sprintf("%s is not configured", toolID)
	if summary.ConfiguredState == model.ConfiguredUnknown {
		msg = fmt.Sprintf("%s configuration state is unknown", toolID)
		if len(summary.Errors) > 0 {
			msg += ": " + EscapeControlChars(summary.Errors[0])
		}
	}
	return Violation{
		ToolID:     toolID,
		Rule:       RuleRequireConfigured,
		Message:    msg,
		Suggestion: fmt.Sprintf("all-cli status --tools %s", toolID),
	}, true
}

func checkRequiredFields(toolID string, rule ToolRule, summary model.ToolSummary) []Violation {
	if len(rule.Require) == 0 {
		return nil
	}
	fields := sortedMapKeys(rule.Require)
	var violations []Violation
	for _, field := range fields {
		pattern := rule.Require[field]
		safeField := EscapeControlChars(field)
		if !summary.Installed {
			violations = append(violations, Violation{
				ToolID:     toolID,
				Rule:       RuleRequire,
				Field:      field,
				Expected:   pattern,
				Message:    fmt.Sprintf("%s is not installed; expected %s matching %q", toolID, safeField, pattern),
				Suggestion: fmt.Sprintf("all-cli doctor --fix --dry-run --tools %s", toolID),
			})
			continue
		}
		actual := strings.TrimSpace(summary.Current[field])
		if actual == "" {
			violations = append(violations, Violation{
				ToolID:     toolID,
				Rule:       RuleRequire,
				Field:      field,
				Expected:   pattern,
				Message:    fmt.Sprintf("%s has no current %s (expected %q)", toolID, safeField, pattern),
				Suggestion: suggestFieldFix(toolID, rule, summary, field, pattern),
			})
			continue
		}
		matched, _ := matchWildcard(pattern, actual)
		if !matched {
			violations = append(violations, Violation{
				ToolID:     toolID,
				Rule:       RuleRequire,
				Field:      field,
				Expected:   pattern,
				Actual:     actual,
				Message:    fmt.Sprintf("%s %s is %q, expected match for %q", toolID, safeField, actual, pattern),
				Suggestion: suggestFieldFix(toolID, rule, summary, field, pattern),
			})
		}
	}
	return violations
}

func checkForbiddenFields(toolID string, rule ToolRule, summary model.ToolSummary) []Violation {
	if len(rule.Forbid) == 0 {
		return nil
	}
	fields := sortedMapKeys(rule.Forbid)
	var violations []Violation
	for _, field := range fields {
		pattern := rule.Forbid[field]
		actual := strings.TrimSpace(summary.Current[field])
		if actual == "" {
			continue
		}
		matched, _ := matchWildcard(pattern, actual)
		if matched {
			violations = append(violations, Violation{
				ToolID:     toolID,
				Rule:       RuleForbid,
				Field:      field,
				Forbidden:  pattern,
				Actual:     actual,
				Message:    fmt.Sprintf("%s %s %q matches forbidden pattern %q", toolID, EscapeControlChars(field), actual, pattern),
				Suggestion: suggestFieldFix(toolID, rule, summary, field, rule.Require[field]),
			})
		}
	}
	return violations
}

func suggestFieldFix(toolID string, rule ToolRule, summary model.ToolSummary, field, targetPattern string) string {
	target := literalPattern(targetPattern)

	switch toolID {
	case "kubectl":
		return suggestKubectlFix(field, target)
	case "gh":
		return suggestGHFix(rule, summary, field)
	case "docker", "glab", "argocd", "kargo":
		return suggestSimpleUseFix(toolID, field, target)
	case "aws", "aliyun":
		if field == "profile" {
			return suggestCloudEnvFix(toolID, target)
		}
	}
	return fmt.Sprintf("all-cli status --tools %s", toolID)
}

func suggestGHFix(rule ToolRule, summary model.ToolSummary, field string) string {
	if field != "user" && field != "hostname" {
		return "all-cli status --tools gh"
	}
	host := literalPattern(rule.Require["hostname"])
	if host == "" {
		host = literalPattern(summary.Current["hostname"])
	}
	if host == "" {
		host = "github.com"
	}
	user := placeholderOr(literalPattern(rule.Require["user"]), "<login>")
	return fmt.Sprintf("all-cli gh use --hostname %s --user %s", host, user)
}

func suggestSimpleUseFix(toolID, field, target string) string {
	switch toolID {
	case "docker":
		if field == "context" {
			return fmt.Sprintf("all-cli docker use %s", placeholderOr(target, "<context>"))
		}
	case "glab":
		if field == "effective_host" || field == "global_host" || field == "host" {
			return fmt.Sprintf("all-cli glab use %s", placeholderOr(target, "<host>"))
		}
	case "argocd":
		if field == "context" {
			return fmt.Sprintf("all-cli argocd use %s", placeholderOr(target, "<context>"))
		}
	case "kargo":
		if field == "project" {
			return fmt.Sprintf("all-cli kargo use %s", placeholderOr(target, "<project>"))
		}
	}
	return fmt.Sprintf("all-cli status --tools %s", toolID)
}

func suggestKubectlFix(field, target string) string {
	switch field {
	case "context":
		return fmt.Sprintf("all-cli kubectl use %s", placeholderOr(target, "<context>"))
	case "namespace":
		return fmt.Sprintf("all-cli kubectl namespace %s", placeholderOr(target, "<namespace>"))
	default:
		return "all-cli status --tools kubectl"
	}
}

func suggestCloudEnvFix(toolID, target string) string {
	if target != "" {
		return fmt.Sprintf(`eval "$(all-cli %s env %s)"`, toolID, target)
	}
	return fmt.Sprintf("all-cli %s list", toolID)
}

// literalPattern returns pattern only when it is a single safe identifier
// suitable for copy-pasteable shell suggestions (no wildcards, leading '-',
// spaces, quotes, shell metacharacters, or control characters).
func literalPattern(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if !isSafeSuggestionValue(pattern) {
		return ""
	}
	return pattern
}

func isSafeSuggestionValue(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if !isSafeSuggestionRune(r) {
			return false
		}
	}
	return true
}

func isSafeSuggestionRune(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
		return true
	}
	switch r {
	case '.', '_', ':', '@', '/', '+', '-':
		return true
	default:
		return false
	}
}

// EscapeControlChars escapes ASCII C0/DEL and C1 terminal control characters so
// untrusted config values, paths, or error strings cannot emit raw ANSI escapes
// or inject fake lines into terminal output.
func EscapeControlChars(s string) string {
	needsEscape := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			needsEscape = true
			break
		}
	}
	if !needsEscape {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func placeholderOr(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
