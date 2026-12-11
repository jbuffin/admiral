// Command flakeguard runs the tests a change adds or edits many times over and fails if any run fails.
// It never retries.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/flakeguard"
)

// Each repetition gets what one run gets: go test's default, and the Makefile's E2E_TIMEOUT for e2e.
const (
	unitTimeout = 10 * time.Minute
	e2eTimeout  = 20 * time.Minute
)

type options struct {
	count, e2eCount int
	short, e2e      bool
}

func main() {
	base := flag.String("base", "origin/main", "revision the change started from")
	head := flag.String("head", "HEAD", "revision of the change")
	list := flag.Bool("list", false, "print the selection and run nothing")
	var o options
	flag.IntVar(&o.count, "count", 10, "runs of each unit test")
	flag.IntVar(&o.e2eCount, "e2e-count", 5, "runs of each e2e and Playwright test")
	flag.BoolVar(&o.short, "short", false, "pass -short to go test")
	flag.BoolVar(&o.e2e, "e2e", true, "run the Go tests under ./e2e")
	flag.Parse()
	if err := run(*base, *head, *list, o); err != nil {
		fmt.Fprintln(os.Stderr, "flakeguard:", err)
		os.Exit(1)
	}
}

func run(base, head string, list bool, o options) error {
	sel, err := flakeguard.Select(".", base, head)
	if err != nil {
		return err
	}
	for _, note := range sel.Notes {
		fmt.Println("note:", note)
	}
	if !o.e2e {
		sel.Go = slices.DeleteFunc(sel.Go, func(g flakeguard.GoGroup) bool {
			if g.Pkg != "./e2e" {
				return false
			}
			fmt.Println("not run here (-e2e=false):", g.Pkg, strings.Join(g.Tests, " "))
			return true
		})
	}
	for _, g := range sel.Go {
		fmt.Println("selected:", g.Pkg, strings.Join(g.Tags, ","), strings.Join(g.Tests, " "))
	}
	for _, spec := range sel.Playwright {
		fmt.Println("selected:", spec)
	}
	selected := len(sel.Go)+len(sel.Playwright) > 0
	if !selected {
		fmt.Println("no tests added or changed")
	}
	if list {
		return output("selected", strconv.FormatBool(selected))
	}

	var failed []error
	var summary []string
	for _, g := range sel.Go {
		lines, err := goTest(g, o)
		summary = append(summary, lines...)
		failed = append(failed, err)
	}
	if len(sel.Playwright) > 0 {
		lines, err := playwright(sel.Playwright, o.e2eCount)
		summary = append(summary, lines...)
		failed = append(failed, err)
	}
	for _, line := range summary {
		fmt.Println(line)
	}
	return errors.Join(failed...)
}

// output hands a value to the later steps of a GitHub Actions job.
func output(name, value string) error {
	file := os.Getenv("GITHUB_OUTPUT")
	if file == "" {
		return nil
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s=%s\n", name, value)
	return errors.Join(err, f.Close())
}

type tally struct{ passed, failed, skipped int }

func (t tally) String() string {
	if t == (tally{}) {
		return "ran 0 times (constrained to another platform?)"
	}
	return fmt.Sprintf("%d passed, %d failed, %d skipped", t.passed, t.failed, t.skipped)
}

func goTest(g flakeguard.GoGroup, o options) ([]string, error) {
	count, timeout := o.count, unitTimeout
	args := []string{"test", "-json"}
	if g.Pkg == "./e2e" {
		// -race would instrument only the test process, not the bin/admiral it starts.
		count, timeout = o.e2eCount, e2eTimeout
		args = append(args, "-parallel", strconv.Itoa(max(1, runtime.NumCPU()*3/4)))
	} else {
		args = append(args, "-race")
	}
	args = append(args, "-count", strconv.Itoa(count), "-timeout", (time.Duration(count) * timeout).String())
	if o.short {
		args = append(args, "-short")
	}
	if len(g.Tags) > 0 {
		args = append(args, "-tags", strings.Join(g.Tags, ","))
	}
	args = append(args, "-run", "^("+strings.Join(g.Tests, "|")+")$", g.Pkg)

	cmd := command("go", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tallies := map[string]tally{}
	for _, name := range g.Tests {
		tallies[name] = tally{}
	}
	events := bufio.NewReader(stdout)
	for {
		line, readErr := events.ReadBytes('\n')
		var ev struct{ Action, Test, Output string }
		if json.Unmarshal(line, &ev) != nil {
			os.Stdout.Write(line)
		} else {
			fmt.Print(ev.Output)
			if t, ok := tallies[ev.Test]; ok {
				switch ev.Action {
				case "pass":
					t.passed++
				case "fail":
					t.failed++
				case "skip":
					t.skipped++
				}
				tallies[ev.Test] = t
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return nil, errors.Join(readErr, cmd.Wait())
			}
			break
		}
	}
	err = cmd.Wait()
	var lines []string
	for _, name := range g.Tests {
		lines = append(lines, fmt.Sprintf("%s %s, %d runs: %s", g.Pkg, name, count, tallies[name]))
	}
	if err != nil {
		err = fmt.Errorf("go test %s: %w", g.Pkg, err)
	}
	return lines, err
}

type suite struct {
	Title  string
	Suites []suite
	Specs  []struct {
		Title, File string
		Tests       []struct {
			ProjectName string
			Results     []struct{ Status string }
		}
	}
}

func (s suite) tally(prefix string, into map[string]tally) {
	for _, spec := range s.Specs {
		for _, test := range spec.Tests {
			key := fmt.Sprintf("%s [%s] %s%s", spec.File, test.ProjectName, prefix, spec.Title)
			t := into[key]
			for _, r := range test.Results {
				switch r.Status {
				case "passed":
					t.passed++
				case "skipped":
					t.skipped++
				default:
					t.failed++
				}
			}
			into[key] = t
		}
	}
	for _, child := range s.Suites {
		child.tally(prefix+child.Title+" > ", into)
	}
}

func playwright(specs []string, count int) ([]string, error) {
	dir, err := os.MkdirTemp("", "flakeguard-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	report := filepath.Join(dir, "report.json")
	args := []string{"--prefix", "web", "run", "e2e", "--"}
	for _, spec := range specs {
		args = append(args, strings.TrimPrefix(spec, "web/"))
	}
	args = append(args, "--repeat-each="+strconv.Itoa(count), "--reporter=list,json")
	cmd := command("npm", args...)
	cmd.Stdout = os.Stdout
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_JSON_OUTPUT_NAME="+report)
	runErr := cmd.Run()
	if runErr != nil {
		runErr = fmt.Errorf("playwright: %w", runErr)
	}

	b, err := os.ReadFile(report)
	if err != nil {
		return nil, errors.Join(runErr, err)
	}
	var parsed struct{ Suites []suite }
	if err := json.Unmarshal(b, &parsed); err != nil {
		return nil, errors.Join(runErr, err)
	}
	tallies := map[string]tally{}
	// The outermost suite is the spec file, which each key already names.
	for _, file := range parsed.Suites {
		file.tally("", tallies)
	}
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(tallies)) {
		lines = append(lines, fmt.Sprintf("%s, %d runs: %s", key, count, tallies[key]))
	}
	return lines, runErr
}

func command(name string, args ...string) *exec.Cmd {
	fmt.Println("+", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	return cmd
}
