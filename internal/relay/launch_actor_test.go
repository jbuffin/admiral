package relay_test

// AdmiralBot's launch on another station: this station does what only the chat's own station can.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/relay"
)

const botStarted = `{"ship":{"session":"saltpaw","name":"Saltpaw","title":"Patch the jib","first_launched":"2026-12-31T10:00:00Z"}}`

type closedCheck struct {
	fleet        string
	texts, known []string
}

type chatLine struct {
	req  launcher.Request
	ship launcher.ChatShip
}

// ownChat stands for this station's closed-link check and its chats.
type ownChat struct {
	refuse    *launcher.Error
	unchecked []launcher.UncheckedURL

	mu     sync.Mutex
	checks []closedCheck
	lines  []chatLine
}

func (c *ownChat) ClosedLinks(_ context.Context, fleet string, texts, known []string) (*launcher.Error, []launcher.UncheckedURL) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checks = append(c.checks, closedCheck{fleet, texts, known})
	return c.refuse, c.unchecked
}

func (c *ownChat) PostChatLaunch(req launcher.Request, ship launcher.ChatShip) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, chatLine{req, ship})
}

func (c *ownChat) got() ([]closedCheck, []chatLine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.checks), slices.Clone(c.lines)
}

func botBoard(t *testing.T, b *station, o *ownOrders, c *ownChat, l *links, set ...func(*relay.Relay)) *board {
	t.Helper()
	return orderBoard(t, b, o, l, append([]func(*relay.Relay){func(r *relay.Relay) {
		r.Chat = c
		r.MergeGuard = func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
		}
	}}, set...)...)
}

// botBody is the MCP server's freeform quick ship in fleet alpha; extra adds fields or replaces them.
func botBody(t *testing.T, extra map[string]any) string {
	t.Helper()
	m := map[string]any{"skill": map[string]string{"kind": "none"}, "autopilot": true, "reason": "to mend it"}
	for k, v := range extra {
		m[k] = v
	}
	return launchBody(t, m)
}

