// A lost ship that cannot resume starts over under its own name, and one call resumes every lost ship that can.
package ships

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

const lostLineMarker = "conversation was lost"

// relaunchOrder is a source whose order can change or go between a launch and a relaunch.
type relaunchOrder struct {
	stubOrder
	text     *string
	gone     *bool
	launched *int
}

func newRelaunchOrder() relaunchOrder {
	text, gone, launched := "ORDER-TEXT-FIRST", false, 0
	return relaunchOrder{text: &text, gone: &gone, launched: &launched}
}

func (o relaunchOrder) Order(source, id string) (string, string, string, string, string, *launcher.Error) {
	if *o.gone {
		return "", "", "", "", "", &launcher.Error{Status: http.StatusNotFound, Msg: "no such order"}
	}
	return *o.text, "Fix it", "", "", "p", nil
}

func (o relaunchOrder) Launched(source, id string) { *o.launched++ }

type goneStack struct{ relaunchOrder }

func (goneStack) Stack(source, id string) (int, string, bool) { return 12, reviewStack, true }

func (r *wakeRig) starts(t *testing.T) int {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(r.rec, "slot-*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// mustRelaunch relaunches a ship that offers `fresh` and answers the harness's nth start.
func (r *wakeRig) mustRelaunch(t *testing.T, session string, nth int) (argv []string, env string) {
	t.Helper()
	if got := r.offered(t, session); got != "fresh" {
		t.Fatalf("recover = %q, want fresh", got)
	}
	rec := r.post(t, "/api/ships/"+session+"/relaunch")
	var body struct {
		Ship Ship `json:"ship"`
	}
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Ship.Session != session {
		t.Fatalf("POST relaunch = %d %s, want 201 naming %s as wake answers: a lost ship cannot be relaunched fresh", rec.Code, rec.Body, session)
	}
	return r.started(t, nth)
}

// wantNewConversation is the prompt of a start that names a conversation of its own and resumes none.
func wantNewConversation(t *testing.T, argv []string, old string) string {
	t.Helper()
	if slices.Contains(argv, "--resume") || slices.Contains(argv, old) {
		t.Errorf("argv = %q, want a new conversation, not %s", argv, old)
	}
	if id := sessionIDOf(t, argv); id == "" {
		t.Errorf("argv = %q, want a new --session-id", argv)
	}
	return prompt(argv)
}

// wantInOrder asserts each part is in s and starts after the one before it.
func wantInOrder(t *testing.T, s string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(strings.ToLower(s[at:]), strings.ToLower(p))
		if i < 0 {
			t.Errorf("prompt = %q, want %q after what comes before it in %q", s, p, parts)
			return
		}
		at += i + len(p)
	}
}

// lostShip launches saltpaw with mod, loses it with no transcript, and answers the ship and its first conversation.
func (r *wakeRig) lostShip(t *testing.T, mod func(*launcher.Request)) (Ship, string) {
	t.Helper()
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, mod)
	argv, _ := r.started(t, 1)
	r.loses(t, pass, sh)
	return sh, sessionIDOf(t, argv)
}

func (r *wakeRig) seedInbox(t *testing.T, session, name, body string) {
	t.Helper()
	_, dir, ok := launcher.ShipFiles(r.home, session)
	if !ok {
		t.Fatalf("%s has no ship files", session)
	}
	writeRef(t, filepath.Join(dir, name), body)
}

func TestALostShipRelaunchedFreshGetsANewConversationWithItsOrderReadAgain(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 1) // the cap is full of the lost ship itself, which must not turn it away
	orders := newRelaunchOrder()
	r.s.Orders = orders
	sh, old := r.lostShip(t, func(q *launcher.Request) {
		q.Source, q.OrderID, q.Prompt, q.Resources = "s", "o1", "", []string{"phone"}
	})
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Conversation = "" })
	*orders.text = "ORDER-TEXT-SECOND"

	argv, _ := r.mustRelaunch(t, sh.Session, 2)

	got := wantNewConversation(t, argv, old)
	wantInOrder(t, got, "ORDER-TEXT-SECOND", lostLineMarker)
	if *orders.launched != 1 {
		t.Errorf("the source was told of a launch %d times, want once: the order launched before the loss", *orders.launched)
	}
	listed, ok := r.listed(sh.Session)
	if !ok || listed.Name != sh.Name || listed.Status == StatusLost {
		t.Errorf("listed = %+v %v, want %s back under its own name", listed, ok, sh.Name)
	}
	woken := r.eventsOf(t, sh.Session, "woken")
	if len(woken) != 1 || woken[0]["by"] != "lost" || woken[0]["fresh"] != true {
		t.Errorf("woken events = %v, want one by lost with fresh true", woken)
	}
}

