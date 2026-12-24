package conptyhost

import (
	"slices"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// Operations that wait on the system do so without the host's lock. Each takes a turn in its
// session's line, as does every later operation on that session, so they run in the order they came.

// turns is the end of each busy session's line, guarded by host.mu.
type turns map[string]chan struct{}

// sessionsOf is the sessions a request is about; the caller holds mu.
func (h *Host) sessionsOf(r *pipeproto.Request) []string {
	var names []string
	add := func(name string) {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	of := func(pane string) {
		if s, _, err := h.find(pane); err == nil {
			add(s.name)
		} else {
			// A program can ask about its pane before the host has finished starting it.
			add(h.starting[pane])
		}
	}
	switch {
	case r.Spec != nil:
		add(r.Spec.Name)
	case r.Pane != "":
		of(r.Pane)
	default:
		add(r.Session)
	}
	for _, b := range r.Batches {
		of(b.Pane)
	}
	return names
}

// ahead waits for what is in those lines now, without joining them; the caller holds mu.
func (h *Host) ahead(names []string) (wait func()) {
	var earlier []chan struct{}
	for _, name := range names {
		if last := h.turns[name]; last != nil {
			earlier = append(earlier, last)
		}
	}
	return func() {
		for _, done := range earlier {
			<-done
		}
	}
}

// line joins the lines of the sessions named; done lets whatever came after go. The caller holds mu for line, not for wait or done.
func (h *Host) line(names []string) (wait, done func()) {
	wait = h.ahead(names)
	mine := make(chan struct{})
	for _, name := range names {
		h.turns[name] = mine
	}
	return wait, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, name := range names {
			if h.turns[name] == mine {
				delete(h.turns, name)
			}
		}
		close(mine)
	}
}

func (h *Host) busy(names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return h.turns[name] != nil })
}

// unlocked makes a call that waits on the system without holding up the rest of the host; the caller holds mu.
func (h *Host) unlocked(call func()) {
	h.mu.Unlock()
	defer h.mu.Lock()
	call()
}
