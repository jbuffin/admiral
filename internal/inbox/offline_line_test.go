package inbox

// A station's offline line: one Inbox item per station, updated in place and cleared by a dismiss.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/server"
)

const (
	stationA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	stationB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var t0 = time.Date(2026, 12, 9, 12, 2, 0, 0, time.UTC)

// offlineLines is the offline lines in the list a browser would get; the service has no watcher, so only Refresh puts a write there.
func offlineLines(s *Service) []Item {
	var out []Item
	for _, it := range s.List() {
		if it.Session == AdmiralSession && strings.HasPrefix(it.ID, "offline-") {
			out = append(out, it)
		}
	}
	return out
}

func titleOf(it Item) string {
	var title string
	_ = json.Unmarshal(it.Field("title"), &title)
	return title
}

func onlyLine(t *testing.T, s *Service) Item {
	t.Helper()
	lines := offlineLines(s)
	if len(lines) != 1 {
		t.Fatalf("got %d offline lines, want 1: %+v", len(lines), lines)
	}
	return lines[0]
}

func facts(t *testing.T, it Item) OfflineLine {
	t.Helper()
	l, ok := it.OfflineLine()
	if !ok {
		t.Fatalf("item %s carries no offline facts", it.ID)
	}
	return l
}

func drop(t *testing.T, s *Service, station string, at time.Time) {
	t.Helper()
	if err := s.StationWentOffline(station, "Mac Studio", at); err != nil {
		t.Fatalf("a drop at %s: %v", at, err)
	}
}

func back(t *testing.T, s *Service, station string, at time.Time) {
	t.Helper()
	if err := s.StationCameBack(station, at); err != nil {
		t.Fatalf("a return at %s: %v", at, err)
	}
}

func TestTheFirstDropWritesOneLineThatReachesTheListWithoutAWatcher(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)

	it := onlyLine(t, s)
	if want := "offline-" + stationA + "-" + strconv.FormatInt(t0.Unix(), 10); it.ID != want {
		t.Errorf("id = %q, want %q", it.ID, want)
	}
	if it.Kind != KindNotice || titleOf(it) != "Mac Studio went offline" {
		t.Errorf("kind %q title %q, want a notice titled %q", it.Kind, titleOf(it), "Mac Studio went offline")
	}
	if !it.Created.Equal(t0) {
		t.Errorf("created = %s, want the first drop %s", it.Created, t0)
	}
	if got, want := facts(t, it), (OfflineLine{Station: stationA, Name: "Mac Studio", Since: t0, Drops: 1}); got != want {
		t.Errorf("facts = %+v, want %+v", got, want)
	}
}

