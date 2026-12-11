package flakeguard_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/flakeguard"
)

// The fixtures are recorded reports: gotest.jsonl is a -count=2 run, playwright.json a --repeat-each=2 one.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sources writes one package under a temp root, each file declaring the tests named for it.
func sources(t *testing.T, files map[string][]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		constraint, tests := "", content
		if len(content) > 0 && strings.HasPrefix(content[0], "//go:build") {
			constraint, tests = content[0]+"\n\n", content[1:]
		}
		var decls []string
		for _, test := range tests {
			decls = append(decls, testFunc(test, "t.Log(1)"))
		}
		repo{t: t, dir: root}.write("internal/a/"+name, constraint+testFile(decls...))
	}
	return root
}

func goRun(dir, goos string, tests ...string) flakeguard.GoRun {
	return flakeguard.GoRun{Dir: dir, Group: group("./internal/a", tests...), GOOS: goos, GOARCH: "arm64"}
}

func goVerdict(t *testing.T, events []byte, run flakeguard.GoRun) flakeguard.Verdict {
	t.Helper()
	v, err := flakeguard.GoVerdict(bytes.NewReader(events), &bytes.Buffer{}, run)
	if err != nil {
		t.Fatalf("GoVerdict: %v", err)
	}
	return v
}

func expectVerdict(t *testing.T, got flakeguard.Verdict, want ...flakeguard.Result) {
	t.Helper()
	if !reflect.DeepEqual([]flakeguard.Result(got), want) {
		t.Errorf("verdict\n got %+v\nwant %+v", got, want)
	}
	failing := false
	for _, r := range want {
		failing = failing || r.Failure != ""
	}
	err := got.Err()
	if (err != nil) != failing {
		t.Errorf("Err() = %v, want failure %v", err, failing)
	}
	for _, r := range want {
		if r.Failure != "" && err != nil && !strings.Contains(err.Error(), r.Name) {
			t.Errorf("Err() = %v, want it to name %q", err, r.Name)
		}
	}
}

func TestGoVerdict_TalliesRecordedRuns(t *testing.T) {
	t.Parallel()
	tests := []string{"TestFailsOnce", "TestMissing", "TestPass", "TestSkips", "TestSub"}
	dir := sources(t, map[string][]string{"a_test.go": tests})
	var echo bytes.Buffer
	got, err := flakeguard.GoVerdict(bytes.NewReader(fixture(t, "gotest.jsonl")), &echo, goRun(dir, "darwin", tests...))
	if err != nil {
		t.Fatalf("GoVerdict: %v", err)
	}
	expectVerdict(t, got,
		flakeguard.Result{Name: "./internal/a TestFailsOnce", Passed: 1, Failed: 1, Failure: "failed 1 of its runs"},
		flakeguard.Result{Name: "./internal/a TestMissing", Failure: "ran 0 times"},
		flakeguard.Result{Name: "./internal/a TestPass", Passed: 2},
		flakeguard.Result{Name: "./internal/a TestSkips", Skipped: 2},
		// A skipped subtest is not the test's own result.
		flakeguard.Result{Name: "./internal/a TestSub", Passed: 2},
	)
	if !strings.Contains(echo.String(), "second run fails") {
		t.Errorf("the test output was not echoed: %q", echo.String())
	}
}

func TestGoVerdict_BuildFailureRunsNothing(t *testing.T) {
	t.Parallel()
	dir := sources(t, map[string][]string{"a_test.go": {"TestBroken"}})
	var echo bytes.Buffer
	got, err := flakeguard.GoVerdict(bytes.NewReader(fixture(t, "gotest-build-failed.jsonl")), &echo, goRun(dir, "darwin", "TestBroken"))
	if err != nil {
		t.Fatalf("GoVerdict: %v", err)
	}
	expectVerdict(t, got, flakeguard.Result{Name: "./internal/a TestBroken", Failure: "ran 0 times"})
	if !strings.Contains(echo.String(), "undefined") {
		t.Errorf("the build error was not echoed: %q", echo.String())
	}
}

