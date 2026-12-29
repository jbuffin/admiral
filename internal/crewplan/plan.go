// Package crewplan turns one scope's saved crew notes and waiting proposals into a merge plan.
package crewplan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/jbuffin/admiral/internal/crew"
)

const (
	savedSaysIt   = "A saved note already says this."
	anotherSaysIt = "Another note already says this."
)

// Saved is one note line of a scope's file.

type Saved struct {
	Line  string   // the exact line, "- 2026-12-01 (ship): text"
	Ships []string // every ship the note came from; empty means the one in the line
}

// Proposal is one note a ship proposed that waits for an answer.
type Proposal struct {
	ID, Note string
	Replaces string // the saved line the ship asked to replace, with or without "- "; may name nothing
	Ships    []string
}

// Input is everything a scope's plan is made from.
type Input struct {
	Member, Where string // Where is "fleet" or "repo <owner/name>": the prompt names it and change ids follow from it
	Saved         []Saved
	Proposals     []Proposal
	Tidy          bool
}

// Change is one entry of a plan.
//
// ID follows from the member, where, action, sources and note, so it lasts across plans and no two scopes share one.
// Saved names lines by text: a line the file holds twice is listed once for each copy used.
type Change struct {
	ID        string   `json:"id"`
	Action    string   `json:"action"`
	Note      string   `json:"note"`
	Proposals []string `json:"proposals"`
	Saved     []string `json:"saved"`
	Ships     []string `json:"ships"`
	Reason    string   `json:"reason"`
	CoveredBy string   `json:"covered_by"`
}

// Plan is what accepting would do to a scope's saved notes.
type Plan struct {
	State                string // "ready" or "failed"
	Basis                string // "judge" or "text"
	Error                string
	Cause                string // why Error: "timeout", "budget", "unusable" or "not_run"
	Base                 string // Fingerprint of the input
	Revision             string // hash of Base and the changes
	Before, After, Limit int
	Changes              []Change
}

// Fingerprint names what a plan of in is made from; a plan is current only while it still matches.
func Fingerprint(in Input) string {
	h := sha256.New()
	// Counts and quoting keep one field's text from reading as the next one's.
	fmt.Fprintf(h, "%t %d %d\n", in.Tidy, len(in.Saved), len(in.Proposals))
	for _, s := range in.Saved {
		fmt.Fprintf(h, "%q %q\n", s.Line, s.Ships)
	}
	for _, p := range in.Proposals {
		fmt.Fprintf(h, "%q %q %q %q\n", p.ID, p.Note, p.Replaces, p.Ships)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// note is one resulting note, or one proposal not yet placed; saved and props index the input.
type note struct {
	text         string
	saved, props []int
	replaces     bool
	reason       string
}

// left is notes with no result.
type left struct {
	saved, props []int
	by           *note // the note that already says it, if any
	reason       string
}

type state struct {
	live, pending []*note
	left          []left
}

// textPass settles the proposals that say what a saved note or an earlier proposal says.
func textPass(in Input) state {
	var st state
	seen, replacing := map[string]*note{}, map[string]*note{}
	for i, s := range in.Saved {
		n := &note{text: crew.NoteFact(s.Line), saved: []int{i}}
		st.live = append(st.live, n)
		seen[crew.NormalizeFact(n.text)] = n
	}
	for i, p := range in.Proposals {
		text := savable(p.Note)
		if text == "" {
			st.left = append(st.left, left{props: []int{i}, reason: "It has no text that can be saved."})
			continue
		}
		key := crew.NormalizeFact(text)
		switch same := seen[key]; {
		case same == nil:
			n := &note{text: text, props: []int{i}}
			st.pending = append(st.pending, n)
			seen[key] = n
		case len(same.saved) > 0:
			// A request to replace a line that says something else is more than a repeat.
			if t := savedLine(in, p.Replaces); t >= 0 && crew.NormalizeFact(crew.NoteFact(in.Saved[t].Line)) != key {
				if n := replacing[key]; n != nil {
					n.props = append(n.props, i)
				} else {
					n = &note{text: text, props: []int{i}}
					replacing[key] = n
					st.pending = append(st.pending, n)
				}
				continue
			}
			st.left = append(st.left, left{props: []int{i}, by: same, reason: savedSaysIt})
		default:
			same.props = append(same.props, i)
		}
	}
	return st
}

// savable is a proposal's text as the crew files take it, or "" when nothing of it shows.
func savable(text string) string {
	if strings.ContainsFunc(text, crew.HiddenRune) {
		text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			switch {
			case unicode.IsSpace(r):
				return ' '
			case crew.HiddenRune(r):
				return -1
			}
			return r
		}, text)), " ")
	}
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// Make works out a plan, asking the model only when something needs judgment.
func Make(ctx context.Context, in Input, ask Ask) Plan {
	p := Plan{Basis: "text", Base: Fingerprint(in), Before: len(in.Saved), After: len(in.Saved), Limit: crew.NoteCap, Changes: []Change{}}
	fail := func(why string) Plan {
		p.State, p.Error = "failed", why
		p.Revision = revision(p.Base, p.Changes)
		return p
	}
	if ctx.Err() != nil {
		return fail(canceled)
	}

	st := textPass(in)
	needless := len(st.pending) == 0 && !in.Tidy && len(in.Saved) <= crew.NoteCap
	if !needless && (len(in.Saved) > 0 || len(st.pending) > 1) {
		judged, why := judged(ctx, in, st, ask)
		switch {
		case ctx.Err() != nil:
			return fail(canceled)
		case why == "":
			st, p.Basis = judged, "judge"
		default:
			p.Error, p.Cause = why, causes[why]
		}
	}
	if p.Basis == "text" {
		st = st.asWritten(in)
		if p.Error != "" && len(st.live) > crew.NoteCap {
			st = st.withoutRepeats(in)
		}
	}

	if len(st.live) > crew.NoteCap {
		return fail(p.Error)
	}
	p.State, p.After = "ready", len(st.live)
	p.Changes = st.changes(in)
	p.Revision = revision(p.Base, p.Changes)
	return p
}

