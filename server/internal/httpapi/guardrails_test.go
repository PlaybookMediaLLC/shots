package httpapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Public routes in internal/httpapi that intentionally bypass session/service
// authentication on the mux itself. Every /v1/* route must go through an
// authenticate* wrapper via mux.Handle.
var allowedPublicHandleFuncPatterns = map[string]string{
	"GET /healthz":            "process liveness probe",
	"GET /readyz":             "database and Temporal readiness probe",
	"OPTIONS /oauth/register": "MCP OAuth dynamic client registration CORS preflight",
	"OPTIONS /oauth/token":    "MCP OAuth token CORS preflight",
	"POST /oauth/register":    "MCP OAuth dynamic client registration endpoint",
	"POST /oauth/token":       "MCP OAuth token exchange endpoint (validates grant/code)",
}

// Local helper wrappers in internal/httpapi that delegate directly to
// s.authenticateProduct / s.authenticateService when registering mux.Handle routes.
var allowedAuthHandleWrappers = map[string]bool{
	"guard":   true, // collab.go service-token middleware (validates COLLAB_SERVICE_TOKEN via subtle.ConstantTimeCompare)
	"product": true, // settings_platform.go / webhooks.go wrapper over s.authenticateProduct
}

func isAuthWrappedHandler(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		return strings.HasPrefix(fn.Sel.Name, "authenticate")
	case *ast.Ident:
		return strings.HasPrefix(fn.Name, "authenticate") || allowedAuthHandleWrappers[fn.Name]
	default:
		return false
	}
}

func checkUnboundedBodyReads(body *ast.BlockStmt, pos func(ast.Node) string) []string {
	if body == nil {
		return nil
	}
	boundsBody := false
	// Inspect only this function scope (do not descend into nested FuncLit closures,
	// which are inspected separately as their own function scopes).
	walkScope := func(visit func(*ast.CallExpr)) {
		ast.Inspect(body, func(inner ast.Node) bool {
			if _, isNested := inner.(*ast.FuncLit); isNested {
				return false
			}
			if call, ok := inner.(*ast.CallExpr); ok {
				visit(call)
			}
			return true
		})
	}
	walkScope(func(call *ast.CallExpr) {
		if isSelector(call.Fun, "http", "MaxBytesReader") || isSelector(call.Fun, "io", "LimitReader") {
			boundsBody = true
		}
	})
	var violations []string
	walkScope(func(call *ast.CallExpr) {
		if !isSelector(call.Fun, "io", "ReadAll") || len(call.Args) != 1 {
			return
		}
		if isBodySelector(call.Args[0]) && !boundsBody {
			violations = append(violations, pos(call)+": unbounded io.ReadAll(r.Body) without http.MaxBytesReader or io.LimitReader")
		}
	})
	return violations
}

