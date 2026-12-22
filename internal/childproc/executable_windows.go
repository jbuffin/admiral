package childproc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Executable is the program at path, or false when nothing there can run. Windows has no
// execute bit: the extension decides, and a path without one takes those of PATHEXT.
func Executable(path string) (string, bool) {
	// A bare name would resolve against whatever the cwd is.
	if !strings.ContainsAny(path, `:\/`) {
		return path, false
	}
	exts := RunnableExts(os.Getenv("PATHEXT"))
	names := []string{path}
	if !slices.Contains(exts, strings.ToLower(filepath.Ext(path))) {
		names = names[:0]
		for _, ext := range exts {
			names = append(names, path+ext)
		}
	}
	for _, name := range names {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return name, true
		}
	}
	return path, false
}
