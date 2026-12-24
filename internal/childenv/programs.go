package childenv

import (
	"slices"
	"strings"
)

// programExts are the extensions Windows starts a process from.
var programExts = []string{".com", ".exe", ".bat", ".cmd"}

// RunnableExts are the extensions of pathext a process can be started from, in its order; all four when it is empty.
func RunnableExts(pathext string) []string {
	if pathext == "" {
		return slices.Clone(programExts)
	}
	var out []string
	for _, e := range strings.Split(strings.ToLower(pathext), ";") {
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if slices.Contains(programExts, e) {
			out = append(out, e)
		}
	}
	return out
}

// windowsExt reads either separator on any host, which filepath.Ext does not.
func windowsExt(p string) string {
	if i := strings.LastIndexAny(p, `.\/`); i >= 0 && p[i] == '.' {
		return strings.ToLower(p[i:])
	}
	return ""
}

// IsProgramName reports whether p already has an extension Windows starts, whatever PATHEXT lists.
func IsProgramName(p string) bool { return slices.Contains(programExts, windowsExt(p)) }

// IsBatch reports whether Windows would hand p to cmd.exe.
func IsBatch(p string) bool {
	ext := windowsExt(p)
	return ext == ".cmd" || ext == ".bat"
}

// WindowsNames are the files p may name on Windows: p itself, else p with each of pathext's extensions.
func WindowsNames(p, pathext string) []string {
	if IsProgramName(p) {
		return []string{p}
	}
	var out []string
	for _, ext := range RunnableExts(pathext) {
		out = append(out, p+ext)
	}
	return out
}

// WindowsAbs reports whether p names one place on Windows, on any host.
func WindowsAbs(p string) bool {
	sep := func(c byte) bool { return c == '\\' || c == '/' }
	return len(p) >= 3 && p[1] == ':' && sep(p[2]) || len(p) >= 2 && sep(p[0]) && sep(p[1])
}

// SplitWindowsPath splits at semicolons outside quotes, as Windows reads PATH.
func SplitWindowsPath(list string) []string {
	var out []string
	var dir strings.Builder
	quoted := false
	for _, r := range list {
		switch {
		case r == '"':
			quoted = !quoted
		case r == ';' && !quoted:
			out = append(out, dir.String())
			dir.Reset()
		default:
			dir.WriteRune(r)
		}
	}
	return append(out, dir.String())
}
