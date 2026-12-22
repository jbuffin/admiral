package sessionhost

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Holes left open, since each would need type information: os/exec imported under another
// name, an exec.Cmd{Path: ...} literal, and a program variable with no "tmux" in its name.

var tmuxCommands = map[string]bool{}

func init() {
	for _, c := range strings.Fields(`new-session new-window respawn-pane respawn-window
		kill-session kill-server kill-pane kill-window list-sessions list-windows list-panes
		send-keys set-option show-options set-window-option show-window-options
		set-environment show-environment set-hook capture-pane pipe-pane load-buffer
		paste-buffer set-buffer delete-buffer resize-window resize-pane attach-session
		has-session display-message refresh-client select-pane select-window wait-for
			if if-shell run-shell split-window rename-window source-file show-buffer save-buffer
			switch-client detach-client`) {
		tmuxCommands[c] = true
	}
}

var tmuxAliases = map[string]bool{
	"set": true, "setw": true, "show": true, "showw": true,
	"display": true, "attach": true, "has": true, "send": true, "kill-ses": true,
	"neww": true, "splitw": true, "lsw": true, "ls": true, "killw": true, "if": true,
}

// tmuxNamesFile names tmux commands to read them, so its literals pass; it may import nothing that could run them.
const tmuxNamesFile = "internal/cli/guard_tmux.go"

var tmuxFlags = map[string]bool{"-t": true, "-p": true, "-g": true, "-w": true, "-u": true, "-S": true}

var execProgramArg = map[string]int{
	"exec.Command":        0,
	"exec.CommandContext": 1,
	"exec.LookPath":       0,
	"syscall.Exec":        0,
	"os.StartProcess":     0,
}

func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

// namesTmux reports whether a program argument is the literal "tmux" or an
// identifier or field whose name contains "tmux" in any case.
func namesTmux(e ast.Expr) bool {
	if s, ok := stringLit(e); ok {
		return s == "tmux"
	}
	switch v := e.(type) {
	case *ast.Ident:
		return strings.Contains(strings.ToLower(v.Name), "tmux")
	case *ast.SelectorExpr:
		return strings.Contains(strings.ToLower(v.Sel.Name), "tmux")
	}
	return false
}

func callName(c *ast.CallExpr) string {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return pkg.Name + "." + sel.Sel.Name
}

func runsPrograms(importPath string) bool {
	return importPath == "os" || importPath == "os/exec" || importPath == "syscall" ||
		strings.HasPrefix(importPath+"/", "golang.org/x/sys/") || strings.Contains(importPath+"/", "/internal/sessionhost/")
}

