package childproc

import (
	"os"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
)

// Executable is the program at path, or false when nothing there can run. Windows has no
// execute bit: the extension decides, and a path without one takes those of PATHEXT.
func Executable(path string) (string, bool) {
	// A bare name would resolve against whatever the cwd is.
	if !strings.ContainsAny(path, `:\/`) {
		return path, false
	}
	pathext, _ := childenv.Lookup(childenv.Base(), "PATHEXT")
	for _, name := range WindowsNames(path, pathext) {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return name, true
		}
	}
	return path, false
}