// covering is the text that now says what n held, or why nothing does.
func (st state) covering(n *note) (text, why string) {
	for {
		holds := func(saved, props []int) bool {
			if len(n.saved) > 0 {
				return slices.Contains(saved, n.saved[0])
			}
			return slices.Contains(props, n.props[0])
		}
		if i := slices.IndexFunc(st.live, func(l *note) bool { return holds(l.saved, l.props) }); i >= 0 {
			return st.live[i].text, ""
		}
		// A note a reply covers another with is kept by that reply, so only a later batch can have left it out.
		i := slices.IndexFunc(st.left, func(l left) bool { return holds(l.saved, l.props) })
		if st.left[i].by == nil {
			return "", st.left[i].reason
		}
		n = st.left[i].by
	}
}

// asWritten places the pending notes without a model: an honored Replaces takes the line's place, the rest are added.
func (st state) asWritten(in Input) state {
	st.live = slices.Clone(st.live)
	saying := func(text string) int {
		key := crew.NormalizeFact(text)
		return slices.IndexFunc(st.live, func(l *note) bool { return crew.NormalizeFact(l.text) == key })
	}
	target := func(n *note) int {
		for _, i := range n.props {
			if t := savedLine(in, in.Proposals[i].Replaces); t >= 0 {
				if at := slices.IndexFunc(st.live, func(l *note) bool { return len(l.props) == 0 && slices.Contains(l.saved, t) }); at >= 0 {
					return at
				}
			}
		}
		return -1
	}
	place := func(n *note) {
		if at := target(n); at >= 0 {
			st.live[at] = &note{text: n.text, saved: st.live[at].saved, props: n.props, replaces: true}
		} else {
			st.live = append(st.live, n)
		}
	}
	// Those a saved note already says go last, once it is known which lines still say it.
	var said []*note
	for _, n := range st.pending {
		if saying(n.text) >= 0 {
			said = append(said, n)
		} else {
			place(n)
		}
	}
	for _, n := range said {
		same, at := saying(n.text), target(n)
		switch {
		case same < 0:
			place(n)
		case at < 0:
			st.left = append(st.left, left{props: n.props, by: st.live[same], reason: savedSaysIt})
		default:
			old := st.live[same]
			st.live[same] = &note{text: old.text, saved: append(slices.Clip(old.saved), st.live[at].saved...),
				props: append(slices.Clip(old.props), n.props...), replaces: true}
			st.live = slices.Delete(st.live, at, at+1)
		}
	}
	st.pending = nil
	return st
}

// withoutRepeats leaves out saved notes that another note says, keeping the newest.
func (st state) withoutRepeats(in Input) state {
	newer := func(n, than *note) bool {
		date := func(n *note) string {
			if len(n.props) > 0 {
				return "~" // sorts after every date
			}
			line := in.Saved[n.saved[0]].Line
			return line[:min(len(line), len("- 2006-01-02"))]
		}
		return date(n) >= date(than)
	}
	newest := map[string]*note{}
	for _, n := range st.live {
		key := crew.NormalizeFact(n.text)
		if newest[key] == nil || newer(n, newest[key]) {
			newest[key] = n
		}
	}
	all := st.live
	st.live = nil
	for _, n := range all {
		if by := newest[crew.NormalizeFact(n.text)]; by != n && len(n.props) == 0 {
			st.left = append(st.left, left{saved: n.saved, by: by, reason: "Another note says the same."})
		} else {
			st.live = append(st.live, n)
		}
	}
	return st
}

