package childenv_test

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

// Directories, files and functions whose children are not the Windows server's.
var notTheServers = []string{
	"internal/childenv/", // reads the process's environment for everyone else
	// A person's terminal, a pane or a Unix service manager.
	"internal/cli/configcmd.go",
	"internal/cli/copilotpane.go",
	"internal/cli/lock.go",
	"internal/cli/service.go",
	"internal/cli/service_systemd.go",
	"internal/cli/statusline.go",
	// tmux, which Windows has none of; a new file here is checked.
	"internal/sessionhost/crew.go",
	"internal/sessionhost/dollar.go",
	"internal/sessionhost/host.go",
	"internal/sessionhost/server.go",
	"internal/sessionhost/tmux_client.go",
	"internal/sessionhost/tmux_endharness.go",
	"internal/sessionhost/conformance/",
	"internal/sessionhost/tmuxtest/",
	"internal/testexe/",
	"internal/proctree/parent.go",                 // ps, on Unix
	"internal/codexpane/codexpane.go:startServer", // the pane's own
	"internal/codexpane/codexpane.go:runTUI",
	"cmd/admiral/update_args.go", // brew, on Unix
	"cmd/admiral/update_exec.go", // the server starting itself again, on Unix
}

// givesEnv reports whether the literal sets Env to something other than nil.
func givesEnv(lit *ast.CompositeLit) bool {
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok && types.ExprString(kv.Key) == "Env" {
			return types.ExprString(kv.Value) != "nil"
		}
	}
	return false
}

func eachSource(t *testing.T, visit func(path string, fset *token.FileSet, file *ast.File)) {
	t.Helper()
	root := filepath.Join("..", "..")
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			visit(filepath.ToSlash(rel), fset, file)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func exempt(path, function string) bool {
	return slices.ContainsFunc(notTheServers, func(e string) bool {
		return e == path || e == path+":"+function || strings.HasSuffix(e, "/") && strings.HasPrefix(path, e)
	})
}

// A command with no Env inherits the server's, and no test of one path sees the next one added.
func TestServerChildrenTakeTheirEnvironmentFromChildenv(t *testing.T) {
	t.Parallel()
	eachSource(t, func(path string, fset *token.FileSet, file *ast.File) {
		for _, decl := range file.Decls {
			function := ""
			if f, ok := decl.(*ast.FuncDecl); ok {
				function = f.Name.Name
			}
			if exempt(path, function) {
				continue
			}
			var starts []*ast.CallExpr
			assigned := map[*ast.CallExpr]string{}
			set := map[string]bool{}
			commands := map[string]bool{}
			var environs []*ast.SelectorExpr
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					if n.Sel.Name == "Environ" {
						environs = append(environs, n)
					}
					switch types.ExprString(n) {
					case "os.Environ", "syscall.Environ":
						t.Errorf("%s:%d: %s: start from childenv.Base()", path, fset.Position(n.Pos()).Line, types.ExprString(n))
					case "os.StartProcess":
						t.Errorf("%s:%d: os.StartProcess: use exec.Command and set its Env", path, fset.Position(n.Pos()).Line)
					}
				case *ast.CallExpr:
					if s := types.ExprString(n.Fun); s == "exec.Command" || s == "exec.CommandContext" {
						starts = append(starts, n)
					}
				case *ast.AssignStmt:
					for i, rhs := range n.Rhs {
						if call, ok := rhs.(*ast.CallExpr); ok && i < len(n.Lhs) {
							assigned[call] = types.ExprString(n.Lhs[i])
							if s := types.ExprString(call.Fun); s == "exec.Command" || s == "exec.CommandContext" {
								commands[assigned[call]] = true
							}
						}
					}
					for i, lhs := range n.Lhs {
						if s, ok := lhs.(*ast.SelectorExpr); ok && s.Sel.Name == "Env" {
							if i < len(n.Rhs) && types.ExprString(n.Rhs[i]) == "nil" {
								t.Errorf("%s:%d: Env = nil inherits the server's environment", path, fset.Position(n.Pos()).Line)
								continue
							}
							set[types.ExprString(s.X)] = true
						}
					}
				case *ast.CompositeLit:
					if n.Type != nil && types.ExprString(n.Type) == "exec.Cmd" {
						t.Errorf("%s:%d: build the command with exec.Command, then set its Env", path, fset.Position(n.Pos()).Line)
					}
					if n.Type != nil && types.ExprString(n.Type) == "conpty.Config" && !givesEnv(n) {
						t.Errorf("%s:%d: conpty.Config without an Env gives the program the host's environment", path, fset.Position(n.Pos()).Line)
					}
				}
				return true
			})
			for _, s := range environs {
				if commands[types.ExprString(s.X)] {
					t.Errorf("%s:%d: %s.Environ() is the server's environment when Env is unset", path, fset.Position(s.Pos()).Line, types.ExprString(s.X))
				}
			}
			for _, call := range starts {
				if !set[assigned[call]] {
					t.Errorf("%s:%d: %s: set its Env, or it inherits the server's environment",
						path, fset.Position(call.Pos()).Line, types.ExprString(call.Args[min(1, len(call.Args)-1)]))
				}
			}
		}
	})
}

