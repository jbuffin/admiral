package sessionhost

import (
	"maps"
	"slices"
	"testing"
)

func TestFocusMovesNotesWhereTmuxMayHaveWrittenFocus(t *testing.T) {
	var m focusMoves
	note := func(line string, read bool, ids ...string) {
		t.Helper()
		got, noted := m.note(line), slices.Sorted(maps.Keys(m.take()))
		if got != read || !slices.Equal(noted, ids) {
			t.Errorf("note(%q) = %v noting %q, want %v noting %q", line, got, noted, read, ids)
		}
	}
	note("%client-session-changed client-12 $1 ship", false)
	note("%client-detached client-12", false)
	note("%client-session-changed client-13 $1 ship", false)
	note("%client-detached /dev/ttys001", false)
	note("%client-session-changed client-14 $1 ship", true, "$1")

	m = focusMoves{}
	note("%client-session-changed /dev/ttys001 $2 ship", true, "$2")

	m = focusMoves{}
	note("%session-window-changed $3 @4", true, "$3")
	note("%window-pane-changed @5 %6", true, "@5")
	note("%client-session-changed client-15 $3 ship", true, "$3")
	note("%window-close @5", false)
}

func TestFocusFormatsNeedsTmux38(t *testing.T) {
	for version, want := range map[string]bool{"3.8": true, "next-3.8": true, "4.0": true, "3.7b": false, "3.4": false, "openbsd-7.6": true} {
		if got := FocusFormats(version); got != want {
			t.Errorf("FocusFormats(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestTmuxAtLeastReadsTheVersionsUbuntuAndHomebrewShip(t *testing.T) {
	for _, c := range []struct {
		version      string
		major, minor int
		want         bool
	}{
		{"3.4", 3, 7, false}, {"3.7", 3, 7, true}, {"3.7a", 3, 7, true}, {"3.8", 3, 7, true}, {"3.6b", 3, 7, false},
		{"next-3.8", 3, 8, true}, {"4.0", 3, 8, true}, {"openbsd-7.6", 3, 8, true},
	} {
		if got := TmuxAtLeast(c.version, c.major, c.minor); got != c.want {
			t.Errorf("TmuxAtLeast(%q, %d, %d) = %v, want %v", c.version, c.major, c.minor, got, c.want)
		}
	}
}
