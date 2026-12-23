package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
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
				if catalog.Permissions[value].Code != "" || catalog.Roles[value].Code != "" {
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