// The guards above read the source, so they cannot see that the server switches before it starts anything.
func TestServeAloneSwitchesToTheFreshBlockBeforeItStartsAnything(t *testing.T) {
	t.Parallel()
	var switched, firstStart token.Pos
	eachSource(t, func(path string, fset *token.FileSet, file *ast.File) {
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			isServe := path == "cmd/admiral/main.go" && f.Name.Name == "serve"
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch types.ExprString(call.Fun) {
				case "childenv.Serve":
					if !isServe {
						t.Errorf("%s:%d: only serve may switch to the fresh block", path, fset.Position(call.Pos()).Line)
					}
					switched = call.Pos()
				case "station.Load":
					if isServe {
						firstStart = call.Pos()
					}
				}
				return true
			})
		}
	})
	if !firstStart.IsValid() {
		t.Fatal("serve no longer calls station.Load: name the first call that can start a child")
	}
	switch {
	case !switched.IsValid():
		t.Error("serve never calls childenv.Serve")
	case switched > firstStart:
		t.Error("serve switches after station.Load, which starts children")
	}
}

// Programs Windows has none of, so no registry PATH finds them.
var notOnWindows = []string{"tmux", "lsof", "mdfind", "brew", "bwrap", "ps"}

// Lookups of tmux, of Linux's sandbox tools and of brew, or made in a person's terminal.
var ownPathLookups = []string{
	"internal/cli/doctor.go",
	"internal/probes/bwrap.go",
	"internal/sessionhost/sessionhost_api.go:noBinary",
	"cmd/admiral/update_brew.go",
}

// exec looks a bare name up on the server's own PATH whatever Env says, which misses a tool installed since logon.
func TestServerToolsAreNotLookedUpOnTheProcessPath(t *testing.T) {
	t.Parallel()
	eachSource(t, func(path string, fset *token.FileSet, file *ast.File) {
		for _, decl := range file.Decls {
			function := ""
			if f, ok := decl.(*ast.FuncDecl); ok {
				function = f.Name.Name
			}
			if exempt(path, function) || slices.Contains(ownPathLookups, path) || slices.Contains(ownPathLookups, path+":"+function) {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					if types.ExprString(n) == "exec.LookPath" {
						t.Errorf("%s:%d: exec.LookPath: use childenv.Find with the child's environment", path, fset.Position(n.Pos()).Line)
					}
				case *ast.CallExpr:
					arg := -1
					switch types.ExprString(n.Fun) {
					case "exec.Command":
						arg = 0
					case "exec.CommandContext":
						arg = 1
					}
					if arg < 0 || arg >= len(n.Args) {
						return true
					}
					lit, ok := n.Args[arg].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return true
					}
					if name := strings.Trim(lit.Value, "\"`"); !strings.ContainsAny(name, `/\`) && !slices.Contains(notOnWindows, name) {
						t.Errorf("%s:%d: exec.Command(%q): find it with childenv.Find first", path, fset.Position(n.Pos()).Line, name)
					}
				}
				return true
			})
		}
	})
}

// A person's terminal: setup finds harnesses on the PATH it was typed into.
var ownPathReads = []string{"internal/cli/setup.go", "internal/config/lookup.go:FindIn"}

// The server's own PATH and PATHEXT are the ones it started with, so they miss what was installed since.
func TestServerCodeReadsPathFromChildenv(t *testing.T) {
	t.Parallel()
	eachSource(t, func(path string, fset *token.FileSet, file *ast.File) {
		for _, decl := range file.Decls {
			function := ""
			if f, ok := decl.(*ast.FuncDecl); ok {
				function = f.Name.Name
			}
			if exempt(path, function) || slices.Contains(ownPathReads, path) || slices.Contains(ownPathReads, path+":"+function) {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				if s := types.ExprString(call.Fun); s != "os.Getenv" && s != "os.LookupEnv" {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				if name := strings.Trim(lit.Value, "\"`"); strings.EqualFold(name, "PATH") || strings.EqualFold(name, "PATHEXT") {
					t.Errorf("%s:%d: %s(%q): read it from childenv.Base() with childenv.Lookup", path, fset.Position(n.Pos()).Line, types.ExprString(call.Fun), name)
				}
				return true
			})
		}
	})
}
