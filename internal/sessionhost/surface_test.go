// The package's exported surface: no tmux type or command builder gets out, and what callers keep stays.
package sessionhost_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strings"
	"testing"
)

var privateNames = []string{
	"Server", "NewServer", "Client", "Attach", "Host", "New",
	"ReadOnce", "ReadCurrent", "WriteCurrent", "WriteCurrentWithin",
	"Join", "Output", "IsNoSession", "ErrWindowGone", "WindowSize",
}

// The Server modifiers; only a method on an exported type is part of the surface.
var privateMethods = []string{"WithoutUTF8", "KeepingTMUXEnv", "StderrErrors"}

var keptNames = []string{
	"OpenAt", "StartAt", "FindTmux", "SessionRowsAt", "GlobalEnvNamesAt", "ReadCrew",
	"CallError", "ShipTarget", "CrewTarget", "CommandSize", "SizeMemo", "ExecAttach",
}

type declared struct {
	top     map[string]bool          // exported top-level funcs, types, vars and consts
	funcs   map[string]*ast.FuncType // exported top-level funcs
	methods map[string]string        // "Type.Method" to the method's name, exported receivers only
}

// Every non-test file is parsed whatever its build tags, so one run covers the Windows files too.
func parseSurface(t *testing.T) declared {
	t.Helper()
	d := declared{top: map[string]bool{}, funcs: map[string]*ast.FuncType{}, methods: map[string]string{}}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id *ast.Ident) {
		if id.IsExported() {
			d.top[id.Name] = true
		}
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					add(decl.Name)
					d.funcs[decl.Name.Name] = decl.Type
					continue
				}
				recv := receiverName(decl.Recv.List[0].Type)
				if decl.Name.IsExported() && ast.IsExported(recv) {
					d.methods[recv+"."+decl.Name.Name] = decl.Name.Name
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						add(spec.Name)
					case *ast.ValueSpec:
						for _, id := range spec.Names {
							add(id)
						}
					}
				}
			}
		}
	}
	if len(d.top) == 0 {
		t.Fatal("no exported declarations parsed")
	}
	return d
}

func receiverName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return receiverName(e.X)
	case *ast.IndexExpr:
		return receiverName(e.X)
	case *ast.IndexListExpr:
		return receiverName(e.X)
	case *ast.Ident:
		return e.Name
	}
	return ""
}

func TestNoTmuxTypeOrCommandBuilderIsExported(t *testing.T) {
	d := parseSurface(t)
	var out []string
	for name := range d.top {
		builder := strings.HasSuffix(name, "Cmd") || strings.HasSuffix(name, "Cmds") || strings.HasSuffix(name, "Call")
		if builder || slices.Contains(privateNames, name) {
			out = append(out, name)
		}
	}
	for full, method := range d.methods {
		if slices.Contains(privateMethods, method) {
			out = append(out, full)
		}
	}
	if len(out) > 0 {
		slices.Sort(out)
		t.Errorf("sessionhost exports %d names that must be private: %s", len(out), strings.Join(out, ", "))
	}
}

func TestTheNamesCallersKeepStayExported(t *testing.T) {
	d := parseSurface(t)
	for _, name := range keptNames {
		if !d.top[name] {
			t.Errorf("%s is no longer exported", name)
		}
	}
	attach, ok := d.funcs["ExecAttach"]
	if !ok {
		t.Fatal("ExecAttach is no longer a func")
	}
	const want = "func(tmux, socket, target string, readOnly bool) error"
	if got := types.ExprString(attach); got != want {
		t.Errorf("ExecAttach is %s, want %s", got, want)
	}
}
