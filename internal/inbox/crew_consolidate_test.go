package inbox_test

// Consolidating a fleet's saved crew notes: the press, the background judge pass and the all-or-none answer.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/server"
)

const (
	widgets = "acme/widgets"

	makeA    = "2026-09-01 (run-a): make builds it"
	makeB    = "2026-09-02 (run-b): Make  builds it."
	tmuxA    = "2026-09-03 (run-a): tests need tmux 3"
	ghA      = "2026-09-04 (run-a): the gh CLI is on the PATH"
	pathB    = "2026-09-05 (run-b): gh is installed"
	oldE2E   = "2026-09-06 (run-a): the e2e suite is quick"
	today    = "2027-03-04"
	judgeOld = "2026-08-01 (run-z): "
)

type consolidationRig struct {
	*crewRig
	days atomic.Int64 // days added to today by the service's clock
}

func newConsolidationRig(t *testing.T) *consolidationRig {
	t.Helper()
	r := &consolidationRig{crewRig: newCrewRig(t)}
	r.s.Now = func() time.Time {
		return time.Date(2027, 3, 4, 12, 0, 0, 0, time.UTC).AddDate(0, 0, int(r.days.Load()))
	}
	return r
}

// saved writes a scope file holding lines, each given without its dash.
func (r *consolidationRig) saved(member, repo string, lines ...string) string {
	r.t.Helper()
	dashed := make([]string, len(lines))
	for i, l := range lines {
		dashed[i] = "- " + l
	}
	return r.fillScope(member, repo, dashed)
}

func (r *consolidationRig) raw(member, repo, content string) string {
	r.t.Helper()
	p := r.fillScope(member, repo, nil)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *consolidationRig) content(path string) string {
	r.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

// tree is every file under the home's fleets, by path.
func (r *consolidationRig) tree() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(filepath.Join(r.home, "fleets"), func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil && !d.IsDir() {
			out[p] = r.content(p)
		}
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *consolidationRig) press(fleet string) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON("/api/fleets/"+fleet+"/crew/notes/consolidate", map[string]any{})
}

// pressed presses for the fleet "work" and gives the id of the item.
func (r *consolidationRig) pressed() string {
	r.t.Helper()
	code, body := r.press("work")
	id, _ := body["id"].(string)
	if code != 200 || id == "" {
		r.t.Fatalf("consolidate = %d %v, want 200 with the item's id", code, body)
	}
	return id
}

func (r *consolidationRig) open() []map[string]any {
	r.t.Helper()
	var out []map[string]any
	for _, it := range listed(r.t, r.s) {
		if it["kind"] == "consolidation" {
			out = append(out, it)
		}
	}
	return out
}

func (r *consolidationRig) item(id string) map[string]any {
	r.t.Helper()
	for _, it := range r.open() {
		if it["id"] == id {
			return it
		}
	}
	r.t.Fatalf("the inbox does not list the consolidation item %s", id)
	return nil
}

func (r *consolidationRig) itemFiles() []string {
	r.t.Helper()
	all, _ := filepath.Glob(filepath.Join(r.home, "inbox", inbox.AdmiralSession, "*.json"))
	return slices.DeleteFunc(all, func(p string) bool { return strings.HasSuffix(p, ".answer.json") })
}

func (r *consolidationRig) answer(id string, decisions map[string]any) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON("/api/inbox/_admiral/"+id+"/consolidation", map[string]any{"changes": decisions})
}

func (r *consolidationRig) mustAnswer(id string, decisions map[string]any) {
	r.t.Helper()
	if code, body := r.answer(id, decisions); code != 200 || body["answered"] != id {
		r.t.Fatalf("answer = %d %v, want 200 answered %s", code, body, id)
	}
}

func (r *consolidationRig) check() { r.s.CheckCrewQueue(context.Background()) }

func object(it map[string]any) map[string]any {
	o, _ := it["consolidation"].(map[string]any)
	return o
}

func rawChanges(it map[string]any) []map[string]any {
	list, _ := object(it)["changes"].([]any)
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, c.(map[string]any))
	}
	return out
}

type change struct {
	Type, Member, Scope, Repo, Note string
	Lines                           []string
}

