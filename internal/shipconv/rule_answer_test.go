package shipconv

// Allow rules answering a running Copilot ship's permission prompts over its --ui-server.

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

// ruledShip is the running Copilot ship "pilot" of fleet work, in a checkout with no origin, so its repo key is its real path.
type ruledShip struct {
	f        *fixture
	srv      *fakeUIServer
	path     string
	repo     string
	store    *allowrules.Store
	launched string // guarded by f.mu

	cards    chan permlog.Event
	ruled    chan string
	terminal chan string
}

func newRuledShip(t *testing.T, rules ...string) *ruledShip {
	t.Helper()
	f := newFixture(t)
	r := &ruledShip{f: f, srv: newFakeUIServer(t), repo: realTempDir(t), launched: "L1",
		cards: make(chan permlog.Event, 8), ruled: make(chan string, 8)}
	home := realTempDir(t)
	r.store = allowrules.Open(home)
	for _, rule := range rules {
		r.allow(t, rule)
	}
	r.path = f.seedCopilot()
	appendTo(t, r.path, toolStartLine("ev-1", callOf("req-1")))
	f.uiServerShip("pilot", r.path, r.srv.port())

	ship := func(session string) (ships.Ship, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		h, ok := f.harness[session]
		return ships.Ship{Session: session, Name: session, Fleet: "work", Harness: h, Dir: r.repo, Launched: r.launched, Status: ships.StatusUnderway}, ok
	}
	f.svc.ship = ship
	f.svc.liveShips = func() []ships.Ship {
		sh, _ := ship("pilot")
		return []ships.Ship{sh}
	}
	f.svc.moored = func(string) (ships.Ship, bool) { return ships.Ship{}, false }
	f.svc.rounds = func(ships.Ship) ([]moor.Round, error) { return nil, nil }
	f.svc.liveRound = func(ships.Ship) int { return 0 }
	f.svc.crew = func(ships.Ship, string) (sessionhost.Crew, string, bool) { return sessionhost.Crew{}, "", false }
	f.svc.Ships = &ships.Service{Launcher: &launcher.Launcher{Home: home},
		EventShip: func(string, string) (bool, bool, string, error) { return false, false, "", nil }}
	f.svc.reconcileEvery, f.svc.uiRetry = 20*time.Millisecond, 20*time.Millisecond
	f.svc.Permissions = func(_ string, evs []permlog.Event) {
		for _, ev := range evs {
			if ev.Ev == "card" {
				r.cards <- ev
			}
		}
	}
	f.svc.RuleAnswered = func(session string) { r.ruled <- session }
	r.terminal = terminalCalls(f)
	return r
}

func (r *ruledShip) allow(t *testing.T, rule string) {
	t.Helper()
	if err := r.store.Add("work", allowrules.Rule{Harness: "copilot", Repo: r.repo, Rule: rule}); err != nil {
		t.Fatal(err)
	}
}

// start runs the service as main does, with no client on any conversation.
func (r *ruledShip) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.f.svc.StartLive(ctx)
}

// dialed is the connection made with nobody watching the ship, attached and with nothing to recover.
func (r *ruledShip) dialed(t *testing.T) *wirePeer {
	t.Helper()
	peer, ok := r.srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("the ship's --ui-server was never dialed with no client open")
	}
	peer.attach()
	peer.recoverWith(nil)
	return peer
}

// callOf gives each prompt its own tool call, as the server does.
func callOf(requestID string) string { return "tc-" + requestID }

func commandsPrompt(requestID string, identifiers []string) map[string]any {
	return map[string]any{"kind": "commands", "commandIdentifiers": identifiers, "toolCallId": callOf(requestID)}
}

// asks sends the prompt for a shell command with these identifiers; change edits its permission request.
func (p *wirePeer) asks(requestID string, change map[string]any, identifiers ...string) {
	p.asksWith(requestID, change, nil, identifiers...)
}

// asksWith is asks with more fields on the event itself.
func (p *wirePeer) asksWith(requestID string, change, event map[string]any, identifiers ...string) {
	commands, segments := []map[string]any{}, []map[string]any{}
	for _, id := range identifiers {
		commands = append(commands, map[string]any{"identifier": id, "readOnly": false})
		segments = append(segments, map[string]any{"identifier": id, "fullCommandText": id, "hasUnboundExecutableContent": false})
	}
	request := map[string]any{"kind": "shell", "toolCallId": callOf(requestID), "commands": commands,
		"commandSegments": segments, "hasParseErrors": false,
		"hasWriteFileRedirection": false, "possibleUrls": []any{}}
	maps.Copy(request, change)
	data := map[string]any{"requestId": requestID, "permissionRequest": request, "promptRequest": commandsPrompt(requestID, identifiers)}
	maps.Copy(data, event)
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": sid, "event": map[string]any{
		"type": "permission.requested", "ephemeral": true, "id": "ask-" + requestID, "timestamp": "2026-01-02T03:04:08.000Z", "parentId": nil,
		"data": data}}})
}

