package execx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// IsFatalExecErr reports whether err is a context/process execution failure
// (timeout, cancellation, or missing binary) that must never be collapsed into
// a soft "logged out" or "unconfigured" state.
func IsFatalExecErr(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, exec.ErrNotFound)
}

// HasJSONValue decodes a raw JSON field and reports whether it contains a
// non-empty, non-null, non-false, non-zero indicator without retaining any
// secret string values.
func HasJSONValue(data []byte) (bool, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return false, err
	}
	return jsonValuePresent(v), nil
}

func jsonValuePresent(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return strings.TrimSpace(x) != ""
	case float64:
		return x != 0
	case []any:
		for _, elem := range x {
			if jsonValuePresent(elem) {
				return true
			}
		}
		return false
	case map[string]any:
		for _, elem := range x {
			if jsonValuePresent(elem) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// ErrMessage extracts a human-readable error string from a CmdResult.
// It prefers trimmed Stderr, then falls back to Err.Error().
func ErrMessage(res CmdResult) string {
	if msg := strings.TrimSpace(res.Stderr); msg != "" {
		return msg
	}
	if res.Err != nil {
		return res.Err.Error()
	}
	return ""
}

// StdoutOrStderr returns Stdout when non-blank, otherwise Stderr.
func StdoutOrStderr(res CmdResult) string {
	if strings.TrimSpace(res.Stdout) != "" {
		return res.Stdout
	}
	return res.Stderr
}

// FirstNonEmpty returns the first value whose trimmed form is non-empty.
func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// AbbreviateHomeDir replaces a leading home directory prefix in path with "~".
func AbbreviateHomeDir(path, home string) string {
	p := strings.TrimSpace(path)
	h := strings.TrimRight(strings.TrimSpace(home), `/\`)
	if p == "" || h == "" {
		return p
	}
	if p == h || (runtime.GOOS == "windows" && strings.EqualFold(p, h)) {
		return "~"
	}
	if len(p) > len(h) && (p[len(h)] == '/' || p[len(h)] == '\\') {
		prefix := p[:len(h)]
		if prefix == h || (runtime.GOOS == "windows" && strings.EqualFold(prefix, h)) {
			return "~" + p[len(h):]
		}
	}
	return p
}

// ValidateArg rejects values that start with '-' or contain ASCII control
// characters so untrusted config or user input cannot be interpreted as CLI
// flags by downstream tools.
func ValidateArg(label, value string) error {
	if strings.HasPrefix(strings.TrimSpace(value), "-") {
		return fmt.Errorf("invalid %s %q: must not start with '-'", label, value)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid %s %q: contains control characters", label, value)
		}
	}
	return nil
}

// ValidateRequiredArg rejects blank values in addition to ValidateArg checks.
func ValidateRequiredArg(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", label)
	}
	return ValidateArg(label, value)
}
