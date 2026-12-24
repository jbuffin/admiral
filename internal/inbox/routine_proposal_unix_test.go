//go:build unix

package inbox_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

func TestAnAnswerThatIsAPipeDoesNotSayTheProposalMovedOn(t *testing.T) {
	s, home, _, _ := routineInbox(t)
	id := publish(t, s, routineProposal("t1", time.Now().Add(24*time.Hour)))
	answer := filepath.Join(shipDir(t, home, inbox.AdmiralSession), id+".answer.json")
	const expired = `{"expired":true}`
	if err := os.WriteFile(answer, []byte(expired), 0o600); err != nil {
		t.Fatal(err)
	}
	if moved, _ := s.MovedOn(inbox.AdmiralSession, id); !moved {
		t.Fatal("an expired answer in a regular file was not read")
	}

	if err := os.Remove(answer); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(answer, 0o600); err != nil {
		t.Fatal(err)
	}
	// The open read end keeps the written bytes in the pipe, so a reader gets them and then EOF without blocking.
	hold, err := os.OpenFile(answer, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	w, err := os.OpenFile(answer, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.WriteString(expired)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	if moved, launching := s.MovedOn(inbox.AdmiralSession, id); moved || launching {
		t.Errorf("MovedOn = %v, %v; want a pipe left unread", moved, launching)
	}
}
