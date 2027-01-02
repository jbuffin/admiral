package actor_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/auth"
)

type rig struct {
	g       *actor.Guard
	h       http.Handler
	reached int
	fleet   string
	acting  bool
}

// Tokens: tok-personal and tok-work. Every ship, item, source and campaign named "w-*" belongs to work, "p-*" to personal; "ghost" has no known fleet.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{}
	of := func(id string) (string, bool) {
		switch {
		case strings.HasPrefix(id, "w-"):
			return "work", true
		case strings.HasPrefix(id, "p-"):
			return "personal", true
		}
		return "", false
	}
	known := func(id string) bool { _, ok := of(id); return ok }
	r.g = &actor.Guard{
		Tokens: func(tok string) (string, bool) {
			switch tok {
			case "tok-personal":
				return "personal", true
			case "tok-work":
				return "work", true
			}
			return "", false
		},
		ShipFleet:     of,
		ShipFound:     func(id string) bool { return id == "ghost" || (id != "" && known(id)) },
		ItemFleet:     func(session, _ string) (string, bool) { return of(session) },
		SourceFleet:   of,
		CampaignFleet: of,
	}
	r.h = r.g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.reached++
		r.fleet, r.acting = actor.FleetOf(req.Context())
		w.WriteHeader(http.StatusOK)
	}))
	return r
}

const (
	local = "127.0.0.1:50000"
	lan   = "192.168.1.20:50000"
)

func (r *rig) do(method, target, body, token, remote string) *httptest.ResponseRecorder {
	r.reached = 0
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = remote
	req.Host = "127.0.0.1:7420"
	if remote == lan {
		req.Host = "192.168.1.10:7420"
	}
	if token != "" {
		req.Header.Set(actor.Header, token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req.WithContext(auth.WithCaller(req.Context(), auth.Known(true))))
	return rec
}

func TestAValidTokenMakesTheRequestAdmiralBotsForItsFleet(t *testing.T) {
	r := newRig(t)
	if c := r.do("GET", "/api/ships", "", "tok-personal", local).Code; c != 200 || r.reached != 1 || !r.acting || r.fleet != "personal" {
		t.Errorf("code %d, reached %d, acting %v for %q; want 200 and the handler told it acts for personal", c, r.reached, r.acting, r.fleet)
	}
}

func TestNoTokenOnLoopbackIsTheEngineersOwnRequest(t *testing.T) {
	r := newRig(t)
	for _, c := range []struct{ method, target string }{{"GET", "/api/config"}, {"POST", "/api/ships/w-1/answer"}, {"PUT", "/api/fleets/work"}} {
		if code := r.do(c.method, c.target, "{}", "", local).Code; code != 200 || r.reached != 1 || r.acting {
			t.Errorf("%s %s with no token: code %d, reached %d, acting %v; want it through as the engineer", c.method, c.target, code, r.reached, r.acting)
		}
	}
}

func TestAnUnknownOrStaleTokenIsRefusedNotTreatedAsTheEngineer(t *testing.T) {
	r := newRig(t)
	for _, tok := range []string{"tok-stale", "tok-personal "} {
		if c := r.do("GET", "/api/ships", "", tok, local).Code; c != 401 || r.reached != 0 {
			t.Errorf("token %q: code %d, reached %d; want 401 and the handler not reached", tok, c, r.reached)
		}
	}
}

func TestTheTokenOffLoopbackIsRefusedEvenWhenValid(t *testing.T) {
	r := newRig(t)
	if c := r.do("GET", "/api/ships", "", "tok-personal", lan).Code; c < 400 || r.reached != 0 {
		t.Errorf("a LAN request with a valid token: code %d, reached %d; want a refusal", c, r.reached)
	}
}

func TestAnActorReachesOnlyTheRoutesAdmiralBotMayCall(t *testing.T) {
	own := `{"fleet":"personal"}`
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, c := range []struct{ method, path, body string }{
			{"GET", "/ships", ""},
			{"GET", "/ships/p-1/conversation", ""},
			{"GET", "/ships/p-1/findings", ""},
			{"GET", "/inbox", ""},
			{"GET", "/sources", ""},
			{"GET", "/campaigns", ""},
			{"GET", "/campaigns/p-1", ""},
			{"GET", "/update", ""},
			{"POST", "/ships", own},
			{"POST", "/sources/p-1/orders", `{"text":"x"}`},
			{"POST", "/inbox/p-1/i-1/answer", `{}`},
			{"POST", "/ships/p-1/stop", ""},
			{"POST", "/ships/p-1/dismiss", ""},
			{"PUT", "/ships/p-1/auto-merge", `{"on":true}`},
			{"POST", "/chat/campaign-commitments", `{"reference":"acme/widgets#20"}`},
		} {
			r := newRig(t)
			if code := r.do(c.method, prefix+c.path, c.body, "tok-personal", local).Code; code != 200 || r.reached != 1 || !r.acting {
				t.Errorf("%s %s%s: code %d, reached %d, acting %v; want AdmiralBot let through as the actor", c.method, prefix, c.path, code, r.reached, r.acting)
			}
		}
	}
}

