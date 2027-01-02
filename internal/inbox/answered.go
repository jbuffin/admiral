package inbox

import "time"

// AnsweredSince is whether ids is non-empty and every one has an answer newer than t.
func AnsweredSince(home, session string, ids []string, t time.Time) bool {
	return false
}
