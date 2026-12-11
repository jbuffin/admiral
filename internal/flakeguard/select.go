// Package flakeguard picks the tests a change adds or edits, so CI can run each of them many times,
// and judges those runs.
package flakeguard

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"maps"
	"os/exec"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Selection is what a change adds or edits.
type Selection struct {
	Go         []GoGroup
	Playwright []string // spec paths from the repo root
	Notes      []string // changes that select nothing and should be said out loud
}

// GoGroup is the tests one go test run can take: one package and one set of -tags.
type GoGroup struct {
	Pkg   string
	Tags  []string
	Tests []string
}

// Select reads the two revisions from git and picks what head adds or edits since it left base.
func Select(dir, base, head string) (Selection, error) {
	var sel Selection
	for _, rev := range []*string{&base, &head} {
		sha, err := git(dir, "rev-parse", "--verify", *rev+"^{commit}")
		if err != nil {
			return sel, fmt.Errorf("revision %s: %w", *rev, err)
		}
		*rev = strings.TrimSpace(sha)
	}
	out, err := git(dir, "merge-base", base, head)
	if err != nil {
		return sel, fmt.Errorf("no merge base for %s and %s (a shallow clone? fetch the full history): %w", base, head, err)
	}
	base = strings.TrimSpace(out)
	// Without rename detection a moved file is an added one, whatever the host's git config says.
	out, err = git(dir, "diff", "--name-status", "--no-renames", "-z", base, head)
	if err != nil {
		return sel, err
	}

	touched := map[string][]string{}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		status, file := fields[i], fields[i+1]
		switch {
		case status == "D":
		case strings.HasPrefix(file, "web/e2e/") && strings.HasSuffix(file, ".spec.ts"):
			sel.Playwright = append(sel.Playwright, file)
		case isGoTestFile(file):
			touched[path.Dir(file)] = append(touched[path.Dir(file)], file)
		}
	}
	slices.Sort(sel.Playwright)

	groups := map[[2]string][]string{}
	for _, pkgDir := range slices.Sorted(maps.Keys(touched)) {
		if err := selectPackage(dir, base, head, pkgDir, touched[pkgDir], groups, &sel); err != nil {
			return Selection{}, err
		}
	}
	keys := slices.SortedFunc(maps.Keys(groups), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
	for _, key := range keys {
		g := GoGroup{Pkg: key[0], Tests: groups[key]}
		if key[1] != "" {
			g.Tags = strings.Split(key[1], ",")
		}
		slices.Sort(g.Tests)
		g.Tests = slices.Compact(g.Tests)
		sel.Go = append(sel.Go, g)
	}
	return sel, nil
}

func selectPackage(dir, base, head, pkgDir string, touched []string, groups map[[2]string][]string, sel *Selection) error {
	pkg := pkgDir
	if pkg != "." {
		pkg = "./" + pkg
	}
	// Declarations are compared by their text across the package, so moving one between files is no change.
	before := map[string]bool{}
	baseFiles, err := testFiles(dir, base, pkgDir)
	if err != nil {
		return err
	}
	for _, name := range baseFiles {
		f, err := parse(dir, base, name)
		if err != nil {
			return err
		}
		for _, d := range f.decls {
			before[d.text] = true
		}
	}

	wholePackage := false
	for _, name := range touched {
		f, err := parse(dir, head, name)
		if err != nil {
			return err
		}
		helperChanged, hasTests := false, false
		for _, d := range f.decls {
			hasTests = hasTests || d.test != ""
			helperChanged = helperChanged || d.test == "" && !before[d.text]
		}
		for _, d := range f.decls {
			if d.test != "" && (helperChanged || !before[d.text]) {
				key := [2]string{pkg, f.tags}
				groups[key] = append(groups[key], d.test)
			}
		}
		switch {
		case !helperChanged || hasTests:
		case pkgDir == "e2e":
			sel.Notes = append(sel.Notes, name+": a helper changed; no tests are repeated for it, the full e2e suite runs once on the pull request")
		default:
			wholePackage = true
		}
	}
	if !wholePackage {
		return nil
	}
	headFiles, err := testFiles(dir, head, pkgDir)
	if err != nil {
		return err
	}
	for _, name := range headFiles {
		f, err := parse(dir, head, name)
		if err != nil {
			return err
		}
		for _, d := range f.decls {
			if d.test != "" {
				key := [2]string{pkg, f.tags}
				groups[key] = append(groups[key], d.test)
			}
		}
	}
	return nil
}

