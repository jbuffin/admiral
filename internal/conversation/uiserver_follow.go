package conversation

// For a reader that outlives its viewers: what prompts it was asked, and a fresh start for the next viewer.

// Moved is signaled when a prompt opened or closed, or an answer got its reply.
func (r *ServerReader) Moved() <-chan struct{} { return r.moved }

func (r *ServerReader) signal() {
	select {
	case r.moved <- struct{}{}:
	default:
	}
}

// Asked is the permission prompts the server asked since the last call that are still open. A recovered one is not among them.
func (r *ServerReader) Asked() []AnswerHandle {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []AnswerHandle
	for _, id := range r.asked {
		if h, ok := r.handles[id]; ok {
			out = append(out, h)
		}
	}
	r.asked = nil
	return out
}

// Attached says whether a connection that passed its ownership check is up.
func (r *ServerReader) Attached() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conn != nil
}

// PermissionPending says whether a permission prompt is open that Admiral hasn't answered.
func (r *ServerReader) PermissionPending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.permissionPending()
}

// permissionPending skips the answered ones, whose completion may still be on its way. r.mu is held.
func (r *ServerReader) permissionPending() bool { return r.permissionOpenExcept("") }

// Rejoin forgets what earlier viewers were told and drops what changed with none, so a new one gets only what comes next.
func (r *ServerReader) Rejoin() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.h.changed()
	r.marks = nil
	r.handlesMoved = true // a prompt already open is told again
}