func TestAnActorIsRefusedEverythingOffTheList(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, c := range []struct{ method, path string }{
			{"POST", "/session-host/restart"},
			{"POST", "/ships/p-1/pr/rerequest"},
			{"POST", "/ships/p-1/crew/boat/answer"},
			{"POST", "/ships/p-1/messages"},
			{"POST", "/ships/p-1/interrupt"},
			{"POST", "/ships/p-1/rereview"},
			{"GET", "/config"},
			{"PUT", "/fleets/personal"},
			{"PUT", "/default-fleet"},
			{"PUT", "/ships-settings"},
			{"PUT", "/campaigns/c-1/max-ships"},
			{"POST", "/sources"},
			{"PUT", "/sources/p-1"},
			{"DELETE", "/sources/p-1"},
			{"POST", "/sources/p-1/connection/check"},
			{"POST", "/sources/p-1/search-count"},
			{"GET", "/sources/p-1/settings"},
			{"GET", "/sources/p-1/repos"},
			{"PUT", "/sources/p-1/orders/o-1"},
			{"POST", "/sources/p-1/rows/r-1/actions/a-1/form"},
			{"POST", "/sources/p-1/rows/r-1/actions/a-1/run"},
			{"POST", "/campaigns"},
			{"POST", "/campaigns/create"},
			{"POST", "/campaigns/c-1/launch"},
			{"POST", "/launch-orders/commodore"},
			{"PUT", "/campaigns/c-1/override"},
			{"POST", "/campaigns/c-1/unfollow"},
			{"PUT", "/campaigns/order"},
			{"GET", "/devices"},
			{"POST", "/update"},
			{"POST", "/inbox/p-1/i-1/submit"},
			{"POST", "/chat/personal/need-cards/need-abc/answer"},
			{"POST", "/chat/personal/restart"},
			{"POST", "/fleets/personal/risk-acceptance/codex/darwin"},
			{"DELETE", "/fleets/personal/risk-acceptance/codex/darwin"},
			{"GET", "/stations/station-b/update"},
			{"GET", "/stations/station-b/update/upgrade"},
			{"POST", "/stations/station-b/update/upgrade"},
			{"POST", "/stations/station-b/update/restart"},
			{"POST", "/update/upgrade"},
			{"POST", "/update/restart"},
		} {
			r := newRig(t)
			if code := r.do(c.method, prefix+c.path, "{}", "tok-personal", local).Code; code != 403 || r.reached != 0 {
				t.Errorf("%s %s%s: code %d, reached %d; want 403 and the handler not reached", c.method, prefix, c.path, code, r.reached)
			}
		}
	}
}

func TestAnActorCannotSlipPastTheListByHowThePathIsWritten(t *testing.T) {
	for _, target := range []string{
		"/api/ships/p-1/stop/../answer",
		"/api/ships/p-1/answer/",
		"/api//ships/p-1/answer",
		"/api/v1/v1/ships/p-1/answer",
		"/api/ships/p-1%2Fanswer",
		"/ws",
		"/ws/v1",
		"/ws/bridge/p-1",
		"/ws/v1/bridge/p-1",
	} {
		r := newRig(t)
		r.do("POST", target, "{}", "tok-personal", local)
		if r.reached != 0 {
			t.Errorf("POST %s reached the handler as AdmiralBot", target)
		}
	}
}

