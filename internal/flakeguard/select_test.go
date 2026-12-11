// Package flakeguard_test checks which tests the flake guard picks to repeat between two revisions.
package flakeguard_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/flakeguard"
)

// The host's git config (signing, renames, prefixes) must reach neither the fixtures nor the selector.
func TestMain(m *testing.M) {
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY"} {
		os.Unsetenv(name)
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Test",
		"GIT_AUTHOR_EMAIL":    "test@example.invalid",
		"GIT_COMMITTER_NAME":  "Test",
		"GIT_COMMITTER_EMAIL": "test@example.invalid",
	} {
		os.Setenv(name, value)
	}
	os.Exit(m.Run())
}

type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) repo {
	t.Helper()
	r := repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r repo) write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r repo) remove(path string) {
	r.t.Helper()
	r.git("rm", "-q", path)
}

func (r repo) rename(from, to string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(r.dir, filepath.FromSlash(to))), 0o755); err != nil {
		r.t.Fatal(err)
	}
	r.git("mv", from, to)
}

// commit records the worktree and returns the new commit's SHA.
func (r repo) commit() string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", "change")
	return r.git("rev-parse", "HEAD")
}

func (r repo) expect(base, head string, want flakeguard.Selection) {
	r.t.Helper()
	got, err := flakeguard.Select(r.dir, base, head)
	if err != nil {
		r.t.Fatalf("Select: %v", err)
	}
	// Printed form, so a nil and an empty list count as the same selection.
	if g, w := fmt.Sprintf("%+v", got), fmt.Sprintf("%+v", want); g != w {
		r.t.Errorf("selection\n got %s\nwant %s", g, w)
	}
}

func goTests(groups ...flakeguard.GoGroup) flakeguard.Selection {
	return flakeguard.Selection{Go: groups}
}

func group(pkg string, tests ...string) flakeguard.GoGroup {
	return flakeguard.GoGroup{Pkg: pkg, Tests: tests}
}

func specs(paths ...string) flakeguard.Selection {
	return flakeguard.Selection{Playwright: paths}
}

// testFile is a _test.go file of package p that imports testing, followed by decls.
func testFile(decls ...string) string {
	return "package p\n\nimport \"testing\"\n\n" + strings.Join(decls, "\n\n") + "\n"
}

// testFunc is a top-level test whose body is the given statement.
func testFunc(name, body string) string {
	return "func " + name + "(t *testing.T) {\n\t" + body + "\n}"
}

func TestSelect_NoTestChanged(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("internal/a/a.go", "package p\n\nconst N = 1\n")
	r.write("internal/a/a_test.go", testFile(testFunc("TestA", "t.Log(1)")))
	r.write("web/e2e/a.spec.ts", "test('a', () => {});\n")
	base := r.commit()
	r.write("internal/a/a.go", "package p\n\nconst N = 2\n")
	r.write("README.md", "words\n")
	head := r.commit()

	r.expect(base, head, flakeguard.Selection{})
}

func TestSelect_AddedAndChangedTests(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("internal/a/a_test.go", testFile(testFunc("TestKept", "t.Log(1)"), testFunc("TestChanged", "t.Log(1)")))
	base := r.commit()
	r.write("internal/a/a_test.go", testFile(testFunc("TestAdded", "t.Log(1)"), testFunc("TestKept", "t.Log(1)"), testFunc("TestChanged", "t.Log(2)")))
	r.write("internal/b/b_test.go", testFile(testFunc("TestNewFile", "t.Log(1)")))
	head := r.commit()

	r.expect(base, head, goTests(
		group("./internal/a", "TestAdded", "TestChanged"),
		group("./internal/b", "TestNewFile"),
	))
}

func TestSelect_NewImportIsNotAHelperChange(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("internal/a/a_test.go", testFile(testFunc("TestKept", "t.Log(1)")))
	base := r.commit()
	r.write("internal/a/a_test.go", "package p\n\nimport (\n\t\"strings\"\n\t\"testing\"\n)\n\n"+
		testFunc("TestKept", "t.Log(1)")+"\n\n"+testFunc("TestAdded", "t.Log(strings.ToUpper(\"a\"))")+"\n")
	head := r.commit()

	r.expect(base, head, goTests(group("./internal/a", "TestAdded")))
}

func TestSelect_ChangedHelperSelectsItsFile(t *testing.T) {
	t.Parallel()
	for name, helper := range map[string][2]string{
		"func": {"func helper() int { return 1 }", "func helper() int { return 2 }"},
		"var":  {"var cases = []int{1}", "var cases = []int{1, 2}"},
		"TestMain": {
			"func TestMain(m *testing.M) {\n\tprintln(1)\n\tm.Run()\n}",
			"func TestMain(m *testing.M) {\n\tprintln(2)\n\tm.Run()\n}",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			tests := []string{testFunc("TestOne", "t.Log(1)"), testFunc("TestTwo", "t.Log(2)")}
			r.write("internal/a/a_test.go", testFile(append(tests, helper[0])...))
			r.write("internal/a/other_test.go", testFile(testFunc("TestOtherFile", "t.Log(1)")))
			base := r.commit()
			r.write("internal/a/a_test.go", testFile(append(tests, helper[1])...))
			head := r.commit()

			r.expect(base, head, goTests(group("./internal/a", "TestOne", "TestTwo")))
		})
	}
}

