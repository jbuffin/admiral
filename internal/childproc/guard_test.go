package childproc_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// directStarts names each cmd that one function passes to childproc.New and also starts itself.
func directStarts(fset *token.FileSet, file *ast.File) (found []string) {
	for _, decl := range file.Decls {
		prepared := map[string]bool{}
		var starts []*ast.SelectorExpr
		ast.Inspect(decl, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					if types.ExprString(sel) == "childproc.New" {
						prepared[types.ExprString(call.Args[0])] = true
					} else if slices.Contains([]string{"Start", "Run", "Output", "CombinedOutput"}, sel.Sel.Name) {
						starts = append(starts, sel)
					}
				}
			}
			return true
		})
		for _, sel := range starts {
			if prepared[types.ExprString(sel.X)] {
				found = append(found, fset.Position(sel.Pos()).String()+": "+types.ExprString(sel))
			}
		}
	}
	return found
}

// Such a start works on Unix and hangs on Windows, so no test run here would notice it.
func TestPreparedCommandsStartThroughTheirTree(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join("..", ".."), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name := d.Name(); d.IsDir() && (name == "node_modules" || name == "testdata" || len(name) > 2 && name[0] == '.') {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, v := range directStarts(fset, file) {
			t.Errorf("%s: start it through the Tree", v)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
