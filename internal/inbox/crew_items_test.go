package inbox_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

const (
	adHocDefinition = "---\nname: scout\nrole: scout\nbased-on: implementer\npick-me-when: a run needs a map of the repo\nad-hoc: true\nad-hoc-run: \"run-a\"\n---\n\nMap the repo.\n"
	longNote        = "x"
)

func workFleet(key string) (inbox.FleetInfo, bool) {
	return inbox.FleetInfo{Key: "work", Name: "Work", Color: "#38bdf8"}, key == "work"
}

func crewDirOf(home string) string { return filepath.Join(home, "fleets", "work", "crew") }

func putAdHoc(t *testing.T, home, name, text string) string {
	t.Helper()
	p := filepath.Join(crewDirOf(home), "ad-hoc", name+".md")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func crewRun(home string) inbox.CrewRun {
	return inbox.CrewRun{Home: home, FleetKey: "work", Fleets: workFleet, Ship: "Saltpaw", Session: "saltpaw",
		Launched: "2026-11-10T09:00:00Z", RunDate: "2026-11-10"}
}

func reportOf(extra map[string]any) []byte {
	r := map[string]any{"version": 2, "result": "done", "why": "ok"}
	for k, v := range extra {
		r[k] = v
	}
	b, _ := json.Marshal(r)
	return b
}

func noteOf(member, role, scope, repo, text string, replaces any, adHoc bool) map[string]any {
	var r any
	if repo != "" {
		r = repo
	}
	return map[string]any{"member": member, "role": role, "scope": scope, "repo": r, "note": text, "replaces": replaces, "ad-hoc": adHoc}
}

// crewItems reads the crew items written into Admiral's own inbox, by kind.
func crewItems(t *testing.T, home string) map[string][]map[string]any {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(home, "inbox", inbox.AdmiralSession, "crew-*.json"))
	out := map[string][]map[string]any{}
	for _, f := range files {
		if strings.HasSuffix(f, ".answer.json") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var it map[string]any
		if err := json.Unmarshal(b, &it); err != nil {
			t.Fatal(err)
		}
		out[it["kind"].(string)] = append(out[it["kind"].(string)], it)
	}
	return out
}

func notesIn(t *testing.T, it map[string]any, kind string) []map[string]any {
	t.Helper()
	obj, _ := it[kind].(map[string]any)
	var out []map[string]any
	for _, n := range obj["notes"].([]any) {
		out = append(out, n.(map[string]any))
	}
	return out
}

func texts(ns []map[string]any) []string {
	out := []string{}
	for _, n := range ns {
		out = append(out, n["note"].(string))
	}
	return out
}

func idHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