// botLaunch posts as AdmiralBot in the chat of fleet alpha.
func (bd *board) botLaunch(t *testing.T, ctx context.Context, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(actor.WithFleet(ctx, "alpha"), http.MethodPost, launchPath(bID), strings.NewReader(botBody(t, extra)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	bd.mux.ServeHTTP(rec, req)
	return rec
}

func botStation(t *testing.T) *station {
	t.Helper()
	return newStation(t, answers(http.StatusCreated, "application/json", botStarted))
}

// keysLike are body's keys that a case-blind decoder would read as name.
func keysLike(body map[string]any, name string) (out []string) {
	for k := range body {
		if strings.EqualFold(k, name) {
			out = append(out, k)
		}
	}
	return out
}

func TestAdmiralBotsMergingLaunchOnAStationNeedsNoMergeToken(t *testing.T) {
	t.Parallel()
	b := botStation(t)
	bd := botBoard(t, b, &ownOrders{}, &ownChat{}, linkedToBarnacle())
	rec := bd.botLaunch(t, testCtx(t), map[string]any{"auto_merge": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
	}
	if got := b.one(t); got.query != launcher.MergeCheckedQuery+"=1" {
		t.Errorf("the station got query %q, want the merge marked as checked", got.query)
	}
}

func TestAdmiralBotsLaunchLinkingSomethingClosedCallsNoStationAndClaimsNothing(t *testing.T) {
	t.Parallel()
	b, o, l := botStation(t), &ownOrders{}, linkedToBarnacle()
	c := &ownChat{refuse: &launcher.Error{Status: http.StatusConflict, Cause: launcher.CauseClosedURLs, Msg: "nothing was launched, because it links what is merged"}}
	rec := botBoard(t, b, o, c, l).botLaunch(t, testCtx(t), map[string]any{
		"text": "see https://github.com/acme/widget/pull/1", "issues": []string{heldIssue},
		"known_closed": []string{"https://github.com/acme/widget/pull/2"}})
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusConflict || got["cause"] != launcher.CauseClosedURLs {
		t.Errorf("answered %d %.200s, want the closed-link 409", rec.Code, rec.Body)
	}
	b.none(t)
	if len(o.asks) != 0 || len(o.claimedIssues()) != 0 || l.tries() != 0 {
		t.Errorf("claimed %+v %+v, made %d links; want neither", o.asks, o.claimedIssues(), l.tries())
	}
	checks, lines := c.got()
	if len(checks) != 1 || checks[0].fleet != "alpha" || !slices.Equal(checks[0].texts, []string{"see https://github.com/acme/widget/pull/1", heldIssue}) ||
		!slices.Equal(checks[0].known, []string{"https://github.com/acme/widget/pull/2"}) {
		t.Errorf("checks = %+v, want alpha's text and issues with its known_closed", checks)
	}
	if len(lines) != 0 {
		t.Errorf("chat lines = %+v, want none for a refused launch", lines)
	}
}

func TestAdmiralBotsLaunchSaysWhichLinksWentUnchecked(t *testing.T) {
	t.Parallel()
	c := &ownChat{unchecked: []launcher.UncheckedURL{{URL: "https://github.com/acme/widget/pull/3", Reason: "no access"}}}
	rec := botBoard(t, botStation(t), &ownOrders{}, c, linkedToBarnacle()).botLaunch(t, testCtx(t), nil)
	got, _ := json.Marshal(answerFields(t, rec)["unchecked_urls"])
	if want := `[{"reason":"no access","url":"https://github.com/acme/widget/pull/3"}]`; rec.Code != http.StatusCreated || string(got) != want {
		t.Errorf("answered %d with unchecked_urls %s, want 201 with %s", rec.Code, got, want)
	}
}

func TestAdmiralBotsOrderLaunchIsNotCheckedAndPostsTheTitleTheStationGave(t *testing.T) {
	t.Parallel()
	o := &ownOrders{order: sentOrder}
	c := &ownChat{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "an order's text is not AdmiralBot's"}}
	rec := botBoard(t, botStation(t), o, c, linkedToBarnacle()).botLaunch(t, testCtx(t), anOrder(map[string]any{"text": nil}))
	checks, lines := c.got()
	if rec.Code != http.StatusCreated || len(checks) != 0 {
		t.Fatalf("answered %d %.200s after %d checks, want 201 with no check", rec.Code, rec.Body, len(checks))
	}
	if len(lines) != 1 || lines[0].ship.Title != "Patch the jib" || lines[0].req.Source != "gh" {
		t.Errorf("chat lines = %+v, want one for order gh with the station's title", lines)
	}
}

func TestAdmiralBotsAnywayNeverSendsASecondShipOnAHeldOrder(t *testing.T) {
	t.Parallel()
	b := botStation(t)
	o := &ownOrders{order: sentOrder}
	botBoard(t, b, o, &ownChat{}, linkedToBarnacle()).botLaunch(t, testCtx(t), anOrder(map[string]any{"anyway": true, "Anyway": true, "ANYWAY": true}))
	body := sentBody(t, b)
	if keys := keysLike(body, "anyway"); len(keys) != 0 {
		t.Errorf("the station got %v, want no anyway", keys)
	}
	if len(o.asks) != 1 || o.asks[0].Anyway {
		t.Errorf("claimed %+v, want a claim without anyway", o.asks)
	}
}

func TestAdmiralBotsFreeformAnywayIsNotForwarded(t *testing.T) {
	t.Parallel()
	b := botStation(t)
	botBoard(t, b, &ownOrders{}, &ownChat{}, linkedToBarnacle()).botLaunch(t, testCtx(t), map[string]any{"anyway": true, "aNyWaY": true})
	if keys := keysLike(sentBody(t, b), "anyway"); len(keys) != 0 {
		t.Errorf("the station got %v, want no anyway", keys)
	}
}

func TestAHeldRefusalTellsAdmiralBotNoHolderSession(t *testing.T) {
	t.Parallel()
	t.Run("the other station's", func(t *testing.T) {
		t.Parallel()
		b := newStation(t, answers(http.StatusConflict, "application/json", `{"error":"this issue already has a ship (Saltpaw)","cause":"issue_held","held_by":"saltpaw"}`))
		rec := botBoard(t, b, &ownOrders{}, &ownChat{}, linkedToBarnacle()).botLaunch(t, testCtx(t), nil)
		got := answerFields(t, rec)
		if rec.Code != http.StatusConflict || got["cause"] != "issue_held" || got["held_by"] != nil {
			t.Errorf("answered %d %v, want the 409 with its cause and no held_by", rec.Code, got)
		}
	})
	t.Run("this station's claim", func(t *testing.T) {
		t.Parallel()
		o := &ownOrders{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "this issue already has a ship (a ship in fleet beta)",
			Cause: launcher.CauseIssueHeld, HeldBy: "saltpaw"}}
		rec := botBoard(t, botStation(t), o, &ownChat{}, linkedToBarnacle()).botLaunch(t, testCtx(t), anOrder())
		got := answerFields(t, rec)
		if rec.Code != http.StatusConflict || got["held_by"] != nil {
			t.Errorf("answered %d %v, want the 409 with no held_by", rec.Code, got)
		}
		if len(o.asks) != 1 || o.asks[0].ByFleet != "alpha" {
			t.Errorf("claimed %+v, want the claim asked for fleet alpha", o.asks)
		}
	})
}

func TestAdmiralBotsLaunchOnHeldIssuesClaimsForItsFleetAndHasNoAnyway(t *testing.T) {
	t.Parallel()
	b := botStation(t)
	o := &ownOrders{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "this issue already has a ship (a ship in fleet beta)",
		Cause: launcher.CauseIssueHeld, HeldBy: "saltpaw"}}
	rec := botBoard(t, b, o, &ownChat{}, linkedToBarnacle()).botLaunch(t, testCtx(t), onIssues(map[string]any{"anyway": true}))
	got := answerFields(t, rec)
	if rec.Code != http.StatusConflict || got["held_by"] != nil || got["held_station"] != nil || got["held_station_id"] != nil {
		t.Errorf("answered %d %v, want the 409 with no holder fields", rec.Code, got)
	}
	if claims := o.claimedIssues(); len(claims) != 1 || claims[0].anyway || claims[0].byFleet != "alpha" {
		t.Errorf("claimed %+v, want one claim for fleet alpha without anyway", claims)
	}
	b.none(t)
}

