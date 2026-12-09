package main

import (
	"errors"
	"os/exec"
	"strings"
)

// restartArgs is the argument list the restarted Admiral runs with: args, with a --listen port of 0 replaced by bound, the address this one listens on.
func restartArgs(args []string, bound string) []string {
	out := append([]string(nil), args...)
	for i, a := range out {
		name, value, joined := strings.Cut(a, "=")
		if name != "--listen" && name != "-listen" {
			continue
		}
		switch {
		case joined && isPortZero(value):
			out[i] = name + "=" + bound
		case !joined && i+1 < len(out) && isPortZero(out[i+1]):
			out[i+1] = bound
		}
	}
	return out
}

// isPortZero is whether addr is host:0, the kernel-drawn port that a restart must not draw again.
func isPortZero(addr string) bool { return strings.HasSuffix(addr, ":0") }

// brewPrefix asks brew for a prefix, for the stable-path lookup.
func brewPrefix(args ...string) (string, error) {
	brew, ok := findBrew()
	if !ok {
		return "", errors.New("brew not found")
	}
	out, err := exec.Command(brew, args...).Output()
	return string(out), err
}
