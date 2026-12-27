package conversation

// What a client is told about which tool calls an open permission prompt can answer, and which prompts closed without Admiral.

import (
	"encoding/json"
	"sort"
	"strings"
)

// callMark is a call item as the sockets were last told of it, and whether it was answerable then.
type callMark struct {
	item       Item
	answerable bool
	owed       bool // a page read showed a state the sockets were not told
}

// permissionOpen says whether a permission prompt is open for the call. r.mu is held.
func (r *ServerReader) permissionOpen(callID string) bool {
	h, ok := r.handleOf(callID)
	return ok && h.Kind == HandlePermission
}

// Annotate sets Answerable on the tool calls among items that an open permission prompt names. Told is whether the
// items go to the open sockets: a page read does not, so what the sockets are owed stays for Restated.
func (r *ServerReader) Annotate(items []Item, told bool) []Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	out, copied := items, false
	for i, it := range items {
		if it.Tool == nil || it.Tool.CallID == "" {
			continue
		}
		on := r.permissionOpen(it.Tool.CallID)
		if it.Tool.Answerable != on {
			if !copied {
				out, copied = append([]Item(nil), items...), true
			}
			t := *it.Tool
			t.Answerable = on
			it.Tool = &t
			out[i] = it
		}
		r.remember(it, on, told)
	}
	return out
}

// remember keeps a call that can still be asked about, so a prompt that opens or closes later finds the item to tell the client of.
func (r *ServerReader) remember(it Item, on, told bool) {
	if it.Tool.Done {
		delete(r.marks, it.ID)
		return
	}
	if r.marks == nil || len(r.marks) >= maxPending {
		r.marks = map[string]callMark{}
	}
	if told {
		r.marks[it.ID] = callMark{item: it, answerable: on}
		return
	}
	m := r.marks[it.ID]
	if m.item.Tool == nil {
		m.item = it
	}
	if on != m.answerable {
		m.owed = true
		r.handlesMoved = true
	}
	r.marks[it.ID] = m
}

// Restated is the calls whose answerable state changed since the client was last told: it looks only when a handle moved.
// Known is the call items held elsewhere, under the ids the client has them by; one never sent is told only if it is answerable.
func (r *ServerReader) Restated(known []Item) []Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.handlesMoved {
		return nil
	}
	r.handlesMoved = false
	cands := map[string]Item{}
	for id, m := range r.marks {
		cands[id] = m.item
	}
	for _, it := range known {
		if it.Tool != nil && it.Tool.CallID != "" && !it.Tool.Done {
			if _, sent := cands[it.ID]; !sent {
				cands[it.ID] = it
			}
		}
	}
	var out []Item
	for id, it := range cands {
		on := r.permissionOpen(it.Tool.CallID)
		if m := r.marks[id]; on == m.answerable && !m.owed {
			continue
		}
		t := *it.Tool
		t.Answerable = on
		it.Tool = &t
		r.remember(it, on, true)
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// HandleOfItem is the open permission handle of the call a client holds under item id.
func (r *ServerReader) HandleOfItem(id string) (AnswerHandle, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.marks[id]
	if !ok {
		return AnswerHandle{}, false
	}
	h, open := r.handleOf(m.item.Tool.CallID)
	return h, open && h.Kind == HandlePermission
}

// ItemOfCall is the item id of a tool call: the one a client was given, or else the held one, which carries no round yet.
func (r *ServerReader) ItemOfCall(callID string) (id string, given, ok bool) {
	if callID == "" {
		return "", false, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, m := range r.marks {
		if m.item.Tool.CallID == callID {
			return id, true, true
		}
	}
	for _, it := range r.h.items {
		if it.Tool != nil && it.Tool.CallID == callID {
			return it.ID, false, true
		}
	}
	return "", false, false
}

// ItemSettled says whether the permission prompt of the call a client holds under item id has ended, as the reader saw it end. An open prompt is not settled.
func (r *ServerReader) ItemSettled(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.marks[id]
	if !ok {
		return false
	}
	call := m.item.Tool.CallID
	if r.handleCalls[call] != "" {
		return false
	}
	req := r.endCalls[call]
	_, ended := r.ends[req]
	return ended && req != ""
}

// PermissionOpen says whether a permission prompt other than except is open and unanswered by Admiral.
func (r *ServerReader) PermissionOpen(except string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.permissionOpenExcept(except)
}

func (r *ServerReader) permissionOpenExcept(except string) bool {
	for id, h := range r.handles {
		if h.Kind == HandlePermission && id != except && !r.ours[id] {
			return true
		}
	}
	return false
}

// TerminalClosed says whether a permission prompt that was open closed since the last call without Admiral answering it, with no other permission prompt open. denied says the terminal's answer was not an approval.
func (r *ServerReader) TerminalClosed() (terminal, denied bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	keep := r.closed[:0]
	for _, id := range r.closed {
		switch {
		case r.answering[id]:
			keep = append(keep, id) // its reply decides whose answer it was
		case r.ours[id]:
			delete(r.ours, id)
		default:
			terminal = true
			// No result means the call finished and its completion never came, so it was not refused.
			res := r.ends[id].Result
			denied = denied || len(res) > 0 && !approved(res)
		}
	}
	r.closed = keep
	if !terminal || r.permissionOpenExcept("") {
		return false, false
	}
	return true, denied
}

// approved says whether a permission's result is an approval; anything else, such as denied-interactively-by-user, leaves the prompt refused.
func approved(result json.RawMessage) bool {
	var res struct {
		Kind string `json:"kind"`
	}
	return json.Unmarshal(result, &res) == nil && strings.HasPrefix(res.Kind, "approved")
}