// decided reads the next permission answer, checks it is for requestID with result kind, and replies success.
func (p *wirePeer) decided(requestID, kind string, success bool) {
	p.t.Helper()
	call := p.nextCall(permissionCall)
	params, _ := call["params"].(map[string]any)
	result, _ := params["result"].(map[string]any)
	if params["sessionId"] != sid || params["requestId"] != requestID || result["kind"] != kind {
		p.t.Fatalf("the permission answer sent was %v, want %s for %s", params, kind, requestID)
	}
	if kind == "approve-once" && len(result) != 1 {
		p.t.Errorf("result = %v, want only the kind", result)
	}
	p.send(map[string]any{"jsonrpc": "2.0", "id": call["id"], "result": map[string]any{"success": success}})
}

func received[T any](t *testing.T, ch chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("within 10s: %s never happened", what)
		panic("unreachable")
	}
}

func (r *ruledShip) wantRuleCard(t *testing.T, requestID, rule string) {
	t.Helper()
	card := received(t, r.cards, "the rule's card event")
	if card.ID != requestID || card.Rule != rule || card.Answer != permlog.Allow || card.Sent != "server" {
		t.Errorf("card event = %+v, want %s allowed by %s over the server", card, requestID, rule)
	}
}

// wantRuleAnswer also wants the stop cleared, so no other prompt may be open.
func (r *ruledShip) wantRuleAnswer(t *testing.T, requestID, rule string) {
	t.Helper()
	r.wantRuleCard(t, requestID, rule)
	if got := received(t, r.ruled, "RuleAnswered"); got != "pilot" {
		t.Errorf("RuleAnswered(%q), want pilot", got)
	}
}

func TestARuleAnswersARunningShipsPromptWithNoClientOpen(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	r.start(t)
	peer := r.dialed(t)

	peer.asks("req-1", nil, "go test")

	peer.decided("req-1", "approve-once", true)
	r.wantRuleAnswer(t, "req-1", "shell(go test)")
}

func TestAPromptNoRuleMayAnswerIsLeftForThePerson(t *testing.T) {
	r := newRuledShip(t, "shell(go test)", "shell(git push)", "shell(go:*)")
	r.start(t)
	peer := r.dialed(t)

	peer.asks("req-1", nil, "go vet") // only a prefix rule covers it
	peer.asks("req-2", nil, "git push")
	peer.asks("req-3", map[string]any{"hasWriteFileRedirection": true}, "go test")
	peer.asksWith("req-5", nil, map[string]any{"approvalPolicy": map[string]any{"hostAutoApprovalAllowed": false}}, "go test")
	peer.asks("req-4", nil, "go test")

	// The wire is in order, so an answer to an earlier prompt would be read first.
	peer.decided("req-4", "approve-once", true)
	r.wantRuleCard(t, "req-4", "shell(go test)")

	outcome := make(chan conversation.AnswerOutcome, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { outcome <- r.f.svc.Answer(ctx, "pilot", "req-1", conversation.Reject("not that")) }()
	peer.decided("req-1", "reject", true)
	if o := <-outcome; o.Status != conversation.Answered {
		t.Errorf("the person's answer with no conversation open = %+v, want answered", o)
	}
}

func TestARuleAnswerThatLostTheRaceRecordsAndClearsNothing(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	r.start(t)
	peer := r.dialed(t)

	peer.asks("req-1", nil, "go test")
	peer.decided("req-1", "approve-once", false)
	peer.permissionEvent("permission.completed", "req-1", callOf("req-1")) // the terminal's answer that won
	peer.asks("req-2", nil, "go test")
	peer.decided("req-2", "approve-once", true)

	r.wantRuleAnswer(t, "req-2", "shell(go test)")
	if len(r.cards) != 0 || len(r.ruled) != 0 {
		t.Errorf("the lost race left %d more card events and %d more clears", len(r.cards), len(r.ruled))
	}
}

func TestARuleAnswerLeavesTheStopWhileAnotherPermissionPromptIsOpen(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	r.start(t)
	peer := r.dialed(t)

	peer.asks("req-1", nil, "go vet")
	for _, id := range []string{"req-2", "req-3"} {
		peer.asks(id, nil, "go test")
		peer.decided(id, "approve-once", true)
		received(t, r.cards, "the card event of "+id)
		peer.permissionEvent("permission.completed", id, callOf(id))
	}
	if len(r.ruled) != 0 {
		t.Errorf("RuleAnswered was called while req-1 is still asking")
	}

	peer.permissionEvent("permission.completed", "req-1", callOf("req-1"))
	wantTerminalCall(t, r.terminal)
}

func TestARestrictedShipsPromptIsNotAnswered(t *testing.T) {
	for _, c := range []struct {
		name       string
		restricted bool
		unreadable error
	}{
		{"a restricted ship", true, nil},
		{"a ship whose trigger record can't be read", false, errors.New("no trigger record")},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRuledShip(t, "shell(go test)")
			var judged atomic.Int32
			// Only the first prompt is judged restricted, so the second's answer shows the first was decided.
			r.f.svc.Ships.EventShip = func(string, string) (bool, bool, string, error) {
				if judged.Add(1) == 1 {
					return c.restricted, false, "", c.unreadable
				}
				return false, false, "", nil
			}
			r.start(t)
			s := openOn(t, r.f, r.srv, r.path, nil)

			s.peer.asks("req-1", nil, "go test")
			s.peer.asks("req-2", nil, "go test")

			s.peer.decided("req-2", "approve-once", true)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			done := make(chan conversation.AnswerOutcome, 1)
			go func() { done <- r.f.svc.Answer(ctx, "pilot", "req-1", conversation.Reject("no")) }()
			s.peer.decided("req-1", "reject", true)
			<-done
		})
	}
}

