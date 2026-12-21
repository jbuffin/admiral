package inbox_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

// Chat questions written and dismissed through the inbox package.

const chatAsk = `{"title":"Which branch?","questions":[{"id":"q1","text":"Which branch?","multi":false,"options":[{"label":"main"}]}]}`

func chatRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	home := t.TempDir()
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, home
}

func TestAFleetsTwentyFirstUnansweredChatQuestionIsRefusedForEveryWriterAndOtherFleetsAreUnaffected(t *testing.T) {
	root, _ := chatRoot(t)
	for i := range 20 {
		if _, err := inbox.WriteQuestion(root, "home", []byte(chatAsk)); err != nil {
			t.Fatalf("question %d: %v", i+1, err)
		}
	}
	_, err := inbox.WriteQuestion(root, "home", []byte(chatAsk))
	var qe *inbox.QuestionError
	if !errors.As(err, &qe) || !strings.Contains(qe.Msg, "20") {
		t.Fatalf("the 21st question = %v, want a *QuestionError naming 20", err)
	}
	if _, err := inbox.WriteQuestionAs(root, "home", "20260101T000000-aaaaaaaa", []byte(chatAsk)); !errors.As(err, &qe) {
		t.Errorf("the 21st question under a chosen id = %v, want the same refusal", err)
	}
	if _, err := inbox.WriteQuestion(root, "work", []byte(chatAsk)); err != nil {
		t.Errorf("another fleet's first question = %v, want it written", err)
	}
}

func TestACampaignProposalIsWrittenPastTheCapOfTwentyQuestions(t *testing.T) {
	root, _ := chatRoot(t)
	for range 20 {
		if _, err := inbox.WriteQuestion(root, "home", []byte(chatAsk)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := inbox.WriteQuestionAs(root, "home", "campaign-w1-ab12-1", []byte(chatAsk)); err != nil {
		t.Errorf("a campaign- id with 20 questions open = %v, want it written", err)
	}
}

func TestWriteQuestionAsKeepsTheContextAndRefusesOneOver2000Bytes(t *testing.T) {
	root, home := chatRoot(t)
	body := func(ctx string) []byte {
		return []byte(`{"title":"Which branch?","context":"` + ctx + `","questions":[{"id":"q1","text":"Which branch?","multi":false,"options":[{"label":"main"}]}]}`)
	}
	id, err := inbox.WriteQuestionAs(root, "home", "20260101T000000-bbbbbbbb", body("PR 41 is green."))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, "chat", "home", "questions", id+".json"))
	if err != nil || !strings.Contains(string(b), `"context":"PR 41 is green."`) {
		t.Errorf("the question file = %s (%v), want it to carry the context", b, err)
	}
	var qe *inbox.QuestionError
	if _, err := inbox.WriteQuestion(root, "home", body(strings.Repeat("a", 2001))); !errors.As(err, &qe) || !strings.Contains(qe.Msg, "2000") {
		t.Errorf("2001 bytes of context = %v, want a *QuestionError naming 2000", err)
	}
	if _, err := inbox.WriteQuestion(root, "home", body(strings.Repeat("a", 2000))); err != nil {
		t.Errorf("2000 bytes of context = %v, want it written", err)
	}
}

func TestRemovingAChatQuestionAsksTheChatToDropItAndSettlesNothingInTheInbox(t *testing.T) {
	s, _, srv := newInbox(t)
	var gotSession, gotID string
	s.RemoveChat = func(session, id string) error { gotSession, gotID = session, id; return nil }
	code, text := post(t, srv.URL+"/api/inbox/_chat-home/20260101T000000-cccccccc/remove", "")
	if code != 200 {
		t.Fatalf("remove = %d %s, want 200", code, text)
	}
	if gotSession != "_chat-home" || gotID != "20260101T000000-cccccccc" {
		t.Errorf("the chat was asked to drop %q %q, want _chat-home and the question's id", gotSession, gotID)
	}
}

func TestRemovingAChatQuestionTheChatDoesNotHaveIs404(t *testing.T) {
	s, _, srv := newInbox(t)
	s.RemoveChat = func(string, string) error { return inbox.ErrNotFound }
	if code, text := post(t, srv.URL+"/api/inbox/_chat-home/20260101T000000-dddddddd/remove", ""); code != 404 {
		t.Errorf("remove of a missing chat question = %d %s, want 404", code, text)
	}
}