// isGoTestFile leaves out what go test ignores: testdata and names starting with _ or a dot.
func isGoTestFile(file string) bool {
	if !strings.HasSuffix(file, "_test.go") {
		return false
	}
	for _, part := range strings.Split(file, "/") {
		if part == "testdata" || strings.HasPrefix(part, "_") || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func testFiles(dir, rev, pkgDir string) ([]string, error) {
	args := []string{"ls-tree", "--name-only", "-z", rev}
	if pkgDir != "." {
		args = append(args, "--", pkgDir+"/")
	}
	out, err := git(dir, args...)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(name string) bool { return !isGoTestFile(name) }), nil
}

type testSource struct {
	tags  string // custom build tags, comma separated
	decls []decl
}

type decl struct {
	text string
	test string // the name, for a Test function
}

func parse(dir, rev, name string) (testSource, error) {
	var out testSource
	src, err := git(dir, "show", rev+":"+name)
	if err != nil {
		return out, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return out, fmt.Errorf("at %s: %w", rev, err)
	}
	var tags []string
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, c := range group.List {
			if constraint.IsGoBuild(c.Text) {
				expr, err := constraint.Parse(c.Text)
				if err != nil {
					return out, fmt.Errorf("%s at %s: %w", name, rev, err)
				}
				tags = customTags(expr, tags)
			}
		}
	}
	slices.Sort(tags)
	out.tags = strings.Join(slices.Compact(tags), ",")
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
			continue
		}
		one := decl{text: src[fset.Position(d.Pos()).Offset:fset.Position(d.End()).Offset]}
		if fn, ok := d.(*ast.FuncDecl); ok && isTest(fn) {
			one.test = fn.Name.Name
		}
		out.decls = append(out.decls, one)
	}
	return out, nil
}

// testNames lists the Test functions a file on disk declares.
func testNames(file string) ([]string, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, d := range parsed.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && isTest(fn) {
			names = append(names, fn.Name.Name)
		}
	}
	return names, nil
}

// isTest follows go test: Test, not followed by a lower-case letter, taking one *testing.T.
func isTest(fn *ast.FuncDecl) bool {
	rest, ok := strings.CutPrefix(fn.Name.Name, "Test")
	first, _ := utf8.DecodeRuneInString(rest)
	if !ok || fn.Recv != nil || unicode.IsLower(first) || len(fn.Type.Params.List) != 1 {
		return false
	}
	star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "T"
}

// platformTags are the constraints go test satisfies by itself, so they never go in -tags.
var platformTags = []string{
	"aix", "android", "darwin", "dragonfly", "freebsd", "illumos", "ios", "js", "linux", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows",
	"386", "amd64", "arm", "arm64", "loong64", "mips", "mipsle", "mips64", "mips64le", "ppc64", "ppc64le", "riscv64", "s390x", "wasm",
	"unix", "cgo", "race", "gc", "gccgo", "ignore",
}

// customTags adds the tags an expression asks for; negated ones are met by leaving them unset.
func customTags(expr constraint.Expr, tags []string) []string {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		if !slices.Contains(platformTags, e.Tag) && !strings.HasPrefix(e.Tag, "go1.") {
			tags = append(tags, e.Tag)
		}
	case *constraint.AndExpr:
		tags = customTags(e.Y, customTags(e.X, tags))
	case *constraint.OrExpr:
		tags = customTags(e.Y, customTags(e.X, tags))
	}
	return tags
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		err = fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
	}
	return string(out), err
}
