//go:build unix

package cli

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestShipNoteLeavesTheContextOutWhenItsFileIsAPipe(t *testing.T) {
	alone := shipNoteContext(t, newShipNoteRig(t, "saltpaw-ii").run(t, sessionStartPayload))
	r := newShipNoteRig(t, "saltpaw-ii")
	path := r.contextFile(t, "saltpaw-ii", "x")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 1)
	go func() { out <- r.run(t, sessionStartPayload) }()
	select {
	case got := <-out:
		if note := shipNoteContext(t, got); note != alone {
			t.Errorf("note = %q, want the note as it is with no context file, %q", note, alone)
		}
	case <-time.After(5 * time.Second):
		// A writer releases the blocked open, so the goroutine ends before the test does.
		w, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		<-out
		_ = w.Close()
		t.Fatal("ship-note blocked on a pipe")
	}
}
