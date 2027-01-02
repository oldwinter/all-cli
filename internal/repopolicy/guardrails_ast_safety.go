package repopolicy

import (
	"go/ast"
	"go/token"
	"strings"
)

func checkTelemetryGuardrails(fset *token.FileSet, file *ast.File, path string) []Violation {
	if !strings.HasPrefix(path, "internal/telemetry/") {
		return nil
	}
	var violations []Violation
	violations = append(violations, checkNoLossyFloatToUint(fset, file, path)...)
	violations = append(violations, checkTelemetryPrivacyAndBodyDrain(fset, file, path)...)
	return violations
}

func checkNoLossyFloatToUint(fset *token.FileSet, file *ast.File, path string) []Violation {
	strconvAlias := importAlias(file, "strconv")
	if strconvAlias == "" || !fileCallsPkgFunc(file, strconvAlias, "ParseFloat") {
		return nil
	}
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			funID, ok := call.Fun.(*ast.Ident)
			if !ok || funID.Name != "uint64" {
				return true
			}
			violations = append(violations, Violation{
				Rule:    "no-lossy-float-to-uint",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "converting float metrics via uint64(...) accepts negative/NaN/Inf values; parse counters directly with strconv.ParseUint",
			})
			return true
		})
	}
	return violations
}

func fileCallsPkgFunc(file *ast.File, pkg, fn string) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && isPkgCall(call, pkg, fn) {
			found = true
			return false
		}
		return true
	})
	return found
}

func checkTelemetryPrivacyAndBodyDrain(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if fn.Name.Name == "capture" {
			violations = append(violations, checkCaptureNoRawError(fset, fn.Body, path)...)
		}
		if closeLine := findBodyCloseWithoutDrain(fset, fn.Body); closeLine > 0 {
			violations = append(violations, Violation{
				Rule:    "telemetry-body-drain",
				Path:    path,
				Line:    closeLine,
				Message: "HTTP response.Body.Close() without io.Copy(io.Discard, response.Body) leaks pooled connections; drain the body first",
			})
		}
	}
	return violations
}

func checkCaptureNoRawError(fset *token.FileSet, body *ast.BlockStmt, path string) []Violation {
	var violations []Violation
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" && len(call.Args) == 0 {
			violations = append(violations, Violation{
				Rule:    "telemetry-no-raw-error-send",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "remote telemetry capture must not call .Error(); classify errors with errorClass(err) (ErrorClass) instead",
			})
		}
		if id, ok := call.Fun.(*ast.Ident); ok && strings.HasPrefix(id.Name, "scrub") {
			violations = append(violations, Violation{
				Rule:    "telemetry-no-raw-error-send",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "remote telemetry capture must not rely on denylist scrubbing (" + id.Name + "); classify with closed-vocabulary errorClass(err)",
			})
		}
		return true
	})
	return violations
}

func findBodyCloseWithoutDrain(fset *token.FileSet, body *ast.BlockStmt) int {
	closeLine := 0
	hasDrain := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isBodyCloseCall(call) && closeLine == 0 {
			closeLine = fset.Position(call.Pos()).Line
		}
		if isDiscardCopyCall(call) {
			hasDrain = true
		}
		return true
	})
	if closeLine > 0 && !hasDrain {
		return closeLine
	}
	return 0
}

func isBodyCloseCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Close" {
		return false
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	return ok && inner.Sel.Name == "Body"
}

func isDiscardCopyCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Copy" || len(call.Args) != 2 {
		return false
	}
	dst, ok := call.Args[0].(*ast.SelectorExpr)
	return ok && dst.Sel.Name == "Discard"
}

func checkRegistryStatelessClosures(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.TYPE {
				violations = append(violations, checkTypeDeclSyncOnce(fset, d, path)...)
			}
		case *ast.FuncDecl:
			if d.Body != nil && d.Name.Name != "DefaultRegistry" {
				violations = append(violations, checkToolBuilderState(fset, d, path)...)
			}
		}
	}
	return violations
}

func checkTypeDeclSyncOnce(fset *token.FileSet, gen *ast.GenDecl, path string) []Violation {
	var violations []Violation
	ast.Inspect(gen, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Once" {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "sync" {
				violations = append(violations, Violation{
					Rule:    "registry-stateless-closures",
					Path:    path,
					Line:    fset.Position(sel.Pos()).Line,
					Message: "tool registry types must stay stateless; do not cache across evaluations with sync.Once (evalScope deduplicates per run)",
				})
			}
		}
		return true
	})
	return violations
}

func checkToolBuilderState(fset *token.FileSet, fn *ast.FuncDecl, path string) []Violation {
	localVars := collectFunctionLocalVars(fn.Body)
	var violations []Violation
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Once" {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "sync" {
				violations = append(violations, Violation{
					Rule:    "registry-stateless-closures",
					Path:    path,
					Line:    fset.Position(sel.Pos()).Line,
					Message: "tool registry builders must stay stateless; do not cache across evaluations with sync.Once (evalScope deduplicates per run)",
				})
			}
		}
		lit, ok := n.(*ast.FuncLit)
		if !ok {
			return true
		}
		violations = append(violations, checkClosureMutations(fset, lit, localVars, path)...)
		return false
	})
	return violations
}

func collectFunctionLocalVars(body *ast.BlockStmt) map[string]bool {
	vars := map[string]bool{}
	for _, stmt := range body.List {
		declStmt, ok := stmt.(*ast.DeclStmt)
		if !ok {
			continue
		}
		gen, ok := declStmt.Decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range vs.Names {
				vars[name.Name] = true
			}
		}
	}
	return vars
}