// changesOf is the item's changes without their ids, their lines and themselves sorted.
func changesOf(it map[string]any) []change {
	out := []change{}
	for _, c := range rawChanges(it) {
		str := func(k string) string { s, _ := c[k].(string); return s }
		got := change{Type: str("type"), Member: str("member"), Scope: str("scope"), Repo: str("repo"), Note: str("note")}
		lines, _ := c["lines"].([]any)
		for _, l := range lines {
			got.Lines = append(got.Lines, l.(string))
		}
		sort.Strings(got.Lines)
		out = append(out, got)
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	return out
}

func wantChanges(t *testing.T, it map[string]any, want ...change) {
	t.Helper()
	if want == nil {
		want = []change{}
	}
	sort.Slice(want, func(i, j int) bool { return fmt.Sprint(want[i]) < fmt.Sprint(want[j]) })
	if got := changesOf(it); !reflect.DeepEqual(got, want) {
		t.Fatalf("changes =\n%+v\nwant\n%+v", got, want)
	}
}

func fleetChange(typ, member, note string, lines ...string) change {
	sort.Strings(lines)
	return change{Type: typ, Member: member, Scope: "fleet", Note: note, Lines: lines}
}

// processingScopes is the scopes the judge has yet to look at, as "member scope repo".
func processingScopes(it map[string]any) []string {
	list, _ := object(it)["processing"].([]any)
	out := []string{}
	for _, e := range list {
		s := e.(map[string]any)
		repo, _ := s["repo"].(string)
		out = append(out, strings.TrimSpace(fmt.Sprintf("%v %v %s", s["member"], s["scope"], repo)))
	}
	sort.Strings(out)
	return out
}

func wantEnded(t *testing.T, it map[string]any, judged bool) {
	t.Helper()
	if got := processingScopes(it); len(got) != 0 {
		t.Fatalf("processing = %v, want none", got)
	}
	if got := object(it)["judged"]; got != judged {
		t.Fatalf("judged = %v, want %v", got, judged)
	}
}

// decide gives every change of the item one decision; edits replaces it for the changes that name one of its lines.
func decide(it map[string]any, decision string, edits map[string]string) map[string]any {
	out := map[string]any{}
	for _, c := range rawChanges(it) {
		d := map[string]any{"decision": decision}
		for _, l := range c["lines"].([]any) {
			if note, ok := edits[l.(string)]; ok {
				d = map[string]any{"decision": "edit", "note": note}
			}
		}
		out[c["id"].(string)] = d
	}
	return out
}

// verdict is one change of a judge reply, naming saved lines; it is made only in the call that shows all of them.
type verdict struct {
	typ, note string
	lines     []string
}

func judging(t *testing.T, r *consolidationRig, proposals ...verdict) *judgeLog {
	t.Helper()
	return replying(t, r.crewRig, func(s shown) map[string]any { return replyOf(s, proposals) })
}

func replyOf(s shown, proposals []verdict) map[string]any {
	changes := []any{}
	for _, p := range proposals {
		ids := []any{}
		for _, line := range p.lines {
			if id, ok := s['s'][line]; ok {
				ids = append(ids, id)
			}
		}
		if len(ids) == len(p.lines) {
			changes = append(changes, map[string]any{"type": p.typ, "ids": ids, "note": p.note})
		}
	}
	return map[string]any{"changes": changes}
}

// overlappingNotes has a text match in bosun's fleet scope and two lines each in two other scopes.
func overlappingNotes(r *consolidationRig) {
	r.t.Helper()
	r.saved("bosun", "", makeA, makeB, ghA, pathB, oldE2E)
	r.saved("bosun", widgets, tmuxA, judgeOld+"the repo uses go")
	r.saved("lookout", "", makeA, judgeOld+"the lookout fact")
}

var textMerge = fleetChange("merge", "bosun", "make builds it", makeA, makeB)

func TestConsolidatingTwiceWhileTheItemIsOpenWritesOneItem(t *testing.T) {
	r := newConsolidationRig(t)
	path := r.saved("bosun", "", makeA, makeB, ghA)
	id := r.pressed()
	first := r.content(r.itemFiles()[0])

	r.days.Add(1)
	r.saved("bosun", widgets, makeA, makeB)
	if again := r.pressed(); again != id {
		t.Errorf("the second press gave %s, want the open item %s", again, id)
	}
	files := r.itemFiles()
	if len(files) != 1 || r.content(files[0]) != first {
		t.Errorf("the second press wrote: %v", files)
	}
	if got := r.content(path); got != "- "+makeA+"\n- "+makeB+"\n- "+ghA+"\n" {
		t.Errorf("a press changed the saved notes: %q", got)
	}
}

func TestConsolidatingAgainAfterAnAnswerWritesANewItem(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	id := r.pressed()
	r.mustAnswer(id, decide(r.item(id), "drop", nil))

	r.days.Add(1)
	next := r.pressed()
	if next == id {
		t.Fatalf("the press after the answer gave the answered item %s", id)
	}
	wantChanges(t, r.item(next), textMerge)
}

func TestConsolidationItemRemovedFromTheInboxDropsEveryChange(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	id := r.pressed()
	before := r.tree()

	code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{})
	if code != 200 || body["forgotten"] != true {
		t.Fatalf("remove = %d %v", code, body)
	}
	if got := r.tree(); !reflect.DeepEqual(got, before) {
		t.Errorf("removing changed the saved notes: %v", got)
	}
	r.days.Add(1)
	if next := r.pressed(); next == id {
		t.Errorf("the press after the removal gave the removed item %s", id)
	}
}

func TestConsolidatingAtOnceWritesOneItem(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	var ticks atomic.Int64
	r.s.Now = func() time.Time { return time.Date(2027, 3, 4, 12, 0, 0, int(ticks.Add(1)), time.UTC) }

	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := http.Post(r.srv.URL+"/api/fleets/work/crew/notes/consolidate", "application/json", strings.NewReader("{}"))
			if err == nil {
				codes[i] = res.StatusCode
				res.Body.Close()
			}
		}()
	}
	wg.Wait()
	if want := []int{200, 200, 200, 200, 200, 200, 200, 200}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("codes = %v", codes)
	}
	if files := r.itemFiles(); len(files) != 1 {
		t.Errorf("%d items, want 1: %v", len(files), files)
	}
}

