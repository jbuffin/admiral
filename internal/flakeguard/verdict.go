package flakeguard

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"io"
	"path/filepath"
	"slices"
)

// Result is how the runs of one selected test or spec came out.
type Result struct {
	Name                    string
	Passed, Failed, Skipped int
	Exempt                  string   // why this runner does not judge it
	Failure                 string   // why it fails the guard
	Skips                   []string // the tests in a spec file that skipped every run
}

// Verdict is one Result for each selected test or spec.
type Verdict []Result

// Err names every test or spec that fails the guard.
func (v Verdict) Err() error {
	var failed []error
	for _, r := range v {
		if r.Failure != "" {
			failed = append(failed, fmt.Errorf("%s: %s", r.Name, r.Failure))
		}
	}
	return errors.Join(failed...)
}

// Lines is the verdict as the job log shows it.
func (v Verdict) Lines() []string {
	var lines []string
	for _, r := range v {
		line := fmt.Sprintf("%s: %d passed, %d failed, %d skipped", r.Name, r.Passed, r.Failed, r.Skipped)
		switch {
		case r.Exempt != "":
			line = "EXEMPT, NOT JUDGED HERE: " + line + ": " + r.Exempt
		case r.Failure != "":
			line = "FAIL: " + line + ": " + r.Failure
		case r.alwaysSkipped():
			line += ": skipped on this runner, every run (not judged here)"
		}
		lines = append(lines, line)
	}
	return lines
}

// Skipped names the tests that skipped every run, which no verdict judges.
func (v Verdict) Skipped() []string {
	var names []string
	for _, r := range v {
		switch {
		case len(r.Skips) > 0:
			names = append(names, r.Skips...)
		case r.alwaysSkipped():
			names = append(names, r.Name)
		}
	}
	return names
}

func (r Result) alwaysSkipped() bool { return r.Skipped > 0 && r.Passed+r.Failed == 0 }

// judge fails a failed run, a mix of pass and skip, and a test that did not run, which proves nothing.
// A skip on every run is deterministic, so it is no flake.
func (r *Result) judge(mixed string) {
	switch {
	case r.Failed > 0:
		r.Failure = fmt.Sprintf("failed %d of its runs", r.Failed)
	case mixed != "":
		r.Failure = mixed
	case r.Passed+r.Skipped == 0:
		r.Failure = "ran 0 times"
	}
}

// GoRun is one go test run and the runner it happens on.
type GoRun struct {
	Dir          string // repo root
	Group        GoGroup
	GOOS, GOARCH string
	Short, Race  bool
}

// The macOS runner is the one that runs every test without -short.
const macOS, macOSArch = "darwin", "arm64"