func checkClosureMutations(fset *token.FileSet, lit *ast.FuncLit, outerVars map[string]bool, path string) []Violation {
	if len(outerVars) == 0 {
		return nil
	}
	var violations []Violation
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || assign.Tok != token.ASSIGN {
			return true
		}
		for _, lhs := range assign.Lhs {
			if id, ok := lhs.(*ast.Ident); ok && outerVars[id.Name] {
				violations = append(violations, Violation{
					Rule:    "registry-stateless-closures",
					Path:    path,
					Line:    fset.Position(assign.Pos()).Line,
					Message: "tool registry closure mutates captured variable " + id.Name + "; construct state per call so DefaultRegistry stays race-free",
				})
			}
		}
		return true
	})
	return violations
}

func checkNoInplaceParamReslice(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Type.Params == nil {
			continue
		}
		sliceParams := collectSliceParamNames(fn.Type.Params)
		if len(sliceParams) == 0 {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			se, ok := n.(*ast.SliceExpr)
			if !ok || se.Low != nil || !isZeroIntLit(se.High) {
				return true
			}
			if id, ok := se.X.(*ast.Ident); ok && sliceParams[id.Name] {
				violations = append(violations, Violation{
					Rule:    "no-inplace-param-reslice",
					Path:    path,
					Line:    fset.Position(se.Pos()).Line,
					Message: "in-place reslice " + id.Name + "[:0] mutates the caller's backing array; allocate a new slice with make(...) instead",
				})
			}
			return true
		})
	}
	return violations
}

func collectSliceParamNames(params *ast.FieldList) map[string]bool {
	names := map[string]bool{}
	for _, field := range params.List {
		arr, ok := field.Type.(*ast.ArrayType)
		if !ok || arr.Len != nil {
			continue
		}
		for _, name := range field.Names {
			names[name.Name] = true
		}
	}
	return names
}

func isZeroIntLit(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "0"
}

func checkTestNoRawOSSetenv(fset *token.FileSet, file *ast.File, path string) []Violation {
	osAlias := importAlias(file, "os")
	if osAlias == "" {
		return nil
	}
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Name.Name == "TestMain" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if isPkgCall(call, osAlias, "Setenv") || isPkgCall(call, osAlias, "Unsetenv") {
				violations = append(violations, Violation{
					Rule:    "test-no-raw-os-setenv",
					Path:    path,
					Line:    fset.Position(call.Pos()).Line,
					Message: "use t.Setenv instead of os.Setenv/os.Unsetenv in tests so Go blocks unsafe parallel process-env mutation",
				})
			}
			return true
		})
	}
	return violations
}

func checkHardcodedDevNull(fset *token.FileSet, file *ast.File, path string) []Violation {
	if strings.HasPrefix(path, "internal/repopolicy/") {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		v, ok := stringLiteralValue(nExpr(n))
		if ok && v == "/dev/null" {
			violations = append(violations, Violation{
				Rule:    "no-hardcoded-devnull",
				Path:    path,
				Line:    fset.Position(n.Pos()).Line,
				Message: "hardcoded \"/dev/null\" breaks on Windows; use os.DevNull instead",
			})
		}
		return true
	})
	return violations
}

func nExpr(n ast.Node) ast.Expr {
	expr, _ := n.(ast.Expr)
	return expr
}

func checkNoFilepathOnURLPath(fset *token.FileSet, file *ast.File, path string) []Violation {
	fpAlias := importAlias(file, "path/filepath")
	if fpAlias == "" {
		return nil
	}
	var violations []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		if !isPkgCall(call, fpAlias, "Base") && !isPkgCall(call, fpAlias, "Dir") && !isPkgCall(call, fpAlias, "Clean") {
			return true
		}
		sel, ok := call.Args[0].(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "Path" {
			violations = append(violations, Violation{
				Rule:    "no-filepath-on-url-path",
				Path:    path,
				Line:    fset.Position(call.Pos()).Line,
				Message: "filepath.* on URL .Path breaks on Windows separators; use path.Base/Dir/Clean instead",
			})
		}
		return true
	})
	return violations
}

func checkCLIArgValidation(fset *token.FileSet, file *ast.File, path string) []Violation {
	var violations []Violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Type.Params == nil {
			continue
		}
		strParams := collectStringParamNames(fn.Type.Params)
		if len(strParams) == 0 {
			continue
		}
		runLine := findParameterizedRunnerCall(fset, fn.Body, strParams)
		if runLine == 0 {
			continue
		}
		if !callsValidateArg(fn.Body) {
			violations = append(violations, Violation{
				Rule:    "cli-arg-validation",
				Path:    path,
				Line:    runLine,
				Message: "passing string parameter to runner.Run without input validation risks flag injection; validate with execx.ValidateArg or execx.ValidateRequiredArg first",
			})
		}
	}
	return violations
}

func collectStringParamNames(params *ast.FieldList) map[string]bool {
	names := map[string]bool{}
	for _, field := range params.List {
		id, ok := field.Type.(*ast.Ident)
		if !ok || id.Name != "string" {
			continue
		}
		for _, name := range field.Names {
			names[name.Name] = true
		}
	}
	return names
}

func findParameterizedRunnerCall(fset *token.FileSet, body *ast.BlockStmt, strParams map[string]bool) int {
	line := 0
	ast.Inspect(body, func(n ast.Node) bool {
		if line > 0 {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 3 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Run" {
			return true
		}
		for _, arg := range call.Args[2:] {
			if id, ok := arg.(*ast.Ident); ok && strParams[id.Name] {
				line = fset.Position(call.Pos()).Line
				return false
			}
		}
		return true
	})
	return line
}

func callsValidateArg(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && (sel.Sel.Name == "ValidateArg" || sel.Sel.Name == "ValidateRequiredArg") {
			found = true
			return false
		}
		return true
	})
	return found
}