func TestConsolidationKeepsOneOpenItemForEachFleet(t *testing.T) {
	r := newConsolidationRig(t)
	r.s.Fleet = func(key string) (inbox.FleetInfo, bool) {
		return inbox.FleetInfo{Key: key, Name: key}, key == "work" || key == "play"
	}
	r.saved("bosun", "", makeA, makeB)
	play := filepath.Join(r.home, "fleets", "play", "crew", "memory", "bosun", "fleet.md")
	if err := os.MkdirAll(filepath.Dir(play), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(play, []byte("- "+ghA+"\n- "+ghA+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	work := r.pressed()
	code, body := r.press("play")
	other, _ := body["id"].(string)
	if code != 200 || other == "" || other == work {
		t.Fatalf("consolidate play = %d %v, want an item of its own beside %s", code, body, work)
	}
	if got := object(r.item(other)); got["fleet"] != "play" {
		t.Errorf("fleet = %v, want play", got["fleet"])
	}
	wantChanges(t, r.item(work), textMerge)
}

func TestConsolidatingAnUnknownFleetIs404(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	if code, body := r.press("nowhere"); code != 404 {
		t.Fatalf("consolidate = %d %v, want 404", code, body)
	}
	if files := r.itemFiles(); len(files) != 0 {
		t.Errorf("wrote %v", files)
	}
}

func TestConsolidatingWithNothingToDoWritesNoItem(t *testing.T) {
	noJudge := func(*consolidationRig) *judgeLog { return &judgeLog{} }
	for name, c := range map[string]struct {
		lines []string
		judge func(*consolidationRig) *judgeLog
	}{
		"no saved notes":                        {nil, noJudge},
		"no saved notes and a judge":            {nil, func(r *consolidationRig) *judgeLog { return judging(r.t, r) }},
		"no text match and no judge":            {[]string{makeA, ghA}, noJudge},
		"no text match and a Choose that fails": {[]string{makeA, ghA}, func(r *consolidationRig) *judgeLog { return failingChoose(r) }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newConsolidationRig(t)
			if c.lines != nil {
				r.saved("bosun", "", c.lines...)
			}
			log := c.judge(r)
			code, body := r.press("work")
			if want := map[string]any{"id": "", "changes": float64(0)}; code != 200 || !reflect.DeepEqual(body, want) {
				t.Fatalf("consolidate = %d %v, want 200 %v", code, body, want)
			}
			r.check()
			if files := r.itemFiles(); len(files) != 0 || len(log.calls) != 0 {
				t.Errorf("items %v and %d judge calls, want none", files, len(log.calls))
			}
		})
	}
}

// failingChoose gives r a judge harness that can't be chosen.
func failingChoose(r *consolidationRig) *judgeLog {
	log := &judgeLog{}
	r.s.Choose = func(string) (judge.Choice, error) { return judge.Choice{}, errors.New("no proven harness") }
	r.s.Judge = func(_ context.Context, _ judge.Choice, c judge.Call) (judge.Reply, error) {
		log.calls = append(log.calls, c)
		return judge.Reply{Fields: map[string]any{"changes": []any{}}}, nil
	}
	return log
}

func TestConsolidationItemIsListedForItsFleetAndAnsweredByItsOwnRoute(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	id := r.pressed()
	it := r.item(id)
	for k, want := range map[string]any{"session": inbox.AdmiralSession, "name": "Admiral", "fleet": "work", "fleet_name": "Work", "fleet_color": "#38bdf8"} {
		if it[k] != want {
			t.Errorf("%s = %v, want %v", k, it[k], want)
		}
	}
	if title, _ := it["title"].(string); title == "" || object(it)["fleet"] != "work" {
		t.Errorf("item = %v, want a title and the fleet", it)
	}
	c := rawChanges(it)
	if len(c) != 1 || c[0]["id"] == "" || c[0]["id"] == nil {
		t.Fatalf("changes = %v, want one with an id", c)
	}
	code, body := r.postJSON("/api/inbox/_admiral/"+id+"/answer", map[string]any{})
	if msg, _ := body["error"].(string); code != 400 || !strings.Contains(msg, "answer it with consolidation") {
		t.Errorf("answer = %d %v, want 400 naming the consolidation route", code, body)
	}
}

func TestConsolidationMergesSavedLinesThatSayTheSameFactInOneScope(t *testing.T) {
	r := newConsolidationRig(t)
	late := "2026-09-09 (run-late): The gh CLI is on the PATH!"
	third := "2026-09-10 (run-c): the  GH cli is on the path"
	// The earliest line by date is not the first in the file.
	r.saved("bosun", "", late, makeA, ghA, third)
	r.saved("bosun", widgets, makeA, makeB)
	r.saved("lookout", "", ghA, makeA)

	it := r.item(r.pressed())
	wantChanges(t, it,
		fleetChange("merge", "bosun", "the gh CLI is on the PATH", ghA, late, third),
		change{Type: "merge", Member: "bosun", Scope: "repo", Repo: widgets, Note: "make builds it", Lines: []string{makeA, makeB}})
	wantEnded(t, it, false)
}

func TestConsolidationProposesOnlyOverTheLinesThatLoad(t *testing.T) {
	r := newConsolidationRig(t)
	var lines []string
	for i := range 29 {
		lines = append(lines, fmt.Sprintf("2026-09-01 (run-a): fact %d", i))
	}
	lines = append(lines, "2026-09-02 (run-b): Fact 0.", "2026-09-03 (run-b): fact 1")
	r.saved("bosun", "", lines...)

	wantChanges(t, r.item(r.pressed()), fleetChange("merge", "bosun", "fact 0", lines[0], lines[29]))
}

func TestConsolidationProposesWhatTheJudgeRepliesInTheBackground(t *testing.T) {
	r := newConsolidationRig(t)
	overlappingNotes(r)
	log := judging(t, r,
		verdict{"merge", "gh is installed on the PATH", []string{ghA, pathB}},
		verdict{"remove", "", []string{oldE2E}},
		verdict{"reword", "tests need tmux 3 or newer", []string{tmuxA}})

	id := r.pressed()
	if len(log.calls) != 0 {
		t.Fatalf("the press made %d judge calls, want none", len(log.calls))
	}
	it := r.item(id)
	wantChanges(t, it, textMerge)
	if got, want := processingScopes(it), []string{"bosun fleet", "bosun repo " + widgets, "lookout fleet"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("processing = %v, want %v", got, want)
	}

	r.check()
	it = r.item(id)
	wantEnded(t, it, true)
	wantChanges(t, it, textMerge,
		fleetChange("merge", "bosun", "gh is installed on the PATH", ghA, pathB),
		fleetChange("remove", "bosun", "", oldE2E),
		change{Type: "reword", Member: "bosun", Scope: "repo", Repo: widgets, Note: "tests need tmux 3 or newer", Lines: []string{tmuxA}})
	ids := map[any]bool{}
	for _, c := range rawChanges(it) {
		ids[c["id"]] = true
	}
	if len(ids) != 4 || ids[nil] || ids[""] {
		t.Errorf("change ids = %v, want four of their own", ids)
	}
	if len(log.calls) != 3 {
		t.Fatalf("%d judge calls, want one for each scope", len(log.calls))
	}
	for _, c := range log.calls {
		if c.Kind != judge.Lookout || c.Timeout <= 0 || len(c.Schema) == 0 {
			t.Errorf("call kind %v, timeout %v: want the small model, a timeout and a schema", c.Kind, c.Timeout)
		}
	}
	for _, f := range log.fleets {
		if f != "work" {
			t.Errorf("chose a judge for %q", f)
		}
	}
}

func TestConsolidationIgnoresJudgeChangesItCannotTake(t *testing.T) {
	r := newConsolidationRig(t)
	line := func(n int) string { return fmt.Sprintf("2026-09-%02d (run-a): fact number %d", n+10, n) }
	lines := []string{makeA, makeB}
	for n := range 10 {
		lines = append(lines, line(n))
	}
	r.saved("bosun", "", lines...)
	proposals := []verdict{
		{"remove", "", []string{line(0)}},
		{"remove", "", []string{makeA}},                         // already in the text merge
		{"merge", "numbers", []string{makeB, line(1)}},          // likewise, so line 1 stays free
		{"reword", "again", []string{line(0)}},                  // already in the first change
		{"merge", "one line", []string{line(2)}},                // a merge takes several
		{"merge", "one line twice", []string{line(3), line(3)}}, // likewise
		{"merge", "", []string{line(4), line(5)}},               // no new line
		{"reword", "two\nlines", []string{line(6)}},
		{"reword", strings.Repeat("x", 301), []string{line(7)}},
		{"reword", "two lines at once", []string{line(8), line(9)}},
		{"reword", "fact number one", []string{line(1)}},
	}
	log := withJudge(r.crewRig, func(_ context.Context, c judge.Call) (judge.Reply, error) {
		reply := replyOf(candidates(t, c.Prompt), proposals)
		reply["changes"] = append(reply["changes"].([]any),
			map[string]any{"type": "remove", "ids": []any{"s99"}, "note": ""},
			map[string]any{"type": "merge", "ids": []any{"s99", "s98"}, "note": "unseen"})
		return judge.Reply{Fields: reply}, nil
	})

	id := r.pressed()
	r.check()
	it := r.item(id)
	if len(log.calls) != 1 {
		t.Fatalf("%d judge calls, want 1", len(log.calls))
	}
	wantChanges(t, it, textMerge,
		fleetChange("remove", "bosun", "", line(0)),
		fleetChange("reword", "bosun", "fact number one", line(1)))
	wantEnded(t, it, true)
}

func TestConsolidationWithoutAJudgeProposesOnlyTextMatches(t *testing.T) {
	for name, set := range map[string]func(*consolidationRig) *judgeLog{
		"no Choose":           func(*consolidationRig) *judgeLog { return &judgeLog{} },
		"a Choose that fails": failingChoose,
	} {
		t.Run(name, func(t *testing.T) {
			r := newConsolidationRig(t)
			overlappingNotes(r)
			log := set(r)
			id := r.pressed()
			wantEnded(t, r.item(id), false)
			r.check()
			it := r.item(id)
			wantEnded(t, it, false)
			wantChanges(t, it, textMerge)
			if len(log.calls) != 0 {
				t.Errorf("%d judge calls, want none", len(log.calls))
			}
		})
	}
}

func TestConsolidationKeepsTextMatchesWhenTheJudgeGivesNoUsableReply(t *testing.T) {
	for name, reply := range map[string]func() (judge.Reply, error){
		"the call fails":     func() (judge.Reply, error) { return judge.Reply{}, errors.New("boom") },
		"the call times out": func() (judge.Reply, error) { return judge.Reply{}, &judge.Failure{Kind: judge.KindTimeout} },
		"the reply does not fit the schema": func() (judge.Reply, error) {
			return judge.Reply{Fields: map[string]any{"changes": "all of them"}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newConsolidationRig(t)
			overlappingNotes(r)
			log := withJudge(r.crewRig, func(context.Context, judge.Call) (judge.Reply, error) { return reply() })
			id := r.pressed()
			r.check()
			it := r.item(id)
			wantEnded(t, it, false)
			wantChanges(t, it, textMerge)
			if len(log.calls) == 0 {
				t.Error("the judge was not called")
			}
			r.mustAnswer(id, decide(it, "keep", nil))
		})
	}
}

func TestConsolidationKeepsOneScopesJudgeChangesWhenAnothersCallFails(t *testing.T) {
	r := newConsolidationRig(t)
	overlappingNotes(r)
	withJudge(r.crewRig, func(_ context.Context, c judge.Call) (judge.Reply, error) {
		s := candidates(t, c.Prompt)
		if _, ok := s['s'][tmuxA]; ok {
			return judge.Reply{}, errors.New("boom")
		}
		return judge.Reply{Fields: replyOf(s, []verdict{{"remove", "", []string{oldE2E}}})}, nil
	})
	id := r.pressed()
	r.check()
	it := r.item(id)
	wantEnded(t, it, false)
	wantChanges(t, it, textMerge, fleetChange("remove", "bosun", "", oldE2E))
}

func TestConsolidationTheJudgeFindsNothingForStandsEmptyUntilAnswered(t *testing.T) {
	r := newConsolidationRig(t)
	path := r.saved("bosun", "", makeA, ghA)
	judging(t, r)
	id := r.pressed()
	r.check()
	it := r.item(id)
	wantChanges(t, it)
	wantEnded(t, it, true)
	before := r.content(path)

	r.mustAnswer(id, map[string]any{})
	if got := r.content(path); got != before {
		t.Errorf("notes = %q, want %q", got, before)
	}
	if left := r.open(); len(left) != 0 {
		t.Errorf("the answered item is still listed: %v", left)
	}
}

func TestConsolidationCheckCutShortIsFinishedAfterARestart(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, ghA, oldE2E)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	withJudge(r.crewRig, func(context.Context, judge.Call) (judge.Reply, error) {
		stop()
		return judge.Reply{}, context.Canceled
	})
	id := r.pressed()
	r.s.CheckCrewQueue(ctx)
	if got := processingScopes(r.item(id)); len(got) != 1 {
		t.Fatalf("processing = %v after a check cut short, want the scope still waiting", got)
	}

	old := r.s
	r.s = &inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: old.Fleet, Now: old.Now}
	judging(t, r, verdict{"remove", "", []string{oldE2E}})
	r.check()
	it := r.item(id)
	wantEnded(t, it, true)
	wantChanges(t, it, fleetChange("remove", "bosun", "", oldE2E))
}

