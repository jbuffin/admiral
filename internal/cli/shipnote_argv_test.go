package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The whole argv is pinned: without -S the stamp would go to tmux's default server.
func TestShipNoteWritesItsStampOnTheNamedServer(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '"+log+"'; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", "/ships/tmux.sock,4242,0")
	t.Setenv("TMUX_PANE", "%7")
	t.Setenv("ADMIRAL_SHIP", "")

	if err := ShipNote(nil, IO{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	want := []string{"-u", "-f", "/dev/null", "-S", "/ships/tmux.sock", "set-option", "-p", "-t", "%7", "@admiral-activity"}
	stamp := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$`)
	if len(got) != len(want)+1 || strings.Join(got[:len(want)], " ") != strings.Join(want, " ") || !stamp.MatchString(got[len(want)]) {
		t.Errorf("tmux argv = %q, want %q and a UTC time", got, want)
	}
}
