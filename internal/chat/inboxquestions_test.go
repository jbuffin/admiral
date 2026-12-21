package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Chat questions that wait in the Inbox: stored context, the cap, the answer turn, expiry and dismissal.

func askWith(title, context string) string {
	b, _ := json.Marshal(map[string]any{"title": title, "context": context, "questions": []map[string]any{
		{"id": "q1", "text": title, "multi": false, "options": []map[string]string{{"label": "main"}, {"label": "dev"}}}}})
	return string(b)
}

func (r *briefRig) ask(t *testing.T, fleet, title string) string {
	t.Helper()
	var got struct{ ID string }
	if err := json.Unmarshal(r.post(t, "/api/chat/questions", askWith(title, ""), fleet).Body.Bytes(), &got); err != nil || got.ID == "" {
		t.Fatalf("ask %q: no id", title)
	}
	return got.ID
}

func (r *briefRig) tryAsk(fleet, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/chat/questions", strings.NewReader(body))
	req = req.WithContext(actorFleet(fleet))
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

func (r *briefRig) answerBody(id string) inbox.QuestionRequest {
	return inbox.QuestionRequest{Answers: map[string]inbox.QuestionAnswer{"q1": {Choice: json.RawMessage(`"main"`), Other: "the release branch"}}, Note: "ship it today"}
}

// turnTexts reads the queued turns' text from the file the queue persists in.
func (r *briefRig) turnTexts(fleet string) map[string]string {
	b, _ := os.ReadFile(filepath.Join(r.home, "chat", fleet, turnsFile))
	var f struct {
		Queue []struct{ ID, Text string }
	}
	_ = json.Unmarshal(b, &f)
	out := map[string]string{}
	for _, q := range f.Queue {
		out[q.ID] = q.Text
	}
	return out
}

func TestAChatQuestionKeepsItsContextAndTheInboxListingCarriesItWithTheChoices(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	var got struct{ ID string }
	body := r.post(t, "/api/chat/questions", askWith("Which branch?", "PR 41 is green; main has two more commits."), "home").Body.Bytes()
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	items := r.WaitingQuestions()
	if len(items) != 1 {
		t.Fatalf("waiting questions = %d, want 1", len(items))
	}
	var ctx string
	if err := json.Unmarshal(items[0].Field("context"), &ctx); err != nil || ctx != "PR 41 is green; main has two more commits." {
		t.Errorf("the Inbox item's context = %q (%v), want the context AdmiralBot sent", ctx, err)
	}
	if b, _ := json.Marshal(items[0]); !strings.Contains(string(b), `"dev"`) {
		t.Errorf("the Inbox item = %s, want its choices", b)
	}
}

func TestAChatQuestionOverTheContextOrTheCapIsRefusedWithAClientError(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	rec := r.tryAsk("home", askWith("Which branch?", strings.Repeat("a", 2001)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "2000") {
		t.Errorf("a context over the limit = %d %s, want 400 naming 2000", rec.Code, rec.Body)
	}
	for i := range 20 {
		r.ask(t, "home", fmt.Sprintf("Question %d?", i))
	}
	rec = r.tryAsk("home", askWith("One too many?", ""))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "20") {
		t.Errorf("the 21st unanswered question = %d %s, want 400 naming 20", rec.Code, rec.Body)
	}
}

func TestUnansweredQuestionsAreNeverCrowdedOutByAnsweredOnes(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	var ids []string
	for i := range 20 {
		ids = append(ids, r.ask(t, "home", fmt.Sprintf("Old %d?", i)))
	}
	for _, id := range ids {
		if err := r.AnswerQuestion(sessionhost.ChatSession("home"), id, r.answerBody(id)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		r.ask(t, "home", fmt.Sprintf("New %d?", i))
	}
	r.chat("home").questions(true)
	if got := len(r.WaitingQuestions()); got != 20 {
		t.Errorf("waiting questions = %d, want all 20 unanswered ones: answered ones must not push them out of the listing", got)
	}
}

func TestAnsweringAChatQuestionQueuesOneAnswerTurnWhicheverRouteAnswersIt(t *testing.T) {
	t.Parallel()
	routes := map[string]func(r *briefRig, t *testing.T, id string){
		"the Inbox route": func(r *briefRig, t *testing.T, id string) {
			if err := r.AnswerQuestion(sessionhost.ChatSession("home"), id, r.answerBody(id)); err != nil {
				t.Fatal(err)
			}
		},
		"the chat card route": func(r *briefRig, t *testing.T, id string) {
			b, _ := json.Marshal(r.answerBody(id))
			req := httptest.NewRequest("POST", "/api/chat/home/questions/"+id+"/answer", strings.NewReader(string(b)))
			rec := httptest.NewRecorder()
			r.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", rec.Code, rec.Body)
			}
		},
	}
	for name, answer := range routes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newBriefRig(t)
			id := r.post2(t, "home", askWith("Which branch?", "PR 41 is green."))
			answer(r, t, id)
			turns := r.turnTexts("home")
			text, ok := turns["answer-"+id]
			if len(turns) != 1 || !ok {
				t.Fatalf("queued turns = %v, want exactly answer-%s", turns, id)
			}
			if !strings.HasPrefix(text, "[Answer: "+id+"]") {
				t.Errorf("the turn starts %q, want [Answer: %s]", text[:min(len(text), 40)], id)
			}
			for _, want := range []string{"Which branch?", "PR 41 is green.", "main", "the release branch", "ship it today"} {
				if !strings.Contains(text, want) {
					t.Errorf("the answer turn lacks %q:\n%s", want, text)
				}
			}
		})
	}
}

