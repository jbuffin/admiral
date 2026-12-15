package inbox_test

// The risk_unaccepted Inbox item a held unattended launch leaves.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

const heldMsg = "Nobody has accepted Copilot's risks on this Mac in this fleet"

func held(what string) inbox.RiskUnaccepted {
	return inbox.RiskUnaccepted{Fleet: "work", Harness: "copilot", Platform: "darwin", What: what, At: time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC)}
}

func riskItems(t *testing.T, s *inbox.Service) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, it := range listed(t, s) {
		if it["kind"] == "risk_unaccepted" {
			out = append(out, it)
		}
	}
	return out
}

func TestAHeldLaunchLeavesOneItemInAdmiralsOwnInboxWithItsFieldsTitleAndBody(t *testing.T) {
	s, home, _ := newInbox(t)
	s.Fleet = func(key string) (inbox.FleetInfo, bool) {
		return inbox.FleetInfo{Key: key, Name: "Work", Color: "#38bdf8"}, key == "work"
	}
	id, err := inbox.PublishRiskUnaccepted(home, held("Nightly sweep"), heldMsg)
	if err != nil {
		t.Fatalf("PublishRiskUnaccepted: %v", err)
	}
	if !strings.HasPrefix(id, "risk-") || !strings.HasSuffix(id, "-copilot-darwin") {
		t.Errorf("item id = %q, want risk-<hash of the fleet key>-copilot-darwin", id)
	}
	items := riskItems(t, s)
	if len(items) != 1 || items[0]["id"] != id {
		t.Fatalf("risk items = %v, want the one published as %q", items, id)
	}
	it := items[0]
	if it["title"] != "Couldn't launch Nightly sweep on Copilot" || it["body"] != heldMsg || it["fleet"] != "work" {
		t.Errorf("item = %v, want the title, the refusal's message as its body and fleet work", it)
	}
	raw, _ := json.Marshal(it["risk_unaccepted"])
	var got inbox.RiskUnaccepted
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("risk_unaccepted object %s: %v", raw, err)
	}
	if got.Fleet != "work" || got.Harness != "copilot" || got.Platform != "darwin" || got.What != "Nightly sweep" || !got.At.Equal(held("").At) {
		t.Errorf("risk_unaccepted = %+v, want the fleet, harness, platform, what and time it was given", got)
	}
}

func TestTheItemIdFitsTheLimitForALongFleetKeyAndIsOnePerFleetHarnessAndPlatform(t *testing.T) {
	_, home, _ := newInbox(t)
	id := func(r inbox.RiskUnaccepted) string {
		t.Helper()
		got, err := inbox.PublishRiskUnaccepted(home, r, heldMsg)
		if err != nil {
			t.Fatalf("PublishRiskUnaccepted(%+v): %v", r, err)
		}
		return got
	}
	long := held("a")
	long.Fleet = strings.Repeat("k", 60)
	base, again, longID := id(held("a")), id(held("b")), id(long)
	other := held("a")
	other.Platform = "windows"
	otherHarness := held("a")
	otherHarness.Harness = "codex"
	if base != again {
		t.Errorf("the same key gave %q then %q, want one id", base, again)
	}
	if len(longID) > 64 {
		t.Errorf("id %q is %d characters, want at most 64", longID, len(longID))
	}
	ids := map[string]bool{base: true, longID: true, id(other): true, id(otherHarness): true}
	if len(ids) != 4 {
		t.Errorf("ids = %v, want one per fleet, harness and platform", ids)
	}
}

func TestAnOpenItemIsWrittenOnceAndLeftAlone(t *testing.T) {
	s, home, _ := newInbox(t)
	for _, what := range []string{"Nightly sweep", "Weekly digest"} {
		if _, err := inbox.PublishRiskUnaccepted(home, held(what), heldMsg); err != nil {
			t.Fatalf("PublishRiskUnaccepted(%q): %v", what, err)
		}
	}
	items := riskItems(t, s)
	if len(items) != 1 || items[0]["title"] != "Couldn't launch Nightly sweep on Copilot" {
		t.Errorf("risk items = %v, want the first one only, unchanged", items)
	}
}

func TestClosingTheItemRemovesItFromTheInboxAndALaterLapseOpensAFreshOne(t *testing.T) {
	s, home, _ := newInbox(t)
	if _, err := inbox.PublishRiskUnaccepted(home, held("Nightly sweep"), heldMsg); err != nil {
		t.Fatal(err)
	}
	if err := inbox.CloseRiskUnaccepted(home, "work", "copilot", "darwin"); err != nil {
		t.Fatalf("CloseRiskUnaccepted: %v", err)
	}
	if items := riskItems(t, s); len(items) != 0 {
		t.Fatalf("risk items = %v after the close, want none", items)
	}
	if _, err := inbox.PublishRiskUnaccepted(home, held("Weekly digest"), heldMsg); err != nil {
		t.Fatal(err)
	}
	items := riskItems(t, s)
	if len(items) != 1 || items[0]["title"] != "Couldn't launch Weekly digest on Copilot" {
		t.Errorf("risk items = %v, want a fresh item for the later lapse", items)
	}
}

func TestClosingLeavesOtherKeysAndClosingNothingIsNotAnError(t *testing.T) {
	s, home, _ := newInbox(t)
	if err := inbox.CloseRiskUnaccepted(home, "work", "copilot", "darwin"); err != nil {
		t.Errorf("closing with nothing open: %v, want none", err)
	}
	other := held("x")
	other.Harness = "codex"
	for _, r := range []inbox.RiskUnaccepted{held("a"), other} {
		if _, err := inbox.PublishRiskUnaccepted(home, r, heldMsg); err != nil {
			t.Fatal(err)
		}
	}
	if err := inbox.CloseRiskUnaccepted(home, "work", "copilot", "darwin"); err != nil {
		t.Fatal(err)
	}
	items := riskItems(t, s)
	if len(items) != 1 || items[0]["title"] != "Couldn't launch x on Codex" {
		t.Errorf("risk items = %v, want only the Codex one left", items)
	}
}

func TestAHarnessHoldingASlashOrDotDotClosesNothingOutsideTheItemDir(t *testing.T) {
	_, home, _ := newInbox(t)
	inboxDir := filepath.Join(home, "inbox")
	victims := []string{filepath.Join(inboxDir, "victim-darwin.json"), filepath.Join(home, "victim-darwin.json")}
	if err := os.MkdirAll(filepath.Join(inboxDir, inbox.AdmiralSession), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, v := range victims {
		if err := os.WriteFile(v, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, harness := range []string{"/../../victim", "/../../../victim", "../victim", "a/b"} {
		if err := inbox.CloseRiskUnaccepted(home, "work", harness, "darwin"); err != nil {
			t.Errorf("CloseRiskUnaccepted(%q): %v, want nothing to close and no error", harness, err)
		}
	}
	for _, v := range victims {
		if _, err := os.Stat(v); err != nil {
			t.Errorf("%s: %v, want it left in place", v, err)
		}
	}
}
