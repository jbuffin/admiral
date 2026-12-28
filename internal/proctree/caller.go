package proctree

// processToken is what a process's token says about who it is and what holds it back.
type processToken struct {
	User                     string // the user's SID
	Restricted, AppContainer bool
	Integrity                uint32
}

const mediumIntegrity = 0x2000

// ownProgram is whether the process runs as self with nothing that sandboxes it.
func ownProgram(t processToken, self string) bool {
	return t.User != "" && t.User == self && !t.Restricted && !t.AppContainer && t.Integrity >= mediumIntegrity
}

// couldHaveConnected is whether a process made at made can be the one that made a connection at connected, both
// FILETIMEs: a process id is reused once its process exits. known is false when either time is missing.
func couldHaveConnected(made, connected uint64) (could, known bool) {
	if made == 0 || connected == 0 {
		return false, false
	}
	return made <= connected, true
}