func scanGoSourceViolations(filename, src string, checkHTTPAPI bool) ([]string, map[string]bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, err
	}
	var violations []string
	seenPublicPatterns := map[string]bool{}
	pos := func(n ast.Node) string {
		p := fset.Position(n.Pos())
		return filename + ":" + strconv.Itoa(p.Line)
	}

	// File-wide AST checks across cmd/ and internal/.
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			// 1. Forbid client.Schema.Create — all DDL belongs in reviewed SQL migrations.
			if node.Sel.Name == "Create" {
				if inner, ok := node.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "Schema" {
					violations = append(violations, pos(node)+": Schema.Create is forbidden (use reviewed SQL migrations in platformmigrations/sql)")
				}
			}
			// 2. Forbid timeout-less package-level http helpers, http.DefaultClient, and default servers.
			if ident, ok := node.X.(*ast.Ident); ok && ident.Name == "http" {
				switch node.Sel.Name {
				case "DefaultClient", "Get", "Post", "PostForm", "Head", "ListenAndServe", "ListenAndServeTLS", "Serve", "ServeTLS":
					violations = append(violations, pos(node)+": http."+node.Sel.Name+" has no timeout/header bounds (construct an *http.Client or *http.Server with explicit limits)")
				}
			}
		case *ast.CallExpr:
			// 2b. Forbid strings.TrimPrefix(..., "Bearer ") — missing "Bearer " would bypass auth; require strings.CutPrefix.
			if isSelector(node.Fun, "strings", "TrimPrefix") && len(node.Args) == 2 {
				if lit, ok := node.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if val, err := strconv.Unquote(lit.Value); err == nil && strings.EqualFold(strings.TrimSpace(val), "Bearer") {
						violations = append(violations, pos(node)+": strings.TrimPrefix(..., \"Bearer \") is forbidden; use strings.CutPrefix so missing Bearer scheme fails closed")
					}
				}
			}
		case *ast.CompositeLit:
			// 2c. Every http.Server literal must set non-zero ReadHeaderTimeout and MaxHeaderBytes.
			if isSelector(node.Type, "http", "Server") {
				var hasReadHeaderTimeout, hasMaxHeaderBytes bool
				for _, elt := range node.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					ident, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					isZeroLit := func(expr ast.Expr) bool {
						lit, ok := expr.(*ast.BasicLit)
						return ok && lit.Kind == token.INT && lit.Value == "0"
					}
					switch ident.Name {
					case "ReadHeaderTimeout":
						hasReadHeaderTimeout = !isZeroLit(kv.Value)
					case "MaxHeaderBytes":
						hasMaxHeaderBytes = !isZeroLit(kv.Value)
					}
				}
				if !hasReadHeaderTimeout {
					violations = append(violations, pos(node)+": http.Server must explicitly set non-zero ReadHeaderTimeout")
				}
				if !hasMaxHeaderBytes {
					violations = append(violations, pos(node)+": http.Server must explicitly set non-zero MaxHeaderBytes")
				}
			}
			// 2d. Every http.Client literal outside documented streaming media/upload clients must set a non-zero Timeout.
			if isSelector(node.Type, "http", "Client") &&
				!strings.HasSuffix(filename, "/social/ssrf/ssrf.go") &&
				!strings.HasSuffix(filename, "/media/s3.go") &&
				!strings.HasSuffix(filename, "/videoprocessing/worker.go") {
				hasTimeout := false
				for _, elt := range node.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					ident, ok := kv.Key.(*ast.Ident)
					if !ok || ident.Name != "Timeout" {
						continue
					}
					lit, isLit := kv.Value.(*ast.BasicLit)
					hasTimeout = !(isLit && lit.Kind == token.INT && lit.Value == "0")
				}
				if !hasTimeout {
					violations = append(violations, pos(node)+": http.Client must explicitly set non-zero Timeout")
				}
			}
			// 2e. Non-idempotent publishing ActivityOptions (those with HeartbeatTimeout) in
			// automation.go and workflow_v2.go must explicitly set RetryPolicy{MaximumAttempts: 1}.
			if (strings.HasSuffix(filename, "/temporalpublishing/automation.go") ||
				strings.HasSuffix(filename, "/temporalpublishing/workflow_v2.go")) &&
				isSelector(node.Type, "workflow", "ActivityOptions") {
				var hasHeartbeat bool
				var retryPolicy *ast.CompositeLit
				for _, elt := range node.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					ident, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					if ident.Name == "HeartbeatTimeout" {
						hasHeartbeat = true
					}
					if ident.Name == "RetryPolicy" {
						if u, ok := kv.Value.(*ast.UnaryExpr); ok {
							if lit, ok := u.X.(*ast.CompositeLit); ok {
								retryPolicy = lit
							}
						}
					}
				}
				if hasHeartbeat {
					if retryPolicy == nil {
						violations = append(violations, pos(node)+": non-idempotent publishing ActivityOptions with HeartbeatTimeout must set RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}")
					} else {
						hasMaxAttemptsOne := false
						for _, elt := range retryPolicy.Elts {
							kv, ok := elt.(*ast.KeyValueExpr)
							if !ok {
								continue
							}
							ident, ok := kv.Key.(*ast.Ident)
							if !ok || ident.Name != "MaximumAttempts" {
								continue
							}
							if lit, ok := kv.Value.(*ast.BasicLit); ok && lit.Kind == token.INT && lit.Value == "1" {
								hasMaxAttemptsOne = true
							}
						}
						if !hasMaxAttemptsOne {
							violations = append(violations, pos(retryPolicy)+": non-idempotent publishing RetryPolicy.MaximumAttempts must be literal 1 (no auto-retry on non-idempotent writes)")
						}
					}
				}
			}
		}
		return true
	})

	if !checkHTTPAPI {
		return violations, seenPublicPatterns, nil
	}

	// HTTP API handler checks.
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			// 3a. Every mux.HandleFunc in httpapi must use a string literal on the public allowlist.
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "HandleFunc" && len(node.Args) >= 1 {
				lit, isLit := node.Args[0].(*ast.BasicLit)
				if !isLit || lit.Kind != token.STRING {
					violations = append(violations, pos(node)+": non-literal mux.HandleFunc pattern is forbidden; register routes with s.authenticate* via mux.Handle")
				} else if pattern, err := strconv.Unquote(lit.Value); err == nil {
					if _, allowed := allowedPublicHandleFuncPatterns[pattern]; !allowed {
						violations = append(violations, pos(node)+": unauthenticated mux.HandleFunc("+pattern+") is forbidden; wrap with s.authenticate* via mux.Handle or document in allowedPublicHandleFuncPatterns")
					} else {
						seenPublicPatterns[pattern] = true
					}
				}
			}
			// 3b. Every mux.Handle in httpapi must wrap its handler with an authenticate* middleware.
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Handle" && len(node.Args) >= 2 {
				if !isAuthWrappedHandler(node.Args[1]) {
					violations = append(violations, pos(node)+": mux.Handle in httpapi must wrap its handler with s.authenticate* (or documented auth wrapper)")
				}
			}
			// 4. Forbid panic(...) in HTTP handlers except panic(http.ErrAbortHandler).
			if ident, ok := node.Fun.(*ast.Ident); ok && ident.Name == "panic" {
				allowed := len(node.Args) == 1 && isSelector(node.Args[0], "http", "ErrAbortHandler")
				if !allowed {
					violations = append(violations, pos(node)+": panic() in httpapi handler is forbidden; return a structured error via writeError/writeStoreError")
				}
			}
		case *ast.FuncDecl:
			// 5. No unbounded io.ReadAll(r.Body) in httpapi functions.
			violations = append(violations, checkUnboundedBodyReads(node.Body, pos)...)
		case *ast.FuncLit:
			// 5b. Also check inline handler closures independently of outer functions.
			violations = append(violations, checkUnboundedBodyReads(node.Body, pos)...)
		}
		return true
	})

	return violations, seenPublicPatterns, nil
}

