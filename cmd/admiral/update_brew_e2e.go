//go:build e2e

package main

import (
	"os"
	"os/exec"
	"strings"

	"github.com/jbuffin/admiral/internal/update"
)

// findBrew in the test build is exactly the brew ADMIRAL_E2E_BREW names, so no test reaches the real one; an empty value is no brew.
func findBrew() (string, bool) {
	if p, set := os.LookupEnv("ADMIRAL_E2E_BREW"); set {
		return p, p != ""
	}
	return update.FindBrew(exec.LookPath, update.Exists)
}

// restartEnv keeps the LAN port the kernel drew, so the restarted Admiral listens where the test's LAN peer expects it.
func restartEnv(env []string) []string {
	lanMu.Lock()
	defer lanMu.Unlock()
	if lanDrawn == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "ADMIRAL_E2E_LAN_PORT=") {
			out = append(out, kv)
		}
	}
	return append(out, "ADMIRAL_E2E_LAN_PORT="+lanDrawn)
}
