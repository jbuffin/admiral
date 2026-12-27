package conversation

// A permission prompt left open while something else finishes: the hook of what finished says the ship is working.

import (
	"encoding/json"
	"sync/atomic"
)

// overtakings numbers them across readers, so a number seen on one connection never comes back on the next.
var overtakings atomic.Int64

// Overtaken names a permission prompt still waiting after another prompt or a tool call finished beside it. The mark
// is new each time that happens again.
func (r *ServerReader) Overtaken() (mark int64, requestID string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.overtaken == 0 {
		return 0, "", false
	}
	for id, h := range r.handles {
		// One being answered is not waiting on the engineer.
		if h.Kind == HandlePermission && !r.ours[id] && !r.answering[id] && (requestID == "" || id < requestID) {
			requestID = id
		}
	}
	return r.overtaken, requestID, requestID != ""
}

// PermissionsOpen counts the permission prompts Admiral hasn't answered.
func (r *ServerReader) PermissionsOpen() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for id, h := range r.handles {
		if h.Kind == HandlePermission && !r.ours[id] {
			n++
		}
	}
	return n
}

// overtake marks the prompts still open as overtaken. r.mu is held.
func (r *ServerReader) overtake() {
	if !r.unjudged && r.permissionPending() {
		r.overtaken = overtakings.Add(1)
		r.signal()
	}
}

// forgetOvertaken drops the mark once no permission prompt is left to carry it. r.mu is held.
func (r *ServerReader) forgetOvertaken() {
	for _, h := range r.handles {
		if h.Kind == HandlePermission {
			return
		}
	}
	r.overtaken = 0
}

// callFinished closes the prompts of a call that ran to its end, in case their completion was missed. r.mu is held.
func (r *ServerReader) callFinished(raw json.RawMessage) {
	var d promptData
	if json.Unmarshal(raw, &d) == nil && d.ToolCallID != "" {
		for id, h := range r.handles {
			if h.Kind == HandlePermission && h.ToolCallID == d.ToolCallID {
				r.closeHandle(HandlePermission, promptData{RequestID: id, ToolCallID: d.ToolCallID})
				r.signal()
			}
		}
	}
	r.overtake()
}

// turnAborted cancels every permission prompt: an aborted turn asks nothing, and need not say so per prompt. r.mu is held.
func (r *ServerReader) turnAborted() {
	for id, h := range r.handles {
		if h.Kind == HandlePermission {
			r.closeHandle(HandlePermission, promptData{RequestID: id, Result: json.RawMessage(`{"kind":"cancelled"}`)})
			r.signal()
		}
	}
}