func TestAReportWithNotesAndAnAdHocMemberWritesOneItemOfEachKindAndNothingToTheCrew(t *testing.T) {
	home := t.TempDir()
	adhoc := putAdHoc(t, home, "scout", adHocDefinition)
	report := reportOf(map[string]any{
		"cast": []any{
			map[string]any{"member": "bosun", "role": "implementer", "ad_hoc": false},
			map[string]any{"member": "scout", "role": "scout", "ad_hoc": true},
		},
		"notes": []any{
			noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false),
			noteOf("bosun", "implementer", "repo", "acme/widgets", "tests need tmux", "2026-10-01 (old): tests need nothing", false),
			noteOf("scout", "scout", "repo", "acme/widgets", "the map lives in docs", nil, true),
		},
	})
	if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
		t.Fatal(err)
	}
	items := crewItems(t, home)
	if len(items["crew_notes"]) != 1 || len(items["crew_member"]) != 1 {
		t.Fatalf("items = %v, want one crew_notes and one crew_member", items)
	}

	cn := items["crew_notes"][0]
	obj := cn["crew_notes"].(map[string]any)
	opened, _ := obj["opened"].(string)
	if _, err := time.Parse(time.RFC3339Nano, opened); err != nil || !strings.HasSuffix(opened, "Z") {
		t.Errorf("opened = %q, want an RFC 3339 UTC time", opened)
	}
	h := idHash("work", opened)
	if cn["id"] != "crew-notes-"+h || cn["version"] != float64(1) || cn["title"] != "Crew notes for Work" || cn["created"] == nil {
		t.Errorf("crew_notes header = %v, want id crew-notes-%s, version 1, the fleet's title and created", cn, h)
	}
	if obj["fleet"] != "work" || obj["ship"] != "Saltpaw" || obj["run_date"] != "2026-11-10" {
		t.Errorf("crew_notes object = %v", obj)
	}
	ns := notesIn(t, cn, "crew_notes")
	if len(ns) != 2 {
		t.Fatalf("crew_notes holds %v, want the two notes of the member that isn't ad hoc", ns)
	}
	if ns[0]["member"] != "bosun" || ns[0]["role"] != "implementer" || ns[0]["scope"] != "fleet" || ns[0]["note"] != "the build needs make" || ns[0]["replaces"] != nil || ns[0]["id"] == "" {
		t.Errorf("first note = %v", ns[0])
	}
	if ns[1]["scope"] != "repo" || ns[1]["repo"] != "acme/widgets" || ns[1]["replaces"] != "2026-10-01 (old): tests need nothing" || ns[1]["id"] == ns[0]["id"] {
		t.Errorf("second note = %v", ns[1])
	}
	for _, n := range ns {
		wantSources(t, n, src("saltpaw", "2026-11-10T09:00:00Z", "Saltpaw", "2026-11-10"))
		if n["status"] != "processing" {
			t.Errorf("note %v: status = %v, want processing", n["note"], n["status"])
		}
	}

	cm := items["crew_member"][0]
	hm := idHash("saltpaw", "2026-11-10T09:00:00Z", "scout")
	mo := cm["crew_member"].(map[string]any)
	if cm["id"] != "crew-member-"+hm || cm["title"] == "" || mo["fleet"] != "work" || mo["ship"] != "Saltpaw" || mo["run_date"] != "2026-11-10" ||
		mo["member"] != "scout" || mo["role"] != "scout" || mo["definition"] != adHocDefinition {
		t.Errorf("crew_member = %v, want id crew-member-%s and the definition as read", cm, hm)
	}
	if got := texts(notesIn(t, cm, "crew_member")); !reflect.DeepEqual(got, []string{"the map lives in docs"}) {
		t.Errorf("crew_member notes = %v, want the ad hoc note", got)
	}

	if _, err := os.Stat(filepath.Join(crewDirOf(home), "memory")); !os.IsNotExist(err) {
		t.Errorf("crew/memory exists before any answer: %v", err)
	}
	if b, _ := os.ReadFile(adhoc); string(b) != adHocDefinition {
		t.Error("the ad hoc file changed")
	}
}

func TestWritingTheSameRunAgainWritesNoDuplicates(t *testing.T) {
	home := t.TempDir()
	putAdHoc(t, home, "scout", adHocDefinition)
	report := reportOf(map[string]any{
		"cast":  []any{map[string]any{"member": "scout", "role": "scout", "ad_hoc": true}},
		"notes": []any{noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false)},
	})
	for i := 0; i < 2; i++ {
		if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(home, "inbox", inbox.AdmiralSession, "*.json"))
	if len(files) != 2 {
		t.Errorf("files = %v, want the two items once", files)
	}
	ns := notesIn(t, crewItems(t, home)["crew_notes"][0], "crew_notes")
	if len(ns) != 1 {
		t.Fatalf("notes = %v, want the one proposal once", ns)
	}
	wantSources(t, ns[0], src("saltpaw", "2026-11-10T09:00:00Z", "Saltpaw", "2026-11-10"))
}

// openItems is the fleet work's unanswered crew notes items that have an opening time.
func openItems(t *testing.T, home, fleet string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, it := range crewItems(t, home)["crew_notes"] {
		obj, _ := it["crew_notes"].(map[string]any)
		_, err := os.Stat(filepath.Join(home, "inbox", inbox.AdmiralSession, it["id"].(string)+".answer.json"))
		if os.IsNotExist(err) && obj["fleet"] == fleet && obj["opened"] != nil {
			out = append(out, it)
		}
	}
	return out
}

func openItem(t *testing.T, home string) (map[string]any, string) {
	t.Helper()
	return openItemOf(t, home, "work")
}

func openItemOf(t *testing.T, home, fleet string) (map[string]any, string) {
	t.Helper()
	open := openItems(t, home, fleet)
	if len(open) != 1 {
		t.Fatalf("open crew notes items of the fleet = %d, want 1; crew_notes items on disk: %v", len(open), crewItems(t, home)["crew_notes"])
	}
	return open[0], open[0]["id"].(string)
}