func isSelector(expr ast.Expr, pkg, name string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == pkg
}

func isBodySelector(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Body"
}

func TestServerStaticGuardrails(t *testing.T) {
	roots := []string{"../../cmd", "../../internal"}
	var allViolations []string
	seenPublic := map[string]bool{}
	scanned := 0

	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".gen.go") {
				return nil
			}
			// Skip generated Ent directories.
			slashed := filepath.ToSlash(path)
			if strings.Contains(slashed, "/ent/") {
				return nil
			}
			scanned++
			isHTTPAPI := strings.Contains(slashed, "/internal/httpapi/")
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			v, seen, scanErr := scanGoSourceViolations(slashed, string(data), isHTTPAPI)
			if scanErr != nil {
				return scanErr
			}
			allViolations = append(allViolations, v...)
			for pat := range seen {
				seenPublic[pat] = true
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	if scanned < 50 {
		t.Fatalf("expected to scan at least 50 Go files, got %d", scanned)
	}
	for pattern := range allowedPublicHandleFuncPatterns {
		if !seenPublic[pattern] {
			allViolations = append(allViolations, "stale allowedPublicHandleFuncPatterns entry: "+pattern+" is no longer registered")
		}
	}
	if len(allViolations) > 0 {
		t.Fatalf("server static guardrail violations:\n  - %s", strings.Join(allViolations, "\n  - "))
	}
}

