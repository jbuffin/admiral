package cli

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// consoleInput opens the console's input, making a console first when the test process has none.
func consoleInput(t *testing.T) *os.File {
	t.Helper()
	f, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		if ok, _, callErr := windows.NewLazySystemDLL("kernel32.dll").NewProc("AllocConsole").Call(); ok == 0 {
			t.Fatalf("no console: open: %v, AllocConsole: %v", err, callErr)
		}
		f, err = os.OpenFile("CONIN$", os.O_RDWR, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestOnlyAConsoleIsATerminal(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "answers"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, c := range []struct {
		name string
		f    *os.File
		want bool
	}{
		{"the console", consoleInput(t), true},
		{"NUL", null, false},
		{"a pipe", r, false},
		{"a file", file, false},
	} {
		if got := isTerminal(c.f); got != c.want {
			t.Errorf("isTerminal(%s) = %v, want %v", c.name, got, c.want)
		}
	}
}