func TestALostShipRelaunchedFreshGetsItsSkillNoteAndTextWithTheLostLineBeforeTheClosingSteps(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		mod   func(*launcher.Request)
		order []string
	}{
		{"just launch", func(q *launcher.Request) { q.Prompt, q.Source, q.OrderID, q.Note = "", "s", "o1", "NOTE-MARKER" },
			[]string{"NOTE-MARKER", "ORDER-TEXT-FIRST", lostLineMarker}},
		{"a skill ship", func(q *launcher.Request) {
			q.Prompt, q.Text, q.Skill = "", "TEXT-MARKER", launcher.Skill{Kind: "skill", Name: "review"}
		}, []string{"/review", "TEXT-MARKER", lostLineMarker}},
		{"a ship launched on an instruction", func(q *launcher.Request) { q.Prompt, q.Text, q.OnInstruction = "", "TEXT-MARKER", true },
			[]string{"TEXT-MARKER", lostLineMarker, "## Closing steps"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			r.s.Orders = newRelaunchOrder()
			sh, old := r.lostShip(t, c.mod)

			argv, _ := r.mustRelaunch(t, sh.Session, 2)

			got := wantNewConversation(t, argv, old)
			wantInOrder(t, got, c.order...)
			if strings.HasPrefix(c.order[0], "/") && !strings.HasPrefix(got, c.order[0]) {
				t.Errorf("prompt = %q, want the slash command first", got)
			}
		})
	}
}

func TestARelaunchOfALostShipNamesOnlyTheCopiesItMade(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		report, inbox bool
	}{
		{"a report and an inbox", true, true},
		{"a report alone", true, false},
		{"neither", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			sh, _ := r.lostShip(t, func(q *launcher.Request) { q.Prompt, q.Text = "", "TEXT-MARKER" })
			report, _, _ := launcher.ShipFiles(r.home, sh.Session)
			if c.report {
				writeRef(t, report, `{"version":2,"result":"done","why":"x","prs":[]}`)
			}
			if c.inbox {
				r.seedInbox(t, sh.Session, "note.json", "INBOX-MARKER")
			}

			argv, _ := r.mustRelaunch(t, sh.Session, 2)

			got := prompt(argv)
			wantInOrder(t, got, "TEXT-MARKER", lostLineMarker)
			reportCopy, inboxCopy := moor.LastReportPath(r.checkout), moor.InboxCopyPath(r.checkout)
			if strings.Contains(got, reportCopy) != c.report || strings.Contains(got, inboxCopy) != c.inbox {
				t.Errorf("prompt = %q, want the report's copy named: %v, the inbox's: %v", got, c.report, c.inbox)
			}
			if b, err := os.ReadFile(reportCopy); c.report && !strings.Contains(string(b), `"done"`) {
				t.Errorf("the report's copy = %q %v, want the old report", b, err)
			}
			if c.inbox {
				files, _ := filepath.Glob(filepath.Join(inboxCopy, "*"))
				if len(files) != 1 {
					t.Errorf("the inbox's copy holds %v, want the one message", files)
				}
			}
			if _, err := os.Stat(report); err == nil {
				t.Errorf("%s is still there, want it cleared as a launch clears it", report)
			}
		})
	}
}

func TestALostShipLaunchedWithNoTextRelaunchesIdle(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, old := r.lostShip(t, func(q *launcher.Request) { q.Prompt = "" })

	argv, _ := r.mustRelaunch(t, sh.Session, 2)

	wantNewConversation(t, argv, old)
	if all := strings.Join(argv, "\x00"); strings.Contains(all, lostLineMarker) {
		t.Errorf("argv = %q, want no lost line: it would set an idle ship to work", argv)
	}
}