func TestAnActorTouchingAnotherFleetIsRefusedByNamingIt(t *testing.T) {
	for _, c := range []struct{ method, target, body string }{
		{"POST", "/api/ships/w-1/stop", ""},
		{"POST", "/api/ships/w-1/dismiss", ""},
		{"PUT", "/api/ships/w-1/auto-merge", `{"on":true}`},
		{"PUT", "/api/v1/ships/w-1/auto-merge", `{"on":true}`},
		{"GET", "/api/ships/w-1/conversation", ""},
		{"POST", "/api/inbox/w-1/i-1/answer", `{}`},
		{"POST", "/api/ships", `{"fleet":"work"}`},
		{"POST", "/api/ships", `{"fleet":"personal","source":"w-1"}`},
		{"POST", "/api/sources/w-1/orders", `{"text":"x"}`},
		{"GET", "/api/campaigns/w-1", ""},
		{"POST", "/api/v1/ships/w-1/stop", ""},
		{"POST", "/api/ships/w-1/admiralbot-messages", `{"text":"x"}`},
		{"POST", "/api/v1/ships/w-1/admiralbot-messages", `{"text":"x"}`},
	} {
		r := newRig(t)
		rec := r.do(c.method, c.target, c.body, "tok-personal", local)
		if rec.Code != 403 || r.reached != 0 || !strings.Contains(rec.Body.String(), "work") {
			t.Errorf("%s %s %s: code %d, reached %d, body %q; want 403 naming fleet work and nothing reached", c.method, c.target, c.body, rec.Code, r.reached, rec.Body)
		}
	}
}

func TestAShipThatCannotBeFoundIsRefusedAsNotFoundNotAsAnUnknownFleet(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		{"Vesper%20Vane", "not found"},
		{"sailed-off", "not found"},
		{"ghost", "unknown fleet"},
	} {
		r := newRig(t)
		rec := r.do("GET", "/api/ships/"+c.id+"/conversation", "", "tok-personal", local)
		body := rec.Body.String()
		if rec.Code != 403 || r.reached != 0 || !strings.Contains(body, c.want) {
			t.Errorf("%s: code %d, reached %d, body %q; want 403 saying %q", c.id, rec.Code, r.reached, body, c.want)
		}
		if c.want == "not found" && !strings.Contains(body, "list_ships") {
			t.Errorf("%s: body %q does not point at list_ships", c.id, body)
		}
	}
}

func TestAnInboxItemOfNoKnownFleetIsRefusedWhenAnswered(t *testing.T) {
	r := newRig(t)
	rec := r.do("POST", "/api/inbox/ghost/i-1/answer", `{}`, "tok-personal", local)
	if rec.Code != 403 || r.reached != 0 || !strings.Contains(strings.ToLower(rec.Body.String()), "unknown") {
		t.Errorf("code %d, reached %d, body %q; want 403 saying the item's fleet is unknown", rec.Code, r.reached, rec.Body)
	}
}

func TestALaunchBodyWithDataAfterItsFirstValueIsRefusedNotPassedThrough(t *testing.T) {
	for _, body := range []string{
		`{"fleet":"work","harness":"claude"} x`,
		`{"fleet":"work","harness":"claude"} {}`,
		`{"fleet":"personal","source":"w-1"} {}`,
		`{"fleet":"personal"} {"fleet":"work"}`,
		`{"fleet":"personal"`,
		`not json`,
	} {
		r := newRig(t)
		rec := r.do("POST", "/api/ships", body, "tok-personal", local)
		if rec.Code != 400 || r.reached != 0 {
			t.Errorf("body %q: code %d, reached %d; want 400 and nothing launched", body, rec.Code, r.reached)
		}
	}
}

func TestAnActorCannotAnswerItsOwnChatsQuestionForTheEngineer(t *testing.T) {
	r := newRig(t)
	r.g.ItemFleet = func(string, string) (string, bool) { return "personal", true }
	rec := r.do("POST", "/api/inbox/_chat-personal/q-1/answer", `{}`, "tok-personal", local)
	if rec.Code != 403 || r.reached != 0 || !strings.Contains(rec.Body.String(), "engineer") {
		t.Errorf("code %d, reached %d, body %q; want 403 saying the engineer answers chat questions", rec.Code, r.reached, rec.Body)
	}
}

