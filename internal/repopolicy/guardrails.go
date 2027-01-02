package repopolicy

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	conflictStartPattern   = regexp.MustCompile(`(?m)^<{7}[ \t]`)
	conflictEndPattern     = regexp.MustCompile(`(?m)^>{7}[ \t]`)
	continueOnErrorPattern = regexp.MustCompile(`(?m)^[ \t]*continue-on-error:[ \t]*true\b`)
)

// AuditGuardrails checks structural, AST, and CI-hygiene invariants derived
// from historical repository defects. It works on both Git working trees and
// plain directory snapshots.
func AuditGuardrails(root string) ([]Violation, error) {
	paths, err := guardrailFiles(root)
	if err != nil {
		return nil, err
	}

	var violations []Violation
	for _, relPath := range paths {
		fullPath := filepath.Join(root, filepath.FromSlash(relPath))
		info, err := os.Stat(fullPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("stat %s: %w", relPath, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}

		content, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", relPath, err)
		}

		violations = append(violations, auditHygieneFile(relPath, content)...)

		if filepath.Ext(relPath) == ".go" {
			goViolations, err := auditGoGuardrails(relPath, content)
			if err != nil {
				return nil, err
			}
			violations = append(violations, goViolations...)
		}
	}

	sortViolations(violations)
	return violations, nil
}

func guardrailFiles(root string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		return repositoryFiles(root)
	}
	var paths []string
	err := filepath.WalkDir(root, func(fullPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, fullPath)
		if relErr != nil {
			return relErr
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() {
			if slash != "." && excludedPath(slash+"/") {
				return filepath.SkipDir
			}
			return nil
		}
		if excludedPath(slash) {
			return nil
		}
		paths = append(paths, slash)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk repository files: %w", err)
	}
	sort.Strings(paths)
	return paths, nil
}

func auditHygieneFile(path string, content []byte) []Violation {
	var violations []Violation
	violations = append(violations, auditConflictMarkers(path, content)...)
	violations = append(violations, auditWorkflowPolicies(path, content)...)
	violations = append(violations, auditCoverageScript(path, content)...)
	return violations
}

func auditConflictMarkers(path string, content []byte) []Violation {
	if strings.HasPrefix(path, "internal/repopolicy/") || bytes.IndexByte(content, 0) >= 0 {
		return nil
	}
	startIdx := conflictStartPattern.FindIndex(content)
	if startIdx == nil {
		return nil
	}
	if !conflictEndPattern.Match(content[startIdx[0]:]) {
		return nil
	}
	return []Violation{{
		Rule:    "merge-conflict-marker",
		Path:    path,
		Line:    lineAt(content, startIdx[0]),
		Message: "unresolved Git merge conflict marker found; resolve the conflict before committing",
	}}
}

func auditWorkflowPolicies(path string, content []byte) []Violation {
	if !strings.HasPrefix(path, ".github/workflows/") {
		return nil
	}
	ext := filepath.Ext(path)
	if ext != ".yml" && ext != ".yaml" {
		return nil
	}
	var violations []Violation
	for _, loc := range continueOnErrorPattern.FindAllIndex(content, -1) {
		violations = append(violations, Violation{
			Rule:    "ci-no-continue-on-error",
			Path:    path,
			Line:    lineAt(content, loc[0]),
			Message: "continue-on-error: true hides failing workflow checks; gate optional jobs explicitly or fail closed",
		})
	}
	return violations
}

func auditCoverageScript(path string, content []byte) []Violation {
	if path != "scripts/check-coverage.sh" {
		return nil
	}
	if bytes.Contains(content, []byte("-coverpkg=./...")) {
		return nil
	}
	return []Violation{{
		Rule:    "coverage-coverpkg",
		Path:    path,
		Line:    1,
		Message: "scripts/check-coverage.sh must pass -coverpkg=./... so cross-package coverage is measured accurately",
	}}
}

func auditGoGuardrails(path string, content []byte) ([]Violation, error) {
	if bytes.Contains(content, []byte("Code generated")) {
		return nil, nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, content, 0)
	if err != nil {
		return nil, fmt.Errorf("parse %s for guardrails: %w", path, err)
	}

	isTest := strings.HasSuffix(path, "_test.go")
	var violations []Violation

	violations = append(violations, checkHardcodedDevNull(fset, file, path)...)
	if isTest {
		violations = append(violations, checkTestNoRawOSSetenv(fset, file, path)...)
		return violations, nil
	}

	violations = append(violations, checkNoRawOSExec(fset, file, path)...)
	violations = append(violations, checkNoRawTabwriter(fset, file, path)...)
	violations = append(violations, checkNoInplaceParamReslice(fset, file, path)...)
	violations = append(violations, checkNoFilepathOnURLPath(fset, file, path)...)
	violations = append(violations, checkCLIGuardrails(fset, file, path)...)
	violations = append(violations, checkToolsGuardrails(fset, file, path)...)
	violations = append(violations, checkDiagnoseGuardrails(fset, file, path)...)
	violations = append(violations, checkTelemetryGuardrails(fset, file, path)...)
	return violations, nil
}