func TestAnsweringACampaignProposalQueuesNoTurn(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	propose(t, r, "home")
	r.reply(t, "home", propID, choice(commitments.ProposalYes))
	if turns := r.turnTexts("home"); len(turns) != 0 {
		t.Errorf("queued turns = %v, want none: the runner reads a proposal's answer", turns)
	}
}

func TestANewChatKeepsUnansweredQuestionsDropsAnsweredOnesAndALaterAnswerStillQueuesItsTurn(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	open := r.post2(t, "home", askWith("Still open?", ""))
	done := r.post2(t, "home", askWith("Already answered?", ""))
	if err := r.AnswerQuestion(sessionhost.ChatSession("home"), done, r.answerBody(done)); err != nil {
		t.Fatal(err)
	}
	r.WithdrawQuestions("home")
	if _, err := os.Stat(r.questionPath("home", open)); err != nil {
		t.Errorf("the unanswered question after a new chat: %v, want it kept", err)
	}
	if _, err := os.Stat(r.questionPath("home", done)); !os.IsNotExist(err) {
		t.Errorf("the answered question after a new chat: %v, want it gone", err)
	}
	if got := len(r.WaitingQuestions()); got != 1 {
		t.Errorf("waiting questions after a new chat = %d, want 1", got)
	}
	if err := r.AnswerQuestion(sessionhost.ChatSession("home"), open, r.answerBody(open)); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.turnTexts("home")["answer-"+open]; !ok {
		t.Errorf("answering after the new chat queued %v, want answer-%s", r.turnTexts("home"), open)
	}
}

func TestAWaitingCallThatReceivesTheAnswerDropsTheQueuedAnswerTurn(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	id := r.post2(t, "home", askWith("Which branch?", ""))
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/chat/questions/"+id+"/answer?wait=3", nil).WithContext(actorFleet("home"))
		r.mux.ServeHTTP(rec, req)
		got <- rec
	}()
	if err := r.AnswerQuestion(sessionhost.ChatSession("home"), id, r.answerBody(id)); err != nil {
		t.Fatal(err)
	}
	if rec := <-got; !strings.Contains(rec.Body.String(), `"answered"`) {
		t.Fatalf("the waiting call = %s, want the answer", rec.Body)
	}
	if turns := r.turnTexts("home"); len(turns) != 0 {
		t.Errorf("queued turns = %v, want none: the waiting call already has the answer", turns)
	}
}

