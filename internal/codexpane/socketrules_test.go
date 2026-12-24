package codexpane

import (
	"regexp"
	"strings"
	"testing"
)

func TestSocketPathByPlatform(t *testing.T) {
	for _, c := range []struct{ goos, want string }{
		{"windows", `^C:\\Users\\First Last\\AppData\\Local\\admiral\\cx\\[0-9a-f]{12}\.sock$`},
		{"darwin", `^/tmp/admiral-501/[0-9a-f]{16}\.sock$`},
		{"linux", `^/tmp/admiral-501/[0-9a-f]{16}\.sock$`},
	} {
		seen := map[string]bool{}
		for range 3 {
			got, err := socketPathFor(c.goos, `C:\Users\First Last\AppData\Local`, 501)
			if err != nil {
				t.Fatal(err)
			}
			if !regexp.MustCompile(c.want).MatchString(got) {
				t.Errorf("%s: socket path = %q, want it to match %s", c.goos, got, c.want)
			}
			seen[got] = true
		}
		if len(seen) != 3 {
			t.Errorf("%s: 3 launches got %d distinct paths", c.goos, len(seen))
		}
	}
}

func TestWindowsRefusesASocketPathOver108BytesAndSaysItsLength(t *testing.T) {
	// é is two bytes: 108 is a limit in bytes, not characters.
	long := `C:\Users\` + strings.Repeat("é", 30) + `\AppData\Local\admiral\cx\0123456789ab.sock`
	if len(long) != 112 || len([]rune(long)) > 108 {
		t.Fatalf("fixture is %d bytes", len(long))
	}
	for name, c := range map[string]struct {
		path, length string
	}{
		"exactly 108 bytes":           {`C:\` + strings.Repeat("a", 100) + `.sock`, "108"},
		"109 bytes":                   {`C:\` + strings.Repeat("a", 101) + `.sock`, "109"},
		"over in bytes, not in runes": {long, "112"},
	} {
		if why := socketTooLong("windows", c.path); !strings.Contains(why, c.length) {
			t.Errorf("%s: reason = %q, want it to name the length %s", name, why, c.length)
		}
	}
	if why := socketTooLong("windows", `C:\`+strings.Repeat("a", 99)+`.sock`); why != "" {
		t.Errorf("a 107-byte path is refused: %q", why)
	}
}
