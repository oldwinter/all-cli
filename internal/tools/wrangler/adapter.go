package wrangler

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
)

var accountIDRe = regexp.MustCompile(`\b[0-9a-f]{32}\b`)

type Adapter struct {
	runner execx.Runner
}

func New(runner execx.Runner) Adapter {
	return Adapter{runner: runner}
}

type Whoami struct {
	LoggedIn   bool
	AccountIDs []string
}

type whoamiJSON struct {
	LoggedIn bool `json:"loggedIn"`
	Accounts []struct {
		ID string `json:"id"`
	} `json:"accounts"`
}

func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	w, warnings, errs, err := a.Whoami(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return w.LoggedIn, warnings, errs, nil
}

func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	w, warnings, errs, err := a.Whoami(ctx)
	if err != nil {
		return map[string]string{}, warnings, errs, err
	}
	out := map[string]string{
		"logged_in": yesNo(w.LoggedIn),
	}
	if len(w.AccountIDs) > 0 {
		out["accounts_count"] = fmt.Sprintf("%d", len(w.AccountIDs))
		if len(w.AccountIDs) == 1 {
			out["account_id"] = w.AccountIDs[0]
		}
	}
	if len(w.AccountIDs) > 1 {
		warnings = append(warnings, "multiple wrangler accounts detected; no single global default")
	}
	return out, warnings, errs, nil
}

func (a Adapter) Whoami(ctx context.Context) (Whoami, []string, []string, error) {
	res := a.runner.Run(ctx, "wrangler", "whoami", "--json")
	if res.Err != nil {
		if execx.IsFatalExecErr(res.Err) {
			return Whoami{}, nil, nil, res.Err
		}
		combined := res.Stdout + "\n" + res.Stderr
		if !looksLikeUnsupportedJSONFlag(combined) && isUnauthenticatedText(combined) {
			return Whoami{LoggedIn: false}, nil, nil, nil
		}
		return a.whoamiFromText(ctx)
	}

	if w, ok := parseWhoamiJSON(res.Stdout); ok {
		return w, nil, nil, nil
	}

	return a.whoamiFromText(ctx)
}

func looksLikeUnsupportedJSONFlag(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "unknown option") ||
		strings.Contains(lower, "unknown argument") ||
		strings.Contains(lower, "unknown flag")
}

func isUnauthenticatedText(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "not logged in") ||
		strings.Contains(lower, "not authenticated") ||
		strings.Contains(lower, "run `wrangler login`") ||
		strings.Contains(lower, "wrangler login")
}

func (a Adapter) whoamiFromText(ctx context.Context) (Whoami, []string, []string, error) {
	res := a.runner.Run(ctx, "wrangler", "whoami")
	if res.Err != nil {
		if execx.IsFatalExecErr(res.Err) {
			return Whoami{}, nil, nil, res.Err
		}
		// wrangler ran, but whoami failed: treat as not logged in
		return Whoami{LoggedIn: false}, nil, nil, nil
	}

	text := execx.StdoutOrStderr(res)
	w := Whoami{
		LoggedIn: strings.Contains(text, "You are logged in"),
	}

	ids := accountIDRe.FindAllString(text, -1)
	w.AccountIDs = uniqueSorted(ids)
	return w, nil, nil, nil
}

func parseWhoamiJSON(stdout string) (Whoami, bool) {
	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return Whoami{}, false
	}
	if start, end := strings.IndexByte(stdout, '{'), strings.LastIndexByte(stdout, '}'); start >= 0 && end > start {
		stdout = stdout[start : end+1]
	}

	var payload whoamiJSON
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		return Whoami{}, false
	}

	accountIDs := make([]string, 0, len(payload.Accounts))
	for _, account := range payload.Accounts {
		accountIDs = append(accountIDs, account.ID)
	}

	return Whoami{
		LoggedIn:   payload.LoggedIn,
		AccountIDs: uniqueSorted(accountIDs),
	}, true
}

func uniqueSorted(in []string) []string {
	m := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		m[v] = true
	}
	out := make([]string, 0, len(m))
	for v := range m {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
