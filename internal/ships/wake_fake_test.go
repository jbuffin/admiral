package ships

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestTheWakeFakeGivesTwoStartsAtOnceTheirOwnRecords(t *testing.T) {
	t.Parallel()
	rec, bin := t.TempDir(), t.TempDir()
	exe := filepath.Join(rec, "fake-claude")
	testexe.Write(t, exe, wakeClaudeScript(rec))
	// The fake runs env after it picks its record and before it writes argv, so this holds each start in between.
	testexe.Write(t, filepath.Join(bin, "env"), "#!/bin/sh\necho held >&2\nread -r _\nexec /usr/bin/env\n")
	if err := os.WriteFile(filepath.Join(rec, "exit"), []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}

	var starts []*exec.Cmd
	var releases []io.Closer
	for range 2 {
		cmd := exec.CommandContext(t.Context(), exe)
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if line, err := bufio.NewReader(stderr).ReadString('\n'); line != "held\n" {
			t.Fatalf("the start said %q, %v, want it held", line, err)
		}
		starts, releases = append(starts, cmd), append(releases, stdin)
	}
	for _, c := range releases {
		_ = c.Close()
	}
	for _, cmd := range starts {
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"argv-1", "argv-2"} {
		if _, err := os.Stat(filepath.Join(rec, name)); err != nil {
			t.Errorf("no record %s: %v", name, err)
		}
	}
}