func TestAnUnansweredQuestionExpiresAfterSevenDaysAndAnAnsweredOneSevenDaysAfterItsAnswerWithoutATurn(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	now := time.Now()
	r.Now = func() time.Time { return now }
	var moved atomic.Int32
	r.OnQuestions = func() { moved.Add(1) }
	open := r.post2(t, "home", askWith("Never answered?", ""))
	done := r.post2(t, "home", askWith("Answered?", ""))
	if err := r.AnswerQuestion(sessionhost.ChatSession("home"), done, r.answerBody(done)); err != nil {
		t.Fatal(err)
	}
	fc := r.chat("home")
	fc.broadcast()
	sweep := func() { fc.questions(true); fc.broadcast() }
	exists := func(id string) bool { _, err := os.Stat(r.questionPath("home", id)); return err == nil }

	now = now.Add(7*24*time.Hour - time.Hour)
	sweep()
	if !exists(open) || !exists(done) {
		t.Fatalf("after 6 days 23 hours: open kept=%v answered kept=%v, want both kept", exists(open), exists(done))
	}
	moved.Store(0)
	now = now.Add(2 * time.Hour)
	sweep()
	if exists(open) || exists(done) {
		t.Errorf("after 7 days: open kept=%v answered kept=%v, want both gone", exists(open), exists(done))
	}
	if moved.Load() == 0 {
		t.Errorf("the Inbox was not told its questions changed after the sweep")
	}
	if got := len(r.WaitingQuestions()); got != 0 {
		t.Errorf("waiting questions after expiry = %d, want 0", got)
	}
	logged := map[string]chatlog.Entry{}
	for _, m := range fc.recent() {
		logged[m.ID] = chatlog.Entry{Kind: m.Kind, Text: m.Text}
	}
	if a := logged["a-"+done]; a.Kind != chatlog.KindAnswer {
		t.Errorf("log %+v, want the expired answered question's answer entry kept", logged)
	}
	if turns := r.turnTexts("home"); len(turns) != 1 {
		t.Errorf("queued turns = %v, want only the answer turn from the answer, none from expiry", turns)
	}
}