// Comments are not parsed, so they never count.
func scanFile(path string, namesOnly bool) (map[int]string, error) {
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, err
	}
	found := map[int]string{}
	add := func(p token.Pos, reason string) {
		line := fset.Position(p).Line
		if _, dup := found[line]; !dup {
			found[line] = reason
		}
	}
	if namesOnly {
		for _, i := range f.Imports {
			if s, ok := stringLit(i.Path); ok && runsPrograms(s) {
				add(i.Pos(), "names tmux commands yet imports "+strconv.Quote(s))
			}
		}
	}
	// ast.Inspect visits a call before its arguments, so the call's reason
	// wins over the literals inside it.
	ast.Inspect(f, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.CallExpr:
			if idx, ok := execProgramArg[callName(v)]; ok && idx < len(v.Args) && namesTmux(v.Args[idx]) {
				add(v.Pos(), "runs tmux via "+callName(v))
				return true
			}
			if len(v.Args) > 1 && !namesOnly {
				if first, ok := stringLit(v.Args[0]); ok && tmuxAliases[first] {
					for _, a := range v.Args[1:] {
						if s, ok := stringLit(a); ok && tmuxFlags[s] {
							add(v.Pos(), "tmux alias "+strconv.Quote(first)+" with flag "+s)
							break
						}
					}
				}
			}
		case *ast.CompositeLit:
			if at, ok := v.Type.(*ast.ArrayType); ok && len(v.Elts) > 0 && !namesOnly {
				if id, ok := at.Elt.(*ast.Ident); ok && id.Name == "string" && at.Len == nil {
					if first, ok := stringLit(v.Elts[0]); ok && tmuxAliases[first] {
						add(v.Pos(), "tmux alias "+strconv.Quote(first)+" opens a []string")
					}
				}
			}
		case *ast.BasicLit:
			s, ok := stringLit(v)
			if !ok {
				return true
			}
			switch {
			case strings.HasPrefix(s, "@admiral-"):
				add(v.Pos(), "tmux option name "+strconv.Quote(s))
			case namesOnly:
			case strings.Contains(s, "#{"):
				add(v.Pos(), "tmux format "+strconv.Quote(s))
			default:
				w := strings.Fields(s)
				switch {
				case len(w) > 0 && tmuxCommands[w[0]]:
					add(v.Pos(), "tmux command "+strconv.Quote(w[0]))
				case len(w) > 1 && tmuxAliases[w[0]] && slices.ContainsFunc(w[1:], func(f string) bool { return tmuxFlags[f] }):
					add(v.Pos(), "tmux alias "+strconv.Quote(w[0])+" with a flag in one literal")
				}
			}
		}
		return true
	})
	return found, nil
}

func scanTmuxViolations(t *testing.T, root, exempt string) []string {
	t.Helper()
	var out []string
	sawExempt := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			name := d.Name()
			switch {
			case rel == "internal/sessionhost", rel == "e2e", rel == "web",
				name == "node_modules", name == "testdata", strings.HasPrefix(name, "."):
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir // a separate module
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		sawExempt = sawExempt || rel == exempt
		lines, err := scanFile(path, rel == exempt)
		if err != nil {
			return err
		}
		for line, reason := range lines {
			out = append(out, rel+":"+strconv.Itoa(line)+": "+reason)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan %s: %v", root, err)
	}
	if exempt != "" && !sawExempt {
		out = append(out, exempt+":0: the exempted file doesn't exist")
	}
	sort.Strings(out)
	return out
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test directory")
		}
		dir = parent
	}
}

func TestNoTmuxOutsideSessionhost(t *testing.T) {
	violations := scanTmuxViolations(t, moduleRoot(t), tmuxNamesFile)
	if len(violations) > 0 {
		t.Errorf("tmux belongs behind internal/sessionhost; %d call sites run it or build its arguments:\n%s",
			len(violations), strings.Join(violations, "\n"))
	}
}

func TestTmuxGuardCatchesPlantedCall(t *testing.T) {
	got := scanTmuxViolations(t, filepath.Join("testdata", "guard"), "")
	var files []string
	for _, v := range got {
		files = append(files, v[:strings.Index(v, ": ")])
	}
	wantLines := []string{
		"cmd/app/planted.go:7", "cmd/app/planted.go:8", "cmd/app/planted.go:9",
		"cmd/app/planted.go:10", "cmd/app/planted.go:11", "cmd/app/planted.go:12",
		"cmd/app/planted.go:16", "cmd/app/planted.go:17", "cmd/app/planted.go:18",
	}
	sort.Strings(wantLines) // lines 10-18 sort before 7-9 as strings
	if strings.Join(files, "\n") != strings.Join(wantLines, "\n") {
		t.Errorf("planted violations:\n got  %v\n want %v\nfull report:\n%s",
			files, wantLines, strings.Join(got, "\n"))
	}
}

