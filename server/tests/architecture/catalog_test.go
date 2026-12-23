package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	definitions "stone-links/server/internal/access"
)

// The production tree may consume codes and attach handlers, but additions to
// the permission and role catalog belong in internal/access. Test-only module
// declarations remain outside production inputs.
func TestAccessDefinitionsAreCentral(t *testing.T) {
	catalog, err := definitions.Freeze(nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, role := range catalog.Roles {
		names[role.Name] = true
	}
	files := token.NewFileSet()
	visit := func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path == filepath.FromSlash("../../internal/access") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		pkg := ""
		for _, spec := range file.Imports {
			if spec.Path.Value == strconv.Quote(access) {
				pkg = "access"
				if spec.Name != nil {
					pkg = spec.Name.Name
				}
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					break
				}
				value, _ := strconv.Unquote(n.Value)
				if catalog.Permissions[value].Code != "" || catalog.Roles[value].Code != "" || names[value] {
					t.Errorf("%s: reference the access constant for %q", files.Position(n.Pos()), value)
				}
			case *ast.CompositeLit:
				sel, ok := n.Type.(*ast.SelectorExpr)
				if !ok {
					break
				}
				id, ok := sel.X.(*ast.Ident)
				if ok && id.Name == pkg {
					switch sel.Sel.Name {
					case "Module", "Role", "Permission":
						t.Errorf("%s: define %s inside internal/access", files.Position(n.Pos()), sel.Sel.Name)
					}
				}
			}
			return true
		})
		return nil
	}
	for _, dir := range []string{"../../cmd", "../../internal"} {
		if err := filepath.WalkDir(dir, visit); err != nil {
			t.Fatal(err)
		}
	}
}

// The underlying policy is also exercised with renamed roles, overlapping
// grants and a third built-in role. These checks guard against reintroducing
// common shortcuts even when those code paths aren't exercised in a fixture.
var oldIdentity = regexp.MustCompile("(?i)platform_?admin|initial_?identity|admin_?grant|grant_?kind|user_?role_?(admin|member)|is_?(admin|super_?user|root)|has_?admin_?role|admin_?role_?(code|id)|member_?role_?code")
var roleLiteral = regexp.MustCompile("(?i)(role_?id|role[.]id|role[.]name|role[.]code|roles?[.]type) *[!=<>]+ *['\\\"]([a-f0-9-]{36}|admin|member|root|identity[.][a-z_]+)['\\\"]")

func roleDecision(file *ast.File, definitions bool) bool {
	bad := false
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Ident:
			if oldIdentity.MatchString(n.Name) {
				bad = true
			}
		case *ast.SelectorExpr:
			if !definitions && (n.Sel.Name == "Builtin" || n.Sel.Name == "Custom") {
				bad = true
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				raw, _ := strconv.Unquote(n.Value)
				if roleLiteral.MatchString(raw) || oldIdentity.MatchString(raw) {
					bad = true
				}
			}
		case *ast.BinaryExpr:
			if n.Op != token.EQL && n.Op != token.NEQ {
				break
			}
			for _, pair := range [][2]ast.Expr{{n.X, n.Y}, {n.Y, n.X}} {
				field, ok := pair[0].(*ast.SelectorExpr)
				lit, constant := pair[1].(*ast.BasicLit)
				if !ok || !constant || lit.Kind != token.STRING {
					continue
				}
				value, _ := strconv.Unquote(lit.Value)
				if value == "" {
					continue
				}
				if field.Sel.Name == "RoleID" || field.Sel.Name == "RoleCode" {
					bad = true
				}
				if parent, ok := field.X.(*ast.Ident); ok && strings.EqualFold(parent.Name, "role") {
					switch field.Sel.Name {
					case "ID", "Code", "Name":
						bad = true
					}
				}
			}
		}
		return !bad
	})
	return bad
}

func TestRoleDecisionBoundaries(t *testing.T) {
	for _, dir := range []string{"../../internal", "../../cmd", "../../migrations"} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			switch filepath.Ext(path) {
			case ".go":
				f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
				if err != nil {
					return err
				}
				if roleDecision(f, strings.HasSuffix(filepath.ToSlash(path), "/identity/application/roles.go")) {
					t.Errorf("role-dependent shortcut in %s", path)
				}
			case ".sql":
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if oldIdentity.Match(raw) || roleLiteral.Match(raw) {
					t.Errorf("legacy SQL role policy in %s", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for expr, bad := range map[string]bool{
		"alias:=u.IsAdmin;return alias":                             true,
		"return role.Type==d.Builtin":                               true,
		"return g.RoleID==\"00000000-0000-4000-8000-000000000002\"": true,
		"return role.Code==\"identity.xyz\"":                        true,
		"return g.RoleID==request.RoleID":                           false,
		"return role.Name":                                          false,
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "example.go", "package sample;func decide()bool{"+expr+"}", 0)
		if err != nil || roleDecision(file, false) != bad {
			t.Fatalf("architecture control %s, %v", expr, err)
		}
	}
}
