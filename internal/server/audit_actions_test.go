package server

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/store"
)

// auditActionsFile lists every action code the server writes to the audit
// log. The web UI needs a phrase for each (web/scripts/test-audit-phrases.ts
// checks that); UPDATE_AUDIT_ACTIONS=1 rewrites the file.
const auditActionsFile = "../../web/src/lib/auditactions.json"

// auditPrefixes expands actions built as "prefix." + value (enum values of
// the API or the operation kinds of stacks).
var auditPrefixes = map[string][]string{
	"container.":     {"start", "stop", "restart", "kill", "pause", "unpause"},
	"stack.":         {"deploy", "rollback", "down", "pull", "recreate", "restart", "start", "stop"},
	"swarm.service.": {"image", "restart", "resume", "rollback", "scale"},
}

// TestAuditActions collects the action codes from the source: Action of
// auditEntry and store.AuditEvent literals and the action argument of
// AuditSystem/auditSystem, following variables and parameters of wrappers
// (one call level).
func TestAuditActions(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	for _, root := range []string{"..", filepath.Join("..", "..", "cmd")} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") ||
				strings.HasSuffix(p, ".gen.go") {
				return err
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				return err
			}
			files = append(files, f)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	c := &actionCollector{t: t, fset: fset, files: files, found: map[string]bool{}}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if fd, ok := n.(*ast.FuncDecl); ok {
				c.inFunc(fd)
				return false
			}
			return true
		})
	}
	var list []string
	for a := range c.found {
		list = append(list, a)
	}
	slices.Sort(list)
	if len(list) < 100 {
		t.Fatalf("only %d actions found", len(list))
	}
	// It has to be decided for every action what is personal in its events:
	// that is what is hidden and what can be deleted.
	for _, a := range list {
		if !store.AuditActionClassified(a) {
			t.Errorf("%s: add it to auditPersonal or auditPlainActions in internal/store/audit_personal.go", a)
		}
	}
	b, _ := json.MarshalIndent(list, "", "\t")
	b = append(b, '\n')
	if os.Getenv("UPDATE_AUDIT_ACTIONS") != "" {
		if err := os.WriteFile(auditActionsFile, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	cur, err := os.ReadFile(auditActionsFile)
	if err != nil || string(cur) != string(b) {
		t.Errorf("%s is out of date: run UPDATE_AUDIT_ACTIONS=1 go test ./internal/server -run TestAuditActions "+
			"and add phrases for new actions in web/src/lib/auditoutcome.ts", auditActionsFile)
	}
}

type actionCollector struct {
	t     *testing.T
	fset  *token.FileSet
	files []*ast.File
	found map[string]bool
}

func (c *actionCollector) inFunc(fd *ast.FuncDecl) {
	// The writers themselves only pass the action through.
	if fd.Body == nil || fd.Name.Name == "writeAudit" || fd.Name.Name == "systemAudit" || fd.Name.Name == "AuditSystem" {
		return
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			if !isAuditType(x.Type) {
				return true
			}
			for _, el := range x.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Action" {
						c.resolve(kv.Value, fd, 0)
					}
				}
			}
		case *ast.CallExpr:
			name := callName(x.Fun)
			idx := -1
			switch name {
			case "AuditSystem", "systemAudit":
				idx = 2
			case "auditSystem":
				idx = 1
			}
			if idx >= 0 && idx < len(x.Args) {
				c.resolve(x.Args[idx], fd, 0)
			}
		}
		return true
	})
}

// isAuditType: auditEntry or store.AuditEvent (not api.AuditEvent).
func isAuditType(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == "auditEntry"
	case *ast.SelectorExpr:
		pkg, ok := x.X.(*ast.Ident)
		return ok && pkg.Name == "store" && x.Sel.Name == "AuditEvent"
	}
	return false
}

func callName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

func (c *actionCollector) where(n ast.Node) string { return c.fset.Position(n.Pos()).String() }

func (c *actionCollector) resolve(e ast.Expr, fd *ast.FuncDecl, depth int) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if v, err := strconv.Unquote(x.Value); err == nil {
			c.found[v] = true
		}
		return
	case *ast.BinaryExpr:
		if lit, ok := x.X.(*ast.BasicLit); ok && x.Op == token.ADD {
			prefix, _ := strconv.Unquote(lit.Value)
			vals, ok := auditPrefixes[prefix]
			if !ok {
				c.t.Errorf("%s: action %q + … needs an entry in auditPrefixes", c.where(x), prefix)
			}
			for _, v := range vals {
				c.found[prefix+v] = true
			}
			return
		}
	case *ast.Ident:
		if depth > 3 {
			break
		}
		// A parameter: resolve the argument of every call of the function.
		if i := paramIndex(fd, x.Name); i >= 0 {
			calls := 0
			for _, f := range c.files {
				ast.Inspect(f, func(n ast.Node) bool {
					outer, ok := n.(*ast.FuncDecl)
					if !ok || outer.Body == nil {
						return true
					}
					ast.Inspect(outer.Body, func(m ast.Node) bool {
						call, ok := m.(*ast.CallExpr)
						if ok && callName(call.Fun) == fd.Name.Name && i < len(call.Args) {
							calls++
							c.resolve(call.Args[i], outer, depth+1)
						}
						return true
					})
					return false
				})
			}
			if calls == 0 {
				c.t.Errorf("%s: no calls of %s found", c.where(x), fd.Name.Name)
			}
			return
		}
		// A local variable: every string assigned to it.
		assigned := 0
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
				for j, l := range as.Lhs {
					if id, ok := l.(*ast.Ident); ok && id.Name == x.Name {
						assigned++
						c.resolve(as.Rhs[j], fd, depth+1)
					}
				}
			}
			return true
		})
		if assigned > 0 {
			return
		}
	}
	c.t.Errorf("%s: cannot resolve the audit action %T", c.where(e), e)
}

func paramIndex(fd *ast.FuncDecl, name string) int {
	i := 0
	for _, f := range fd.Type.Params.List {
		for _, n := range f.Names {
			if n.Name == name {
				return i
			}
			i++
		}
		if len(f.Names) == 0 {
			i++
		}
	}
	return -1
}
