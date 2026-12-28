package conversation

import (
	"cmp"
	"encoding/json"
	"hash/fnv"
	"os"
	"slices"
	"strings"
	"time"
)

// Prompt is a permission prompt Copilot's transcript shows open.
type Prompt struct {
	Request string
	Item    string // its tool call's item, "" when the transcript does not say
	// Unmatched marks a prompt no card can be told to be for, so no keys answer it.
	Unmatched bool
	// Ask is what the request is for: a command, file or URL, "" when the transcript names none.
	Ask string
	// At is when it was asked, in Unix milliseconds, zero when the line does not say.
	At int64
}

// Prompts is what a transcript says is open. Known is false when a request could be missing from Open.
type Prompts struct {
	Open  []Prompt
	Known bool
	// Mark is new with each thing that finished beside an open prompt, zero until one does.
	Mark int64
	// Ended is when an open prompt last ended, in Unix milliseconds, and Refused whether it ran nothing.
	Ended   int64
	Refused bool
	// Aborted is when the turn was aborted with nothing run since, Went whether something has since Ended.
	Aborted int64
	Went    bool
	// Question is when the ask_user call still waiting started, zero with none, and Answered when the last one ended.
	Question int64
	Answered int64
	// Moved is when the lead last did anything.
	Moved int64
	// Absent marks a transcript that is not there to read.
	Absent bool
	// Asking is the waiting question's text and Choices its options.
	Asking  string
	Choices []string
}

type asked struct {
	Prompt
	call     string
	agent    string
	subagent bool
}

// Since is p without what was asked before start, in Unix milliseconds: the process that asked it is gone, and Copilot
// writes nothing on a resume until the next message.
func (p Prompts) Since(start int64) Prompts {
	p.Open = slices.DeleteFunc(slices.Clone(p.Open), func(o Prompt) bool { return o.At > 0 && o.At < start })
	if p.Question > 0 && p.Question < start {
		p.Question, p.Asking, p.Choices = 0, "", nil
	}
	return p
}

// NewWholeReader reads a transcript from its start however long it is, since a prompt is missed by reading its tail.
func NewWholeReader(o Options) *Reader {
	r := NewReader(o)
	r.fromStart = true
	return r
}

// Prompts reads f to its end and gives the permission prompts open in it.
func (r *Reader) Prompts(f *os.File) (Prompts, error) {
	// Stat here, under the caller's lock: an older size than the offset reads as a cut file.
	info, err := f.Stat()
	if err != nil {
		return Prompts{}, err
	}
	for {
		before := r.offset
		if _, err := r.Refresh(f, info); err != nil {
			return Prompts{}, err
		}
		if r.offset >= info.Size() || r.offset == before {
			break
		}
	}
	d, ok := r.h.dec.(*copilotDecoder)
	if !ok {
		return Prompts{}, nil
	}
	p := Prompts{Known: !d.missed && r.offset >= info.Size() && len(r.split.pending) == 0 && !r.split.skip, Mark: d.mark,
		Ended: d.ended, Refused: d.refused, Aborted: d.aborted, Went: d.went,
		Question: d.questionAt, Answered: d.answered, Moved: d.moved}
	if d.questionAt > 0 {
		p.Asking, p.Choices = d.asks.Text, choiceLabels(d.asks)
	}
	for _, a := range d.asking {
		p.Open = append(p.Open, a.Prompt)
	}
	return p, nil
}

// track keeps the prompts open as their request and completion lines go by.
func (d *copilotDecoder) track(l copilotLine, nested bool) (call string, ok bool) {
	kind := l.Type
	p, ok := readPermission(l.Data)
	if !ok || (p.RequestID == "" && !p.ResolvedByHook) {
		d.missed = d.missed || kind == "permission.requested"
		return "", false
	}
	if kind == "permission.completed" {
		d.settle(l.Timestamp, !strings.HasPrefix(p.Result.Kind, "approved"), func(a asked) bool { return a.Request == p.RequestID })
		return p.ToolCallID, true
	}
	if p.ResolvedByHook {
		return "", false
	}
	if len(d.asking) >= maxPending {
		d.missed = true
		return p.Req.ToolCallID, true
	}
	a := asked{Prompt: Prompt{Request: p.RequestID, Unmatched: nested, Ask: cmp.Or(p.Req.FullCommand, p.Req.FileName, p.Req.URL, p.Req.Path), At: unixMilli(l.Timestamp)}, call: p.Req.ToolCallID, agent: l.AgentID, subagent: nested || l.AgentID != ""}
	if c, had := d.calls[a.call]; had && !nested {
		a.Item = c.id
	}
	d.asking = append(d.asking, a)
	return a.call, true
}

func (d *copilotDecoder) settle(written string, refused bool, over func(asked) bool) {
	open := len(d.asking)
	d.asking = slices.DeleteFunc(d.asking, over)
	if len(d.asking) < open {
		d.ended, d.refused, d.went = unixMilli(written), refused, false
	}
}

// goesOn marks a line that shows the lead at work again.
func (d *copilotDecoder) goesOn() { d.went, d.aborted = true, 0 }

func unixMilli(written string) int64 {
	at, err := time.Parse(time.RFC3339Nano, written)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

// finished marks that the line may have had a hook write working over a prompt still open.
func (d *copilotDecoder) finished(lineID string) {
	if len(d.asking) == 0 {
		d.mark = 0
		return
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(lineID))
	d.mark = int64(h.Sum64())
}

func (d *copilotDecoder) answer(call, written string) {
	if call != "" && call == d.question {
		d.question, d.questionAt, d.answered = "", 0, unixMilli(written)
	}
}

func isRewind(data []byte) bool {
	var info struct {
		InfoType string `json:"infoType"`
	}
	return json.Unmarshal(data, &info) == nil && info.InfoType == "rewind"
}

// settles is whether a resume or rewind line says anything about now: one already read before a rewrite does not.
func (d *copilotDecoder) settles(id string) bool {
	d.settlers[id] = true
	return !d.stale[id]
}

// forget is for a line after which no earlier prompt is open.
func (d *copilotDecoder) forget() {
	d.asking, d.mark = nil, 0
	d.ended, d.refused, d.aborted, d.went = 0, false, 0, false
	d.question, d.questionAt, d.answered = "", 0, 0
}

func choiceLabels(q Question) []string {
	var out []string
	for _, o := range q.Options {
		out = append(out, o.Label)
	}
	return out
}