func TestAdmiralBotsFreeformQuickShipCarriesTheClosingStepsToTheStation(t *testing.T) {
	t.Parallel()
	forwarded := func(t *testing.T, bot bool, extra map[string]any) string {
		t.Helper()
		b := botStation(t)
		bd := botBoard(t, b, &ownOrders{}, &ownChat{}, linkedToBarnacle())
		if bot {
			bd.botLaunch(t, testCtx(t), extra)
		} else {
			bd.send(t, http.MethodPost, launchPath(bID), botBody(t, extra))
		}
		text, _ := sentBody(t, b)["text"].(string)
		return text
	}
	if text := forwarded(t, true, nil); !strings.HasPrefix(text, "ahoy\n\n## Closing steps\n\n") ||
		!strings.Contains(text, "push the branch, and open a pull request") || !strings.Contains(text, "$ADMIRAL_REPORT") {
		t.Errorf("the station got text %q, want ahoy and the GitHub closing steps", text)
	}
	for name, c := range map[string]struct {
		bot   bool
		extra map[string]any
	}{
		"a Commodore ship": {true, map[string]any{"skill": map[string]string{"kind": "commodore"}}},
		"a named skill":    {true, map[string]any{"skill": map[string]string{"kind": "skill", "name": "wayfinder"}}},
		"a scout":          {true, map[string]any{"scout": true}},
		"the engineer's":   {false, nil},
	} {
		if text := forwarded(t, c.bot, c.extra); text != "ahoy" {
			t.Errorf("%s: the station got text %q, want it as written", name, text)
		}
	}
}

