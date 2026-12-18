// Which transcript paths are accepted under each path flavor, Unix or Windows, on any host.
package sessionhost

import (
	"slices"
	"testing"
)

const windowsRollout = `C:\Users\First Last\.codex\sessions\2026\12\16\rollout-2026-12-16T10-00-00-01a2622a-36f0-7ac1-bbd7-7cee05503ed6.jsonl`

func TestTranscriptPathByFlavor(t *testing.T) {
	checks := map[string]func(string, bool) bool{"transcript": validTranscriptPath, "crew transcript": validCrewTranscriptPath}
	for check, valid := range checks {
		for _, c := range []struct {
			path    string
			windows bool
			want    bool
		}{
			{windowsRollout, true, true},
			{windowsRollout, false, false},
			{`C:\x.jsonl`, false, false},
			{`sessions\x.jsonl`, true, false},
			{`C:x.jsonl`, true, false},
			{`C:\x.txt`, true, false},
			{"C:\\a\nb.jsonl", true, false},
			{"/home/first last/x.jsonl", false, true},
		} {
			if got := valid(c.path, c.windows); got != c.want {
				t.Errorf("%s path %q, windows %v: valid = %v, want %v", check, c.path, c.windows, got, c.want)
			}
		}
	}
}

func TestOnlyTheCrewCheckRefusesABackslashInAUnixPath(t *testing.T) {
	const path = `/a\b.jsonl`
	if !validTranscriptPath(path, false) {
		t.Errorf("transcript path %q is refused", path)
	}
	if validCrewTranscriptPath(path, false) {
		t.Errorf("crew transcript path %q is accepted", path)
	}
}

func TestWindowsCrewTranscriptPathRefusesShellAndBidiCharacters(t *testing.T) {
	if !validCrewTranscriptPath(`C:\a b\x.jsonl`, true) {
		t.Fatal("a plain Windows path with a space is refused")
	}
	for _, c := range []string{"'", `"`, "`", "$", "#", ";", "{", "}", "\t", "\u202e", "\u2066", "\u2028"} {
		if path := `C:\a` + c + `b\x.jsonl`; validCrewTranscriptPath(path, true) {
			t.Errorf("%q is accepted", path)
		}
	}
}

func TestWindowsRolloutPathsRoundTripThroughBothLists(t *testing.T) {
	const other = `C:\Users\First Last\100% %20\b.jsonl`
	list := appendRollout(appendRollout("", windowsRollout, true), other, true)
	if got := parseRollouts(list, true); !slices.Equal(got, []string{windowsRollout, other}) {
		t.Errorf("rollouts parsed %q from %q", got, list)
	}
	boats := []ClosedBoat{{"scout", "codex", windowsRollout}, {"codey", "codex", other}}
	list = appendClosed("", boats, true)
	if got := parseClosed(list, true); !slices.Equal(got, boats) {
		t.Errorf("closed crew parsed %+v from %q", got, list)
	}
}
