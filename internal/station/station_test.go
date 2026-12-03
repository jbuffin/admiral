// Tests for a station's fixed ID and default short name.
package station_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/jbuffin/admiral/internal/station"
)

const storedID = "0123456789abcdef0123456789abcdef"

var idShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestDefaultName(t *testing.T) {
	for _, c := range []struct{ what, computer, hostname, want string }{
		{"owner dropped", "Jason's Mac Studio", "studio.local", "Mac Studio"},
		{"curly apostrophe and a two-word owner", "Jason Buffin’s MacBook Pro", "mbp.local", "MacBook Pro"},
		{"only the first possessive", "Jason's Kid's Mac", "kid.local", "Kid's Mac"},
		{"no possessive", "Build Mac", "build.local", "Build Mac"},
		{"surrounding space", "  Build Mac \n", "build.local", "Build Mac"},
		{"only a possessive", "Jason's", "studio.local", "studio"},
		{"only a curly possessive", "Jason’s", "studio.local", "studio"},
		{"empty", "", "studio.local", "studio"},
		{"hostname without .local", "", "studio.example.com", "studio.example.com"},
		{"nothing at all", "", "", "Admiral"},
	} {
		if got := station.DefaultName(c.computer, c.hostname); got != c.want {
			t.Errorf("%s: DefaultName(%q, %q) = %q, want %q", c.what, c.computer, c.hostname, got, c.want)
		}
	}
}

func says(name string, err error) func() (string, error) {
	return func() (string, error) { return name, err }
}

func macStudio() station.Lookup {
	return station.Lookup{ComputerName: says("Jason's Mac Studio", nil), Hostname: says("studio.local", nil)}
}

func load(t *testing.T, home string, lookup station.Lookup) station.Identity {
	t.Helper()
	got, err := station.Load(home, lookup)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return got
}

func seed(t *testing.T, home, body string) string {
	t.Helper()
	path := filepath.Join(home, "station.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadMakesTheIdentityOnceAndKeepsIt(t *testing.T) {
	home := t.TempDir()
	first := load(t, home, macStudio())
	if !idShape.MatchString(first.ID) {
		t.Errorf("ID = %q, want 32 lowercase hex characters", first.ID)
	}
	if first.Name != "Mac Studio" {
		t.Errorf("Name = %q, want %q", first.Name, "Mac Studio")
	}

	path := filepath.Join(home, "station.json")
	if info, err := os.Stat(path); err != nil {
		t.Errorf("station.json: %v", err)
	} else if info.Mode().Perm() != 0o600 {
		t.Errorf("station.json mode = %o, want 600", info.Mode().Perm())
	}
	var file map[string]any
	if body, err := os.ReadFile(path); err != nil {
		t.Errorf("station.json: %v", err)
	} else if err := json.Unmarshal(body, &file); err != nil || file["id"] != first.ID || file["name"] != "Mac Studio" {
		t.Errorf("station.json = %q (%v), want the id and name Load returned", body, err)
	}

	asked := 0
	renamed := func() (string, error) { asked++; return "Renamed Mac", nil }
	again := load(t, home, station.Lookup{ComputerName: renamed, Hostname: renamed})
	if again != first {
		t.Errorf("second Load = %+v, want the first's %+v", again, first)
	}
	if asked != 0 {
		t.Errorf("second Load looked the Mac's names up %d times, want 0", asked)
	}

	if other := load(t, t.TempDir(), macStudio()); other.ID == first.ID {
		t.Errorf("two homes share the ID %q", other.ID)
	}
}

func TestLoadKeepsAStoredName(t *testing.T) {
	home := t.TempDir()
	seed(t, home, `{"id":"`+storedID+`","name":"Studio"}`)
	want := station.Identity{ID: storedID, Name: "Studio"}
	if got := load(t, home, macStudio()); got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoadNamesTheStationWhenALookupFails(t *testing.T) {
	failed := errors.New("lookup failed")
	for _, c := range []struct {
		what               string
		computer, hostname func() (string, error)
		want               string
	}{
		{"no computer name", says("ignored", failed), says("studio.local", nil), "studio"},
		{"no hostname either", says("", nil), says("ignored", failed), "Admiral"},
		{"no hostname, a computer name", says("Jason's Mac Studio", nil), says("", failed), "Mac Studio"},
	} {
		got := load(t, t.TempDir(), station.Lookup{ComputerName: c.computer, Hostname: c.hostname})
		if got.Name != c.want {
			t.Errorf("%s: Name = %q, want %q", c.what, got.Name, c.want)
		}
	}
}

// A new ID would orphan the stations paired with the old one.
func TestLoadRefusesAFileWithoutAUsableIDAndLeavesIt(t *testing.T) {
	for _, body := range []string{"not json {", `{"id":""}`, `{"name":"Studio"}`, ""} {
		home := t.TempDir()
		path := seed(t, home, body)
		if got, err := station.Load(home, macStudio()); err == nil {
			t.Errorf("Load of %q = %+v, want an error", body, got)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != body {
			t.Errorf("station.json after Load of %q = %q (%v), want it unchanged", body, after, err)
		}
	}
}

func TestLoadNamesAStoredIDThatHasNoName(t *testing.T) {
	home := t.TempDir()
	seed(t, home, `{"id":"`+storedID+`","name":""}`)
	want := station.Identity{ID: storedID, Name: "Mac Studio"}
	if got := load(t, home, macStudio()); got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}