func TestAnAnsweredQuestionPastTheListingCapStillExpiresSevenDaysAfterItsAnswer(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	now := time.Now()
	r.Now = func() time.Time { return now }
	var ids []string
	for i := range maxQuestions + 3 {
		id := r.post2(t, "home", askWith(fmt.Sprintf("Answered %d?", i), ""))
		if err := r.AnswerQuestion(sessionhost.ChatSession("home"), id, r.answerBody(id)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	fc := r.chat("home")
	fc.questions(true)
	now = now.Add(7*24*time.Hour + time.Hour)
	fc.questions(true)
	fc.questions(true)
	for _, id := range ids {
		if _, err := os.Stat(r.questionPath("home", id)); err == nil {
			t.Errorf("answered question %s is still there after 7 days, want it gone whether or not the listing showed it", id)
		}
	}
}

func TestRemovingAChatQuestionFromTheInboxDropsItQueuesNoTurnAndAWaitingCallReadsWithdrawn(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	id := r.post2(t, "home", askWith("Which branch?", ""))
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/chat/questions/"+id+"/answer?wait=3", nil).WithContext(actorFleet("home"))
		r.mux.ServeHTTP(rec, req)
		got <- rec
	}()
	if err := r.RemoveQuestion(sessionhost.ChatSession("home"), id); err != nil {
		t.Fatalf("RemoveQuestion = %v", err)
	}
	if _, err := os.Stat(r.questionPath("home", id)); !os.IsNotExist(err) {
		t.Errorf("the question file after Remove: %v, want gone", err)
	}
	if rec := <-got; !strings.Contains(rec.Body.String(), `"withdrawn"`) {
		t.Errorf("the waiting call = %s, want withdrawn", rec.Body)
	}
	if turns := r.turnTexts("home"); len(turns) != 0 {
		t.Errorf("queued turns = %v, want none: removing is not answering", turns)
	}
	if err := r.RemoveQuestion(sessionhost.ChatSession("home"), id); err == nil {
		t.Errorf("removing a question that is gone = nil, want not found")
	}
}

func TestAnInterruptKeepsAnUnansweredQuestionInTheInbox(t *testing.T) {
	r := newTurnRig(t, "claude")
	r.recordTmux()
	r.setState("working", "")
	id := r.askQuestion()
	interrupted(t, r.interrupt(), http.StatusOK, true)
	if _, err := os.Stat(filepath.Join(r.svc.Home, "chat", "work", "questions", id+".json")); err != nil {
		t.Errorf("the question after an interrupt: %v, want it kept", err)
	}
	if got := len(r.svc.WaitingQuestions()); got != 1 {
		t.Errorf("waiting questions after an interrupt = %d, want 1", got)
	}
}

func TestAnAnswerTurnIsTypedOnAnIdleChatAndItDoesNotGateAdmiralBotsWrites(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	id := r.askQuestion()
	r.answerQuestion(id)
	want := "[Answer: " + id + "]"
	r.tickUntil("the answer turn typed once", r.typedOnce(want))
	if cannotAct(r.svc, "work") {
		t.Errorf("TurnCantAct = true while the answer turn is active, want false: AdmiralBot acts on an answer")
	}
	r.promptStarts()
	if cannotAct(r.svc, "work") {
		t.Errorf("TurnCantAct = true while the answer turn runs, want false")
	}
	r.turnEnds()
}

func TestAnAsyncQuestionLeavesTheChatIdleAndOnlyAWaitingCallMakesItWaiting(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	r.setState("idle", "")
	id := r.askQuestion()
	if got := r.fc.currentFresh().State; got != "idle" {
		t.Fatalf("state with an async question open = %q, want idle: nothing waits on it", got)
	}
	done := r.waitOn(id)
	if got := r.fc.currentFresh().State; got != "waiting" {
		t.Fatalf("state while a call waits on the question = %q, want waiting", got)
	}
	r.answerQuestion(id)
	<-done
	if got := r.fc.currentFresh().State; got == "waiting" {
		t.Errorf("state after the waiting call got its answer = %q, want not waiting", got)
	}
}

func actorFleet(fleet string) context.Context {
	return actor.WithFleet(context.Background(), fleet)
}

// post2 asks as AdmiralBot of fleet and returns the question's id.
func (r *briefRig) post2(t *testing.T, fleet, body string) string {
	t.Helper()
	var got struct{ ID string }
	if err := json.Unmarshal(r.post(t, "/api/chat/questions", body, fleet).Body.Bytes(), &got); err != nil || got.ID == "" {
		t.Fatalf("ask: no id")
	}
	return got.ID
}

// waitOn starts a call that waits on the question and returns once it has registered, which OnQuestions reports.
func (r *turnRig) waitOn(id string) (done <-chan struct{}) {
	r.t.Helper()
	registered := make(chan struct{})
	var once sync.Once
	r.svc.OnQuestions = func() {
		r.fc.wmu.Lock()
		on := r.fc.waiters[id] > 0
		r.fc.wmu.Unlock()
		if on {
			once.Do(func() { close(registered) })
		}
	}
	mux := http.NewServeMux()
	r.svc.Routes(mux)
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		req := httptest.NewRequest("GET", "/api/chat/questions/"+id+"/answer?wait=100", nil).WithContext(actorFleet("work"))
		mux.ServeHTTP(httptest.NewRecorder(), req)
	}()
	<-registered
	return ch
}

func TestAQueuedItemWaitsWhileACallWaitsOnAChatQuestionAndIsTypedOnceItIsAnswered(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	id := r.askQuestion()
	done := r.waitOn(id)
	r.enqueue("a", "REPORT-A")
	r.hold("REPORT-A typed while a call waits on a question", func() bool { return r.typed("REPORT-A") > 0 })
	r.answerQuestion(id)
	<-done
	r.tickUntil("REPORT-A typed after the answer", r.typedOnce("REPORT-A"))
}

