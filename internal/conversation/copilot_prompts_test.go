package conversation

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// prompts reads the lines as a transcript that grows one line at a time, and gives what is open after each line of the named kind.
func promptsAfter(t *testing.T, lines []string, kind string) []Prompts {
	t.Helper()
	r, grow := growingTranscript(t)
	var out []Prompts
	for _, l := range lines {
		grow(l + "\n")
		if strings.HasPrefix(l, `{"type":"`+kind+`"`) {
			out = append(out, r())
		}
	}
	return out
}

// growingTranscript gives a function that reads the prompts open in a transcript and one that appends to it.
func growingTranscript(t *testing.T) (read func() Prompts, grow func(string)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	r := NewWholeReader(Options{Harness: "copilot"})
	read = func() Prompts {
		p, err := r.Prompts(f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	return read, func(s string) {
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
}

func recorded(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name+".events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func requests(p Prompts) []string {
	out := []string{}
	for _, o := range p.Open {
		out = append(out, o.Request[:4])
	}
	return out
}

func TestTwoRecordedCopilotPromptsStayOpenUntilEachCompletes(t *testing.T) {
	t.Parallel()
	lines := recorded(t, "copilot-two-prompts")
	got := promptsAfter(t, lines, "permission.requested")
	if len(got) != 2 || !slices.Equal(requests(got[1]), []string{"8d31", "5dcc"}) || !got[1].Known || got[1].Mark != 0 {
		t.Fatalf("after both requests = %+v, want both open, known, with nothing finished beside them", got)
	}
	if got[1].Open[0].Item == "" || got[1].Open[0].Item == got[1].Open[1].Item {
		t.Errorf("items = %+v, want each prompt's own tool call", got[1].Open)
	}
	done := promptsAfter(t, lines, "permission.completed")
	if !slices.Equal(requests(done[0]), []string{"5dcc"}) || done[0].Mark == 0 {
		t.Errorf("after the first answer = %+v, want the second open under a mark", done[0])
	}
	if len(done[1].Open) != 0 || done[1].Mark != 0 {
		t.Errorf("after the second answer = %+v, want none open", done[1])
	}
	// The first call's result lands after its answer, a second event a hook can write working for.
	ran := promptsAfter(t, lines, "tool.execution_complete")
	if ran[0].Mark == 0 || ran[0].Mark == done[0].Mark {
		t.Errorf("mark after the first call ran = %d, after its answer = %d, want a new one", ran[0].Mark, done[0].Mark)
	}
}

func TestARecordedSubagentPromptIsOpenWithItsOwnCallsItem(t *testing.T) {
	t.Parallel()
	got := promptsAfter(t, recorded(t, "copilot-subagent-prompt"), "permission.requested")
	if len(got) != 1 || len(got[0].Open) != 1 || got[0].Open[0].Item == "" || got[0].Open[0].Unmatched {
		t.Fatalf("after the subagent's request = %+v, want it open against its call", got)
	}
}

func TestARecordedEscEndsTheCopilotPrompt(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"abort", "permission.completed"} {
		got := promptsAfter(t, recorded(t, "copilot-prompt-esc"), kind)
		if len(got) != 1 || len(got[0].Open) != 0 || !got[0].Known {
			t.Errorf("after %s = %+v, want none open", kind, got)
		}
	}
}

func TestWhatEndsACopilotPrompt(t *testing.T) {
	t.Parallel()
	line := func(kind, id, extra, data string) string {
		return `{"type":"` + kind + `","id":"` + id + `",` + extra + `"timestamp":"2026-01-02T03:04:05.000Z","data":{` + data + `}}`
	}
	asked := func(req, call, extra string) string {
		return line("permission.requested", "l-"+req, "", `"requestId":"`+req+`",`+extra+`"permissionRequest":{"toolCallId":"`+call+`"}`)
	}
	for name, c := range map[string]struct {
		lines []string
		open  int
	}{
		"its call finishes and no answer was written": {[]string{asked("r1", "t1", ""), line("tool.execution_complete", "c", "", `"toolCallId":"t1"`)}, 0},
		"another call finishes":                       {[]string{asked("r1", "t1", ""), line("tool.execution_complete", "c", "", `"toolCallId":"t2"`)}, 1},
		"a hook answered it":                          {[]string{asked("r1", "t1", `"resolvedByHook":true,`)}, 0},
		"a subagent's turn ends":                      {[]string{asked("r1", "t1", ""), line("assistant.turn_end", "e", `"agentId":"a",`, `"parentToolCallId":"t0"`)}, 1},
		"a subagent aborts":                           {[]string{asked("r1", "t1", ""), line("abort", "a", `"agentId":"a",`, ``)}, 1},
		"the session resumes":                         {[]string{asked("r1", "t1", ""), line("session.resume", "s", "", ``)}, 0},
		"one marked with a parent call":               {[]string{asked("r1", "t1", `"parentToolCallId":"t0",`)}, 1},
		"one marked with a parent call completes": {[]string{asked("r1", "t1", `"parentToolCallId":"t0",`),
			line("permission.completed", "d", "", `"requestId":"r1","parentToolCallId":"t0"`)}, 0},
	} {
		read, grow := growingTranscript(t)
		grow(strings.Join(c.lines, "\n") + "\n")
		p := read()
		if len(p.Open) != c.open {
			t.Errorf("%s: open = %+v, want %d", name, p.Open, c.open)
		}
		if name == "one marked with a parent call" && (len(p.Open) != 1 || !p.Open[0].Unmatched) {
			t.Errorf("%s: open = %+v, want it unmatched", name, p.Open)
		}
	}
}

func TestCopilotPromptsAreUnknownWhenARequestCouldBeMissed(t *testing.T) {
	t.Parallel()
	over := `{"type":"tool.execution_complete","id":"big","data":{"toolCallId":"t","result":{"content":"` + strings.Repeat("x", maxLine) + `"}}}` + "\n"
	resume := `{"type":"session.resume","id":"s","data":{}}` + "\n"
	var many strings.Builder
	for i := range maxPending + 1 {
		many.WriteString(`{"type":"permission.requested","id":"l","data":{"requestId":"r` + strconv.Itoa(i) + `"}}` + "\n")
	}
	for name, lines := range map[string]string{
		"a line too long to read":       over,
		"more prompts than are kept":    many.String(),
		"a request with no id":          `{"type":"permission.requested","id":"l","data":{}}` + "\n",
		"a request that will not parse": `{"type":"permission.requested","id":"l","data":{"requestId":7}}` + "\n",
		"a line still being written":    `{"type":"permission.requ`,
		"a long line not yet written":   strings.Repeat("x", maxLine+2),
	} {
		read, grow := growingTranscript(t)
		grow(lines)
		if read().Known {
			t.Errorf("%s: Known = true", name)
		}
	}
	read, grow := growingTranscript(t)
	grow(over + resume)
	if !read().Known {
		t.Error("Known = false after the session resumed, which leaves no earlier prompt open")
	}
}

// A long session is read from its start, so it does not leave every prompt to the terminal.
func TestCopilotPromptsAreKnownInASessionLongerThanThePageTail(t *testing.T) {
	t.Parallel()
	read, grow := growingTranscript(t)
	grow(`{"type":"permission.requested","id":"a","data":{"requestId":"early"}}` + "\n")
	filler := `{"type":"system.notification","id":"n","data":{"content":"` + strings.Repeat("x", 1000) + `"}}` + "\n"
	grow(strings.Repeat(filler, (readBudget+tailStart)/len(filler)))
	if p := read(); !p.Known || len(p.Open) != 1 {
		t.Errorf("Prompts = %+v, want the early prompt, known", p)
	}
}

func TestAnAbortEndsOnlyItsOwnAgentsCopilotPrompts(t *testing.T) {
	t.Parallel()
	asked := func(req, extra string) string {
		return `{"type":"permission.requested","id":"l-` + req + `",` + extra + `"data":{"requestId":"` + req + `","permissionRequest":{"toolCallId":"t-` + req + `"}}}`
	}
	ended := func(kind, extra string) string { return `{"type":"` + kind + `","id":"end",` + extra + `"data":{}}` }
	sub, other := `"agentId":"a",`, `"agentId":"b",`
	for name, c := range map[string]struct {
		lines []string
		open  []string
	}{
		"the main agent aborts": {[]string{asked("main", ""), asked("sub0", sub), ended("abort", "")}, []string{"sub0"}},
		"the session errors":    {[]string{asked("main", ""), asked("sub0", sub), ended("session.error", "")}, []string{"sub0"}},
		"a subagent aborts":     {[]string{asked("main", ""), asked("sub0", sub), asked("sub1", other), ended("abort", sub)}, []string{"main", "sub1"}},
	} {
		read, grow := growingTranscript(t)
		grow(strings.Join(c.lines, "\n") + "\n")
		if p := read(); !slices.Equal(requests(p), c.open) || p.Mark == 0 {
			t.Errorf("%s: open = %v, mark %d; want %v under a mark", name, requests(p), p.Mark, c.open)
		}
	}
	read, grow := growingTranscript(t)
	grow("not json\n" + ended("abort", "") + "\n")
	if read().Known {
		t.Error("Known = true after an abort, which says nothing of what was not read")
	}
}

func TestAnAbortLeavesASurvivingCopilotPromptsCallRunning(t *testing.T) {
	t.Parallel()
	d := newDecoder(Options{Harness: "copilot"})
	var done []string
	for _, l := range []string{
		`{"type":"tool.execution_start","id":"mine","data":{"toolCallId":"t1","toolName":"bash","arguments":{}}}`,
		`{"type":"tool.execution_start","id":"theirs","data":{"toolCallId":"t2","toolName":"bash","arguments":{}}}`,
		`{"type":"permission.requested","id":"p","agentId":"a","data":{"requestId":"r","permissionRequest":{"toolCallId":"t2"}}}`,
		`{"type":"abort","id":"end","data":{}}`,
	} {
		out, _ := d.line([]byte(l))
		for _, e := range out {
			if e.Update && e.Item.Tool != nil && e.Item.Tool.Done {
				done = append(done, e.Item.ID)
			}
		}
	}
	if !slices.Equal(done, []string{"mine"}) {
		t.Errorf("calls ended = %v, want only the main agent's", done)
	}
}

func TestCopilotPromptsAreUnknownAfterALineThatCannotBeRead(t *testing.T) {
	t.Parallel()
	long := func(head string) string { return head + strings.Repeat("x", maxLine) + `"}}` + "\n" }
	for name, c := range map[string]struct {
		lines string
		known bool
	}{
		"a line that is not JSON":              {"{\"type\":\n", false},
		"a line with no type":                  {`{"id":"a","data":{}}` + "\n", false},
		"a request whose data is not a thing":  {`{"type":"permission.requested","id":"a","data":"x"}` + "\n", false},
		"a subagent's request with no id":      {`{"type":"permission.requested","id":"a","data":{"parentToolCallId":"t"}}` + "\n", false},
		"a long attachment":                    {long(`{"type":"session.binary_asset","id":"a","data":{"content":"`), true},
		"a long request":                       {long(`{"type":"permission.requested","id":"a","data":{"content":"`), false},
		"a long line that names its type late": {long(`{"id":"a","type":"session.binary_asset","data":{"content":"`), false},
	} {
		read, grow := growingTranscript(t)
		grow(`{"type":"session.info","id":"i","data":{}}` + "\n" + c.lines)
		if got := read().Known; got != c.known {
			t.Errorf("%s: Known = %v, want %v", name, got, c.known)
		}
	}
}

// rewrittenTranscript is one reader over a file that is written whole each time, as a rewind leaves it.
func rewrittenTranscript(t *testing.T) func(content string) Prompts {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := NewWholeReader(Options{Harness: "copilot"})
	read := func(content string) Prompts {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		p, err := r.Prompts(f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	return read
}

func TestAReplacedCopilotTranscriptIsUnknownUntilAResume(t *testing.T) {
	t.Parallel()
	read := rewrittenTranscript(t)
	start := `{"type":"session.start","id":"s","data":{}}` + "\n"
	old := `{"type":"session.resume","id":"r0","data":{}}` + "\n"
	note := `{"type":"system.notification","id":"n","data":{"content":"a line that makes the first file the longer one"}}` + "\n"
	if !read(start + old + note).Known {
		t.Fatal("Known = false before the file changed")
	}
	if read(start + old).Known {
		t.Error("Known = true after the file was shortened, on a resume that was already in it")
	}
	if !read(start + old + `{"type":"session.resume","id":"r1","data":{}}` + "\n").Known {
		t.Error("Known = false after the session resumed")
	}
}

// The rewind lines Copilot wrote for /undo: of a later turn, of the turn after a resume and of the first turn.
const (
	rewound            = `{"type":"session.info","data":{"infoType":"rewind"},"id":"13a70994-4600-487f-8cbf-6b59c24efdaa","timestamp":"2026-12-27T16:58:26.909Z"}`
	rewoundAfterResume = `{"type":"session.info","data":{"infoType":"rewind"},"id":"b48f0813-3b05-45b6-9bd2-c3fb83b556cc","timestamp":"2026-12-27T17:02:02.977Z"}`
	rewoundToFirst     = `{"type":"session.info","data":{"infoType":"rewind"},"id":"6caffa35-2fa8-47e9-8d46-82e53b717464","timestamp":"2026-12-27T17:02:33.671Z"}`
)

func TestARecordedCopilotUndoLeavesTheTranscriptKnownWithNothingOpen(t *testing.T) {
	t.Parallel()
	lines := recorded(t, "copilot-before-undo")
	kept := func(n int, last ...string) string {
		return strings.Join(append(slices.Clone(lines[:n]), last...), "\n") + "\n"
	}
	// Line 22 is an earlier /undo's and line 27 the resume.
	for name, c := range map[string]struct {
		before, after string
		at            string
	}{
		"never resumed":            {kept(21), kept(6, rewoundToFirst), "2026-12-27T17:02:33.671Z"},
		"the old resume kept":      {kept(len(lines)), kept(29, rewoundAfterResume), "2026-12-27T17:02:02.977Z"},
		"the resume cut away":      {kept(len(lines)), kept(6, rewoundToFirst), "2026-12-27T17:02:33.671Z"},
		"an earlier undo, redone":  {kept(len(lines)), kept(21, rewound), ""},
		"shortened some other way": {kept(len(lines)), kept(24), "unknown"},
	} {
		read := rewrittenTranscript(t)
		read(c.before)
		p := read(c.after)
		if c.at == "unknown" || c.at == "" {
			// A rewind line the file already held says nothing about what happened since.
			if p.Known {
				t.Errorf("%s: Known = true", name)
			}
			continue
		}
		if !p.Known || len(p.Open) != 0 || p.Question != 0 || p.Aborted != unixMilli(c.at) {
			t.Errorf("%s: Prompts = %+v, want known, nothing open, the turn ended at the rewind", name, p)
		}
	}
}

func TestARewindCoveredByALongerNewTurnKeepsItsOpenRequest(t *testing.T) {
	t.Parallel()
	lines := recorded(t, "copilot-before-undo")
	before := strings.Join(lines[:21], "\n") + "\n"
	turn := []string{
		`{"type":"user.message","id":"u","data":{"content":"again"}}`,
		`{"type":"tool.execution_start","id":"x","data":{"toolCallId":"t9","toolName":"create","arguments":{}}}`,
		`{"type":"permission.requested","id":"p","data":{"requestId":"req-9","permissionRequest":{"toolCallId":"t9"}}}`,
		`{"type":"assistant.message","id":"m","data":{"content":"` + strings.Repeat("x", len(before)) + `"}}`,
	}
	read := rewrittenTranscript(t)
	read(before)
	p := read(strings.Join(append(append(slices.Clone(lines[:6]), rewoundToFirst), turn...), "\n") + "\n")
	if !p.Known || len(p.Open) != 1 || p.Open[0].Request != "req-9" {
		t.Errorf("Prompts = %+v, want the new turn's request open", p)
	}
}

func TestOnlyTheLeadsActivityMovesACopilotTranscriptOn(t *testing.T) {
	t.Parallel()
	read, grow := growingTranscript(t)
	grow(`{"type":"assistant.message","id":"a","timestamp":"1970-01-01T00:00:05Z","data":{"content":"hi"}}` + "\n")
	grow(`{"type":"assistant.message","id":"b","timestamp":"1970-01-01T00:00:09Z","agentId":"sub","data":{"content":"yo"}}` + "\n")
	if got := read().Moved; got != 5000 {
		t.Errorf("Moved = %d, want the lead's 5000", got)
	}
}