// endRun ends one run with these proposals.
func endRun(t *testing.T, run inbox.CrewRun, notes ...any) {
	t.Helper()
	if err := inbox.WriteCrewItems(run, reportOf(map[string]any{"notes": notes})); err != nil {
		t.Fatal(err)
	}
}

func runOf(home, ship, session, launched, date string) inbox.CrewRun {
	run := crewRun(home)
	run.Ship, run.Session, run.Launched, run.RunDate = ship, session, launched, date
	return run
}

// src is a source as sourcesOf prints it.
func src(session, launched, ship, date string) string {
	return idHash(session, launched) + "|" + ship + "|" + date
}

func sourcesOf(n map[string]any) []string {
	list, _ := n["sources"].([]any)
	out := []string{}
	for _, e := range list {
		s, _ := e.(map[string]any)
		out = append(out, fmt.Sprintf("%v|%v|%v", s["run"], s["ship"], s["run_date"]))
	}
	return out
}

func wantSources(t *testing.T, n map[string]any, want ...string) {
	t.Helper()
	if got := sourcesOf(n); !reflect.DeepEqual(got, want) {
		t.Errorf("note %v: sources = %v, want %v", n["note"], got, want)
	}
}

// rowsByNote is the item's proposals by their text, and fails on a repeated text or id.
func rowsByNote(t *testing.T, it map[string]any) map[string]map[string]any {
	t.Helper()
	out, ids := map[string]map[string]any{}, map[string]bool{}
	for _, n := range notesIn(t, it, "crew_notes") {
		text, id := n["note"].(string), n["id"].(string)
		if out[text] != nil || ids[id] || id == "" {
			t.Errorf("repeated or empty row: %v", n)
		}
		out[text], ids[id] = n, true
	}
	return out
}

func TestTwoRunsOfAFleetShareOneItemThatListsEachProposalsRuns(t *testing.T) {
	home := t.TempDir()
	first := runOf(home, "Saltpaw", "saltpaw", "2026-11-10T09:00:00Z", "2026-11-10")
	second := runOf(home, "Brine", "brine", "2026-11-11T09:00:00Z", "2026-11-11")
	endRun(t, first,
		noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false),
		noteOf("lookout", "reviewer", "repo", "acme/widgets", "the map lives in docs", nil, false))
	before, firstID := openItem(t, home)
	rows := rowsByNote(t, before)
	makeID, mapID := rows["the build needs make"]["id"], rows["the map lives in docs"]["id"]

	endRun(t, second, noteOf("gunner", "implementer", "fleet", "", "tests need tmux", nil, false))

	it, id := openItem(t, home)
	obj := it["crew_notes"].(map[string]any)
	if id != firstID || obj["opened"] != before["crew_notes"].(map[string]any)["opened"] {
		t.Errorf("open item = %s %v, want the one the first run opened, %s", id, obj["opened"], firstID)
	}
	if obj["ship"] != "Saltpaw" || obj["run_date"] != "2026-11-10" {
		t.Errorf("ship and run_date = %v %v, want those of the run that opened the item", obj["ship"], obj["run_date"])
	}
	rows = rowsByNote(t, it)
	if len(rows) != 3 {
		t.Fatalf("rows = %v, want both runs' proposals", rows)
	}
	if rows["the build needs make"]["id"] != makeID || rows["the map lives in docs"]["id"] != mapID {
		t.Errorf("the first run's note ids changed: %v", rows)
	}
	mine := src("saltpaw", "2026-11-10T09:00:00Z", "Saltpaw", "2026-11-10")
	wantSources(t, rows["the build needs make"], mine)
	wantSources(t, rows["the map lives in docs"], mine)
	wantSources(t, rows["tests need tmux"], src("brine", "2026-11-11T09:00:00Z", "Brine", "2026-11-11"))
	for text, n := range rows {
		if n["status"] != "processing" {
			t.Errorf("%s: status = %v, want processing", text, n["status"])
		}
	}
}