func TestAnInterruptEndsTheWaitOfACallOnAQuestionButKeepsTheQuestion(t *testing.T) {
	r := newTurnRig(t, "claude")
	r.recordTmux()
	r.setState("working", "")
	id := r.askQuestion()
	done := r.waitOn(id)
	interrupted(t, r.interrupt(), http.StatusOK, true)
	if _, err := os.Stat(filepath.Join(r.svc.Home, "chat", "work", "questions", id+".json")); err != nil {
		t.Fatalf("the question after an interrupt: %v, want it kept", err)
	}
	if got := r.fc.currentFresh().State; got == "waiting" {
		t.Errorf("state after an interrupt = %q, want not waiting: the turn that asked is over", got)
	}
	r.answerQuestion(id)
	<-done
	if !slices.Contains(r.svc.QueuedTurns("work"), "answer-"+id) {
		t.Errorf("queued turns after an answer that came past an interrupt = %v, want answer-%s: no call took the answer", r.svc.QueuedTurns("work"), id)
	}
}

func TestANewChatKeepsTheAnswerTurnOfAQuestionACallWasWaitingOn(t *testing.T) {
	r := newTurnRig(t, "claude")
	r.setState("working", "")
	id := r.askQuestion()
	done := r.waitOn(id)
	if code, _ := r.newChat(); code != http.StatusOK {
		t.Fatalf("New chat = %d, want 200", code)
	}
	r.answerQuestion(id)
	<-done
	if !slices.Contains(r.svc.QueuedTurns("work"), "answer-"+id) {
		t.Errorf("queued turns after an answer that came past a New chat = %v, want answer-%s", r.svc.QueuedTurns("work"), id)
	}
}

func TestAWaitingCallDuringATurnThatCantActLeavesTheAnswerTurnQueued(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	id := r.askQuestion()
	r.enqueue("a", "REPORT-A")
	r.tickUntil("REPORT-A typed", r.typedOnce("REPORT-A"))
	r.promptStarts()
	if !cannotAct(r.svc, "work") {
		t.Fatal("the report turn can act, want it fenced")
	}
	done := r.waitOn(id)
	r.answerQuestion(id)
	<-done
	if !slices.Contains(r.svc.QueuedTurns("work"), "answer-"+id) {
		t.Errorf("queued turns = %v, want answer-%s kept: a read in a turn that can't act must not cancel the engineer's answer", r.svc.QueuedTurns("work"), id)
	}
}

func TestAnAnswerTurnQueuedBeforeARestartIsStillOneAdmiralBotMayActOn(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	id := r.askQuestion()
	r.answerQuestion(id)
	r.svc = r.restart()
	r.tickUntil("the answer turn typed once", r.typedOnce("[Answer: "+id+"]"))
	if cannotAct(r.svc, "work") {
		t.Errorf("TurnCantAct = true for an answer turn delivered after a restart, want false: the acts flag is kept with the queued turn")
	}
}

func TestAScheduledResetIsNotHeldBackByAnAsyncChatQuestion(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	r.askQuestion()
	y, m, d := time.Now().Date()
	now := time.Date(y, m, d, 12, 0, 0, 0, time.Local)
	r.fc.resetTick(now)
	r.fc.resetTick(now.Add(25 * time.Hour))
	r.tickUntil("a scheduled reset began with an async question open: nothing waits on it", func() bool { return pasted(t, r.svc, r.fc) })
}

func TestAFlushIsNotCutShortByAnAsyncChatQuestion(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	r.svc.FlushWait = 20 * time.Second
	r.askQuestion()
	path := filepath.Join(r.fc.loginDirFor("claude"), "projects", "p", claudeSession+".jsonl")
	go endFlushTurn(t, r.svc, r.fc, path, nil)
	sess, _ := r.fc.session()
	if !r.fc.flush(sess.PaneID) {
		t.Error("the flush gave up with an async question open, want it to wait for its turn to end")
	}
}
