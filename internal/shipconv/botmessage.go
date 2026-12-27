package shipconv

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

// A live resume is recorded right after the text is typed, so the item and its record are this close.
const botRecordWindow = 30 * time.Second

// botLogs keeps each month file's live resumes by AdmiralBot, by ship, until the file changes.
type botLogs struct {
	mu    sync.Mutex
	files map[string]botLog
}

type botLog struct {
	size    int64
	mtime   time.Time
	sent    map[string][]time.Time
	prompts map[string][]botPrompt
}

// markBotMessages marks the user items a record says AdmiralBot sent the ship, on a copy. A message also loses its marker,
// which alone proves nothing since anyone can type it. No record is about a crew boat.
func (s *Service) markBotMessages(session, crew string, items []conversation.Item, j judged) []conversation.Item {
	if crew != "" || s.Ships == nil || s.Ships.State == nil || s.Ships.Launcher == nil {
		return items
	}
	stored := sync.OnceValue(func() []state.AdmiralBotMessage { return s.Ships.State.AdmiralBotMessages(session) })
	out := items
	for i, it := range items {
		if it.Kind != conversation.KindUser {
			continue
		}
		words, ok := ships.CutMessage(it.Text)
		if !ok {
			continue
		}
		delivered := slices.ContainsFunc(stored(), func(m state.AdmiralBotMessage) bool {
			// A harness may trim what was typed.
			return (m.Status == state.MessageDelivered || m.Status == state.MessageUnconfirmed) && strings.TrimSpace(m.Text) == strings.TrimSpace(words)
		})
		if !delivered && !s.botResumed(session, it.At) {
			continue
		}
		if &out[0] == &items[0] {
			out = slices.Clone(items)
		}
		out[i].From, out[i].Text = actor.Via, words
	}
	return s.markBotPrompts(session, out, j)
}

// botResumed is whether AdmiralBot typed something into the running ship around at.
func (s *Service) botResumed(session, at string) bool {
	when, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return false
	}
	from, to := when.Add(-botRecordWindow), when.Add(botRecordWindow)
	months, err := outcomes.MonthFiles(filepath.Join(s.Ships.Launcher.Home, "outcomes"))
	if err != nil {
		return false
	}
	for _, f := range months {
		if f.Start.After(to) || (!f.End().IsZero() && !f.End().After(from)) {
			continue
		}
		resumed, _ := s.botLogs.read(f.Path)
		if slices.ContainsFunc(resumed[session], func(t time.Time) bool { return !t.Before(from) && !t.After(to) }) {
			return true
		}
	}
	return false
}

// read is the month file's admiralbot records by ship: when it typed at a running one, and the sends they hold.
func (c *botLogs) read(path string) (map[string][]time.Time, map[string][]botPrompt) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Stat before reading, so a line appended in between is read again next time.
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil
	}
	if f, ok := c.files[path]; ok && f.size == info.Size() && f.mtime.Equal(info.ModTime()) {
		return f.sent, f.prompts
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	sent, prompts := map[string][]time.Time{}, map[string][]botPrompt{}
	br := bufio.NewReaderSize(bytes.NewReader(data), 64<<10)
	for {
		line, err := outcomes.ReadLine(br)
		var r struct {
			TS       time.Time          `json:"ts"`
			Ship     string             `json:"ship"`
			Event    string             `json:"event"`
			Live     bool               `json:"live"`
			Via      string             `json:"via"`
			Launched time.Time          `json:"launched"`
			Sent     *conversation.Sent `json:"sent"`
		}
		if bytes.HasPrefix(line, []byte("{")) && json.Unmarshal(line, &r) == nil && r.Via == actor.Via {
			switch {
			case r.Event == "resumed" && r.Live:
				sent[r.Ship] = append(sent[r.Ship], r.TS)
				if r.Sent != nil {
					prompts[r.Ship] = append(prompts[r.Ship], botPrompt{Sent: *r.Sent, until: r.TS.Add(botRecordWindow)})
				}
			case r.Event == "woken" && r.Sent != nil && !r.Launched.IsZero():
				p := botPrompt{Sent: *r.Sent, until: r.Launched.Add(botWakeWindow)}
				p.Wake = true
				prompts[r.Ship] = append(prompts[r.Ship], p)
			}
		}
		if err != nil {
			break
		}
	}
	if c.files == nil {
		c.files = map[string]botLog{}
	}
	c.files[path] = botLog{size: info.Size(), mtime: info.ModTime(), sent: sent, prompts: prompts}
	return sent, prompts
}
