// Command panebot is the pane program of the conformance suite: it stays alive until a gate file appears, then exits as the file says.
// With -tty it is a terminal program instead, doing what a command file says and reporting what reaches it.
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// The gate file holds an exit status, or "kill" to die by SIGKILL; panebot polls for it, so the test, not a delay, ends the pane.
func main() {
	if len(os.Args) == 4 && os.Args[1] == "-tty" {
		terminal(os.Args[2], os.Args[3])
		return
	}
	if len(os.Args) != 2 && len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: panebot <gate file> [<record file>] | -tty <command file> <report file>")
		os.Exit(2)
	}
	gate := os.Args[1]
	if len(os.Args) == 3 {
		record(os.Args[2])
	}
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		body, err := os.ReadFile(gate)
		if err != nil || !strings.HasSuffix(string(body), "\n") {
			continue // absent, or not fully written yet
		}
		what := strings.TrimSpace(string(body))
		if what == "kill" {
			self, err := os.FindProcess(os.Getpid())
			if err == nil {
				_ = self.Kill()
			}
			select {} // Kill is asynchronous on some systems
		}
		status, err := strconv.Atoi(what)
		if err != nil {
			fmt.Fprintf(os.Stderr, "panebot: gate says %q\n", what)
			os.Exit(2)
		}
		os.Exit(status)
	}
}

// record writes the variables a hook reads its pane from, whole or not at all.
func record(path string) {
	body := os.Getenv("ADMIRAL_TMUX_SOCKET") + "\n" + os.Getenv("ADMIRAL_PANE") + "\n"
	err := os.WriteFile(path+".part", []byte(body), 0o600)
	if err == nil {
		err = os.Rename(path+".part", path)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "panebot:", err)
		os.Exit(2)
	}
}