// A helpers file has no tests of its own, and its package's tests are the ones that use it.
func TestSelect_ChangedHelperInAFileWithNoTests(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("internal/a/helpers_test.go", testFile("func helper() int { return 1 }"))
	r.write("internal/a/a_test.go", testFile(testFunc("TestA", "t.Log(1)")))
	r.write("internal/a/b_test.go", "//go:build packaging\n\n"+testFile(testFunc("TestB", "t.Log(1)")))
	base := r.commit()
	r.write("internal/a/helpers_test.go", testFile("func helper() int { return 2 }"))
	head := r.commit()

	r.expect(base, head, goTests(
		group("./internal/a", "TestA"),
		flakeguard.GoGroup{Pkg: "./internal/a", Tags: []string{"packaging"}, Tests: []string{"TestB"}},
	))
}

// The whole e2e suite already runs once on the pull request, so repeating all of it is left out and logged.
func TestSelect_ChangedE2EHelperIsOnlyLogged(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("e2e/harness_test.go", testFile("func helper() int { return 1 }"))
	r.write("e2e/a_test.go", testFile(testFunc("TestA", "t.Log(1)")))
	base := r.commit()
	r.write("e2e/harness_test.go", testFile("func helper() int { return 2 }"))
	head := r.commit()

	got, err := flakeguard.Select(r.dir, base, head)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if len(got.Go) != 0 || len(got.Playwright) != 0 {
		t.Errorf("selection = %+v, want no tests", got)
	}
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "e2e/harness_test.go") {
		t.Errorf("notes = %q, want one naming e2e/harness_test.go", got.Notes)
	}
}

// Only go test's Test functions are ever selected.
func TestSelect_OnlyTestFunctions(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	file := func(n string) string {
		return testFile(
			"func TestMain(m *testing.M) {\n\tprintln("+n+")\n\tm.Run()\n}",
			testFunc("TestReal", "t.Log(1)"),
			"func Testimony(t *testing.T) {\n\tt.Log("+n+")\n}",
			"func BenchmarkX(b *testing.B) {\n\tb.Log("+n+")\n}",
			"func ExampleX() {\n\tprintln("+n+")\n}",
			"func FuzzX(f *testing.F) {\n\tf.Log("+n+")\n}",
		)
	}
	r.write("internal/a/a_test.go", file("1"))
	base := r.commit()
	r.write("internal/a/a_test.go", file("2"))
	head := r.commit()

	r.expect(base, head, goTests(group("./internal/a", "TestReal")))
}

func TestSelect_SubtestChangeSelectsTopLevelTest(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	table := func(n string) string {
		return testFunc("TestTable", "t.Run(\"sub\", func(t *testing.T) { t.Log("+n+") })")
	}
	r.write("internal/a/a_test.go", testFile(table("1"), testFunc("TestKept", "t.Log(1)")))
	base := r.commit()
	r.write("internal/a/a_test.go", testFile(table("2"), testFunc("TestKept", "t.Log(1)")))
	head := r.commit()

	r.expect(base, head, goTests(group("./internal/a", "TestTable")))
}

func TestSelect_DeletedTestsAreNotSelected(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("internal/a/a_test.go", testFile(testFunc("TestKept", "t.Log(1)"), testFunc("TestGone", "t.Log(2)")))
	r.write("internal/b/b_test.go", testFile(testFunc("TestGoneWithItsFile", "t.Log(1)")))
	r.write("web/e2e/gone.spec.ts", "test('a', () => {});\n")
	base := r.commit()
	r.write("internal/a/a_test.go", testFile(testFunc("TestKept", "t.Log(1)")))
	r.remove("internal/b/b_test.go")
	r.remove("web/e2e/gone.spec.ts")
	head := r.commit()

	r.expect(base, head, flakeguard.Selection{})
}

func TestSelect_RenamedGoFile(t *testing.T) {
	t.Parallel()
	before := testFile(testFunc("TestOne", "t.Log(1)"), testFunc("TestTwo", "t.Log(2)"), testFunc("TestThree", "t.Log(3)"))
	edited := testFile(testFunc("TestOne", "t.Log(1)"), testFunc("TestTwo", "t.Log(20)"), testFunc("TestThree", "t.Log(3)"))
	for _, c := range []struct {
		name, to, content string
		want              flakeguard.Selection
	}{
		{"same package, unchanged", "internal/a/new_test.go", before, flakeguard.Selection{}},
		{"same package, one test edited", "internal/a/new_test.go", edited, goTests(group("./internal/a", "TestTwo"))},
		{"moved to another package", "internal/b/new_test.go", before, goTests(group("./internal/b", "TestOne", "TestThree", "TestTwo"))},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.write("internal/a/old_test.go", before)
			base := r.commit()
			r.rename("internal/a/old_test.go", c.to)
			r.write(c.to, c.content)
			head := r.commit()

			r.expect(base, head, c.want)
		})
	}
}

