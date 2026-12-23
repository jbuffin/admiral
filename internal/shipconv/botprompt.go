package shipconv

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// botWakeWindow is how long after its round launched a harness may take to write a wake's first prompt.
const botWakeWindow = 2 * time.Minute

// botPrompt is a next prompt or a wake that holds AdmiralBot's words; a zero until means its record is not written yet.
type botPrompt struct {
	conversation.Sent
	until time.Time
}

// judged is what a slice of a conversation is judged against: a send marks only the first item that matches it.
type judged struct {
	items []conversation.Item // holds the slice, and may hold more
	whole bool                // items begins at the start of the conversation or of its round
	// older reads what comes before an item; nil when nothing more can be read.
	older func(before string) (items []conversation.Item, whole, ok bool)
}

// markBotPrompts marks the items of out that a send of the ship's matches, on a copy.
func (s *Service) markBotPrompts(session string, out []conversation.Item, j judged) []conversation.Item {
	var from time.Time // the oldest item of out that a send could match
	at := map[string]int{}
	for i, it := range out {
		if when, ok := promptTime(it); ok {
			at[it.ID] = i
			if from.IsZero() || when.Before(from) {
				from = when
			}
		}
	}
	if from.IsZero() {
		return out
	}
	marked := out
	for _, p := range s.botPrompts(session, from) {
		first := slices.IndexFunc(j.items, p.matches)
		if first < 0 {
			continue
		}
		if _, ok := at[j.items[first].ID]; !ok {
			continue
		}
		for first >= 0 {
			proven, cut := nothingEarlier(j.items[:first], p.At)
			if !cut && (proven || j.whole) {
				break
			}
			if cut || j.older == nil {
				first = -1
				break
			}
			older, whole, ok := j.older(j.items[0].ID)
			if !ok {
				first = -1
				break
			}
			j.items, j.whole = append(older, j.items...), whole
			first = slices.IndexFunc(j.items, p.matches)
		}
		// An untimed copy before the match could be the one the send wrote.
		if first >= 0 && slices.ContainsFunc(j.items[:first], p.untimedCopy) {
			continue
		}
		if first < 0 {
			continue
		}
		i, ok := at[j.items[first].ID]
		if !ok {
			continue
		}
		if &marked[0] == &out[0] {
			marked = slices.Clone(out)
		}
		if p.Wake {
			marked[i].Parts = parts(marked[i].Text, p.Start, p.End)
		} else {
			marked[i].From = actor.Via
		}
	}
	return marked
}

// nothingEarlier looks back through items: one written before the send, or the divider of a round read
// from its start, proves nothing earlier could match; the divider of any other round means none can.
func nothingEarlier(items []conversation.Item, ms int64) (proven, cut bool) {
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Kind == conversation.KindRound {
			return it.Whole, !it.Whole
		} else if before(it, ms) {
			return true, false
		}
	}
	return false, false
}

// promptTime is when an unmarked user item was written; ok is false for any other item.
func promptTime(it conversation.Item) (time.Time, bool) {
	if it.Kind != conversation.KindUser || it.From != "" {
		return time.Time{}, false
	}
	when, err := time.Parse(time.RFC3339Nano, it.At)
	return when, err == nil
}

func before(it conversation.Item, ms int64) bool {
	when, err := time.Parse(time.RFC3339Nano, it.At)
	return err == nil && when.UnixMilli() < ms
}

func (p botPrompt) matches(it conversation.Item) bool {
	when, ok := promptTime(it)
	if !ok || when.UnixMilli() < p.At || (!p.until.IsZero() && when.After(p.until)) {
		return false
	}
	return p.holds(it.Text)
}

func (p botPrompt) untimedCopy(it conversation.Item) bool {
	return it.Kind == conversation.KindUser && it.From == "" && it.At == "" && p.holds(it.Text)
}

// holds reports whether text is a prompt with the send's words where the record says.
func (p botPrompt) holds(text string) bool {
	if p.Start < 0 || p.Start >= p.End || p.End > len(text) || !utf8.RuneStart(text[p.Start]) || (p.End < len(text) && !utf8.RuneStart(text[p.End])) {
		return false
	}
	// A wake's prompt may go on after the words, past a blank line.
	if rest := text[p.End:]; rest != "" && (!p.Wake || !strings.HasPrefix(rest, "\n\n")) {
		return false
	}
	sum := sha256.Sum256([]byte(text[:p.End]))
	return hex.EncodeToString(sum[:]) == p.SHA256
}

func parts(text string, start, end int) []conversation.Part {
	var out []conversation.Part
	for _, p := range []conversation.Part{{Text: text[:start]}, {Text: text[start:end], From: actor.Via}, {Text: text[end:]}} {
		if p.Text = strings.TrimSpace(p.Text); p.Text != "" {
			out = append(out, p)
		}
	}
	return out
}

// botPrompts is the ship's sends that could match an item written at from or later.
func (s *Service) botPrompts(session string, from time.Time) []botPrompt {
	pending := s.Ships.PendingBotSends(session) // before the log, so a send is never in neither
	var all []botPrompt
	months, err := outcomes.MonthFiles(filepath.Join(s.Ships.Launcher.Home, "outcomes"))
	if err == nil {
		for _, f := range months {
			if end := f.End(); end.IsZero() || end.After(from.Add(-botWakeWindow)) {
				_, prompts := s.botLogs.read(f.Path)
				all = append(all, prompts[session]...)
			}
		}
	}
	for _, sent := range pending {
		if !slices.ContainsFunc(all, func(p botPrompt) bool { return p.At == sent.At && p.SHA256 == sent.SHA256 }) {
			all = append(all, botPrompt{Sent: sent})
		}
	}
	return all
}

// olderInFile reads what comes before an item of the conversation at loc.
func olderInFile(loc where) func(string) ([]conversation.Item, bool, bool) {
	return func(id string) ([]conversation.Item, bool, bool) {
		f, info, _, err := loc.open(true)
		if err != nil {
			return nil, false, false
		}
		defer f.Close()
		items, _, err := conversation.Page(f, info, conversation.Options{Harness: loc.harness}, id, math.MaxInt)
		// A window cut short of the file's start can hold nothing before id, and asking again reads the same.
		whole := conversation.Whole(info.Size())
		return items, whole, err == nil && (whole || len(items) > 0)
	}
}

// olderStitched reads the page of rounds that comes before an item.
func olderStitched(segs []segment) func(string) ([]conversation.Item, bool, bool) {
	return func(id string) ([]conversation.Item, bool, bool) {
		page, err := stitch(segs, id)
		if err != nil {
			return nil, false, false
		}
		whole := !page.More && wholeSegment(segs[0])
		return page.Items, whole, whole || len(page.Items) > 0
	}
}

func wholeSegment(seg segment) bool {
	f, info, _ := seg.open()
	if f == nil {
		return false
	}
	defer f.Close()
	return conversation.Whole(info.Size())
}