func TestOnlyAShipKnownToBeUnrestrictedMayBeAnsweredByRule(t *testing.T) {
	answers := func(restricted, fromEvent bool, tier string, err error) func(string, string) (bool, bool, string, error) {
		return func(string, string) (bool, bool, string, error) { return restricted, fromEvent, tier, err }
	}
	for _, c := range []struct {
		name      string
		eventShip func(string, string) (bool, bool, string, error)
		may       bool
	}{
		{"an ordinary ship", answers(false, false, "", nil), true},
		{"an unrestricted event ship", answers(false, true, "T1", nil), true},
		{"a restricted ship", answers(true, true, "T3", nil), false},
		{"an unreadable trigger log", answers(false, false, "", errors.New("unreadable")), false},
		{"an event ship with no tier", answers(false, true, "", nil), false},
		{"nothing wired to say", nil, false},
	} {
		may, err := mayAnswerByRule(c.eventShip, "work", "pilot")
		if may != c.may {
			t.Errorf("%s: may = %v (%v), want %v", c.name, may, err, c.may)
		}
	}
}

// A failed git call makes the repo key the checkout's path, which matches no rule of a repo with an origin.
func TestARepoKeyReadThatFellBackToThePathIsReadAgain(t *testing.T) {
	r := newRuledShip(t)
	if err := r.store.Add("work", allowrules.Rule{Harness: "copilot", Repo: "octo/app", Rule: "shell(go test)"}); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	r.f.svc.repoKey = func(dir string) string {
		if reads.Add(1) == 1 {
			return dir
		}
		return "octo/app"
	}
	r.f.svc.liveReadEvery = 20 * time.Millisecond
	r.start(t)

	peer := r.dialed(t)
	peer.asks("req-1", nil, "go test")
	peer.decided("req-1", "approve-once", true)
}

func TestARuleAddedWhileTheShipRunsAnswersItsNextPrompt(t *testing.T) {
	r := newRuledShip(t)
	r.start(t)
	if _, ok := r.srv.accepted(quietWindow); ok {
		t.Fatal("a fleet with no allow rule for the repo was dialed with no client open")
	}

	r.allow(t, "shell(go test)")

	peer, ok := r.srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("adding the first rule never dialed the ship's --ui-server")
	}
	peer.attach()
	// A recovered prompt carries no permission request, so no rule can judge it.
	peer.recoverWith([]map[string]any{{"requestId": "req-1", "request": commandsPrompt("req-1", []string{"go test"})}})
	peer.asks("req-2", nil, "go test")

	peer.decided("req-2", "approve-once", true)
	r.wantRuleCard(t, "req-2", "shell(go test)")
}

func TestARelaunchedShipsPromptsAreStillAnswered(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	r.start(t)
	r.dialed(t)

	r.f.mu.Lock()
	r.launched = "L2"
	r.f.mu.Unlock()

	peer := r.dialed(t)
	peer.asks("req-1", nil, "go test")
	peer.decided("req-1", "approve-once", true)
}

func TestAClientThatOpensAfterRuleAnswersGetsNothingOld(t *testing.T) {
	r := newRuledShip(t, "shell(go test)")
	r.start(t)
	peer := r.dialed(t)
	peer.asks("req-1", nil, "go test")
	peer.decided("req-1", "approve-once", true)
	r.wantRuleAnswer(t, "req-1", "shell(go test)")
	peer.permissionEvent("permission.completed", "req-1", callOf("req-1"))
	peer.delta("m-old", "before")
	peer.asks("req-2", nil, "go vet")
	peer.permissionEvent("permission.completed", "req-2", callOf("req-2"))
	wantTerminalCall(t, r.terminal) // with no client open, the close is still reported

	sub := dial(t, serve(t, r.f))
	sub.send("conversation_open", "pilot")
	sub.opened("pilot")
	if _, ok := r.srv.accepted(quietWindow); ok {
		t.Fatal("opening the conversation dialed a second connection")
	}
	peer.delta("m-new", "after")

	for seen := false; !seen; {
		items, _ := sub.next("the reply sent after the open")["items"].([]any)
		for _, it := range items {
			o := it.(map[string]any)
			if o["text"] != "after" {
				t.Errorf("the new client was pushed %v, from before it opened", o)
			}
			seen = seen || o["text"] == "after"
		}
	}
	wantNoMoreTerminalCalls(t, &permissionShip{peer: peer}, r.terminal)
	if len(r.ruled) != 0 {
		t.Errorf("opening the conversation cleared a stop again")
	}
}

// realTempDir is a temp dir by the path a checkout's repo key names it.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
