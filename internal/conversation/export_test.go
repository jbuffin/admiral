package conversation

import (
	"context"
	"time"
)

var ObserveUIServerWithin = func(ctx context.Context, port int, sessionID string, r *ServerReader, wait time.Duration) error {
	return observeUIServer(ctx, port, sessionID, r, nil, wait)
}

// NextApplied is closed once the reader has applied the next frame from the server.
var NextApplied = (*ServerReader).nextApplied

var (
	ReadClaudeCode = readClaudeCode
	ReadCopilot    = readCopilot
)
