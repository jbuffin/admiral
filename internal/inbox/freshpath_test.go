package inbox

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestAReviewsGhIsTheDocksElseTheBaseEnvironments(t *testing.T) {
	for _, c := range []struct {
		name string
		dock bool // the ship's dock has a PATH with a gh of its own
		want string
	}{{"a dock's gh", true, "dock"}, {"no dock", false, "fresh"}} {
		t.Run(c.name, func(t *testing.T) {
			fresh, own := childenvtest.SplitPath(t)
			childenvtest.Program(t, own, "gh")
			dock := t.TempDir()
			paths := map[string]string{"fresh": childenvtest.Program(t, fresh, "gh"), "dock": childenvtest.Program(t, dock, "gh")}
			want := paths[c.want]
			// Elsewhere than Windows a review runs the gh on Admiral's PATH, dock or not.
			if runtime.GOOS != "windows" {
				want = paths["fresh"]
			}
			s := &Service{}
			if c.dock {
				s.Dock = func(string) ([]string, string) { return []string{"PATH=" + dock}, "" }
			}
			g, err := s.ghFor("alpha", "github.com")
			if err != nil {
				t.Fatal(err)
			}
			// Never print g: its environment holds the machine's own secrets.
			if !strings.EqualFold(g.bin, want) {
				t.Errorf("bin = %s, want %s", g.bin, want)
			}
		})
	}
}

func TestAReviewIgnoresAGhOnlyTheServersOwnPathHas(t *testing.T) {
	_, own := childenvtest.SplitPath(t)
	childenvtest.Program(t, own, "gh")
	g, err := (&Service{}).ghFor("alpha", "github.com")
	var missing *GhError
	if !errors.As(err, &missing) || !missing.Missing {
		bin := ""
		if g != nil {
			bin = g.bin
		}
		t.Errorf("ghFor found %q, err %v; want gh reported missing", bin, err)
	}
}
