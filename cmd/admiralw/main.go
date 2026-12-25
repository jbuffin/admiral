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
	if h.elevated {
		refuse(h)
		// Refusing is not a failure.
		return 0
	}
	var log *os.File
	// The home may only be usable later, on a drive not yet there at logon, say.
	open := func() (err error) {
		if log == nil {
			log, err = openLog()
		}
		return err
	}
	defer func() {
		if log != nil {
			_ = log.Close()
		}
	}()
	// Lost while there is no log to write it to.
	logf := func(format string, a ...any) {
		if log != nil {
			writeLine(log, h.now(), format, a...)
		}
	}
	_ = open()
	if parseErr != nil {
		logf("admiralw: %v", parseErr)
		return 1
	}
	server := filepath.Join(filepath.Dir(h.self), "admiral.exe")
	if _, err := os.Stat(server); err != nil {
		logf("admiralw: no admiral.exe beside it: %v", err)
		return 1
	}
	winservice.Supervisor{
		Start: func() (func() int, error) {
			if err := open(); err != nil {
				return nil, err
			}
			wait, _, err := startServer(server, log)
			return wait, err
		},
		Now:   h.now,
		Sleep: h.sleep,
		Logf:  logf,
	}.Run()
	return 0
}

func openLog() (*os.File, error) {
	data, err := home.Resolve()
	if err != nil {
		return nil, err
	}
	logs := filepath.Join(data, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return nil, err
	}
	return appendTo(filepath.Join(logs, "admiral.log"))
}

func appendTo(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

func writeLine(w io.Writer, at time.Time, format string, a ...any) {
	fmt.Fprintf(w, "%s %s\n", at.UTC().Format(time.RFC3339), fmt.Sprintf(format, a...))
}

// refuse logs why nothing starts. Administrator rights must not create a folder, or write through a link, that
// the user's account could have put there, so it says nothing unless logs is already a real folder.
func refuse(h host) {
	// Path, then Resolve: Resolve makes a missing home.
	data, err := home.Path()
	if err != nil {
		return
	}
	logs := filepath.Join(data, "logs")
	// A junction is irregular, not a link.
	if info, err := os.Lstat(logs); err != nil || !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return
	}
	if _, err := home.Resolve(); err != nil {
		return
	}
	log, err := appendTo(filepath.Join(logs, "admiral.log"))
	if err != nil {
		return
	}
	defer log.Close()
	writeLine(log, h.now(), "admiralw: Admiral runs as you, not as administrator; not starting")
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