func TestConsolidationItemRemovedDuringTheJudgeCallStaysRemoved(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, ghA)
	var id string
	removed := 0
	withJudge(r.crewRig, func(context.Context, judge.Call) (judge.Reply, error) {
		removed, _ = r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{})
		return judge.Reply{Fields: map[string]any{"changes": []any{}}}, nil
	})
	id = r.pressed()
	r.check()
	if removed != 200 {
		t.Fatalf("remove during the judge call = %d, want 200", removed)
	}
	if left := r.open(); len(left) != 0 {
		t.Errorf("the removed item is listed again: %v", left)
	}
}

func TestConsolidationAnswerIsRefusedWhileAScopeIsProcessing(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB, ghA)
	var id string
	var during int
	judge1 := func(context.Context, judge.Call) (judge.Reply, error) {
		during, _ = r.answer(id, decide(r.item(id), "keep", nil))
		return judge.Reply{Fields: map[string]any{"changes": []any{}}}, nil
	}
	withJudge(r.crewRig, judge1)
	id = r.pressed()
	before := r.tree()

	code, body := r.answer(id, decide(r.item(id), "keep", nil))
	if msg, _ := body["error"].(string); code != 400 || !strings.Contains(msg, "processing") {
		t.Fatalf("answer before the check = %d %v, want 400 saying it is processing", code, body)
	}
	r.check()
	if during != 400 {
		t.Errorf("answer during the judge call = %d, want 400", during)
	}
	r.assertUnanswered(id)
	if got := r.tree(); !reflect.DeepEqual(got, before) {
		t.Errorf("a refused answer wrote: %v", got)
	}
	r.mustAnswer(id, decide(r.item(id), "keep", nil))
}