func TestServerStaticGuardrailsNegativeControls(t *testing.T) {
	cases := []struct {
		name         string
		checkHTTPAPI bool
		src          string
		wantSubstr   string
	}{
		{
			name:       "Schema.Create blocked",
			src:        `package p; func f() { _ = client.Schema.Create(ctx) }`,
			wantSubstr: "Schema.Create",
		},
		{
			name:       "http.DefaultClient blocked",
			src:        `package p; import "net/http"; func f() { _ = http.DefaultClient }`,
			wantSubstr: "http.DefaultClient",
		},
		{
			name:       "http.Get blocked",
			src:        `package p; import "net/http"; func f() { _, _ = http.Get("https://example.test") }`,
			wantSubstr: "http.Get",
		},
		{
			name:         "unauthenticated mux.HandleFunc blocked",
			checkHTTPAPI: true,
			src:          `package httpapi; import "net/http"; func f(mux *http.ServeMux) { mux.HandleFunc("GET /v1/secret", nil) }`,
			wantSubstr:   "unauthenticated mux.HandleFunc",
		},
		{
			name:         "non-literal mux.HandleFunc pattern blocked",
			checkHTTPAPI: true,
			src:          `package httpapi; import "net/http"; func f(mux *http.ServeMux, p string) { mux.HandleFunc(p, nil) }`,
			wantSubstr:   "non-literal mux.HandleFunc",
		},
		{
			name:         "unwrapped mux.Handle blocked",
			checkHTTPAPI: true,
			src:          `package httpapi; import "net/http"; func f(mux *http.ServeMux, h http.Handler) { mux.Handle("GET /v1/open", h) }`,
			wantSubstr:   "mux.Handle in httpapi must wrap",
		},
		{
			name:         "unbounded io.ReadAll(r.Body) blocked",
			checkHTTPAPI: true,
			src:          `package httpapi; import ("io"; "net/http"); func f(w http.ResponseWriter, r *http.Request) { _, _ = io.ReadAll(r.Body) }`,
			wantSubstr:   "unbounded io.ReadAll",
		},
		{
			name:         "unbounded io.ReadAll inside nested FuncLit blocked even when outer bounds body",
			checkHTTPAPI: true,
			src: `package httpapi
import ("io"; "net/http")
func outer(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	_ = func(w2 http.ResponseWriter, r2 *http.Request) { _, _ = io.ReadAll(r2.Body) }
}`,
			wantSubstr: "unbounded io.ReadAll",
		},
		{
			name:         "handler panic blocked",
			checkHTTPAPI: true,
			src:          `package httpapi; func f() { panic("boom") }`,
			wantSubstr:   "panic() in httpapi",
		},
		{
			name:       "strings.TrimPrefix Bearer blocked",
			src:        `package p; import "strings"; func f(h string) string { return strings.TrimPrefix(h, "Bearer ") }`,
			wantSubstr: `strings.TrimPrefix(..., "Bearer ")`,
		},
		{
			name:       "strings.TrimPrefix Bearer without space blocked",
			src:        `package p; import "strings"; func f(h string) string { return strings.TrimPrefix(h, "Bearer") }`,
			wantSubstr: `strings.TrimPrefix(..., "Bearer ")`,
		},
		{
			name:       "http.ListenAndServe blocked",
			src:        `package p; import "net/http"; func f() { _ = http.ListenAndServe(":8080", nil) }`,
			wantSubstr: "http.ListenAndServe",
		},
		{
			name:       "http.Server missing ReadHeaderTimeout blocked",
			src:        `package p; import "net/http"; func f() *http.Server { return &http.Server{MaxHeaderBytes: 1024} }`,
			wantSubstr: "ReadHeaderTimeout",
		},
		{
			name:       "http.Server zero ReadHeaderTimeout blocked",
			src:        `package p; import "net/http"; func f() *http.Server { return &http.Server{ReadHeaderTimeout: 0, MaxHeaderBytes: 1024} }`,
			wantSubstr: "ReadHeaderTimeout",
		},
		{
			name:       "http.Server missing MaxHeaderBytes blocked",
			src:        `package p; import ("net/http"; "time"); func f() *http.Server { return &http.Server{ReadHeaderTimeout: time.Second} }`,
			wantSubstr: "MaxHeaderBytes",
		},
		{
			name:       "http.Server zero MaxHeaderBytes blocked",
			src:        `package p; import ("net/http"; "time"); func f() *http.Server { return &http.Server{ReadHeaderTimeout: time.Second, MaxHeaderBytes: 0} }`,
			wantSubstr: "MaxHeaderBytes",
		},
		{
			name:       "http.Client missing Timeout blocked",
			src:        `package p; import "net/http"; func f() *http.Client { return &http.Client{} }`,
			wantSubstr: "http.Client must explicitly set non-zero Timeout",
		},
		{
			name:       "http.Client zero Timeout blocked",
			src:        `package p; import "net/http"; func f() *http.Client { return &http.Client{Timeout: 0} }`,
			wantSubstr: "http.Client must explicitly set non-zero Timeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			violations, _, err := scanGoSourceViolations("synthetic.go", tc.src, tc.checkHTTPAPI)
			if err != nil {
				t.Fatal(err)
			}
			if len(violations) == 0 || !strings.Contains(violations[0], tc.wantSubstr) {
				t.Fatalf("expected violation containing %q, got %v", tc.wantSubstr, violations)
			}
		})
	}

	// Negative controls for Rule 2e (non-idempotent publishing ActivityOptions).
	for _, tc := range []struct {
		name       string
		file       string
		src        string
		wantSubstr string
	}{
		{
			name:       "omitted RetryPolicy on HeartbeatTimeout ActivityOptions blocked",
			file:       "../../internal/temporalpublishing/automation.go",
			src:        `package temporalpublishing; import ("time"; "go.temporal.io/sdk/workflow"); func f() workflow.ActivityOptions { return workflow.ActivityOptions{HeartbeatTimeout: time.Second} }`,
			wantSubstr: "must set RetryPolicy",
		},
		{
			name:       "omitted MaximumAttempts on HeartbeatTimeout RetryPolicy blocked",
			file:       "../../internal/temporalpublishing/workflow_v2.go",
			src:        `package temporalpublishing; import ("time"; "go.temporal.io/sdk/temporal"; "go.temporal.io/sdk/workflow"); func f() workflow.ActivityOptions { return workflow.ActivityOptions{HeartbeatTimeout: time.Second, RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second}} }`,
			wantSubstr: "MaximumAttempts must be literal 1",
		},
		{
			name:       "MaximumAttempts > 1 on HeartbeatTimeout RetryPolicy blocked",
			file:       "../../internal/temporalpublishing/workflow_v2.go",
			src:        `package temporalpublishing; import ("time"; "go.temporal.io/sdk/temporal"; "go.temporal.io/sdk/workflow"); func f() workflow.ActivityOptions { return workflow.ActivityOptions{HeartbeatTimeout: time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3}} }`,
			wantSubstr: "MaximumAttempts must be literal 1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			violations, _, err := scanGoSourceViolations(tc.file, tc.src, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(violations) == 0 || !strings.Contains(violations[0], tc.wantSubstr) {
				t.Fatalf("expected violation containing %q, got %v", tc.wantSubstr, violations)
			}
		})
	}

	// Positive control: bounded body read, authenticated mux.Handle, CutPrefix Bearer, compliant http.Server, and panic(http.ErrAbortHandler) pass.
	okSrc := `package httpapi
import ("io"; "net/http"; "strings"; "time")
func ok(s *Server, mux *http.ServeMux, w http.ResponseWriter, r *http.Request) *http.Server {
	_, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	mux.Handle("GET /v1/items", s.authenticateProduct(http.HandlerFunc(func(w2 http.ResponseWriter, r2 *http.Request) {
		r2.Body = http.MaxBytesReader(w2, r2.Body, 1<<20)
		_, _ = io.ReadAll(r2.Body)
	})))
	if r == nil { panic(http.ErrAbortHandler) }
	return &http.Server{ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 64 << 10}
}
`
	if got, _, err := scanGoSourceViolations("ok.go", okSrc, true); err != nil || len(got) != 0 {
		t.Fatalf("expected clean handler to pass, err=%v got=%v", err, got)
	}
}
