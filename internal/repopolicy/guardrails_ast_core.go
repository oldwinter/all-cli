package repopolicy

import (
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

var fixedWidthStringVerbPattern = regexp.MustCompile(`%-[0-9]+s`)

func checkNoRawOSExec(fset *token.FileSet, file *ast.File, path string) []Violation {
	if strings.HasPrefix(path, "internal/execx/") || strings.HasPrefix(path, "internal/repopolicy/") {
		return nil
	}
	execAlias := importAlias(file, "os/exec")
	if execAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isPkgCall(call, execAlias, "Command") || isPkgCall(call, execAlias, "CommandContext") {
			violations = append(violations, Violation{
				Rule:    "no-raw-os-exec",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "direct os/exec.Command call bypasses timeout and output caps; use internal/execx.Runner instead",
			})
		}
		return true
	})
	return violations
}

func checkNoRawTabwriter(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	if path != "internal/output/tabwriter.go" {
		for _, imp := range file.Imports {
			if unquoteImport(imp) == "text/tabwriter" {
				violations = append(violations, Violation{
					Rule:    "no-raw-tabwriter",
					Path:    path,
					Line:    fset.Position(imp.Pos()).Line,
					Message: "import text/tabwriter directly misaligns wide/CJK characters; use internal/output.NewTabWriter instead",
				})
			}
		}
	}
	if strings.HasPrefix(path, "internal/cli/") {
		violations = append(violations, checkCLIRawTabWrites(fset, file, path)...)
	}
	if strings.HasPrefix(path, "internal/cli/") || strings.HasPrefix(path, "internal/output/") {
		violations = append(violations, checkFixedWidthStringVerbs(fset, file, path)...)
	}
	return violations
}

func checkFixedWidthStringVerbs(fset *token.FileSet, file *ast.File, path string) []Violation {
	fmtAlias := importAlias(file, "fmt")
	if fmtAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		if !isPkgCall(call, fmtAlias, "Fprintf") && !isPkgCall(call, fmtAlias, "Sprintf") {
			return true
		}
		fmtIdx := 1
		if isPkgCall(call, fmtAlias, "Sprintf") {
			fmtIdx = 0
		}
		if v, ok := stringLiteralValue(call.Args[fmtIdx]); ok && fixedWidthStringVerbPattern.MatchString(v) {
			violations = append(violations, Violation{
				Rule:    "no-raw-tabwriter",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "fixed-width %-Ns formatting counts runes instead of terminal columns and misaligns CJK text; use output.PadRight or output.NewTabWriter instead",
			})
		}
		return true
	})
	return violations
}

func checkCLIRawTabWrites(fset *token.FileSet, file *ast.File, path string) []Violation {
	fmtAlias := importAlias(file, "fmt")
	if fmtAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		if !isPkgCall(call, fmtAlias, "Fprintf") && !isPkgCall(call, fmtAlias, "Fprintln") {
			return true
		}
		if !isOutOrStdoutCall(call.Args[0]) {
			return true
		}
		if literalContainsTab(call.Args[1]) {
			violations = append(violations, Violation{
				Rule:    "no-raw-tabwriter",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "writing raw tab characters to cmd.OutOrStdout() misaligns table columns; use output.NewTabWriter instead",
			})
		}
		return true
	})
	return violations
}

func checkCLIGuardrails(fset *token.FileSet, file *ast.File, path string) []Violation {
	if !strings.HasPrefix(path, "internal/cli/") {
		return nil
	}
	var violations []Violation
	violations = append(violations, checkCobraExplicitArgs(fset, file, path)...)
	violations = append(violations, checkJSONNilSliceLiterals(fset, file, path)...)
	return violations
}

func checkCobraExplicitArgs(fset *token.FileSet, file *ast.File, path string) []Violation {
	cobraAlias := importAlias(file, "github.com/spf13/cobra")
	if cobraAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isSelectorType(lit.Type, cobraAlias, "Command") {
			return true
		}
		hasRun, hasArgs := false, false
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "Run", "RunE":
				hasRun = true
			case "Args":
				hasArgs = true
			}
		}
		if hasRun && !hasArgs {
			violations = append(violations, Violation{
				Rule:    "cobra-explicit-args",
				Path:    path,
				Line:    fset.Position(lit.Pos()).Line,
				Message: "runnable cobra.Command omits Args and silently accepts arbitrary args; set Args (e.g. cobra.NoArgs or cobra.ExactArgs)",
			})
		}
		return true
	})
	return violations
}