func TestARepeatedProposalAddsItsRunToTheRowItRepeats(t *testing.T) {
	home := t.TempDir()
	first := runOf(home, "Saltpaw", "saltpaw", "2026-11-10T09:00:00Z", "2026-11-10")
	second := runOf(home, "Brine", "brine", "2026-11-11T09:00:00Z", "2026-11-11")
	old := "2026-10-01 (old): the build needs nothing"
	endRun(t, first,
		noteOf("bosun", "implementer", "fleet", "", "The build needs make.", old, false),
		noteOf("bosun", "implementer", "repo", "acme/widgets", "tests need tmux", nil, false))
	endRun(t, second,
		noteOf("bosun", "reviewer", "fleet", "", "the build  needs MAKE", nil, false),
		noteOf("bosun", "implementer", "repo", "acme/gadgets", "tests need tmux", nil, false),
		noteOf("lookout", "reviewer", "fleet", "", "the build needs make", nil, false))
	endRun(t, first, noteOf("bosun", "implementer", "fleet", "", "The build needs make.", old, false))

	it, _ := openItem(t, home)
	var got []string
	for _, n := range notesIn(t, it, "crew_notes") {
		repo, _ := n["repo"].(string)
		got = append(got, fmt.Sprintf("%v|%s|%v %v", n["member"], repo, n["note"], sourcesOf(n)))
	}
	a := src("saltpaw", "2026-11-10T09:00:00Z", "Saltpaw", "2026-11-10")
	b := src("brine", "2026-11-11T09:00:00Z", "Brine", "2026-11-11")
	want := []string{
		"bosun||The build needs make. [" + a + " " + b + "]",
		"bosun|acme/widgets|tests need tmux [" + a + "]",
		"bosun|acme/gadgets|tests need tmux [" + b + "]",
		"lookout||the build needs make [" + b + "]",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	rowsIDs := map[any]bool{}
	for _, n := range notesIn(t, it, "crew_notes") {
		rowsIDs[n["id"]] = true
		if n["note"] == "The build needs make." && (n["role"] != "implementer" || n["replaces"] != old) {
			t.Errorf("merged row = %v, want the first proposal's role and replaces", n)
		}
	}
	if len(rowsIDs) != 4 {
		t.Errorf("note ids = %v, want four different ones", rowsIDs)
	}
}

func TestTwoRunsEndingAtOnceMakeOneItemHoldingBoth(t *testing.T) {
	home := t.TempDir()
	runs := []inbox.CrewRun{
		runOf(home, "Saltpaw", "saltpaw", "2026-11-10T09:00:00Z", "2026-11-10"),
		runOf(home, "Brine", "brine", "2026-11-10T09:00:00Z", "2026-11-10"),
	}
	start, done := make(chan struct{}), make(chan error, len(runs))
	for i, run := range runs {
		report := reportOf(map[string]any{"notes": []any{noteOf("bosun", "implementer", "fleet", "", fmt.Sprintf("fact %d", i), nil, false)}})
		go func() {
			<-start
			done <- inbox.WriteCrewItems(run, report)
		}()
	}
	close(start)
	for range runs {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	it, _ := openItem(t, home)
	if rows := rowsByNote(t, it); len(rows) != 2 || rows["fact 0"] == nil || rows["fact 1"] == nil {
		t.Errorf("rows = %v, want both runs' proposals", rows)
	}
}

func TestARunThatWouldPutTheItemPastTheReadCapAddsNothingToIt(t *testing.T) {
	home := t.TempDir()
	endRun(t, runOf(home, "Saltpaw", "saltpaw", "2026-11-10T09:00:00Z", "2026-11-10"),
		noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false))
	_, id := openItem(t, home)
	path := filepath.Join(home, "inbox", inbox.AdmiralSession, id+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Each "<" is six bytes once encoded, so 300 rows pass the cap.
	wide := strings.Repeat("<", 290)
	var notes []any
	for i := range 300 {
		notes = append(notes, noteOf(fmt.Sprintf("m%d", i/3), "implementer", "fleet", "", fmt.Sprintf("%d %s", i, wide), "2026-10-01 (old): "+wide, false))
	}
	err = inbox.WriteCrewItems(runOf(home, "Brine", "brine", "2026-11-10T09:00:00Z", "2026-11-10"), reportOf(map[string]any{"notes": notes}))

	if err == nil || !strings.Contains(err.Error(), idHash("brine", "2026-11-10T09:00:00Z")) || !strings.Contains(err.Error(), "Brine") {
		t.Errorf("error = %.300v, want one naming Brine's run", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("the item was rewritten: %d bytes, was %d", len(after), len(before))
	}
	if all := crewItems(t, home)["crew_notes"]; len(all) != 1 {
		t.Errorf("crew_notes items = %d, want only the earlier one", len(all))
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := inbox.ReadItem(root, inbox.AdmiralSession, id); err != nil {
		t.Errorf("the earlier run's item can no longer be read: %v", err)
	}
}

func TestANewProposalIsNumberedAfterTheHighestIdInTheItem(t *testing.T) {
	r := newCrewRig(t)
	r.seedFleetItem(
		fleetNote("n2", "the build needs make", "checked", source("run-a", "Saltpaw", "2026-11-08")),
		fleetNote("n3", "tests need tmux", "checked", source("run-b", "Gale", "2026-11-09")),
	)

	item, _ := writeRun(t, r, "Brine", "brine", proposed("bosun", "", "the logs are in /var/log"))

	if got := rowsByNote(t, item)["the logs are in /var/log"]["id"]; got != "n4" {
		t.Errorf("new row's id = %v, want n4", got)
	}
}

func TestAnAdHocMemberOfTheCastWithNoNotesStillGetsAnItem(t *testing.T) {
	home := t.TempDir()
	putAdHoc(t, home, "scout", adHocDefinition)
	report := reportOf(map[string]any{"cast": []any{map[string]any{"member": "scout", "role": "scout", "ad_hoc": true}}})
	if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
		t.Fatal(err)
	}
	items := crewItems(t, home)
	if len(items["crew_member"]) != 1 || len(items["crew_notes"]) != 0 {
		t.Fatalf("items = %v, want one crew_member and no crew_notes", items)
	}
	if got := notesIn(t, items["crew_member"][0], "crew_member"); len(got) != 0 {
		t.Errorf("notes = %v, want none", got)
	}
}

// savedLine is a note line, without its dash, of n characters.
func savedLine(n int) string {
	const head = "2026-10-01 (old): "
	return head + strings.Repeat("x", n-len(head))
}

func TestBadNotesAreSkippedOneByOneAndTheRestAreKept(t *testing.T) {
	home := t.TempDir()
	good := func(i string) map[string]any {
		return noteOf("bosun", "implementer", "fleet", "", "good fact "+i, nil, false)
	}
	notes := []any{
		good("1"),
		noteOf("Bad Name", "implementer", "fleet", "", "bad member name", nil, false),
		noteOf("bosun", "implementer", "repo", "acme/..", "dotdot repo", nil, false),
		noteOf("bosun", "implementer", "repo", "../widgets", "dotdot owner", nil, false),
		noteOf("bosun", "implementer", "fleet", "", "two\nlines", nil, false),
		noteOf("bosun", "implementer", "fleet", "", "hidden‮character", nil, false),
		noteOf("bosun", "implementer", "fleet", "", "   ", nil, false),
		noteOf("bosun", "implementer", "fleet", "", strings.Repeat("x", 301), nil, false),
		noteOf("bosun", "implementer", "galaxy", "", "bad scope", nil, false),
		noteOf("bosun", "implementer", "fleet", "", "replaces a non-note", "just some text", false),
		noteOf("checker", "fix-checker", "fleet", "", "a fix checker has no memory", nil, false),
		good("2"),
		good("3"),
		good("4 is over the cap of three per member"),
		noteOf("lookout", "reviewer", "fleet", "", "lookout fact", nil, false),
		noteOf("gunner", "reviewer", "fleet", "", "replaces a line too long to be a saved one", savedLine(380), false),
		noteOf("gunner", "reviewer", "fleet", "", "replaces the longest saved line", savedLine(379), false),
	}
	if err := inbox.WriteCrewItems(crewRun(home), reportOf(map[string]any{"notes": notes})); err != nil {
		t.Fatal(err)
	}
	items := crewItems(t, home)
	if len(items["crew_notes"]) != 1 {
		t.Fatalf("items = %v", items)
	}
	want := []string{"good fact 1", "good fact 2", "good fact 3", "lookout fact", "replaces the longest saved line"}
	if got := texts(notesIn(t, items["crew_notes"][0], "crew_notes")); !reflect.DeepEqual(got, want) {
		t.Errorf("notes = %v, want %v", got, want)
	}
}

func TestAFleetNoteDropsItsRepoAndAMaximumLengthNoteIsKept(t *testing.T) {
	home := t.TempDir()
	max := strings.Repeat("x", 300)
	report := reportOf(map[string]any{"notes": []any{
		noteOf("bosun", "implementer", "fleet", "acme/widgets", max, nil, false),
	}})
	if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
		t.Fatal(err)
	}
	ns := notesIn(t, crewItems(t, home)["crew_notes"][0], "crew_notes")
	if len(ns) != 1 || ns[0]["note"] != max {
		t.Fatalf("notes = %v, want the 300-character note", ns)
	}
	if repo, _ := ns[0]["repo"].(string); repo != "" {
		t.Errorf("repo = %v, want it dropped on a fleet note", ns[0]["repo"])
	}
}

func TestNoItemIsWrittenWhenThereIsNothingToProposeOrNoFleetToProposeTo(t *testing.T) {
	note := []any{noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false)}
	for name, c := range map[string]struct {
		run    func(inbox.CrewRun) inbox.CrewRun
		report []byte
	}{
		"no fleet":           {func(r inbox.CrewRun) inbox.CrewRun { r.FleetKey = ""; return r }, reportOf(map[string]any{"notes": note})},
		"unconfigured fleet": {func(r inbox.CrewRun) inbox.CrewRun { r.FleetKey = "gone"; return r }, reportOf(map[string]any{"notes": note})},
		"a key that climbs":  {func(r inbox.CrewRun) inbox.CrewRun { r.FleetKey = "../work"; return r }, reportOf(map[string]any{"notes": note})},
		"version 1":          {func(r inbox.CrewRun) inbox.CrewRun { return r }, []byte(`{"version":1,"result":"done","why":"ok","notes":[{"member":"bosun","role":"implementer","scope":"fleet","repo":null,"note":"the build needs make","replaces":null,"ad-hoc":false}]}`)},
		"no notes":           {func(r inbox.CrewRun) inbox.CrewRun { return r }, reportOf(nil)},
		"only fix-checker":   {func(r inbox.CrewRun) inbox.CrewRun { return r }, reportOf(map[string]any{"notes": []any{noteOf("checker", "fix-checker", "fleet", "", "x", nil, false)}})},
		"not JSON":           {func(r inbox.CrewRun) inbox.CrewRun { return r }, []byte(`{`)},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			_ = inbox.WriteCrewItems(c.run(crewRun(home)), c.report)
			if items := crewItems(t, home); len(items) != 0 {
				t.Errorf("items = %v, want none", items)
			}
		})
	}
}

