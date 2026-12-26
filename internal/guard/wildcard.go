package guard

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrBadPattern indicates a malformed wildcard pattern.
var ErrBadPattern = errors.New("syntax error in pattern")

func validateWildcard(pattern string) error {
	_, err := compileWildcard(pattern)
	return err
}

func matchWildcard(pattern, value string) (bool, error) {
	re, err := compileWildcard(pattern)
	if err != nil {
		return false, err
	}
	return re.MatchString(value), nil
}

// compileWildcard translates a string glob pattern into an anchored RE2 regexp.
// Unlike path.Match, '*' and '?' match any rune including '/', so patterns such
// as "*prod*" match EKS ARNs, OpenShift contexts, URLs, and SSO profile names.
func compileWildcard(pattern string) (*regexp.Regexp, error) {
	runes := []rune(pattern)
	var buf strings.Builder
	buf.WriteString("^(?s:")

	for i := 0; i < len(runes); {
		switch runes[i] {
		case '*':
			buf.WriteString(".*")
			i++
		case '?':
			buf.WriteByte('.')
			i++
		case '\\':
			if i+1 >= len(runes) {
				return nil, fmt.Errorf("%w: trailing backslash", ErrBadPattern)
			}
			buf.WriteString(regexp.QuoteMeta(string(runes[i+1])))
			i += 2
		case '[':
			next, err := parseCharClass(runes, i, &buf)
			if err != nil {
				return nil, err
			}
			i = next
		default:
			buf.WriteString(regexp.QuoteMeta(string(runes[i])))
			i++
		}
	}

	buf.WriteString(")$")
	re, err := regexp.Compile(buf.String())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadPattern, err)
	}
	return re, nil
}

func parseCharClass(runes []rune, start int, buf *strings.Builder) (int, error) {
	i := start + 1
	if i >= len(runes) {
		return 0, fmt.Errorf("%w: unclosed character class", ErrBadPattern)
	}

	buf.WriteByte('[')
	if runes[i] == '^' || runes[i] == '!' {
		buf.WriteByte('^')
		i++
	}

	count := 0
	for i < len(runes) {
		if runes[i] == ']' {
			if count == 0 {
				return 0, fmt.Errorf("%w: empty character class", ErrBadPattern)
			}
			buf.WriteByte(']')
			return i + 1, nil
		}

		lo, next, err := readClassAtom(runes, i)
		if err != nil {
			return 0, err
		}
		if next < len(runes) && runes[next] == '-' && next+1 < len(runes) && runes[next+1] != ']' {
			hi, afterHi, err := readClassAtom(runes, next+1)
			if err != nil {
				return 0, err
			}
			if hi < lo {
				return 0, fmt.Errorf("%w: invalid range %q-%q", ErrBadPattern, lo, hi)
			}
			writeClassRune(buf, lo)
			buf.WriteByte('-')
			writeClassRune(buf, hi)
			i = afterHi
		} else {
			writeClassRune(buf, lo)
			i = next
		}
		count++
	}
	return 0, fmt.Errorf("%w: unclosed character class", ErrBadPattern)
}

func readClassAtom(runes []rune, idx int) (rune, int, error) {
	if runes[idx] != '\\' {
		return runes[idx], idx + 1, nil
	}
	if idx+1 >= len(runes) {
		return 0, 0, fmt.Errorf("%w: trailing backslash in character class", ErrBadPattern)
	}
	return runes[idx+1], idx + 2, nil
}

func writeClassRune(buf *strings.Builder, r rune) {
	switch r {
	case '\\', ']', '^', '-', '[':
		buf.WriteByte('\\')
	}
	buf.WriteRune(r)
}