func TestARelaunchOfALostWokenShipSendsTheWakeAgainAtItsRound(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	r.moored(t, 0)
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	argv, _ := r.started(t, 1)
	old := sessionIDOf(t, argv)
	r.loses(t, pass, sh)

	argv, env := r.mustRelaunch(t, sh.Session, 2)

	got := wantNewConversation(t, argv, old)
	if !strings.Contains(got, "/commodore resume run-7") || strings.Contains(got, lostLineMarker) {
		t.Errorf("prompt = %q, want the wake's prompt again with no lost line", got)
	}
	if doc := r.contextOf(t, env); !strings.Contains(doc, "woken for round 1") {
		t.Errorf("context = %q, want the wake's document at the same round", doc)
	}
	if o := r.options(t, sh.Session); o["round"] != "1" {
		t.Errorf("round = %q, want 1", o["round"])
	}
	woken := r.eventsOf(t, sh.Session, "woken")
	if last := woken[len(woken)-1]; len(woken) != 2 || last["by"] != "lost" || last["fresh"] != true || last["round"] != float64(1) {
		t.Errorf("woken events = %v, want the wake and then one by lost, fresh, for round 1", woken)
	}
}

func TestARelaunchOfALostShipThatAnswersAStackKeepsTheStack(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 0)
	pass, _ := a.running(t)
	a.stacked(t, "/commodore resume run-7")
	if rec := a.answerStack(`{"stack":"` + wakeStack + `"}`); rec.Code != http.StatusCreated {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body)
	}
	argv, _ := a.started(t, 1)
	old, want := sessionIDOf(t, argv), prompt(argv)
	sh, _ := a.listed("saltpaw")
	a.loses(t, pass, sh)
	rec, _ := a.launchRecord(t, sh.Name)
	if b, _ := json.Marshal(rec); strings.Contains(string(b), "/commodore "+wakeStack) {
		t.Errorf("record = %s, want the stack recorded without the Commodore command", b)
	}

	argv, _ = a.mustRelaunch(t, sh.Session, 2)

	if got := wantNewConversation(t, argv, old); got != want {
		t.Errorf("prompt = %q, want the wake's %q", got, want)
	}
	if o := a.options(t, sh.Session); o["round"] != "3" {
		t.Errorf("round = %q, want 3", o["round"])
	}
}

func TestALostShipThatWasHandedToCommodoreRelaunchesAsCommodore(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	argv, _ := r.started(t, 1)
	old := sessionIDOf(t, argv)
	writeRef(t, r.queue(t, `{"kind":"issue"}`), "https://github.com/acme/widgets/issues/9\n")
	r.endTurn(t)
	argv, _ = r.started(t, 2)
	want := prompt(argv)
	r.s.settleWG.Wait()
	pass, _ := r.running(t)
	sh, ok := r.listed("saltpaw")
	if !ok {
		t.Fatal("the handed ship is not listed")
	}
	r.kill(t, "saltpaw")
	pass()
	pass()
	r.wantListedLost(t, "saltpaw")

	argv, _ = r.mustRelaunch(t, sh.Session, 3)

	got := wantNewConversation(t, argv, old)
	wantInOrder(t, got, want, lostLineMarker)
	if o := r.options(t, "saltpaw"); o["skill-kind"] != "commodore" || o["round"] != "1" {
		t.Errorf("options = %v, want Commodore at round 1", o)
	}
}

// wantListedLost is wantLost for a ship that has an earlier ended outcome of its own.
func (r *wakeRig) wantListedLost(t *testing.T, session string) {
	t.Helper()
	if sh, ok := r.listed(session); !ok || sh.Status != StatusLost {
		t.Fatalf("listed = %+v %v, want %s lost", sh, ok, session)
	}
}