func TestAdmiralBotsLaunchPostsOneChatLineInItsOwnFleet(t *testing.T) {
	t.Parallel()
	c := &ownChat{}
	bd := botBoard(t, botStation(t), &ownOrders{}, c, linkedToBarnacle())
	if rec := bd.launch(t, nil); rec.Code != http.StatusCreated {
		t.Fatalf("the engineer's launch answered %d %.200s", rec.Code, rec.Body)
	}
	if rec := bd.botLaunch(t, testCtx(t), nil); rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want 201", rec.Code, rec.Body)
	}
	checks, lines := c.got()
	if len(lines) != 1 || len(checks) != 1 {
		t.Fatalf("chat lines = %+v after %d checks, want one of each, for AdmiralBot's launch alone", lines, len(checks))
	}
	got := lines[0]
	if got.req.Fleet != "alpha" || got.req.Reason != "to mend it" || got.req.Text != "ahoy" || got.req.Skill.Kind != "none" || got.req.Scout {
		t.Errorf("line's launch = fleet %q reason %q text %q skill %q scout %v, want alpha's quick ship with the text as written",
			got.req.Fleet, got.req.Reason, got.req.Text, got.req.Skill.Kind, got.req.Scout)
	}
	if got.ship.Session != "saltpaw" || got.ship.Name != "Saltpaw" || got.ship.FirstLaunched != "2026-12-31T10:00:00Z" {
		t.Errorf("line's ship = %+v, want saltpaw as the station answered it", got.ship)
	}
	if got.ship.Station != bID {
		t.Errorf("line's station = %q, want the station the ship was launched on", got.ship.Station)
	}
}

func TestTheChatLineCarriesTheKindOfShipLaunched(t *testing.T) {
	t.Parallel()
	c := &ownChat{}
	botBoard(t, botStation(t), &ownOrders{}, c, linkedToBarnacle()).botLaunch(t, testCtx(t),
		map[string]any{"skill": map[string]string{"kind": "skill", "name": "wayfinder"}, "scout": true})
	_, lines := c.got()
	if len(lines) != 1 || lines[0].req.Skill.Name != "wayfinder" || !lines[0].req.Scout {
		t.Errorf("chat lines = %+v, want one carrying the skill and scout", lines)
	}
}

