// AdmiralBot's waiting messages to a ship survive a restart.
package state

import (
	"strings"
	"testing"
	"time"
)

func TestAdmiralBotsMessagesToAShipSurviveARestartInTheOrderTheyStartedWaiting(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	// The two share a time, so only a sequence keeps their order.
	for _, m := range []struct{ session, id, text string }{
		{"calm-otter", "m-z", "first"},
		{"calm-otter", "m-a", "second\nline"},
		{"calm-otter", "m-q", "third"},
		{"brisk-heron", "m-h", "for another ship"},
	} {
		if err := s.AddAdmiralBotMessage(m.session, "work", m.id, m.text, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SettleAdmiralBotMessage("calm-otter", "m-z", MessageDelivered); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleAdmiralBotMessage("calm-otter", "m-q", MessageUndelivered); err != nil {
		t.Fatal(err)
	}
	s.Close()

	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := again.AdmiralBotMessages("calm-otter")
	want := []struct{ id, text, status string }{
		{"m-z", "first", MessageDelivered},
		{"m-a", "second\nline", MessageWaiting},
		{"m-q", "third", MessageUndelivered},
	}
	if len(got) != len(want) {
		t.Fatalf("messages after a restart = %+v, want %d", got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.ID != w.id || g.Text != w.text || g.Status != w.status || !g.At.Equal(at) {
			t.Errorf("message %d = %+v, want id %s, text %q, status %s, at %s", i, g, w.id, w.text, w.status, at)
		}
		if i > 0 && g.Seq <= got[i-1].Seq {
			t.Errorf("message %d has sequence %d, not after %d", i, g.Seq, got[i-1].Seq)
		}
	}
	if other := again.AdmiralBotMessages("brisk-heron"); len(other) != 1 || other[0].ID != "m-h" {
		t.Errorf("the other ship's messages = %+v, want its one", other)
	}
}

func TestAShipThatNoLongerExistsLosesItsSettledMessagesAndKeepsItsWaitingOnes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, session := range []string{"calm-otter", "brisk-heron", "lone-gull"} {
		for _, status := range []string{MessageDelivered, MessageUndelivered, MessageWaiting} {
			id := session + "-" + status
			if err := s.AddAdmiralBotMessage(session, "work", id, "go", at); err != nil {
				t.Fatal(err)
			}
			if session == "lone-gull" && status == MessageWaiting {
				status = MessageDelivered // a gone ship with nothing waiting
			}
			if err := s.SettleAdmiralBotMessage(session, id, status); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A later one, settled but still newer than what is dropped.
	if err := s.AddAdmiralBotMessage("brisk-heron", "work", "brisk-heron-newer", "go", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleAdmiralBotMessage("brisk-heron", "brisk-heron-newer", MessageDelivered); err != nil {
		t.Fatal(err)
	}

	s.DropSettledMessages(map[string]bool{"calm-otter": true}, at.Add(time.Minute))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	for session, want := range map[string]string{
		"calm-otter":  "calm-otter-delivered calm-otter-undelivered calm-otter-waiting",
		"brisk-heron": "brisk-heron-waiting brisk-heron-newer",
		"lone-gull":   "",
	} {
		var ids []string
		for _, m := range again.AdmiralBotMessages(session) {
			ids = append(ids, m.ID)
		}
		if got := strings.Join(ids, " "); got != want {
			t.Errorf("%s keeps %q, want %q", session, got, want)
		}
	}
}