func checkJSONNilSliceLiterals(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isMapStringAny(lit.Type) {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := stringLiteralValue(kv.Key)
			if !ok || (key != "warnings" && key != "errors") {
				continue
			}
			if isNilStringSliceConv(kv.Value) || isBareIdent(kv.Value) {
				violations = append(violations, Violation{
					Rule:    "json-no-nil-slice-literal",
					Path:    path,
					Line:    fset.Position(kv.Pos()).Line,
					Message: "JSON map key \"" + key + "\" may serialize nil as null; wrap with dedupeMessages(...) so empty lists emit []",
				})
			}
		}
		return true
	})
	return violations
}

func checkDiagnoseGuardrails(fset *token.FileSet, file *ast.File, path string) []Violation {
	if !strings.HasPrefix(path, "internal/diagnose/") {
		return nil
	}
	reflectAlias := importAlias(file, "reflect")
	if reflectAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isPkgCall(call, reflectAlias, "DeepEqual") {
			return true
		}
		for _, arg := range call.Args {
			sel, ok := arg.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			switch sel.Sel.Name {
			case "Current", "Warnings", "Errors":
				violations = append(violations, Violation{
					Rule:    "no-deepequal-snapshot-diff",
					Path:    path,
					Line:    fset.Position(call.Pos()).Line,
					Message: "reflect.DeepEqual treats nil and empty " + sel.Sel.Name + " as different; use stringMapEqual or stringSliceEqual instead",
				})
				return true
			}
		}
		return true
	})
	return violations
}

func checkToolsGuardrails(fset *token.FileSet, file *ast.File, path string) []Violation {
	if !strings.HasPrefix(path, "internal/tools/") {
		return nil
	}
	var violations []Violation
	violations = append(violations, checkNoScannerOnString(fset, file, path)...)
	violations = append(violations, checkNoRawStderrOnErr(fset, file, path)...)
	violations = append(violations, checkFatalExecErrNotFound(fset, file, path)...)
	violations = append(violations, checkNoNaiveJSONPresence(fset, file, path)...)
	violations = append(violations, checkCLIArgValidation(fset, file, path)...)
	if strings.HasPrefix(path, "internal/tools/registry") {
		violations = append(violations, checkRegistryStatelessClosures(fset, file, path)...)
	}
	return violations
}

func checkNoScannerOnString(fset *token.FileSet, file *ast.File, path string) []Violation {
	bufioAlias := importAlias(file, "bufio")
	stringsAlias := importAlias(file, "strings")
	if bufioAlias == "" || stringsAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isPkgCall(call, bufioAlias, "NewScanner") || len(call.Args) != 1 {
			return true
		}
		inner, ok := call.Args[0].(*ast.CallExpr)
		if ok && isPkgCall(inner, stringsAlias, "NewReader") {
			violations = append(violations, Violation{
				Rule:    "no-scanner-on-string",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "bufio.NewScanner(strings.NewReader(...)) fails on lines over 64 KiB; iterate with strings.Split(text, \"\\n\") instead",
			})
		}
		return true
	})
	return violations
}

func checkNoRawStderrOnErr(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		ifStmt, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		resVar, ok := errNotNilVar(ifStmt.Cond)
		if !ok {
			return true
		}
		if blockHasFallback(ifStmt.Body, resVar) {
			return true
		}
		if line := findRawStderrReturnLine(fset, ifStmt.Body, resVar); line > 0 {
			violations = append(violations, Violation{
				Rule:    "no-raw-stderr-on-err",
				Path:    path,
				Line:    line,
				Message: "returning raw " + resVar + ".Stderr without fallback drops causes when stderr is empty; use execx.ErrMessage(" + resVar + ") instead",
			})
		}
		return true
	})
	return violations
}

