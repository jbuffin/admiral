package sessionhost_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Paste is how a resume prompt of more than one line goes in, so its buffer keeps the name that says so.
func TestPasteLoadsAResumeBuffer(t *testing.T) {
	dir := t.TempDir()
	tmux, log := filepath.Join(dir, "tmux"), filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncat > /dev/null\n"
	if err := os.WriteFile(tmux, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := sessionhost.OpenAt(tmux, "unused").Paste(context.Background(), "%1", "one\ntwo", true); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	want := regexp.MustCompile(`^-u -f /dev/null -S unused load-buffer -b (admiral-resume-[0-9a-f]{16}) -$`)
	if len(lines) != 2 || !want.MatchString(lines[0]) {
		t.Fatalf("tmux was run as %q, want a load into an admiral-resume- buffer and its paste", lines)
	}
	buf := want.FindStringSubmatch(lines[0])[1]
	if paste := "-u -f /dev/null -S unused paste-buffer -p -r -d -b " + buf + " -t %1"; lines[1] != paste {
		t.Errorf("the paste was %q, want %q", lines[1], paste)
	}
}