func TestAnActorCannotRemoveItsOwnChatsQuestionFromTheInbox(t *testing.T) {
	r := newRig(t)
	r.g.ItemFleet = func(string, string) (string, bool) { return "personal", true }
	rec := r.do("POST", "/api/inbox/_chat-personal/q-1/remove", ``, "tok-personal", local)
	if rec.Code != 403 || r.reached != 0 {
		t.Errorf("code %d, reached %d, body %q; want 403 and the handler not reached: only the engineer dismisses a chat question", rec.Code, r.reached, rec.Body)
	}
}

func TestAnEngineersRequestIsNotFencedToAFleet(t *testing.T) {
	r := newRig(t)
	if c := r.do("POST", "/api/ships/w-1/stop", "", "", local).Code; c != 200 || r.reached != 1 {
		t.Errorf("code %d, reached %d; want the engineer's stop of a ship in any fleet through", c, r.reached)
	}
}

func TestAnActorMayDraftACampaignOnlyInItsOwnFleet(t *testing.T) {
	r := newRig(t)
	for _, path := range []string{"/api/fleets/work/campaign-drafts", "/api/v1/fleets/work/campaign-drafts"} {
		if code := r.do("POST", path, `{"repo":"acme/widgets","title":"T","body":"B"}`, "tok-work", local).Code; code != 200 || r.reached != 1 || r.fleet != "work" || !r.acting {
			t.Errorf("POST %s as work's AdmiralBot: code %d, reached %d for %q; want 200 acting for work", path, code, r.reached, r.fleet)
		}
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/fleets/personal/campaign-drafts"},
		{"GET", "/api/fleets/work/campaign-drafts"},
	} {
		r := newRig(t)
		if code := r.do(c.method, c.path, "{}", "tok-work", local).Code; code != 403 || r.reached != 0 {
			t.Errorf("%s %s as work's AdmiralBot: code %d, reached %d; want 403 and the handler not reached", c.method, c.path, code, r.reached)
		}
	}
}

// Holds today because no allow entry covers these routes; it fails if one for create, dismiss or remove is ever added.
func TestAnActorIsNeverLetThroughToCreateOrDismissACampaignDraft(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, path := range []string{"/inbox/_admiral/campaign-1/create", "/inbox/_admiral/campaign-1/dismiss", "/inbox/_admiral/campaign-1/remove"} {
			r := newRig(t)
			if code := r.do("POST", prefix+path, `{"repo":"acme/widgets","title":"T","body":"B"}`, "tok-work", local).Code; code != 403 || r.reached != 0 {
				t.Errorf("POST %s%s as AdmiralBot: code %d, reached %d; want 403 and the handler not reached", prefix, path, code, r.reached)
			}
		}
	}
}

// The handler fences findings by fleet; a guard that named a foreign ship's fleet would say it has findings.
func TestTheGuardLetsAFindingsReadOfAnyShipReachTheHandlerWhichFencesIt(t *testing.T) {
	for _, ship := range []string{"w-1", "ghost", "nobody"} {
		r := newRig(t)
		if code := r.do("GET", "/api/ships/"+ship+"/findings", "", "tok-personal", local).Code; code != 200 || r.reached != 1 || r.fleet != "personal" {
			t.Errorf("findings of %s: code %d, reached %d, fleet %q; want the handler reached acting for personal", ship, code, r.reached, r.fleet)
		}
	}
}

func TestAnActorCannotAnswerAnAllowRuleProposal(t *testing.T) {
	r := newRig(t)
	rec := r.do("POST", "/api/inbox/_admiral/allow-rules-work/allow-rules", `{"cards":{"c1":{"decision":"add"}}}`, "tok-personal", local)
	if rec.Code != 403 || r.reached != 0 {
		t.Errorf("code %d, reached %d; want AdmiralBot refused with 403 and nothing reached", rec.Code, r.reached)
	}
}