func TestARelaunchOfALostStackOrOtherStationsShipNeedsNoOrderRead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, want string
		mod        func(*launcher.Request)
	}{
		{"a stack ship", reviewStack, func(q *launcher.Request) { q.Source, q.OrderID, q.Prompt, q.Stack = "s", "o1", "", true }},
		{"another station's order", "THEIR-ORDER-TEXT", func(q *launcher.Request) {
			q.Source, q.OrderID, q.Prompt, q.OrderStation = "s", "o1", "", "other"
			q.Order = &launcher.SentOrder{Text: "THEIR-ORDER-TEXT", Title: "Theirs", View: "p"}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			orders := newRelaunchOrder()
			r.s.Orders = goneStack{orders}
			sh, old := r.lostShip(t, c.mod)
			*orders.gone = true

			argv, _ := r.mustRelaunch(t, sh.Session, 2)

			wantInOrder(t, wantNewConversation(t, argv, old), c.want, lostLineMarker)
		})
	}
}

func TestARelaunchOfALostDraftingShipKeepsItsCampaignRefAndSaysSo(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	writeRef(t, filepath.Join(r.checkout, ".claude", "skills", "review", "SKILL.md"), "---\nname: review\n---\n")
	sh, _ := r.lostShip(t, func(q *launcher.Request) {
		q.Prompt, q.Text, q.Drafting, q.Skill = "", "TEXT-MARKER", true, launcher.Skill{Kind: "skill", Name: "review"}
	})
	ref := filepath.Join(r.home, "ships", sh.Session, launcher.CampaignRefFile)
	writeRef(t, ref, "https://github.com/acme/widgets/issues/40\n")

	argv, _ := r.mustRelaunch(t, sh.Session, 2)

	got := prompt(argv)
	_, line, _ := strings.Cut(got, lostLineMarker)
	if !strings.Contains(line, ref) {
		t.Errorf("prompt = %q, want the lost line to send the ship to read %s before filing another parent issue", got, ref)
	}
	if b, err := os.ReadFile(ref); err != nil || !strings.Contains(string(b), "issues/40") {
		t.Errorf("campaign ref = %q %v, want it kept", b, err)
	}
}

func TestARelaunchOfALostRoundZeroShipKeepsItsFirstLaunch(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, func(q *launcher.Request) { q.Prompt, q.Text = "", "TEXT-MARKER" })
	first := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	stamp := first.Format(time.RFC3339)
	if err := r.s.State.SetFirstLaunch(sh.Session, first); err != nil {
		t.Fatal(err)
	}
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.FirstLaunched = stamp })

	r.mustRelaunch(t, sh.Session, 2)

	if got, _ := r.s.State.FirstLaunch(sh.Session); !got.Equal(first) {
		t.Errorf("first launch = %v, want %v kept", got, first)
	}
	if got, _ := r.listed(sh.Session); got.FirstLaunched != stamp {
		t.Errorf("listed first_launched = %q, want %q", got.FirstLaunched, stamp)
	}
}