// Tags are what go test needs in -tags; platform constraints are not among them.
func TestSelect_BuildTags(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit()
	r.write("e2e/plain_test.go", testFile(testFunc("TestPlain", "t.Log(1)")))
	r.write("e2e/release_test.go", "//go:build packaging\n\n"+testFile(testFunc("TestRelease", "t.Log(1)")))
	r.write("e2e/service_test.go", "//go:build packaging && !windows\n\n"+testFile(testFunc("TestService", "t.Log(1)")))
	r.write("internal/a/unix_test.go", "//go:build unix\n\n"+testFile(testFunc("TestUnix", "t.Log(1)")))
	r.write("internal/a/notwindows_test.go", "//go:build !windows\n\n"+testFile(testFunc("TestNotWindows", "t.Log(1)")))
	head := r.commit()

	r.expect(base, head, goTests(
		group("./e2e", "TestPlain"),
		flakeguard.GoGroup{Pkg: "./e2e", Tags: []string{"packaging"}, Tests: []string{"TestRelease", "TestService"}},
		group("./internal/a", "TestNotWindows", "TestUnix"),
	))
}

func TestSelect_PlaywrightSpecs(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("web/e2e/changed.spec.ts", "test('a', () => {});\n")
	r.write("web/e2e/kept.spec.ts", "test('a', () => {});\n")
	r.write("web/e2e/old.spec.ts", "test('renamed', () => {});\n")
	r.write("web/e2e/fixtures.ts", "export const n = 1;\n")
	base := r.commit()
	r.write("web/e2e/changed.spec.ts", "test('a', () => { run(); });\n")
	r.write("web/e2e/added-phone.spec.ts", "test('b', () => {});\n")
	r.write("web/e2e/sub/nested.spec.ts", "test('c', () => {});\n")
	// The name picks the Playwright project, so a renamed spec is new to the runner.
	r.rename("web/e2e/old.spec.ts", "web/e2e/new.spec.ts")
	r.write("web/e2e/fixtures.ts", "export const n = 2;\n")
	r.write("web/src/not-a-journey.spec.ts", "test('d', () => {});\n")
	head := r.commit()

	r.expect(base, head, specs(
		"web/e2e/added-phone.spec.ts",
		"web/e2e/changed.spec.ts",
		"web/e2e/new.spec.ts",
		"web/e2e/sub/nested.spec.ts",
	))
}

// A pull request's base SHA is the base branch's tip, which may have moved since the branch point.
func TestSelect_ComparesFromTheMergeBase(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("internal/a/a_test.go", testFile(testFunc("TestA", "t.Log(1)")))
	r.commit()
	r.git("checkout", "-q", "-b", "topic")
	r.write("internal/b/b_test.go", testFile(testFunc("TestOnTopic", "t.Log(1)")))
	head := r.commit()
	r.git("checkout", "-q", "main")
	r.write("internal/a/a_test.go", testFile(testFunc("TestA", "t.Log(2)"), testFunc("TestOnMain", "t.Log(1)")))
	base := r.commit()

	// main is checked out here, so the selector also has to read head, not the worktree.
	r.expect(base, head, goTests(group("./internal/b", "TestOnTopic")))
}

// An empty selection passes the guard, so what can't be read has to be an error.
func TestSelect_FailsClosed(t *testing.T) {
	t.Parallel()
	t.Run("unknown base revision", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		head := r.commit()

		_, err := flakeguard.Select(r.dir, "no-such-rev", head)
		if err == nil || !strings.Contains(err.Error(), "no-such-rev") {
			t.Errorf("error = %v, want one naming no-such-rev", err)
		}
	})
	// A shallow fetch leaves both commits without their common history.
	t.Run("no merge base", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.write("a.txt", "a\n")
		base := r.commit()
		r.git("checkout", "-q", "--orphan", "other")
		r.write("internal/a/a_test.go", testFile(testFunc("TestA", "t.Log(1)")))
		head := r.commit()

		_, err := flakeguard.Select(r.dir, base, head)
		if err == nil || !strings.Contains(err.Error(), "merge base") {
			t.Errorf("error = %v, want one about the merge base", err)
		}
	})
	t.Run("test file that does not parse", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		base := r.commit()
		r.write("internal/a/broken_test.go", "package p\n\nfunc TestBroken(t *testing.T) {\n")
		head := r.commit()

		_, err := flakeguard.Select(r.dir, base, head)
		if err == nil || !strings.Contains(err.Error(), "internal/a/broken_test.go") {
			t.Errorf("error = %v, want one naming internal/a/broken_test.go", err)
		}
	})
}