func TestAnActorCannotPublishOrUnpublishCrewOrCreateTheShareRepo(t *testing.T) {
	routes := []struct{ method, path string }{
		{"GET", "/fleets/personal/crew/sharing"},
		{"POST", "/fleets/personal/crew/sharing/repo"},
		{"POST", "/fleets/personal/crew/members/bosun/share/preview"},
		{"POST", "/fleets/personal/crew/members/bosun/share"},
		{"GET", "/fleets/personal/crew/published/bosun"},
		{"DELETE", "/fleets/personal/crew/published/bosun"},
		{"POST", "/fleets/personal/crew/imports/preview"},
		{"POST", "/fleets/personal/crew/imports"},
		{"PUT", "/fleets/personal/crew/sources"},
		{"GET", "/fleets/personal/crew/sources/octocat/admiral-crew"},
		{"GET", "/fleets/personal/crew/updates"},
		{"POST", "/fleets/personal/crew/members/bosun/update/preview"},
		{"POST", "/fleets/personal/crew/members/bosun/update"},
	}
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, rt := range routes {
			r := newRig(t)
			if code := r.do(rt.method, prefix+rt.path, "", "tok-personal", local).Code; code != 403 || r.reached != 0 {
				t.Errorf("%s %s%s as AdmiralBot: code %d, reached %d; want 403 and the handler not reached", rt.method, prefix, rt.path, code, r.reached)
			}
		}
	}
}

// Unlike the crew, the missions are not part of the fleet map: an actor may not even read them.
func TestAnActorCannotReadOrWriteMissions(t *testing.T) {
	routes := []struct{ method, path string }{
		{"GET", "/fleets/personal/missions"},
		{"POST", "/fleets/personal/missions"},
		{"POST", "/fleets/personal/missions/draft"},
		{"PUT", "/fleets/personal/missions/sweep"},
		{"POST", "/fleets/personal/missions/sweep/rename"},
		{"DELETE", "/fleets/personal/missions/sweep"},
		{"PUT", "/fleets/personal/missions/broken/sweep.md"},
		{"DELETE", "/fleets/personal/missions/broken/sweep.md"},
		{"GET", "/fleets/personal/missions/sharing"},
		{"POST", "/fleets/personal/missions/sharing/repo"},
		{"POST", "/fleets/personal/missions/sweep/share/preview"},
		{"POST", "/fleets/personal/missions/sweep/share"},
		{"POST", "/fleets/personal/missions/sweep/make-mine"},
		{"GET", "/fleets/personal/missions/published/sweep"},
		{"DELETE", "/fleets/personal/missions/published/sweep"},
		{"POST", "/fleets/personal/missions/imports/preview"}, {"POST", "/fleets/personal/missions/imports"},
		{"GET", "/fleets/personal/missions/updates"}, {"POST", "/fleets/personal/missions/sweep/update/preview"}, {"POST", "/fleets/personal/missions/sweep/update"},
		{"GET", "/fleets/personal/missions/sources/acme/plans"},
	}
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, rt := range routes {
			r := newRig(t)
			if code := r.do(rt.method, prefix+rt.path, "", "tok-personal", local).Code; code != 403 || r.reached != 0 {
				t.Errorf("%s %s%s as AdmiralBot: code %d, reached %d; want 403 and the handler not reached", rt.method, prefix, rt.path, code, r.reached)
			}
		}
	}
}

func TestAnActorCannotMakeACrewMemberItsOwn(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		r := newRig(t)
		if code := r.do("POST", prefix+"/fleets/personal/crew/members/bosun/make-mine", "", "tok-personal", local).Code; code != 403 || r.reached != 0 {
			t.Errorf("POST %s make-mine as AdmiralBot: code %d, reached %d; want 403 and the handler not reached", prefix, code, r.reached)
		}
	}
}

func TestAnActorCannotInterruptItsOwnChat(t *testing.T) {
	r := newRig(t)
	for _, p := range []string{"/api/chat/work/interrupt", "/api/v1/chat/work/interrupt"} {
		if c := r.do("POST", p, "", "tok-work", local).Code; c != 403 || r.reached != 0 {
			t.Errorf("POST %s as AdmiralBot: code %d, reached %d; want 403 and the handler not reached", p, c, r.reached)
		}
	}
}