func TestARelaunchOfALostShipIsRefusedAndTheShipStaysLost(t *testing.T) {
	t.Parallel()
	freeform := func(q *launcher.Request) { q.Prompt, q.Text = "", "TEXT-MARKER" }
	for _, c := range []struct {
		name  string
		mod   func(*launcher.Request)
		set   func(t *testing.T, r *wakeRig, sh Ship, orders relaunchOrder)
		words []string
	}{
		{"it offers resume", freeform, func(t *testing.T, r *wakeRig, sh Ship, _ relaunchOrder) { r.writeTranscript(t, sh) },
			[]string{"resume"}},
		{"it offers only Dismiss", freeform, func(t *testing.T, r *wakeRig, sh Ship, _ relaunchOrder) {
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Restricted = true })
		}, []string{"dismiss"}},
		{"its order cannot be read", func(q *launcher.Request) { q.Source, q.OrderID, q.Prompt = "s", "o1", "" },
			func(t *testing.T, r *wakeRig, _ Ship, orders relaunchOrder) { *orders.gone = true },
			[]string{"order", "try again once the source has loaded", "dismiss"}},
		{"its worktree is gone", freeform, func(t *testing.T, r *wakeRig, sh Ship, _ relaunchOrder) {
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Worktree = true })
		}, []string{"worktree"}},
		{"its launch text is not known", freeform, func(t *testing.T, r *wakeRig, sh Ship, _ relaunchOrder) {
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) {
				rec.LaunchText, rec.Note, rec.Unknown = "", "", []string{"launch_text", "note"}
			})
		}, []string{"text", "know"}},
		{"its wake recorded no stack to answer", freeform, func(t *testing.T, r *wakeRig, sh Ship, _ relaunchOrder) {
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) {
				rec.Round, rec.By, rec.PR, rec.Stack, rec.LaunchText, rec.Layers = 3, "hand", "", false, "", nil
				rec.Skill, rec.Resume, rec.PRs = moor.Skill{Kind: "skill", Name: "commodore"}, "/commodore resume run-7", []string{wakePR, wakePR2}
				rec.Unknown = []string{"layers", "stack"}
			})
		}, []string{"dismiss"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			orders := newRelaunchOrder()
			r.s.Orders = orders
			sh, _ := r.lostShip(t, c.mod)
			c.set(t, r, sh, orders)

			rec := r.post(t, "/api/ships/"+sh.Session+"/relaunch")

			body := strings.ToLower(rec.Body.String())
			if rec.Code < 400 || rec.Code >= 500 || rec.Code == http.StatusNotFound {
				t.Errorf("POST relaunch = %d %s, want a refusal saying why", rec.Code, rec.Body)
			}
			for _, w := range c.words {
				if !strings.Contains(body, w) {
					t.Errorf("refusal = %s, want it to say %q", rec.Body, w)
				}
			}
			r.wantLost(t, sh)
			if n := r.starts(t); n != 1 {
				t.Errorf("the harness started %d times, want once", n)
			}
		})
	}
	t.Run("there is no such lost ship", func(t *testing.T) {
		t.Parallel()
		r := newWakeRig(t, 0)
		rec := r.post(t, "/api/ships/nobody/relaunch")
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no lost ship nobody") {
			t.Errorf("POST relaunch = %d %s, want 404 naming the missing lost ship", rec.Code, rec.Body)
		}
	})
}

type resumedRow struct {
	Session string `json:"session"`
	Name    string `json:"name"`
	Ship    *Ship  `json:"ship"`
	Error   string `json:"error"`
}

func (r *wakeRig) resumeAll(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	return r.post(t, "/api/lost/resume")
}