func TestGoVerdict_ExemptsOnlyFilesThatDoNotBuildHere(t *testing.T) {
	t.Parallel()
	dir := sources(t, map[string][]string{
		"suffix_windows_test.go": {"TestSuffix", "TestBoth"},
		"tag_test.go":            {"//go:build windows", "TestTag"},
		"kqueue_test.go":         {"//go:build darwin || freebsd", "TestKqueue"},
		"unix_test.go":           {"//go:build unix", "TestBoth"},
		"packaging_test.go":      {"//go:build packaging", "TestPackaging"},
	})
	zero := func(name string) flakeguard.Result {
		return flakeguard.Result{Name: "./internal/a " + name, Failure: "ran 0 times"}
	}
	exempt := func(name, platform string) flakeguard.Result {
		return flakeguard.Result{Name: "./internal/a " + name, Exempt: "its file does not build for " + platform}
	}
	tests := []string{"TestBoth", "TestKqueue", "TestPackaging", "TestSuffix", "TestTag"}
	for goos, want := range map[string][]flakeguard.Result{
		"darwin": {zero("TestBoth"), zero("TestKqueue"), zero("TestPackaging"), exempt("TestSuffix", "darwin/arm64"), exempt("TestTag", "darwin/arm64")},
		"linux":  {zero("TestBoth"), exempt("TestKqueue", "linux/arm64"), zero("TestPackaging"), exempt("TestSuffix", "linux/arm64"), exempt("TestTag", "linux/arm64")},
	} {
		run := goRun(dir, goos, tests...)
		run.Group.Tags = []string{"packaging"}
		expectVerdict(t, goVerdict(t, nil, run), want...)
	}
}

func TestGoVerdict_ShortSkipOnLinuxIsLeftToMacOS(t *testing.T) {
	t.Parallel()
	events := fixture(t, "gotest.jsonl")
	everywhere := sources(t, map[string][]string{"a_test.go": {"TestSkips", "TestMissing"}})
	linuxOnly := sources(t, map[string][]string{"a_linux_test.go": {"TestSkips"}})
	skipped := flakeguard.Result{Name: "./internal/a TestSkips", Skipped: 2}
	short := func(dir, goos string, tests ...string) flakeguard.GoRun {
		run := goRun(dir, goos, tests...)
		run.Short = true
		return run
	}

	expectVerdict(t, goVerdict(t, events, short(everywhere, "linux", "TestMissing", "TestSkips")),
		flakeguard.Result{Name: "./internal/a TestMissing", Failure: "ran 0 times"},
		flakeguard.Result{Name: "./internal/a TestSkips", Skipped: 2, Exempt: "skipped under -short; macOS runs it in full"},
	)
	expectVerdict(t, goVerdict(t, events, short(everywhere, "darwin", "TestSkips")), skipped)
	expectVerdict(t, goVerdict(t, events, short(linuxOnly, "linux", "TestSkips")), skipped)
	expectVerdict(t, goVerdict(t, events, goRun(everywhere, "linux", "TestSkips")), skipped)
}

// runs is a go test -json stream giving one test these results.
func runs(test string, actions ...string) []byte {
	var b bytes.Buffer
	for _, action := range actions {
		fmt.Fprintf(&b, "{\"Action\":%q,\"Test\":%q}\n", action, test)
	}
	return b.Bytes()
}

func TestGoVerdict_ASkipOnEveryRunPasses(t *testing.T) {
	t.Parallel()
	dir := sources(t, map[string][]string{"a_test.go": {"TestName"}})
	got := goVerdict(t, runs("TestName", slices.Repeat([]string{"skip"}, 10)...), goRun(dir, "darwin", "TestName"))
	expectVerdict(t, got, flakeguard.Result{Name: "./internal/a TestName", Skipped: 10})
	want := []string{"./internal/a TestName: 0 passed, 0 failed, 10 skipped: skipped on this runner, every run (not judged here)"}
	if !slices.Equal(got.Lines(), want) {
		t.Errorf("Lines() = %q, want %q", got.Lines(), want)
	}
	if want := []string{"./internal/a TestName"}; !slices.Equal(got.Skipped(), want) {
		t.Errorf("Skipped() = %q, want %q", got.Skipped(), want)
	}
}