func TestConsolidationAnswerRewritesOnlyTheAffectedLines(t *testing.T) {
	r := newConsolidationRig(t)
	head := "# Notes\n\nkept by hand\n- not a note\n"
	path := r.raw("bosun", "", head+"- "+ghA+"\n- "+tmuxA+"\n\n- "+oldE2E+"\n- "+pathB+"\n- "+makeA+"\n")
	otherContent := "- " + judgeOld + "the lookout fact\n- " + judgeOld + "another lookout fact"
	other := r.raw("lookout", "", otherContent)
	judging(t, r,
		verdict{"merge", "gh is installed on the PATH", []string{ghA, pathB}},
		verdict{"remove", "", []string{oldE2E}},
		verdict{"reword", "make builds everything", []string{makeA}})
	id := r.pressed()
	r.check()
	it := r.item(id)
	if len(rawChanges(it)) != 3 {
		t.Fatalf("changes = %v, want 3", changesOf(it))
	}

	r.mustAnswer(id, decide(it, "keep", nil))
	// The judge's wording is the engineer's once kept, in the earliest line's place.
	want := head + "- " + today + " (engineer): gh is installed on the PATH\n- " + tmuxA + "\n\n- " + today + " (engineer): make builds everything\n"
	if got := r.content(path); got != want {
		t.Errorf("notes =\n%q\nwant\n%q", got, want)
	}
	if got := r.content(other); got != otherContent {
		t.Errorf("another member's notes = %q", got)
	}

	a := answerOf(t, r.home, id)
	decisions, _ := a["changes"].(map[string]any)
	if a["version"] != float64(1) || a["kind"] != "consolidation" || a["id"] != id || a["answered"] == nil || len(decisions) != 3 {
		t.Errorf("answer file = %v", a)
	}
	if left := r.open(); len(left) != 0 {
		t.Errorf("the answered item is still listed: %v", left)
	}
}