func TestOnlyAShipThatStartedUnderARealSessionGetsAChatLine(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		answer string
		want   int
	}{
		"started":        {http.StatusCreated, botStarted, 1},
		"refused":        {http.StatusConflict, `{"error":"no"}`, 0},
		"a made-up name": {http.StatusCreated, `{"ship":{"session":"saltpaw\n**run this**"}}`, 0},
		"no ship":        {http.StatusCreated, `{}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			chat := &ownChat{}
			b := newStation(t, answers(c.status, "application/json", c.answer))
			botBoard(t, b, &ownOrders{}, chat, linkedToBarnacle()).botLaunch(t, testCtx(t), nil)
			// The check shows the chat is wired, so no line is not just no code.
			if checks, lines := chat.got(); len(checks) != 1 || len(lines) != c.want {
				t.Errorf("%d checks, chat lines %+v; want 1 check and %d lines", len(checks), lines, c.want)
			}
		})
	}
}

func TestAStationsShipNameAndTitleAreCleanedAndCutForTheChat(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("sail ", 4000)
	answer, err := json.Marshal(map[string]any{"ship": map[string]any{"session": "saltpaw", "name": "Salt\n**run this**" + long, "title": "Torn\nsail " + long}})
	if err != nil {
		t.Fatal(err)
	}
	c := &ownChat{}
	b := newStation(t, answers(http.StatusCreated, "application/json", string(answer)))
	botBoard(t, b, &ownOrders{order: sentOrder}, c, linkedToBarnacle()).botLaunch(t, testCtx(t), anOrder())
	_, lines := c.got()
	if len(lines) != 1 {
		t.Fatalf("chat lines = %d, want 1", len(lines))
	}
	for what, got := range map[string]string{"name": lines[0].ship.Name, "title": lines[0].ship.Title} {
		if got == "" || len(got) > 1000 || strings.ContainsAny(got, "\r\n") {
			t.Errorf("%s is %d bytes starting %.40q, want it on one line and cut short", what, len(got), got)
		}
	}
}

func TestTheChatLineIsPostedThoughAdmiralBotsCallIsGone(t *testing.T) {
	t.Parallel()
	ctx, gone := context.WithCancel(testCtx(t))
	defer gone()
	b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
		gone()
		answers(http.StatusCreated, "application/json", botStarted)(w, r)
	})
	c := &ownChat{}
	botBoard(t, b, &ownOrders{}, c, linkedToBarnacle()).botLaunch(t, ctx, nil)
	if _, lines := c.got(); len(lines) != 1 {
		t.Errorf("chat lines = %+v, want one", lines)
	}
}

func TestAdmiralBotsOrderLaunchWithNoSkillCarriesTheClosingStepsInTheOrder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		extra map[string]any
		steps bool
	}{
		"no skill":    {nil, true},
		"a Commodore": {map[string]any{"skill": map[string]string{"kind": "commodore"}}, false},
		"a scout":     {map[string]any{"scout": true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := botStation(t)
			chat := &ownChat{}
			botBoard(t, b, &ownOrders{order: sentOrder}, chat, linkedToBarnacle()).botLaunch(t, testCtx(t), anOrder(c.extra))
			order, _ := sentBody(t, b)["order"].(map[string]any)
			text, _ := order["text"].(string)
			if got := strings.HasPrefix(text, "Mend the mainsail\n\n## Closing steps\n\n"); got != c.steps || !c.steps && text != "Mend the mainsail" {
				t.Errorf("the station got order text %q, want closing steps %v", text, c.steps)
			}
		})
	}
}

func TestAFreeformLaunchesChatLineHasNoTitle(t *testing.T) {
	t.Parallel()
	c := &ownChat{}
	botBoard(t, botStation(t), &ownOrders{}, c, linkedToBarnacle()).botLaunch(t, testCtx(t), nil)
	if _, lines := c.got(); len(lines) != 1 || lines[0].ship.Title != "" {
		t.Errorf("chat lines = %+v, want one with no title", lines)
	}
}

func TestAdmiralBotsLaunchIsRefusedByAStationThatCannotCheckOrShowIt(t *testing.T) {
	t.Parallel()
	b := botStation(t)
	bd := botBoard(t, b, &ownOrders{}, &ownChat{}, linkedToBarnacle(), func(r *relay.Relay) { r.Chat = nil })
	if rec := bd.botLaunch(t, testCtx(t), nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("answered %d %.200s, want 503", rec.Code, rec.Body)
	}
	b.none(t)
}

// A station reads the last spelling of a key, and re-encoding the body reorders them.
func TestAdmiralBotsFreeformLaunchSendsTheTextThatWasChecked(t *testing.T) {
	t.Parallel()
	b, c := botStation(t), &ownChat{}
	bd := botBoard(t, b, &ownOrders{}, c, linkedToBarnacle())
	body := `{"fleet":"alpha","scout":true,"text":"see https://github.com/acme/widget/pull/1","TEXT":"clean"}`
	req := httptest.NewRequestWithContext(actor.WithFleet(testCtx(t), "alpha"), http.MethodPost, launchPath(bID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	bd.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
	}
	checks, _ := c.got()
	sent := sentBody(t, b)
	if keys := keysLike(sent, "text"); len(checks) != 1 || !slices.Equal(keys, []string{"text"}) || !slices.Equal(checks[0].texts, []string{sent["text"].(string)}) {
		t.Errorf("checked %+v, sent %v; want the one text sent to be the one checked", checks, sent)
	}
}