func TestAnAdHocMemberWithoutAUsableFileGetsNoItemAndItsNotesAreDropped(t *testing.T) {
	report := reportOf(map[string]any{"notes": []any{
		noteOf("scout", "scout", "fleet", "", "the map lives in docs", nil, true),
		noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false),
	}})
	for name, setup := range map[string]func(t *testing.T, home string){
		"a symlink": func(t *testing.T, home string) {
			real := filepath.Join(t.TempDir(), "scout.md")
			if err := os.WriteFile(real, []byte(adHocDefinition), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(crewDirOf(home), "ad-hoc"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(crewDirOf(home), "ad-hoc", "scout.md")); err != nil {
				t.Fatal(err)
			}
		},
		"a file without ad-hoc: true": func(t *testing.T, home string) {
			putAdHoc(t, home, "scout", strings.Replace(adHocDefinition, "ad-hoc: true\n", "", 1))
		},
		"no file": func(t *testing.T, home string) {},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			setup(t, home)
			if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
				t.Fatal(err)
			}
			items := crewItems(t, home)
			if len(items["crew_member"]) != 0 {
				t.Errorf("crew_member items = %v, want none", items["crew_member"])
			}
			if len(items["crew_notes"]) != 1 || !reflect.DeepEqual(texts(notesIn(t, items["crew_notes"][0], "crew_notes")), []string{"the build needs make"}) {
				t.Errorf("crew_notes = %v, want only the note of the member that isn't ad hoc, never the ad hoc one", items["crew_notes"])
			}
		})
	}
}