func TestConsolidationAnswerWritesAnEditAsTheEngineers(t *testing.T) {
	r := newConsolidationRig(t)
	fleet := r.saved("bosun", "", makeA, makeB, ghA)
	repo := r.saved("bosun", widgets, tmuxA, oldE2E)
	judging(t, r, verdict{"reword", "tests need tmux 3 or newer", []string{tmuxA}})
	id := r.pressed()
	r.check()
	long := strings.Repeat("é", 300)

	r.mustAnswer(id, decide(r.item(id), "keep", map[string]string{makeA: "  make builds all of it \n", tmuxA: long}))
	if got, want := r.fileLines(fleet), []string{"- " + today + " (engineer): make builds all of it", "- " + ghA}; !reflect.DeepEqual(got, want) {
		t.Errorf("fleet notes = %q, want %q", got, want)
	}
	if got, want := r.fileLines(repo), []string{"- " + today + " (engineer): " + long, "- " + oldE2E}; !reflect.DeepEqual(got, want) {
		t.Errorf("repo notes = %q, want %q", got, want)
	}
}

func TestConsolidationAnswerKeepsTheFactOfAnExactDuplicateMerge(t *testing.T) {
	r := newConsolidationRig(t)
	again := "2026-09-09 (run-b): make builds it"
	path := r.saved("bosun", "", makeA, ghA, again, tmuxA)
	id := r.pressed()
	r.mustAnswer(id, decide(r.item(id), "keep", nil))
	if got, want := r.content(path), "- "+makeA+"\n- "+ghA+"\n- "+tmuxA+"\n"; got != want {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestConsolidationAnswerKeepsTheEarliestDateAndRunOfATextMerge(t *testing.T) {
	r := newConsolidationRig(t)
	late := "2026-09-09 (run-late): The gh CLI is on the PATH!"
	path := r.saved("bosun", "", late, tmuxA, ghA)
	id := r.pressed()
	r.mustAnswer(id, decide(r.item(id), "keep", nil))
	// ghA is the earliest, so its line stays as it is.
	if got, want := r.content(path), "- "+tmuxA+"\n- "+ghA+"\n"; got != want {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestConsolidationSaysWhichChangesAreTheJudges(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB, ghA, pathB)
	judging(t, r, verdict{"merge", "gh is installed on the PATH", []string{ghA, pathB}})
	id := r.pressed()
	r.check()
	var got []any
	for _, c := range rawChanges(r.item(id)) {
		got = append(got, c["source"])
	}
	if want := []any{"text", "judge"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sources = %v, want %v", got, want)
	}
}

func TestConsolidationJudgesOnlyScopesOfTwoOrMoreLines(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, ghA)
	r.saved("lookout", "", tmuxA)
	log := judging(t, r)
	id := r.pressed()
	if got, want := processingScopes(r.item(id)), []string{"bosun fleet"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("processing = %v, want %v", got, want)
	}
	r.check()
	wantEnded(t, r.item(id), true)
	if len(log.calls) != 1 {
		t.Errorf("%d judge calls, want 1", len(log.calls))
	}
}

func TestConsolidatingOnlyOneLineScopesWritesNoItem(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA)
	r.saved("lookout", "", tmuxA)
	log := judging(t, r)
	code, body := r.press("work")
	if want := map[string]any{"id": "", "changes": float64(0)}; code != 200 || !reflect.DeepEqual(body, want) {
		t.Fatalf("consolidate = %d %v, want 200 %v", code, body, want)
	}
	r.check()
	if files := r.itemFiles(); len(files) != 0 || len(log.calls) != 0 {
		t.Errorf("items %v and %d judge calls, want none", files, len(log.calls))
	}
}

func TestConsolidationScopeThatNoLongerLoadsIsNotJudged(t *testing.T) {
	for name, left := range map[string]string{"gone": "", "down to one line": "- " + makeA + "\n", "no notes": "# Notes\n"} {
		t.Run(name, func(t *testing.T) {
			r := newConsolidationRig(t)
			path := r.saved("bosun", "", makeA, ghA)
			log := judging(t, r)
			id := r.pressed()
			if left == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				r.raw("bosun", "", left)
			}
			r.check()
			it := r.item(id)
			wantEnded(t, it, false)
			if len(log.calls) != 0 {
				t.Errorf("%d judge calls, want none", len(log.calls))
			}
		})
	}
}

