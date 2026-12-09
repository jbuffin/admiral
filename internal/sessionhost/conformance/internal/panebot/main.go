// Command panebot is the pane program of the conformance suite: it stays alive until a gate file appears, then exits as the file says.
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
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: panebot <gate file>")
		os.Exit(2)
	}
	gate := os.Args[1]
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