func TestTheListTagsCrewItemsWithTheirFleetAndLeavesTheTagsOffForAFleetThatIsGone(t *testing.T) {
	s, home, _ := newInbox(t)
	s.Fleet = workFleet
	putAdHoc(t, home, "scout", adHocDefinition)
	report := reportOf(map[string]any{
		"cast":  []any{map[string]any{"member": "scout", "role": "scout", "ad_hoc": true}},
		"notes": []any{noteOf("bosun", "implementer", "fleet", "", "the build needs make", nil, false)},
	})
	if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
		t.Fatal(err)
	}
	gone := crewNotesItem("crew-notes-gone", "gone", "Saltpaw", []map[string]any{crewNote("n1", "bosun", "fleet", "", "x", nil)})
	writeItem(t, shipDir(t, home, inbox.AdmiralSession), "crew-notes-gone.json", gone)

	byID := map[string]map[string]any{}
	for _, it := range listed(t, s) {
		byID[it["id"].(string)] = it
	}
	for id, it := range byID {
		if id == "crew-notes-gone" {
			if it["fleet"] != nil || it["fleet_name"] != nil || it["fleet_color"] != nil {
				t.Errorf("%s = %v, want no fleet tags for a fleet that is no longer configured", id, it)
			}
			continue
		}
		if it["fleet"] != "work" || it["fleet_name"] != "Work" || it["fleet_color"] != "#38bdf8" || it["name"] != "Admiral" {
			t.Errorf("%s = %v, want the work fleet's tags on an item named Admiral", id, it)
		}
	}
	if len(byID) != 3 {
		t.Errorf("listed %d items, want the two written and the one seeded", len(byID))
	}
}

