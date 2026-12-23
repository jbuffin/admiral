package ships

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/outcomes"
)

func TestBotWakeSendIsNotHeldOnceItsRecordIsLost(t *testing.T) {
	quiet := func(string, ...any) {}
	closed := outcomes.New(t.TempDir(), quiet)
	closed.Close()
	notADir := filepath.Join(t.TempDir(), "outcomes")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	failing := outcomes.New(notADir, quiet)
	t.Cleanup(failing.Close)

	for name, log := range map[string]*outcomes.Writer{"dropped": closed, "failed to write": failing, "no outcome log": nil} {
		s := &Service{Outcomes: log}
		sent := conversation.NewSent("hello", 0, 5)
		s.holdBotSend("saltpaw", sent)
		s.launched(launcher.Request{Round: 1, BotSent: &sent}, &launcher.Launched{Session: "saltpaw"}, "")
		if log != nil {
			log.Flush()
		}
		if got := s.PendingBotSends("saltpaw"); len(got) != 0 {
			t.Errorf("%s: sends held = %v, want none", name, got)
		}
	}
}