func resumedRows(t *testing.T, rec *httptest.ResponseRecorder) []resumedRow {
	t.Helper()
	var body struct {
		Ships []resumedRow `json:"ships"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("POST /api/lost/resume = %d %s, want 200 with a row per ship tried: every lost ship cannot be resumed at once", rec.Code, rec.Body)
	}
	return body.Ships
}

// lostFleet launches n ships and loses them all, giving a transcript to each but those at fresh.
func (r *wakeRig) lostFleet(t *testing.T, n int, fresh ...int) []Ship {
	t.Helper()
	pass, _ := r.running(t)
	ships := make([]Ship, n)
	for i := range ships {
		ships[i] = r.mustLaunch(t, func(q *launcher.Request) { q.Resources = []string{"phone"} })
		r.started(t, i+1)
		if !slices.Contains(fresh, i) {
			r.writeTranscript(t, ships[i])
		}
	}
	for _, sh := range ships {
		r.kill(t, sh.Session)
	}
	pass()
	pass()
	for _, sh := range ships {
		r.wantLost(t, sh)
	}
	return ships
}

func TestResumeAllResumesEveryShipThatCanInListOrderAndCarriesOnPastOneThatCannot(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	ships := r.lostFleet(t, 4, 3)
	stuck, fresh := ships[1], ships[3]
	r.amendRecordFile(t, stuck.Name, func(rec *moor.LaunchRecord) { rec.Resources = []string{"gone"} })
	var want []string
	for _, sh := range r.s.List() {
		if sh.Session != fresh.Session {
			want = append(want, sh.Session)
		}
	}

	rows := resumedRows(t, r.resumeAll(t))

	var got []string
	for _, row := range rows {
		got = append(got, row.Session)
		failed := row.Session == stuck.Session
		if (row.Error != "") != failed || (row.Ship != nil) == failed || row.Name == "" {
			t.Errorf("row = %+v, want a named refusal for %s and a resumed ship for the others", row, stuck.Name)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v, the order of the list", got, want)
	}
	for _, sh := range []Ship{ships[0], ships[2]} {
		if listed, _ := r.listed(sh.Session); listed.Status == StatusLost {
			t.Errorf("%s is still lost, want it resumed", sh.Name)
		}
	}
	for _, sh := range []Ship{stuck, fresh} {
		r.wantListedLost(t, sh.Session)
	}
	// A harness records its start after the launch answers.
	r.started(t, 5)
	r.started(t, 6)
	if n := r.starts(t); n != 6 {
		t.Errorf("the harness started %d times, want 6: four launches and one more for each of two ships", n)
	}
}

func TestResumeAllTwiceAtOnceResumesEachShipOnce(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	ships := r.lostFleet(t, 2)
	// Only the first launch is held, so the second call can go on to the other ship.
	var held atomic.Bool
	entered, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	reserve := r.s.Reserve
	r.s.Reserve = func(names []string) (func(), string, string) {
		if held.CompareAndSwap(false, true) {
			close(entered)
			<-gate
		}
		return reserve(names)
	}
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- r.resumeAll(t) }()
	select {
	case <-entered:
	case rec := <-first:
		t.Fatalf("POST /api/lost/resume = %d %s, want it launching: every lost ship cannot be resumed at once", rec.Code, rec.Body)
	}

	// The second runs whole while the first is held inside a ship's launch.
	refused := 0
	for _, row := range resumedRows(t, r.resumeAll(t)) {
		if strings.Contains(row.Error, "already in progress") {
			refused++
		}
	}
	release()
	resumedRows(t, <-first)

	if refused != 1 {
		t.Errorf("the second Resume all was refused %d ships as already in progress, want the one the first holds", refused)
	}
	r.started(t, 3)
	r.started(t, 4)
	if n := r.starts(t); n != 4 {
		t.Errorf("the harness started %d times, want 4: each ship resumed once", n)
	}
	for _, sh := range ships {
		if woken := r.eventsOf(t, sh.Session, "woken"); len(woken) != 1 {
			t.Errorf("%s has woken events %v, want one", sh.Session, woken)
		}
	}
}

func TestResumeAllWithNothingToResumeAnswersNoRows(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	rec := r.resumeAll(t)
	if rows := resumedRows(t, rec); len(rows) != 0 || !strings.Contains(rec.Body.String(), `"ships":[]`) {
		t.Errorf("body = %s, want an empty ships list", rec.Body)
	}
}

func TestARelaunchOfAWokenShipLostAgainAfterAGoodResumeStillSendsTheWake(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	r.moored(t, 0)
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	r.started(t, 1)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	r.mustResume(t, sh.Session)
	r.started(t, 2)
	rec, _ := r.launchRecord(t, sh.Name)
	r.tmux(t, "set-option", "-p", "-t", "="+sh.Session+":", sessionhost.ConversationOption,
		strconv.FormatInt(time.Now().UnixNano(), 10)+" resume "+rec.Conversation)
	pass()
	r.kill(t, sh.Session)
	pass()
	pass()
	r.wantListedLost(t, sh.Session)
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Conversation = "" })

	argv, _ := r.mustRelaunch(t, sh.Session, 3)

	if got := prompt(argv); !strings.Contains(got, "/commodore resume run-7") {
		t.Errorf("prompt = %q, want the wake's prompt again", got)
	}
}

func TestARelaunchedShipWhoseHarnessEndsBeforeItsFirstHookIsLostAgainAndOffersFresh(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.loses(t, pass, sh)
	r.mustRelaunch(t, sh.Session, 2)

	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the relaunched ship to be listed as lost", func() bool {
		pass()
		got, ok := r.listed(sh.Session)
		return !ok || got.Status == StatusLost || got.Status == StatusAnchored
	})

	r.wantListedLost(t, sh.Session)
	if o := r.offered(t, sh.Session); o != "fresh" {
		t.Errorf("recover = %q, want fresh again", o)
	}
	ended := r.eventsOf(t, sh.Session, "ended")
	if len(ended) != 2 || ended[0]["reason"] != "lost" || ended[1]["reason"] != "resume_failed" {
		t.Errorf("ended outcomes = %v, want lost then resume_failed", ended)
	}
}

func TestARelaunchWhileOneIsUnderWayStartsNothing(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, func(q *launcher.Request) { q.Resources = []string{"phone"} })
	hold := make(chan struct{})
	r.mu.Lock()
	r.hold, r.entered, r.once = hold, make(chan struct{}), sync.Once{}
	entered := r.entered
	r.mu.Unlock()
	release := sync.OnceFunc(func() { close(hold) })
	defer release()

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- r.post(t, "/api/ships/"+sh.Session+"/relaunch") }()
	select {
	case <-entered:
	case rec := <-done:
		t.Fatalf("POST relaunch = %d %s before it took the ship's resource, want it to be relaunching", rec.Code, rec.Body)
	}
	if rec := r.post(t, "/api/ships/"+sh.Session+"/relaunch"); rec.Code != http.StatusConflict {
		t.Errorf("the second relaunch = %d %s, want 409", rec.Code, rec.Body)
	}
	release()

	if rec := <-done; rec.Code != http.StatusCreated {
		t.Errorf("the first relaunch = %d %s, want 201", rec.Code, rec.Body)
	}
	r.started(t, 2)
	if n := r.starts(t); n != 2 {
		t.Errorf("the harness started %d times, want 2: the launch and one relaunch", n)
	}
}

func TestResumeAllResumesOnlyOneOfTwoShipsInOneConversation(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	first, second := r.lostPair(t)

	rows := resumedRows(t, r.resumeAll(t))

	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want one for each ship", rows)
	}
	resumed, skipped := rows[0], rows[1]
	if resumed.Ship == nil {
		resumed, skipped = rows[1], rows[0]
	}
	want := "ship " + skipped.Session + " cannot be resumed: ship " + resumed.Name + " has its conversation"
	if resumed.Ship == nil || resumed.Error != "" || skipped.Ship != nil || skipped.Error != want {
		t.Errorf("rows = %+v, want one resumed and the other refused with %q", rows, want)
	}
	left := first
	if skipped.Session == second.Session {
		left = second
	}
	r.wantListedLost(t, left.Session)
	r.started(t, 3)
	if n := r.starts(t); n != 3 {
		t.Errorf("the harness started %d times, want 3: two launches and one Resume", n)
	}
}

// failedResumeLeftOpen is a ship whose Resume failed and whose session no pass has closed yet; its next harness starts.
func (r *wakeRig) failedResumeLeftOpen(t *testing.T, pass func()) Ship {
	t.Helper()
	sh := r.resumedUnstarted(t, pass)
	r.exitHarness(t, 1)
	r.paneDead(t, sh.Session)
	return sh
}

func (r *wakeRig) wantRunningPastTwoPasses(t *testing.T, sh Ship, pass func()) {
	t.Helper()
	pass()
	pass()
	if sess, ok := r.s.find(sh.Session); !ok || sess.PaneDead {
		t.Fatalf("%s has no running session, want the relaunched one", sh.Session)
	}
	if got, ok := r.listed(sh.Session); !ok || got.Status == StatusLost {
		t.Errorf("%s is listed as %q (listed %v), want it running", sh.Session, got.Status, ok)
	}
	if got := r.endings(t, sh.Session); !slices.Equal(got, lostThenResumeFailed) {
		t.Errorf("ended reasons = %v, want %v", got, lostThenResumeFailed)
	}
}

// A pane split off a failed Resume's keeps its session, and so the ship's name, after that pane is killed.
func TestARelaunchClosesAFailedResumesSessionThatASplitPaneKeepsAlive(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	r.s.Host = unkillableHost{r.s.Host, &stuck}
	pass, _ := r.running(t)
	sh := r.failedResumeLeftOpen(t, pass)
	out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "split-window", "-d", "-t", sh.Session, "sleep 600").CombinedOutput()
	if err != nil {
		t.Fatalf("split-window: %v: %s", err, out)
	}
	pass()
	if err := os.Remove(filepath.Join(r.rec, "exit")); err != nil {
		t.Fatal(err)
	}
	stuck.Store(false)

	r.mustRelaunch(t, sh.Session, 3)

	r.wantRunningPastTwoPasses(t, sh, pass)
}

func TestARelaunchClosesAFailedResumesSessionFirstOrIsRefused(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	r.s.Host = unkillableHost{r.s.Host, &stuck}
	pass, _ := r.running(t)
	sh := r.failedResumeLeftOpen(t, pass)
	pass()
	if err := os.Remove(filepath.Join(r.rec, "exit")); err != nil {
		t.Fatal(err)
	}
	woken := len(r.eventsOf(t, sh.Session, "woken"))

	rec := r.post(t, "/api/ships/"+sh.Session+"/relaunch")

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "could not be closed") {
		t.Fatalf("relaunch while the session will not die = %d %s, want 409 saying it could not be closed", rec.Code, rec.Body)
	}
	r.stillLost(t, sh)
	if n := r.starts(t); n != 2 {
		t.Errorf("the harness started %d times, want 2: nothing for the refused relaunch", n)
	}
	if got := len(r.eventsOf(t, sh.Session, "woken")); got != woken {
		t.Errorf("woken events = %d, want %d", got, woken)
	}
	stuck.Store(false)

	r.mustRelaunch(t, sh.Session, 3)

	r.wantRunningPastTwoPasses(t, sh, pass)
	got, _ := r.launchRecord(t, sh.Name)
	if got.FailedExit != nil || got.ResumeFailed {
		t.Errorf("record = %+v, want nothing left of the failed Resume", got)
	}
}

// heldKillHost holds the first kill until released.
type heldKillHost struct {
	sessionhost.SessionHost
	held             *atomic.Bool
	entered, release chan struct{}
}

func (h heldKillHost) KillTarget(ctx context.Context, t sessionhost.Target) error {
	if h.held.CompareAndSwap(false, true) { // later kills go straight through
		close(h.entered)
		<-h.release
	}
	return h.SessionHost.KillTarget(ctx, t)
}

func TestARelaunchIsNotKilledByAPassStillClosingTheFailedResume(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	held := heldKillHost{r.s.Host, &atomic.Bool{}, make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(held.release) })
	t.Cleanup(release)
	r.s.Host = held
	pass, _ := r.running(t)
	t.Cleanup(release) // again, so it runs before Run is stopped
	sh := r.failedResumeLeftOpen(t, pass)
	done := make(chan struct{})
	go func() {
		defer close(done)
		pass()
	}()
	<-held.entered
	if err := os.Remove(filepath.Join(r.rec, "exit")); err != nil {
		t.Fatal(err)
	}

	answer := make(chan *httptest.ResponseRecorder, 1)
	go func() { answer <- r.post(t, "/api/ships/"+sh.Session+"/relaunch") }()
	release() // the relaunch waits out the pass's close, however far it got first
	if w := <-answer; w.Code != http.StatusCreated {
		t.Fatalf("relaunch = %d %s, want 201", w.Code, w.Body)
	}
	<-done
	r.started(t, 3)

	r.wantRunningPastTwoPasses(t, sh, pass)
}

func TestARelaunchOfACrewMemberShipUsesTheMemberAsItIsNow(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	file := filepath.Join(r.home, "fleets", "work", "crew", "coder.md")
	member := func(model string) {
		writeRef(t, file, "---\nname: coder\nrole: scribe\npick-me-when: code is wanted\nmodel: "+model+"\n---\nYou code.\n")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	member("member-model-1")
	sh, _ := r.lostShip(t, func(q *launcher.Request) { q.Member, q.Model = "coder", "" })
	member("member-model-2")

	argv, _ := r.mustRelaunch(t, sh.Session, 2)

	if !slices.Contains(argv, "member-model-2") || slices.Contains(argv, "member-model-1") {
		t.Errorf("argv = %q, want the model the member has now", argv)
	}
	rec, _ := r.launchRecord(t, sh.Name)
	if !slices.Contains(rec.MemberArgs, "member-model-2") || slices.Contains(rec.MemberArgs, "member-model-1") {
		t.Errorf("record's member flags = %q, want the new ones", rec.MemberArgs)
	}
}
