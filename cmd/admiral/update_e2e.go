//go:build e2e

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// The test build points the update check at a local releases server and gives it a running version, since make build stamps
// none; without both it requests nothing, so no run reaches GitHub. A release is built without this file.
// The version "cellar" reads it from the Cellar/admiral/<v>/ directory the binary runs from, so a restart onto a newly
// poured keg reports the new version.
func updateSeam(version string) (baseURL, running string, on bool) {
	baseURL, running = os.Getenv("ADMIRAL_UPDATE_TEST_URL"), os.Getenv("ADMIRAL_UPDATE_TEST_VERSION")
	if running == "cellar" {
		running = cellarVersion()
	}
	return baseURL, running, baseURL != "" && running != ""
}

// cellarVersion resolves symlinks first, as main does, since after an exec of the stable path the executable can be the link.
func cellarVersion() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	parts := strings.Split(filepath.ToSlash(exe), "/")
	for i := len(parts) - 3; i >= 0; i-- {
		if parts[i] == "Cellar" && parts[i+1] == "admiral" {
			return parts[i+2]
		}
	}
	return ""
}