func checkFatalExecErrNotFound(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ifStmt, ok := n.(*ast.IfStmt)
			if !ok {
				return true
			}
			if exprMentionsSelector(ifStmt.Cond, "DeadlineExceeded") &&
				exprMentionsSelector(ifStmt.Cond, "Canceled") &&
				!exprMentionsSelector(ifStmt.Cond, "ErrNotFound") {
				violations = append(violations, Violation{
					Rule:    "fatal-exec-err-not-found",
					Path:    path,
					Line:    fset.Position(ifStmt.Pos()).Line,
					Message: "checking DeadlineExceeded/Canceled without exec.ErrNotFound can misclassify missing binaries as logged out; use execx.IsFatalExecErr(err) instead",
				})
			}
			return true
		})
	}
	return violations
}

func exprMentionsSelector(expr ast.Expr, name string) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}

func checkNoNaiveJSONPresence(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "UnmarshalJSON" || fn.Body == nil {
			continue
		}
		if !usesStructuredJSONDecode(fn.Body) {
			violations = append(violations, Violation{
				Rule:    "no-naive-json-presence-check",
				Path:    path,
				Line:    fset.Position(fn.Pos()).Line,
				Message: "UnmarshalJSON must decode via json.Unmarshal or execx.HasJSONValue instead of raw string comparisons against null/empty",
			})
		}
	}
	return violations
}

func usesStructuredJSONDecode(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name == "Unmarshal" || sel.Sel.Name == "HasJSONValue" || sel.Sel.Name == "NewDecoder" {
			found = true
			return false
		}
		return true
	})
	return found
}

func errNotNilVar(cond ast.Expr) (string, bool) {
	bin, ok := cond.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return "", false
	}
	sel, ok := bin.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Err" {
		return "", false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	nilIdent, ok := bin.Y.(*ast.Ident)
	if !ok || nilIdent.Name != "nil" {
		return "", false
	}
	return ident.Name, true
}

func blockHasFallback(body *ast.BlockStmt, resVar string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name == "ErrMessage" || sel.Sel.Name == "StdoutOrStderr" {
			found = true
			return false
		}
		if sel.Sel.Name == "Error" {
			if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "Err" {
				if id, ok := inner.X.(*ast.Ident); ok && id.Name == resVar {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func findRawStderrReturnLine(fset *token.FileSet, body *ast.BlockStmt, resVar string) int {
	line := 0
	ast.Inspect(body, func(n ast.Node) bool {
		if line > 0 {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		ast.Inspect(ret, func(inner ast.Node) bool {
			sel, ok := inner.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Stderr" {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == resVar {
				line = fset.Position(sel.Pos()).Line
				return false
			}
			return true
		})
		return true
	})
	return line
}

func importAlias(file *ast.File, targetPath string) string {
	for _, imp := range file.Imports {
		if unquoteImport(imp) != targetPath {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				return ""
			}
			return imp.Name.Name
		}
		parts := strings.Split(targetPath, "/")
		return parts[len(parts)-1]
	}
	return ""
}

func unquoteImport(imp *ast.ImportSpec) string {
	if imp == nil || imp.Path == nil {
		return ""
	}
	v, err := strconv.Unquote(imp.Path.Value)
	if err != nil {
		return ""
	}
	return v
}

func isPkgCall(call *ast.CallExpr, pkg, fn string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != fn {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func isSelectorType(expr ast.Expr, pkg, name string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func isMapStringAny(expr ast.Expr) bool {
	mt, ok := expr.(*ast.MapType)
	if !ok {
		return false
	}
	k, ok := mt.Key.(*ast.Ident)
	if !ok || k.Name != "string" {
		return false
	}
	if v, ok := mt.Value.(*ast.Ident); ok && v.Name == "any" {
		return true
	}
	_, isIface := mt.Value.(*ast.InterfaceType)
	return isIface
}

func stringLiteralValue(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return v, true
}

func isNilStringSliceConv(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	arr, ok := call.Fun.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	nilID, ok := call.Args[0].(*ast.Ident)
	return ok && nilID.Name == "nil"
}

func isBareIdent(expr ast.Expr) bool {
	_, ok := expr.(*ast.Ident)
	return ok
}

func isOutOrStdoutCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "OutOrStdout"
}

func literalContainsTab(expr ast.Expr) bool {
	v, ok := stringLiteralValue(expr)
	return ok && strings.Contains(v, "\t")
}
