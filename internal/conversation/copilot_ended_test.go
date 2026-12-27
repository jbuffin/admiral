package conversation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lastRecorded(t *testing.T, name string) Prompts {
	t.Helper()
	read, grow := growingTranscript(t)
	grow(strings.Join(recorded(t, name), "\n") + "\n")
	return read()
}

func TestARecordedNoOrEscLeavesTheCopilotPromptsRefusedAndAborted(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"copilot-no-one-of-two", "copilot-esc-two", "copilot-esc-one", "copilot-esc-subagent-and-main"} {
		p := lastRecorded(t, name)
		if len(p.Open) != 0 || !p.Known || p.Ended == 0 || !p.Refused || p.Aborted == 0 || p.Went {
			t.Errorf("%s: Prompts = %+v, want all ended, refused, then aborted", name, p)
		}
	}
}

func TestARecordedNoThatCopilotGoesOnFromIsNotAborted(t *testing.T) {
	t.Parallel()
	p := lastRecorded(t, "copilot-no-background-subagent")
	if len(p.Open) != 0 || !p.Refused || !p.Went || p.Aborted != 0 {
		t.Errorf("Prompts = %+v, want refused with Copilot going on", p)
	}
}

func TestASubagentsCopilotAbortIsTheTurnsOnlyWithNoCallRunning(t *testing.T) {
	t.Parallel()
	const at = `"timestamp":"2026-01-02T03:04:05.000Z",`
	start := `{"type":"tool.execution_start","id":"s",` + at + `"data":{"toolCallId":"t0","toolName":"task","arguments":{}}}`
	done := `{"type":"tool.execution_complete","id":"c",` + at + `"data":{"toolCallId":"t0"}}`
	abort := `{"type":"abort","id":"a","agentId":"sub",` + at + `"data":{}}`
	for name, c := range map[string]struct {
		lines   []string
		aborted bool
	}{
		"the lead still runs its call": {[]string{start, abort}, false},
		"the lead runs nothing":        {[]string{start, done, abort}, true},
	} {
		read, grow := growingTranscript(t)
		grow(strings.Join(c.lines, "\n") + "\n")
		if p := read(); (p.Aborted != 0) != c.aborted {
			t.Errorf("%s: Aborted = %d, want set %v", name, p.Aborted, c.aborted)
		}
	}
}

func TestARecordedCopilotQuestionBehindAPromptWaitsUntilItIsAnswered(t *testing.T) {
	t.Parallel()
	lines := recorded(t, "copilot-question-behind-prompt")
	read, grow := growingTranscript(t)
	fed := 0
	feedUntil := func(marker string) Prompts {
		t.Helper()
		for from := fed; fed < len(lines); {
			fed++
			if strings.Contains(lines[fed-1], marker) {
				grow(strings.Join(lines[from:fed], "\n") + "\n")
				return read()
			}
		}
		t.Fatalf("no line holds %s", marker)
		return Prompts{}
	}
	asked := feedUntil(`"type":"permission.requested"`)
	if asked.Question == 0 || asked.Answered != 0 || len(asked.Open) != 1 {
		t.Fatalf("Prompts = %+v, want the question waiting behind the prompt", asked)
	}
	if p := feedUntil(`"type":"permission.completed"`); p.Question != asked.Question || len(p.Open) != 0 || p.Ended <= p.Question {
		t.Errorf("Prompts = %+v, want the question still waiting", p)
	}
	if p := feedUntil(`"type":"human_response.recorded"`); p.Question != 0 || p.Answered <= asked.Question {
		t.Errorf("Prompts = %+v, want the question answered", p)
	}
}

func TestACopilotQuestionEndsWithItsTurn(t *testing.T) {
	t.Parallel()
	const at = `"timestamp":"2026-01-02T03:04:05.000Z",`
	ask := `{"type":"tool.execution_start","id":"s",` + at + `"data":{"toolCallId":"q","toolName":"ask_user","arguments":{}}}`
	for name, end := range map[string]string{
		"abort":     `{"type":"abort","id":"e",` + at + `"data":{}}`,
		"result":    `{"type":"tool.execution_complete","id":"e",` + at + `"data":{"toolCallId":"q"}}`,
		"new words": `{"type":"user.message","id":"e",` + at + `"data":{"content":"never mind"}}`,
	} {
		read, grow := growingTranscript(t)
		grow(ask + "\n")
		if p := read(); p.Question == 0 {
			t.Fatalf("%s: Prompts = %+v, want a question waiting", name, p)
		}
		grow(end + "\n")
		if p := read(); p.Question != 0 {
			t.Errorf("%s: Question = %d, want none", name, p.Question)
		}
	}
}

func TestASubagentsCopilotAbortDoesNotEndTheLeadsTurnWhileItAsks(t *testing.T) {
	t.Parallel()
	const at = `"timestamp":"2026-01-02T03:04:05.000Z",`
	path := filepath.Join(t.TempDir(), "events.jsonl")
	lines := `{"type":"user.message","id":"u",` + at + `"data":{"content":"go"}}
{"type":"tool.execution_start","id":"s",` + at + `"data":{"toolCallId":"q","toolName":"ask_user","arguments":{"question":"Which?","choices":["a","b"]}}}
{"type":"abort","id":"a","agentId":"sub",` + at + `"data":{}}
`
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	r := NewReader(Options{Harness: "copilot"})
	if _, err := r.Refresh(f, info); err != nil {
		t.Fatal(err)
	}
	items := r.Items()
	if last := items[len(items)-1]; last.Kind != KindQuestion {
		t.Errorf("last item is %s, want the question still open to answer", last.Kind)
	}
}

func TestASubagentsCopilotAbortLeavesTheLeadsQuestionWaiting(t *testing.T) {
	t.Parallel()
	const at = `"timestamp":"2026-01-02T03:04:05.000Z",`
	ask := `{"type":"tool.execution_start","id":"s",` + at + `"data":{"toolCallId":"q","toolName":"ask_user","arguments":{}}}`
	subAsk := `{"type":"tool.execution_start","id":"s","agentId":"sub",` + at + `"data":{"toolCallId":"q","toolName":"ask_user","arguments":{}}}`
	abort := `{"type":"abort","id":"a","agentId":"sub",` + at + `"data":{}}`
	for name, c := range map[string]struct {
		lines           []string
		asking, aborted bool
	}{
		"the lead's question": {[]string{ask, abort}, true, false},
		"its own question":    {[]string{subAsk, abort}, false, true},
	} {
		read, grow := growingTranscript(t)
		grow(strings.Join(c.lines, "\n") + "\n")
		if p := read(); (p.Question != 0) != c.asking || (p.Aborted != 0) != c.aborted {
			t.Errorf("%s: Prompts = %+v, want asking %v, aborted %v", name, p, c.asking, c.aborted)
		}
	}
}