var _ = regexp.MustCompile

func TestAnAdHocMemberNamedLikeAStandingMemberGetsNoItem(t *testing.T) {
	for name, member := range map[string]string{"a built-in": "reviewer", "a fleet member": "scout"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			def := strings.ReplaceAll(adHocDefinition, "name: scout", "name: "+member)
			putAdHoc(t, home, member, def)
			if member == "scout" {
				if err := os.WriteFile(filepath.Join(crewDirOf(home), "scout.md"), []byte(strings.Replace(adHocDefinition, "ad-hoc: true\nad-hoc-run: \"run-a\"\n", "", 1)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run := crewRun(home)
			run.BuiltIns = func(string) []string { return []string{"reviewer"} }
			report := reportOf(map[string]any{
				"cast":  []any{map[string]any{"member": member, "role": member, "ad_hoc": true}},
				"notes": []any{noteOf(member, "implementer", "fleet", "", "a fact", nil, true)},
			})
			if err := inbox.WriteCrewItems(run, report); err != nil {
				t.Fatal(err)
			}
			if items := crewItems(t, home); len(items["crew_member"]) != 0 || len(items["crew_notes"]) != 0 {
				t.Errorf("items = %v, want none", items)
			}
		})
	}
}

func TestANoteOfAnAdHocCastMemberWaitsOnTheMembersItemEvenWithItsFlagOff(t *testing.T) {
	home := t.TempDir()
	putAdHoc(t, home, "scout", adHocDefinition)
	report := reportOf(map[string]any{
		"cast":  []any{map[string]any{"member": "scout", "role": "scout", "ad_hoc": true}},
		"notes": []any{noteOf("scout", "scout", "fleet", "", "the map lives in docs", nil, false)},
	})
	if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
		t.Fatal(err)
	}
	items := crewItems(t, home)
	if len(items["crew_notes"]) != 0 || len(items["crew_member"]) != 1 {
		t.Fatalf("items = %v, want one crew_member and no crew_notes", items)
	}
	if got := texts(notesIn(t, items["crew_member"][0], "crew_member")); !reflect.DeepEqual(got, []string{"the map lives in docs"}) {
		t.Errorf("member notes = %v", got)
	}
}

func TestAnAdHocFileThatIsNotUTF8GetsNoItem(t *testing.T) {
	home := t.TempDir()
	putAdHoc(t, home, "scout", adHocDefinition+"\xff\xfe\n")
	report := reportOf(map[string]any{"cast": []any{map[string]any{"member": "scout", "role": "scout", "ad_hoc": true}}})
	if err := inbox.WriteCrewItems(crewRun(home), report); err != nil {
		t.Fatal(err)
	}
	if items := crewItems(t, home); len(items["crew_member"]) != 0 {
		t.Errorf("items = %v, want none", items)
	}
}
