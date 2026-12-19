package sessionhost

import "testing"

func TestAPaneDeathSignalIsNamedWhetherTmuxPrintsANameOrANumber(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ goos, raw, want string }{
		{"linux", "15", "term"},
		{"linux", "9", "kill"},
		{"linux", "1", "hup"},
		{"linux", "7", "bus"},
		{"linux", "10", "usr1"},
		{"darwin", "10", "bus"},
		{"darwin", "30", "usr1"},
		{"darwin", "15", "term"},
		{"linux", "term", "term"},
		{"linux", "kill", "kill"},
		{"linux", "", ""},
		{"linux", "99", "99"},
	} {
		if got := signalNameFor(c.goos, c.raw); got != c.want {
			t.Errorf("%s: %q = %q, want %q", c.goos, c.raw, got, c.want)
		}
	}
}