// GoVerdict reads a `go test -json` stream, echoing its output, and judges each test of the run.
func GoVerdict(events io.Reader, echo io.Writer, run GoRun) (Verdict, error) {
	results := make(Verdict, len(run.Group.Tests))
	byName := map[string]*Result{}
	for i, name := range run.Group.Tests {
		results[i].Name = run.Group.Pkg + " " + name
		byName[name] = &results[i]
	}

	lines := bufio.NewReader(events)
	for {
		line, readErr := lines.ReadBytes('\n')
		var ev struct{ Action, Test, Output string }
		if json.Unmarshal(line, &ev) != nil {
			if _, err := echo.Write(line); err != nil {
				return nil, err
			}
		} else {
			if _, err := io.WriteString(echo, ev.Output); err != nil {
				return nil, err
			}
			if r := byName[ev.Test]; r != nil {
				switch ev.Action {
				case "pass":
					r.Passed++
				case "fail":
					r.Failed++
				case "skip":
					r.Skipped++
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}

	pkgDir := filepath.Join(run.Dir, filepath.FromSlash(run.Group.Pkg))
	here, err := run.builds(pkgDir, run.GOOS, run.GOARCH)
	if err != nil {
		return nil, err
	}
	onMac, err := run.builds(pkgDir, macOS, macOSArch)
	if err != nil {
		return nil, err
	}
	for i, name := range run.Group.Tests {
		r := &results[i]
		ran := r.Passed+r.Failed > 0
		built, declared := here[name]
		switch {
		case !ran && r.Skipped == 0 && declared && !built:
			r.Exempt = fmt.Sprintf("its file does not build for %s/%s", run.GOOS, run.GOARCH)
		case !ran && r.Skipped > 0 && run.Short && run.GOOS == "linux" && onMac[name]:
			r.Exempt = "skipped under -short; macOS runs it in full"
		default:
			mixed := ""
			if r.Passed > 0 && r.Skipped > 0 {
				mixed = fmt.Sprintf("passed %d and skipped %d of its runs", r.Passed, r.Skipped)
			}
			r.judge(mixed)
		}
	}
	return results, nil
}

// builds says for each test declared in pkgDir whether any file declaring it builds for the platform.
func (run GoRun) builds(pkgDir, goos, goarch string) (map[string]bool, error) {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH = goos, goarch
	ctx.BuildTags = slices.Clone(run.Group.Tags)
	if run.Race {
		ctx.BuildTags = append(ctx.BuildTags, "race")
	}
	files, err := filepath.Glob(filepath.Join(pkgDir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, file := range files {
		matches, err := ctx.MatchFile(pkgDir, filepath.Base(file))
		if err != nil {
			return nil, err
		}
		names, err := testNames(file)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			out[name] = out[name] || matches
		}
	}
	return out, nil
}

type suite struct {
	Title  string
	Suites []suite
	Specs  []struct {
		Title        string
		File         string
		Line, Column int
		Tests        []struct {
			ProjectName string
			Results     []struct{ Status string }
		}
	}
}

// specTest is one test of one project, tallied over its repeats.
type specTest struct {
	file, name      string
	line, column    int
	passed, skipped int
}

// tally adds each result to its spec file and to its test, which a report lists once for each repeat.
func (s suite) tally(path string, into map[string]*Result, tests *[]*specTest, byKey map[specTest]*specTest) {
	if s.Title != "" {
		path += s.Title + " › "
	}
	for _, spec := range s.Specs {
		file := "web/e2e/" + spec.File
		r := into[file]
		if r == nil {
			continue
		}
		for _, test := range spec.Tests {
			key := specTest{file: file, line: spec.Line, column: spec.Column,
				name: "web/e2e/" + path + spec.Title + " [" + test.ProjectName + "]"}
			t := byKey[key]
			if t == nil {
				first := key
				t = &first
				byKey[key] = t
				*tests = append(*tests, t)
			}
			for _, result := range test.Results {
				switch result.Status {
				case "passed":
					r.Passed++
					t.passed++
				case "skipped":
					r.Skipped++
					t.skipped++
				default:
					r.Failed++
				}
			}
		}
	}
	for _, child := range s.Suites {
		child.tally(path, into, tests, byKey)
	}
}

// PlaywrightVerdict judges each selected spec file, named from the repo root, by a JSON reporter's report.
func PlaywrightVerdict(report []byte, specs []string) (Verdict, error) {
	var parsed struct{ Suites []suite }
	if err := json.Unmarshal(report, &parsed); err != nil {
		return nil, fmt.Errorf("playwright report: %w", err)
	}
	results := make(Verdict, len(specs))
	byName := map[string]*Result{}
	for i, spec := range specs {
		results[i].Name = spec
		byName[spec] = &results[i]
	}
	var tests []*specTest
	byKey := map[specTest]*specTest{}
	for _, file := range parsed.Suites {
		file.tally("", byName, &tests, byKey)
	}
	mixed := map[string]string{}
	for _, t := range tests {
		switch {
		case t.skipped == 0:
		case t.passed == 0:
			byName[t.file].Skips = append(byName[t.file].Skips, t.name)
		case mixed[t.file] == "":
			mixed[t.file] = t.name + " passed some runs and skipped others"
		}
	}
	for i := range results {
		r := &results[i]
		r.judge(mixed[r.Name])
		if r.Passed+r.Failed+r.Skipped == 0 {
			r.Failure = "missing from the Playwright report"
		}
	}
	return results, nil
}
