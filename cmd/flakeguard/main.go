// Command flakeguard runs the tests a change adds or edits many times over and fails if any run fails,
// a test passes some runs and skips others, or a selected test never runs. It never retries.
package main

import (
	"errors"
	"flag"
	"fmt"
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
		return appendTo("GITHUB_OUTPUT", fmt.Sprintf("selected=%t\n", selected))
	}

	var failed []error
	var verdict flakeguard.Verdict
	for _, g := range sel.Go {
		results, err := goTest(g, o)
		verdict = append(verdict, results...)
		failed = append(failed, err)
	}
	if len(sel.Playwright) > 0 {
		results, err := playwright(sel.Playwright, o.e2eCount)
		verdict = append(verdict, results...)
		failed = append(failed, err)
	}
	for _, line := range verdict.Lines() {
		fmt.Println(line)
	}
	failed = append(failed, reportSkips(verdict.Skipped()))
	return errors.Join(failed...)
}

// reportSkips puts the unjudged tests where a reader of the pull request's checks sees them.
func reportSkips(names []string) error {
	if len(names) == 0 || os.Getenv("GITHUB_STEP_SUMMARY") == "" {
		return nil
	}
	fmt.Printf("::warning title=Flake guard skips::%d skipped every run on %s; the job summary names them\n", len(names), runtime.GOOS)
	return appendTo("GITHUB_STEP_SUMMARY", fmt.Sprintf("### Skipped every run on %s, not judged here\n\n```\n%s\n```\n",
		runtime.GOOS, strings.Join(names, "\n")))
}

// appendTo writes to the file a GitHub Actions job names in an environment variable, if it names one.
func appendTo(env, text string) error {
	file := os.Getenv(env)
	if file == "" {
		return nil
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

func goTest(g flakeguard.GoGroup, o options) (flakeguard.Verdict, error) {
	count, timeout := o.count, unitTimeout
	race := g.Pkg != "./e2e"
	args := []string{"test", "-json"}
	if race {
		args = append(args, "-race")
	} else {
		// -race would instrument only the test process, not the bin/admiral it starts.
		count, timeout = o.e2eCount, e2eTimeout
		args = append(args, "-parallel", strconv.Itoa(max(1, runtime.NumCPU()*3/4)))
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
	verdict, err := flakeguard.GoVerdict(stdout, os.Stdout, flakeguard.GoRun{
		Dir: ".", Group: g, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Short: o.short, Race: race,
	})
	// The exit status catches what no test event carries, such as a timeout or a broken package.
	runErr := cmd.Wait()
	if runErr != nil {
		runErr = fmt.Errorf("go test %s: %w", g.Pkg, runErr)
	}
	if err != nil {
		return nil, errors.Join(runErr, err)
	}
	return verdict, errors.Join(runErr, verdict.Err())
}

func playwright(specs []string, count int) (flakeguard.Verdict, error) {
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
	verdict, err := flakeguard.PlaywrightVerdict(b, specs)
	if err != nil {
		return nil, errors.Join(runErr, err)
	}
	return verdict, errors.Join(runErr, verdict.Err())
}

func command(name string, args ...string) *exec.Cmd {
	fmt.Println("+", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	return cmd
}