func TestTmuxGuardExemptionIsNarrow(t *testing.T) {
	const exempt = "cmd/app/names.go"
	names := `package app

var (
	a = "send-keys"
	b = "#{pane_id}"
	c = []string{"set", "x"}
	d = "ls -t"
)

func f() { g("send", "-t") }
`
	imports := func(spec string) string { return "package app\n\nimport " + spec + "\n" }
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"names only":        {map[string]string{exempt: names}, nil},
		"os/exec":           {map[string]string{exempt: imports(`"os/exec"`)}, []string{exempt + ":3"}},
		"renamed":           {map[string]string{exempt: imports(`run "os/exec"`)}, []string{exempt + ":3"}},
		"blank":             {map[string]string{exempt: imports(`_ "os"`)}, []string{exempt + ":3"}},
		"dot":               {map[string]string{exempt: imports(`. "syscall"`)}, []string{exempt + ":3"}},
		"x/sys":             {map[string]string{exempt: imports(`"golang.org/x/sys/unix"`)}, []string{exempt + ":3"}},
		"sessionhost":       {map[string]string{exempt: imports(`h "example.com/m/internal/sessionhost"`)}, []string{exempt + ":3"}},
		"under sessionhost": {map[string]string{exempt: imports(`"example.com/m/internal/sessionhost/fakehost"`)}, []string{exempt + ":3"}},
		"runs tmux":         {map[string]string{exempt: "package app\n\nfunc f() { exec.Command(\"tmux\") }\n"}, []string{exempt + ":3"}},
		"option name":       {map[string]string{exempt: "package app\n\nvar a = \"@admiral-x\"\n"}, []string{exempt + ":3"}},
		"the file beside it": {map[string]string{exempt: "package app\n", "cmd/app/other.go": "package app\n\nvar a = \"send-keys\"\n"},
			[]string{"cmd/app/other.go:3"}},
		"no such file": {map[string]string{"cmd/app/renamed.go": "package app\n"}, []string{exempt + ":0"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for path, src := range c.files {
				full := filepath.Join(root, filepath.FromSlash(path))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := scanTmuxViolations(t, root, exempt)
			var at []string
			for _, v := range got {
				at = append(at, v[:strings.Index(v, ": ")])
			}
			if !slices.Equal(at, c.want) {
				t.Errorf("violations at %v, want %v\n%s", at, c.want, strings.Join(got, "\n"))
			}
		})
	}
}

// A ship option missing from the format shifts every field after it, and no ship parses.
func TestFormatListsEveryOption(t *testing.T) {
	f := strings.Split(rawFormat, sep)
	for i, n := range optionNames {
		if got := f[fixedFields+i]; got != "#{@admiral-"+n+"}" {
			t.Fatalf("format field %d = %s, want option %s", fixedFields+i, got, n)
		}
	}
	if len(f) != fixedFields+len(optionNames)+tailFields {
		t.Errorf("format has %d fields, want %d", len(f), fixedFields+len(optionNames)+tailFields)
	}
}

// The bridge joins panes through the SessionHost and so names nothing of tmux's side.
func TestBridgeHoldsNoTmuxType(t *testing.T) {
	banned := []string{"TmuxClient", "NewTmuxControl", "TmuxControl", "TmuxBatch", "ParseSize", "PaneOn", "PinnedSizes", "Resolver", "NewResolver", "Server", "NewServer", "TmuxPane", "PaneSocket"}
	files, err := filepath.Glob(filepath.Join(moduleRoot(t), "internal", "bridge", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	scanned := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		scanned++
		fset := token.NewFileSet()
		f, err := goparser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || !slices.Contains(banned, sel.Sel.Name) {
				return true
			}
			// PinnedSizes is a method, so it is reached through a value rather than the package.
			if x, ok := sel.X.(*ast.Ident); sel.Sel.Name == "PinnedSizes" || ok && x.Name == "sessionhost" {
				found = append(found, filepath.Base(path)+":"+strconv.Itoa(fset.Position(sel.Pos()).Line)+": "+sel.Sel.Name)
			}
			return true
		})
	}
	if scanned == 0 {
		t.Fatal("no bridge source was scanned")
	}
	if len(found) > 0 {
		t.Errorf("internal/bridge holds tmux's side in %d places:\n%s", len(found), strings.Join(found, "\n"))
	}
}