func TestConsolidationAnswerRefusesRewritesThatWouldLoseAFact(t *testing.T) {
	r := newConsolidationRig(t)
	path := r.saved("bosun", "", ghA, tmuxA)
	tmuxFact, ghFact := crew.NoteFact(tmuxA), crew.NoteFact(ghA)
	judging(t, r,
		verdict{"reword", tmuxFact, []string{ghA}},
		verdict{"reword", "something else", []string{tmuxA}})
	id := r.pressed()
	r.check()
	it := r.item(id)
	before := r.content(path)

	code, body := r.answer(id, decide(it, "keep", map[string]string{tmuxA: ghFact}))
	if msg, _ := body["error"].(string); code != 400 || !strings.Contains(msg, "change c1") || !strings.Contains(msg, "change c2") {
		t.Fatalf("answer = %d %v, want 400 naming the changes that collide", code, body)
	}
	if got := r.content(path); got != before {
		t.Errorf("notes = %q, want %q", got, before)
	}
	r.assertUnanswered(id)
	// Dropping one of the two is taken, so the refusal was for the swap.
	decisions := decide(it, "keep", nil)
	decisions["c2"] = map[string]any{"decision": "drop"}
	r.mustAnswer(id, decisions)
}

func TestConsolidationAnswerRefusesAStoredNoteThatWouldNotLoad(t *testing.T) {
	for name, c := range map[string]struct{ typ, source, note string }{
		"a reword of two lines":    {"reword", "judge", "one\ntwo"},
		"a reword past 300 runes":  {"reword", "judge", strings.Repeat("x", 301)},
		"an empty reword":          {"reword", "judge", ""},
		"a judge merge of control": {"merge", "judge", "bell\a"},
		"a text merge of control":  {"merge", "text", "bell\a"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newConsolidationRig(t)
			r.saved("bosun", "", makeA, makeB)
			id := "consolidation-0123456789abcdef"
			r.seed(map[string]any{"version": 1, "id": id, "kind": "consolidation", "created": "2027-03-04T12:00:00Z",
				"title": "Consolidate crew notes for Work",
				"consolidation": map[string]any{"fleet": "work", "judged": true, "changes": []any{
					map[string]any{"id": "c1", "type": c.typ, "source": c.source, "member": "bosun", "scope": "fleet",
						"lines": []string{makeA}, "note": c.note}}}})
			before := r.tree()
			code, body := r.answer(id, map[string]any{"c1": map[string]any{"decision": "keep"}})
			if code != 400 {
				t.Fatalf("answer = %d %v, want 400", code, body)
			}
			r.assertUnanswered(id)
			if got := r.tree(); !reflect.DeepEqual(got, before) {
				t.Errorf("a refused answer wrote: %v", got)
			}
		})
	}
}

