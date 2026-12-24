package conptyhost

import (
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// foldNames: Windows reads a variable's name in any case.
const foldNames = runtime.GOOS == "windows"

func sameName(a, b string, fold bool) bool { return a == b || fold && strings.EqualFold(a, b) }

// Windows' own =C:-style variables, which a client that splits at the first = reads as nameless.
var (
	windowsNamed    = regexp.MustCompile(`^=([A-Za-z]:|::|ExitCode|ExitCodeAscii)$`)
	windowsNameless = regexp.MustCompile(`^([A-Za-z]:|::|ExitCode|ExitCodeAscii)=`)
)

// checkEnvNames refuses a name that the program would read as part of another entry, or not at all.
func checkEnvNames(env map[string]string, windows bool) error {
	for _, name := range slices.Sorted(maps.Keys(env)) {
		switch {
		case windows && (windowsNamed.MatchString(name) || name == "" && windowsNameless.MatchString(env[name])):
		case name == "" || strings.ContainsAny(name, "=\x00"):
			return fmt.Errorf("sessionhost: %q is no environment variable name", name)
		}
	}
	return nil
}

// overlay sets src over dst, leaving one value per name.
func overlay(dst, src map[string]string, fold bool) {
	for name := range src {
		unset(dst, name, fold)
	}
	// Sorted, so of two spellings in src the upper-case one, which Admiral writes, comes first and counts.
	for _, name := range slices.Sorted(maps.Keys(src)) {
		if _, set := lookup(dst, name, fold); !set {
			dst[name] = src[name]
		}
	}
}

// unset removes every spelling of the name.
func unset(env map[string]string, name string, fold bool) {
	maps.DeleteFunc(env, func(k, _ string) bool { return sameName(k, name, fold) })
}

func lookup(env map[string]string, name string, fold bool) (string, bool) {
	if v, set := env[name]; set || !fold {
		return v, set
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		if sameName(k, name, fold) {
			return env[k], true
		}
	}
	return "", false
}
