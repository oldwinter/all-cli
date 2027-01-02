package guard

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrBadPattern indicates a malformed wildcard pattern.
var ErrBadPattern = errors.New("syntax error in pattern")

func validateWildcard(pattern string) error {
	if !strings.ContainsAny(pattern, "[\\") {
		return nil
	}
	for i := 0; i < len(pattern); {
		switch pattern[i] {
		case '\\':
			if i+1 >= len(pattern) {
				return fmt.Errorf("%w: trailing backslash", ErrBadPattern)
			}
			_, sz := utf8.DecodeRuneInString(pattern[i+1:])
			i += 1 + sz
		case '[':
			next, err := validateCharClass(pattern, i)
			if err != nil {
				return err
			}
			i = next
		default:
			_, sz := utf8.DecodeRuneInString(pattern[i:])
			i += sz
		}
	}
	return nil
}

// matchWildcard evaluates a glob pattern against value in linear O(len(pattern)*len(value))
// time with zero heap allocations. Unlike path.Match, '*' and '?' match any rune
// including '/', so patterns such as "*prod*" match EKS ARNs, OpenShift contexts,
// URLs, and SSO profile names.
func matchWildcard(pattern, value string) (bool, error) {
	if !strings.ContainsAny(pattern, "*?[\\") {
		return pattern == value, nil
	}

	pi, vi := 0, 0
	starPat, starVal := -1, -1

	for vi < len(value) {
		if pi < len(pattern) {
			if pattern[pi] == '*' {
				for pi < len(pattern) && pattern[pi] == '*' {
					pi++
				}
				starPat = pi
				starVal = vi
				continue
			}
			matched, nextPi, nextVi, err := matchWildcardStep(pattern, pi, value, vi)
			if err != nil {
				return false, err
			}
			if matched {
				pi = nextPi
				vi = nextVi
				continue
			}
		}
		if starPat >= 0 {
			_, vsz := utf8.DecodeRuneInString(value[starVal:])
			starVal += vsz
			vi = starVal
			pi = starPat
			continue
		}
		if err := validateWildcard(pattern[pi:]); err != nil {
			return false, err
		}
		return false, nil
	}

	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	if pi == len(pattern) {
		return true, nil
	}
	if err := validateWildcard(pattern[pi:]); err != nil {
		return false, err
	}
	return false, nil
}

func matchWildcardStep(pattern string, pi int, value string, vi int) (bool, int, int, error) {
	vr, vsz := utf8.DecodeRuneInString(value[vi:])
	switch pattern[pi] {
	case '?':
		return true, pi + 1, vi + vsz, nil
	case '\\':
		if pi+1 >= len(pattern) {
			return false, 0, 0, fmt.Errorf("%w: trailing backslash", ErrBadPattern)
		}
		pr, psz := utf8.DecodeRuneInString(pattern[pi+1:])
		if pr == vr {
			return true, pi + 1 + psz, vi + vsz, nil
		}
		return false, 0, 0, nil
	case '[':
		matched, nextPi, err := matchCharClass(pattern, pi, vr)
		if err != nil {
			return false, 0, 0, err
		}
		if matched {
			return true, nextPi, vi + vsz, nil
		}
		return false, 0, 0, nil
	default:
		pr, psz := utf8.DecodeRuneInString(pattern[pi:])
		if pr == vr {
			return true, pi + psz, vi + vsz, nil
		}
		return false, 0, 0, nil
	}
}

func validateCharClass(pattern string, start int) (int, error) {
	_, next, err := matchCharClass(pattern, start, 0)
	return next, err
}

func matchCharClass(pattern string, start int, target rune) (bool, int, error) {
	i := start + 1
	if i >= len(pattern) {
		return false, 0, fmt.Errorf("%w: unclosed character class", ErrBadPattern)
	}

	negated := false
	if pattern[i] == '^' || pattern[i] == '!' {
		negated = true
		i++
	}

	count := 0
	matched := false
	for i < len(pattern) {
		if pattern[i] == ']' {
			if count == 0 {
				return false, 0, fmt.Errorf("%w: empty character class", ErrBadPattern)
			}
			if negated {
				matched = !matched
			}
			return matched, i + 1, nil
		}

		lo, next, err := readClassAtom(pattern, i)
		if err != nil {
			return false, 0, err
		}
		if next < len(pattern) && pattern[next] == '-' && next+1 < len(pattern) && pattern[next+1] != ']' {
			hi, afterHi, err := readClassAtom(pattern, next+1)
			if err != nil {
				return false, 0, err
			}
			if hi < lo {
				return false, 0, fmt.Errorf("%w: invalid range %q-%q", ErrBadPattern, lo, hi)
			}
			if target >= lo && target <= hi {
				matched = true
			}
			i = afterHi
		} else {
			if target == lo {
				matched = true
			}
			i = next
		}
		count++
	}
	return false, 0, fmt.Errorf("%w: unclosed character class", ErrBadPattern)
}

func readClassAtom(pattern string, idx int) (rune, int, error) {
	if pattern[idx] != '\\' {
		r, sz := utf8.DecodeRuneInString(pattern[idx:])
		return r, idx + sz, nil
	}
	if idx+1 >= len(pattern) {
		return 0, 0, fmt.Errorf("%w: trailing backslash in character class", ErrBadPattern)
	}
	r, sz := utf8.DecodeRuneInString(pattern[idx+1:])
	return r, idx + 1 + sz, nil
}