func TestConsolidationAnswerTakesALongTextMerge(t *testing.T) {
	r := newConsolidationRig(t)
	long := "2026-09-01 (run-a): " + strings.Repeat("x", 301)
	path := r.saved("bosun", "", long, "2026-09-02 (run-b): "+strings.Repeat("x", 301))
	id := r.pressed()
	r.mustAnswer(id, decide(r.item(id), "keep", nil))
	if got, want := r.content(path), "- "+long+"\n"; got != want {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestConsolidationAnswerTakesEveryRemovalBeforeAnyRewrite(t *testing.T) {
	r := newConsolidationRig(t)
	path := r.saved("bosun", "", ghA, tmuxA)
	// The new wording of one line is the fact of the line another change removes.
	judging(t, r,
		verdict{"reword", "tests need tmux 3", []string{ghA}},
		verdict{"remove", "", []string{tmuxA}})
	id := r.pressed()
	r.check()
	r.mustAnswer(id, decide(r.item(id), "keep", nil))
	if got, want := r.content(path), "- "+today+" (engineer): tests need tmux 3\n"; got != want {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestConsolidationDroppingEveryChangeLeavesTheNotesByteForByte(t *testing.T) {
	r := newConsolidationRig(t)
	r.raw("bosun", "", "# Notes\r\n- "+makeA+"\r\n- "+makeB+"\r\n\r\n- "+oldE2E)
	r.saved("bosun", widgets, tmuxA, ghA)
	judging(t, r, verdict{"remove", "", []string{oldE2E}}, verdict{"reword", "tmux 3", []string{tmuxA}})
	before := r.tree()
	id := r.pressed()
	r.check()
	it := r.item(id)
	if len(rawChanges(it)) != 3 {
		t.Fatalf("changes = %v, want 3", changesOf(it))
	}

	r.mustAnswer(id, decide(it, "drop", nil))
	answerOf(t, r.home, id)
	if got := r.tree(); !reflect.DeepEqual(got, before) {
		t.Errorf("files =\n%q\nwant\n%q", got, before)
	}
}

func TestConsolidationAnswerNeverTakesAScopeOverTheCap(t *testing.T) {
	r := newConsolidationRig(t)
	var lines []string
	for i := range 29 {
		lines = append(lines, fmt.Sprintf("2026-09-01 (run-a): fact %d", i))
	}
	lines = append(lines, "2026-09-02 (run-b): Fact 0.")
	path := r.saved("bosun", "", lines...)
	judging(t, r, verdict{"reword", "the second fact", []string{lines[1]}})
	id := r.pressed()
	r.check()
	r.mustAnswer(id, decide(r.item(id), "keep", nil))

	want := []string{"- " + lines[0], "- " + today + " (engineer): the second fact"}
	for _, l := range lines[2:29] {
		want = append(want, "- "+l)
	}
	if got := r.fileLines(path); !reflect.DeepEqual(got, want) {
		t.Errorf("%d notes = %q", len(got), got)
	}
}

func TestConsolidationAnswerIsRefusedWholeWhenALineHasChanged(t *testing.T) {
	for name, proposals := range map[string][]verdict{
		"a rewrite": {{"reword", "tests need tmux 3 or newer", []string{tmuxA}}},
		"a removal": {{"remove", "", []string{tmuxA}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newConsolidationRig(t)
			r.saved("bosun", "", makeA, makeB)
			repo := r.saved("bosun", widgets, tmuxA, oldE2E)
			judging(t, r, proposals...)
			id := r.pressed()
			r.check()
			it := r.item(id)
			if len(rawChanges(it)) != 2 {
				t.Fatalf("changes = %v, want 2", changesOf(it))
			}
			r.saved("bosun", widgets, "2026-09-03 (run-a): tests need tmux 4", oldE2E)
			before := r.tree()

			code, body := r.answer(id, decide(it, "keep", nil))
			if msg, _ := body["error"].(string); code != 409 || msg == "" {
				t.Fatalf("answer = %d %v, want 409", code, body)
			}
			if got := r.tree(); !reflect.DeepEqual(got, before) {
				t.Errorf("a refused answer wrote %s: %v", repo, got)
			}
			r.assertUnanswered(id)
			r.item(id)
		})
	}
}

func TestConsolidationAnswerRefusesABadDecision(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	r.saved("bosun", widgets, makeA, makeB)
	id := r.pressed()
	it := r.item(id)
	if len(rawChanges(it)) != 2 {
		t.Fatalf("changes = %v, want 2", changesOf(it))
	}
	first := rawChanges(it)[0]["id"].(string)
	before := r.tree()

	for name, d := range map[string]any{
		"no decision":           nil,
		"not a decision":        map[string]any{"decision": "maybe"},
		"keep with text":        map[string]any{"decision": "keep", "note": "other"},
		"drop with text":        map[string]any{"decision": "drop", "note": "other"},
		"edit without text":     map[string]any{"decision": "edit"},
		"edit to blank":         map[string]any{"decision": "edit", "note": "   "},
		"edit to two lines":     map[string]any{"decision": "edit", "note": "one\ntwo"},
		"edit to a hidden rune": map[string]any{"decision": "edit", "note": "bell\a"},
		"edit past 300 runes":   map[string]any{"decision": "edit", "note": strings.Repeat("x", 301)},
	} {
		decisions := decide(it, "keep", nil)
		if d == nil {
			delete(decisions, first)
		} else {
			decisions[first] = d
		}
		if code, body := r.answer(id, decisions); code != 400 {
			t.Errorf("%s: answer = %d %v, want 400", name, code, body)
		}
	}
	unknown := decide(it, "keep", nil)
	unknown["c99"] = map[string]any{"decision": "drop"}
	if code, body := r.answer(id, unknown); code != 400 {
		t.Errorf("an unknown change: answer = %d %v, want 400", code, body)
	}
	r.assertUnanswered(id)
	if got := r.tree(); !reflect.DeepEqual(got, before) {
		t.Errorf("a refused answer wrote: %v", got)
	}
	r.mustAnswer(id, decide(it, "keep", nil))
}

func TestConsolidationAnswerRefusesTwoChangesThatNameOneLine(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, ghA)
	id := "consolidation-0123456789abcdef"
	one := func(cid, typ, note string, lines ...string) map[string]any {
		return map[string]any{"id": cid, "type": typ, "member": "bosun", "scope": "fleet", "lines": lines, "note": note}
	}
	seed := func(id, removes string) {
		r.seed(map[string]any{"version": 1, "id": id, "kind": "consolidation", "created": "2027-03-04T12:00:00Z",
			"title": "Consolidate crew notes for Work",
			"consolidation": map[string]any{"fleet": "work", "judged": true,
				"changes": []any{one("c1", "reword", "make builds all", makeA), one("c2", "remove", "", removes)}}})
	}
	keep := map[string]any{"c1": map[string]any{"decision": "keep"}, "c2": map[string]any{"decision": "keep"}}
	seed(id, makeA)
	before := r.tree()

	if code, body := r.answer(id, keep); code != 400 {
		t.Fatalf("answer = %d %v, want 400", code, body)
	}
	r.assertUnanswered(id)
	if got := r.tree(); !reflect.DeepEqual(got, before) {
		t.Errorf("a refused answer wrote: %v", got)
	}
	// The same item naming two lines is taken, so the refusal was for the shared line.
	apart := "consolidation-fedcba9876543210"
	seed(apart, ghA)
	r.mustAnswer(apart, keep)
}

func TestConsolidationAnswerForAFleetThatIsGoneWritesNothing(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	id := r.pressed()
	it := r.item(id)
	before := r.tree()
	r.s.Fleet = func(string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{}, false }

	if code, body := r.answer(id, decide(it, "keep", nil)); code != 409 {
		t.Fatalf("answer = %d %v, want 409", code, body)
	}
	r.assertUnanswered(id)
	if got := r.tree(); !reflect.DeepEqual(got, before) {
		t.Errorf("a refused answer wrote: %v", got)
	}
}

func TestConsolidationAnsweredTwiceIs409(t *testing.T) {
	r := newConsolidationRig(t)
	r.saved("bosun", "", makeA, makeB)
	id := r.pressed()
	it := r.item(id)
	r.mustAnswer(id, decide(it, "drop", nil))
	if code, body := r.answer(id, decide(it, "keep", nil)); code != 409 {
		t.Errorf("second answer = %d %v, want 409", code, body)
	}
}
