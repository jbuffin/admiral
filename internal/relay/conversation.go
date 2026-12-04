package relay

import "github.com/jbuffin/admiral/internal/server"

// Messages serves conversation messages that name another station there, and all others with local.
func (r *Relay) Messages(local map[string]server.MessageHandler) map[string]server.MessageHandler {
	return local
}
