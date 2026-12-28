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

	"github.com/jbuffin/admiral/internal/crew"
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
	Member, Where string // Where is "fleet" or "repo <name>", for the prompt only
	Saved         []Saved
	Proposals     []Proposal
	Tidy          bool
}

// Change is one entry of a plan.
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
	seen := map[string]*note{}
	for i, s := range in.Saved {
		n := &note{text: crew.NoteFact(s.Line), saved: []int{i}}
		st.live = append(st.live, n)
		seen[crew.NormalizeFact(n.text)] = n
	}
	for i, p := range in.Proposals {
		key := crew.NormalizeFact(p.Note)
		switch same := seen[key]; {
		case same == nil:
			n := &note{text: p.Note, props: []int{i}}
			st.pending = append(st.pending, n)
			seen[key] = n
		case len(same.saved) > 0:
			st.left = append(st.left, left{props: []int{i}, by: same, reason: "A saved note already says this."})
		default:
			same.props = append(same.props, i)
		}
	}
	return st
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
			p.Error = why
		}
	}
	if p.Basis == "text" {
		st = st.asWritten(in)
	}

	if len(st.live) > crew.NoteCap {
		return fail(p.Error)
	}
	p.State, p.After = "ready", len(st.live)
	p.Changes = st.changes(in, p.Base)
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
	for _, n := range st.pending {
		at := -1
		for _, i := range n.props {
			if target := savedLine(in, in.Proposals[i].Replaces); target >= 0 {
				at = slices.IndexFunc(st.live, func(l *note) bool { return len(l.props) == 0 && slices.Contains(l.saved, target) })
				if at >= 0 {
					break
				}
			}
		}
		if at < 0 {
			st.live = append(st.live, n)
			continue
		}
		st.live[at] = &note{text: n.text, saved: st.live[at].saved, props: n.props, replaces: true}
	}
	st.pending = nil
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
func (st state) changes(in Input, base string) []Change {
	out := []Change{}
	add := func(c Change, saved, props []int) {
		c.ID = fmt.Sprintf("%.12s-%d", base, len(out)+1)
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
		if len(l.saved) > 0 {
			add(Change{Action: "drop", Reason: l.reason}, l.saved, nil)
		}
		if len(l.props) > 0 {
			c := Change{Action: "skip", Reason: l.reason}
			if l.by != nil {
				text, why := st.covering(l.by)
				c.CoveredBy = text
				if text == "" {
					c.Reason = why
				}
			}
			add(c, nil, l.props)
		}
	}
	return out
}

func sameFact(in Input, props []int) bool {
	return !slices.ContainsFunc(props, func(i int) bool {
		return crew.NormalizeFact(in.Proposals[i].Note) != crew.NormalizeFact(in.Proposals[props[0]].Note)
	})
}

func revision(base string, changes []Change) string {
	// Strings and slices of strings always marshal.
	b, _ := json.Marshal(changes)
	sum := sha256.Sum256(append([]byte(base), b...))
	return hex.EncodeToString(sum[:])
}
