package execx

import (
	"fmt"
	"strings"
)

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
