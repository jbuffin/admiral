//go:build e2e

package main

import (
	"os"
	"strings"
)

// findBrew in the test build is exactly the brew ADMIRAL_E2E_BREW names, and none when unset, so no test reaches the real one.
func findBrew() (string, bool) {
	p := os.Getenv("ADMIRAL_E2E_BREW")
	return p, p != ""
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