func TestTheLineCarriesItsFactsAsDataForTheShell(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	back(t, s, stationA, t0.Add(68*time.Minute))
	b, err := json.Marshal(onlyLine(t, s))
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Station *string `json:"station"`
		Notice  struct {
			Body    string `json:"body"`
			Offline struct {
				Name    string `json:"name"`
				Station string `json:"station"`
				Since   string `json:"since"`
				Drops   int    `json:"drops"`
				Back    string `json:"back"`
			} `json:"offline"`
		} `json:"notice"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		t.Fatal(err)
	}
	o := wire.Notice.Offline
	if o.Name != "Mac Studio" || o.Station != stationA || o.Since != "2026-12-09T12:02:00Z" || o.Drops != 1 || o.Back != "2026-12-09T13:10:00Z" {
		t.Errorf("notice.offline = %+v, want the station, RFC 3339 since and back, and 1 drop (item %s)", o, b)
	}
	if wire.Notice.Body == "" {
		t.Errorf("notice.body is empty, an older client reads nothing (item %s)", b)
	}
	if wire.Station != nil {
		t.Errorf("the item names station %q itself; the station ID belongs only in notice.offline", *wire.Station)
	}
}

func TestADropWhileTheLineStandsUpdatesItInPlaceAndCountsTheDrops(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	first := onlyLine(t, s)

	at := t0
	for i := 2; i <= 5; i++ {
		at = at.Add(10 * time.Minute)
		back(t, s, stationA, at.Add(time.Minute))
		drop(t, s, stationA, at.Add(2*time.Minute))
	}

	it := onlyLine(t, s)
	if it.ID != first.ID {
		t.Errorf("id = %q, want the same line %q", it.ID, first.ID)
	}
	if !it.Created.Equal(t0) {
		t.Errorf("created = %s, want the first drop %s so the line keeps its place", it.Created, t0)
	}
	if got := facts(t, it); got.Drops != 5 || !got.Since.Equal(t0) || !got.Back.IsZero() {
		t.Errorf("facts = %+v, want 5 drops since %s and not back", got, t0)
	}
	if titleOf(it) != "Mac Studio went offline" || !strings.Contains(it.NoticeBody(), "5 times") {
		t.Errorf("title %q body %q, want %q and a body saying 5 times", titleOf(it), it.NoticeBody(), "Mac Studio went offline")
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Home, "inbox", AdmiralSession)); len(entries) != 1 {
		t.Errorf("%d files under _admiral, want the one line (no temp file left, no second line)", len(entries))
	}
}

func TestTheReturnMarksTheLineBackAndKeepsItsPlace(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	first := onlyLine(t, s)
	backAt := t0.Add(68 * time.Minute)
	back(t, s, stationA, backAt)

	it := onlyLine(t, s)
	if it.ID != first.ID || !it.Created.Equal(t0) {
		t.Errorf("id %q created %s, want the same line %q created %s", it.ID, it.Created, first.ID, t0)
	}
	if got, want := facts(t, it), (OfflineLine{Station: stationA, Name: "Mac Studio", Since: t0, Drops: 1, Back: backAt}); got != want {
		t.Errorf("facts = %+v, want %+v", got, want)
	}
	if titleOf(it) != "Mac Studio was offline" {
		t.Errorf("title = %q, want %q", titleOf(it), "Mac Studio was offline")
	}
}

func TestDismissingTheLineClearsItAndTheNextDropStartsANewOne(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	first := onlyLine(t, s)
	if _, err := s.RemoveItem(AdmiralSession, first.ID); err != nil {
		t.Fatal(err)
	}
	if lines := offlineLines(s); len(lines) != 0 {
		t.Fatalf("after the dismiss: %+v, want no line", lines)
	}

	// The return of a dismissed line is nothing to update, and does not bring it back.
	back(t, s, stationA, t0.Add(time.Minute))
	if lines := offlineLines(s); len(lines) != 0 {
		t.Fatalf("a return after the dismiss wrote %+v, want no line", lines)
	}

	again := t0.Add(time.Hour)
	drop(t, s, stationA, again)
	it := onlyLine(t, s)
	if it.ID == first.ID {
		t.Errorf("the new line reuses id %q; a dismissed id stays hidden in the shell's queue", it.ID)
	}
	if got := facts(t, it); got.Drops != 1 || !got.Since.Equal(again) {
		t.Errorf("facts = %+v, want a fresh line, 1 drop since %s", got, again)
	}
}

func TestTwoStationsMakeTwoLines(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	if err := s.StationWentOffline(stationB, "Mac Mini", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	back(t, s, stationA, t0.Add(time.Hour))

	byStation := map[string]OfflineLine{}
	for _, it := range offlineLines(s) {
		l := facts(t, it)
		byStation[l.Station] = l
	}
	if len(byStation) != 2 || byStation[stationA].Back.IsZero() || !byStation[stationB].Back.IsZero() || byStation[stationB].Drops != 1 {
		t.Errorf("lines = %+v, want one per station, A back and B still offline", byStation)
	}
}

func TestAStationIDThatIsNot32HexCharactersIsRefusedAndWritesNothing(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	for _, id := range []string{"", "short", "../../etc/passwd", strings.ToUpper(stationA), stationA + "0", "gggggggggggggggggggggggggggggggg"} {
		if err := s.StationWentOffline(id, "x", t0); err == nil {
			t.Errorf("a drop of station %q was accepted", id)
		}
		if err := s.StationCameBack(id, t0); err == nil {
			t.Errorf("a return of station %q was accepted", id)
		}
	}
	if lines := offlineLines(s); len(lines) != 0 {
		t.Errorf("lines = %+v, want none", lines)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "inbox")); err == nil {
		if entries, _ := os.ReadDir(filepath.Join(s.Home, "inbox", AdmiralSession)); len(entries) != 0 {
			t.Errorf("%d files written for a refused id", len(entries))
		}
	}
}

func TestAReturnWithNoLineWritesNothing(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	back(t, s, stationA, t0)
	if lines := offlineLines(s); len(lines) != 0 {
		t.Errorf("lines = %+v, want none", lines)
	}
	// The no-op leaves nothing behind: the next drop is an ordinary first drop.
	drop(t, s, stationA, t0.Add(time.Hour))
	if got, want := facts(t, onlyLine(t, s)), (OfflineLine{Station: stationA, Name: "Mac Studio", Since: t0.Add(time.Hour), Drops: 1}); got != want {
		t.Errorf("facts = %+v, want %+v", got, want)
	}
}

func TestAnEventOlderThanTheLastOneAppliedIsIgnored(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	back(t, s, stationA, t0.Add(time.Hour))
	// The drop's hook ran late: a second drop that happened before the return.
	drop(t, s, stationA, t0.Add(30*time.Minute))
	got := facts(t, onlyLine(t, s))
	if got.Drops != 1 || got.Back.IsZero() {
		t.Errorf("facts = %+v after a late drop, want still 1 drop and back", got)
	}

	// A return that happened before the latest drop does not clear it.
	drop(t, s, stationA, t0.Add(2*time.Hour))
	back(t, s, stationA, t0.Add(90*time.Minute))
	got = facts(t, onlyLine(t, s))
	if got.Drops != 2 || !got.Back.IsZero() {
		t.Errorf("facts = %+v after a late return, want 2 drops and not back", got)
	}
}

func TestADropThatLandsAfterItsOwnReturnLeavesNoLine(t *testing.T) {
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	back(t, s, stationA, t0.Add(time.Minute))
	drop(t, s, stationA, t0)
	if lines := offlineLines(s); len(lines) != 0 {
		t.Errorf("lines = %+v, want none: the station was back before the drop was written", lines)
	}
	// Ignoring it must not silence a real drop after the return.
	later := t0.Add(time.Hour)
	drop(t, s, stationA, later)
	if got := facts(t, onlyLine(t, s)); !got.Since.Equal(later) || got.Drops != 1 {
		t.Errorf("facts = %+v, want a line for the later drop at %s", got, later)
	}
}

func TestARestartedAdmiralHearingAReturnAgainLeavesTheBackTimeAlone(t *testing.T) {
	home := t.TempDir()
	s := &Service{Home: home, Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	back(t, s, stationA, t0.Add(68*time.Minute))

	// A restart forgets the in-memory order guard; every stored station's first list then reads as a return.
	again := &Service{Home: home, Hub: server.NewHub()}
	back(t, again, stationA, t0.Add(5*time.Hour))
	again.Refresh() // the startup scan

	got := facts(t, onlyLine(t, again))
	if want := t0.Add(68 * time.Minute); !got.Back.Equal(want) {
		t.Errorf("back = %s, want the first return %s", got.Back, want)
	}
}

func TestALineStillOfflineWhenAdmiralStoppedIsMarkedBackByTheFirstReturnAfterTheRestart(t *testing.T) {
	home := t.TempDir()
	drop(t, &Service{Home: home, Hub: server.NewHub()}, stationA, t0)
	again := &Service{Home: home, Hub: server.NewHub()}
	back(t, again, stationA, t0.Add(5*time.Hour))
	if got := facts(t, onlyLine(t, again)); !got.Back.Equal(t0.Add(5 * time.Hour)) {
		t.Errorf("back = %s, want the first return this Admiral saw", got.Back)
	}
}

func TestWithMoreThanOneStandingLineTheNewestIsUpdated(t *testing.T) {
	home := t.TempDir()
	s := &Service{Home: home, Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	// A second line for the station, as a stray file would be: same shape, a later first drop.
	dir := filepath.Join(home, "inbox", AdmiralSession)
	oldID := "offline-" + stationA + "-" + strconv.FormatInt(t0.Unix(), 10)
	newer := t0.Add(time.Hour)
	newID := "offline-" + stationA + "-" + strconv.FormatInt(newer.Unix(), 10)
	b, err := os.ReadFile(filepath.Join(dir, oldID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.NewReplacer(oldID, newID, t0.Format(time.RFC3339), newer.Format(time.RFC3339)).Replace(string(b)))
	if err := os.WriteFile(filepath.Join(dir, newID+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	drop(t, s, stationA, t0.Add(2*time.Hour))
	s.Refresh()
	byID := map[string]OfflineLine{}
	for _, it := range offlineLines(s) {
		byID[it.ID] = facts(t, it)
	}
	if len(byID) != 2 || byID[oldID].Drops != 1 || byID[newID].Drops != 2 {
		t.Errorf("lines = %+v, want the older untouched and the newer at 2 drops", byID)
	}
}
