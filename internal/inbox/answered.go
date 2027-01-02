package inbox

import "time"

// AnsweredSince is whether ids is non-empty and every one has an answer newer than t.
func AnsweredSince(home, session string, ids []string, t time.Time) bool {
	dir, err := openShipDir(home, session)
	if err != nil {
		return false
	}
	defer dir.Close()
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			return false
		}
		// The answer is not read: one written by Remove from inbox settles its item too.
		fi, err := dir.Lstat(answerName(id))
		if err != nil || !fi.Mode().IsRegular() || !fi.ModTime().After(t) {
			return false
		}
	}
	return len(ids) > 0
}