func TestGoVerdict_PassingSomeRunsAndSkippingOthersFails(t *testing.T) {
	t.Parallel()
	dir := sources(t, map[string][]string{"a_test.go": {"TestName"}})
	got := goVerdict(t, runs("TestName", "pass", "skip", "pass"), goRun(dir, "darwin", "TestName"))
	expectVerdict(t, got, flakeguard.Result{Name: "./internal/a TestName", Passed: 2, Skipped: 1,
		Failure: "passed 2 and skipped 1 of its runs"})
}

func TestPlaywrightVerdict(t *testing.T) {
	t.Parallel()
	report := fixture(t, "playwright.json")
	specs := []string{"web/e2e/missing.spec.ts", "web/e2e/mixed.spec.ts", "web/e2e/skipped.spec.ts"}
	missing := flakeguard.Result{Name: "web/e2e/missing.spec.ts", Failure: "missing from the Playwright report"}
	skipped := flakeguard.Result{Name: "web/e2e/skipped.spec.ts", Skipped: 2,
		Skips: []string{"web/e2e/skipped.spec.ts › never runs [ipad-landscape]"}}
	// The recorded mixed spec holds one test that skips every run beside tests that run.
	skips := []string{"web/e2e/mixed.spec.ts › group › is skipped [ipad-landscape]"}

	got, err := flakeguard.PlaywrightVerdict(report, specs)
	if err != nil {
		t.Fatalf("PlaywrightVerdict: %v", err)
	}
	expectVerdict(t, got, missing,
		flakeguard.Result{Name: "web/e2e/mixed.spec.ts", Passed: 3, Failed: 1, Skipped: 2, Failure: "failed 1 of its runs", Skips: skips},
		skipped,
	)
	if want := slices.Concat(skips, skipped.Skips); !slices.Equal(got.Skipped(), want) {
		t.Errorf("Skipped() = %q, want %q", got.Skipped(), want)
	}

	for status, want := range map[string]flakeguard.Result{
		"passed":      {Name: "web/e2e/mixed.spec.ts", Passed: 4, Skipped: 2, Skips: skips},
		"timedOut":    {Name: "web/e2e/mixed.spec.ts", Passed: 3, Failed: 1, Skipped: 2, Failure: "failed 1 of its runs", Skips: skips},
		"interrupted": {Name: "web/e2e/mixed.spec.ts", Passed: 3, Failed: 1, Skipped: 2, Failure: "failed 1 of its runs", Skips: skips},
	} {
		changed := bytes.ReplaceAll(report, []byte(`"status": "failed"`), []byte(`"status": "`+status+`"`))
		got, err := flakeguard.PlaywrightVerdict(changed, specs[1:2])
		if err != nil {
			t.Fatalf("PlaywrightVerdict: %v", err)
		}
		expectVerdict(t, got, want)
	}

	// One test that passes on one repeat and skips on another fails its file.
	passing := bytes.ReplaceAll(report, []byte(`"status": "failed"`), []byte(`"status": "passed"`))
	got, err = flakeguard.PlaywrightVerdict(bytes.Replace(passing, []byte(`"status": "passed"`), []byte(`"status": "skipped"`), 1), specs[1:2])
	if err != nil {
		t.Fatalf("PlaywrightVerdict: %v", err)
	}
	expectVerdict(t, got, flakeguard.Result{Name: "web/e2e/mixed.spec.ts", Passed: 3, Skipped: 3, Skips: skips,
		Failure: "web/e2e/mixed.spec.ts › group › passes [ipad-landscape] passed some runs and skipped others"})

	if _, err := flakeguard.PlaywrightVerdict([]byte("not a report"), specs); err == nil {
		t.Error("an unreadable report passed")
	}
}
