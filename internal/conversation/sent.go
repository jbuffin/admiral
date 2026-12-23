package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Sent is where AdmiralBot's words are in a prompt Admiral gave a ship: a byte range and a hash up to its end, never the text.
type Sent struct {
	At     int64  `json:"at"` // Unix ms, just before the prompt was typed or the round launched
	Start  int    `json:"start"`
	End    int    `json:"end"`
	SHA256 string `json:"sha256"`
	Wake   bool   `json:"-"` // a wake's first prompt, which may hold more after End
}

// NewSent is a send, stamped now, of prompt[start:end].
func NewSent(prompt string, start, end int) Sent {
	sum := sha256.Sum256([]byte(prompt[:end]))
	return Sent{At: time.Now().UnixMilli(), Start: start, End: end, SHA256: hex.EncodeToString(sum[:])}
}
