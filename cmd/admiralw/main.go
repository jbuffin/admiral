// Command admiralw keeps Admiral's server running for the Windows logon task, without a console window.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/elevation"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/winservice"
)

type host struct {
	self     string // admiralw's own path, which admiral.exe sits beside
	elevated bool
	now      func() time.Time
	sleep    func(time.Duration)
}

// startServer starts server marked as supervised. It drains when stdin closes, so stdin is held while it should run,
// and Windows closes it for us if admiralw is killed. No job object: that would kill the server with admiralw.
func startServer(server string, output *os.File) (wait func() int, stdin io.WriteCloser, err error) {
	cmd := exec.Command(server, winservice.SupervisedFlag)
	cmd.Env = append(childenv.Base(), winservice.SupervisedEnv+"=1")
	// The file itself, so the server writes to it with nothing of admiralw's in between.
	cmd.Stdout, cmd.Stderr = output, output
	hideWindow(cmd)
	stdin, err = cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return func() int {
		_ = cmd.Wait()
		return cmd.ProcessState.ExitCode()
	}, stdin, nil
}

// run answers admiralw's exit code. It has no console, so everything it has to say goes to the log.
func run(args []string, h host) int {
	fs := flag.NewFlagSet("admiralw", flag.ContinueOnError)
	dir := fs.String("home", "", "Admiral's data folder")
	parseErr := fs.Parse(args)
	if *dir != "" {
		if err := os.Setenv("ADMIRAL_HOME", *dir); err != nil {
			return 1
		}
	}
	data, err := home.Resolve()
	if err != nil {
		return 1
	}
	logs := filepath.Join(data, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return 1
	}
	log, err := os.OpenFile(filepath.Join(logs, "admiral.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer log.Close()
	logf := func(format string, a ...any) {
		fmt.Fprintf(log, "%s %s\n", h.now().UTC().Format(time.RFC3339), fmt.Sprintf(format, a...))
	}
	if parseErr != nil {
		logf("admiralw: %v", parseErr)
		return 1
	}
	if h.elevated {
		// Refusing is not a failure.
		logf("admiralw: Admiral runs as you, not as administrator; not starting")
		return 0
	}
	server := filepath.Join(filepath.Dir(h.self), "admiral.exe")
	if _, err := os.Stat(server); err != nil {
		logf("admiralw: no admiral.exe beside it: %v", err)
		return 1
	}
	winservice.Supervisor{
		Start: func() (func() int, error) {
			wait, _, err := startServer(server, log)
			return wait, err
		},
		Now:   h.now,
		Sleep: h.sleep,
		Logf:  logf,
	}.Run()
	return 0
}

func main() {
	self, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	os.Exit(run(os.Args[1:], host{self: self, elevated: elevation.Current(), now: time.Now, sleep: time.Sleep}))
}