// savedLine is the index of the saved line that replaces names, or -1.
func savedLine(in Input, replaces string) int {
	if replaces == "" {
		return -1
	}
	return slices.IndexFunc(in.Saved, func(s Saved) bool {
		return strings.TrimPrefix(s.Line, "- ") == strings.TrimPrefix(replaces, "- ")
	})
}

// changes derives each change's action from the sources of every result.
func (st state) changes(in Input) []Change {
	out := []Change{}
	ids := map[string]int{}
	add := func(c Change, saved, props []int) {
		c.Saved, c.Proposals, c.Ships = []string{}, []string{}, []string{}
		ship := func(ships ...string) {
			for _, s := range ships {
				if !slices.Contains(c.Ships, s) {
					c.Ships = append(c.Ships, s)
				}
			}
		}
		for _, i := range saved {
			s := in.Saved[i]
			c.Saved = append(c.Saved, s.Line)
			if len(s.Ships) > 0 {
				ship(s.Ships...)
			} else if _, rest, ok := strings.Cut(s.Line, " ("); ok {
				name, _, _ := strings.Cut(rest, "): ")
				ship(name)
			}
		}
		for _, i := range props {
			c.Proposals = append(c.Proposals, in.Proposals[i].ID)
			ship(in.Proposals[i].Ships...)
		}
		if c.Reason == "" {
			c.Reason = unsaid[c.Action]
		}
		c.ID = changeID(in, c)
		// Two copies of a line can be left out the same way, one change each.
		if ids[c.ID]++; ids[c.ID] > 1 {
			c.ID = fmt.Sprintf("%s-%d", c.ID, ids[c.ID])
		}
		out = append(out, c)
	}
	for _, n := range st.live {
		unchanged := len(n.saved) == 1 && n.text == crew.NoteFact(in.Saved[n.saved[0]].Line)
		c := Change{Action: "combine", Note: n.text, Reason: n.reason}
		switch {
		case unchanged && len(n.props) == 0:
			continue
		case unchanged:
			// The proposals are already said, so the saved line stays out of the change.
			add(Change{Action: "skip", Reason: n.reason, CoveredBy: n.text}, nil, n.props)
			continue
		case len(n.saved) == 0 && sameFact(in, n.props):
			c.Action = "add"
		case n.replaces && len(n.saved) > 0 && len(n.props) > 0:
			c.Action = "replace"
		}
		add(c, n.saved, n.props)
	}
	for _, l := range st.left {
		why, coveredBy := l.reason, ""
		if l.by != nil {
			text, gone := st.covering(l.by)
			coveredBy = text
			switch {
			case text == "":
				why = gone
			case why == savedSaysIt && !slices.ContainsFunc(in.Saved, func(s Saved) bool { return crew.NoteFact(s.Line) == text }):
				why = "Another proposed note already says this."
			}
		}
		if len(l.saved) > 0 {
			add(Change{Action: "drop", Reason: why, CoveredBy: coveredBy}, l.saved, nil)
		}
		if len(l.props) > 0 {
			add(Change{Action: "skip", Reason: why, CoveredBy: coveredBy}, nil, l.props)
		}
	}
	return out
}

// unsaid is the reason of a change that nothing gave one.
var unsaid = map[string]string{
	"add":     "A ship proposed this.",
	"combine": "Merged or reworded.",
	"replace": "Corrects a saved note.",
	"drop":    "Left out of the merged notes.",
	"skip":    "Not added to the notes.",
}

func changeID(in Input, c Change) string {
	// Sources are sorted so the same change keeps its id however a reply orders them.
	saved, proposals := slices.Sorted(slices.Values(c.Saved)), slices.Sorted(slices.Values(c.Proposals))
	sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q %q %q", in.Member, in.Where, c.Action, saved, proposals, c.Note))
	return hex.EncodeToString(sum[:8])
}

func sameFact(in Input, props []int) bool {
	return !slices.ContainsFunc(props, func(i int) bool {
		return crew.NormalizeFact(savable(in.Proposals[i].Note)) != crew.NormalizeFact(savable(in.Proposals[props[0]].Note))
	})
}

func revision(base string, changes []Change) string {
	// Strings and slices of strings always marshal.
	b, _ := json.Marshal(changes)
	sum := sha256.Sum256(append([]byte(base), b...))
	return hex.EncodeToString(sum[:])
}
