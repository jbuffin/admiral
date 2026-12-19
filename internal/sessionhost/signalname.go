package sessionhost

import (
	"runtime"
	"strconv"
)

// commonSignals are the numbers Linux and macOS agree on.
var commonSignals = map[int]string{1: "hup", 2: "int", 3: "quit", 4: "ill", 5: "trap", 6: "abrt", 8: "fpe", 9: "kill", 11: "segv", 13: "pipe", 14: "alrm", 15: "term"}

var osSignals = map[string]map[int]string{
	"linux":  {7: "bus", 10: "usr1", 12: "usr2"},
	"darwin": {10: "bus", 12: "sys", 30: "usr1", 31: "usr2"},
}

// signalName is the lowercase name of the signal that killed a pane. tmux prints the number on some builds (seen on Linux with 3.4) and the name on others (macOS with 3.8).
func signalName(raw string) string { return signalNameFor(runtime.GOOS, raw) }

func signalNameFor(goos, raw string) string {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return raw
	}
	if name, ok := osSignals[goos][n]; ok {
		return name
	}
	if name, ok := commonSignals[n]; ok {
		return name
	}
	return raw
}
