// Tests for a station's fixed ID and default short name.
package station_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"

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

func TestOnlyAWindowsPCWithAGeneratedNameIsCalledPC(t *testing.T) {
	failed := errors.New("lookup failed")
	for _, c := range []struct {
		what, goos, computer, hostname string
		lookupErr                      error
		want                           string
	}{
		{"a generated desktop name", "windows", "DESKTOP-4F2K9", "unused", nil, "PC"},
		{"a generated laptop name", "windows", "LAPTOP-8QJ3M1VD", "unused", nil, "PC"},
		{"the hostname stands in and is generated", "windows", "", "DESKTOP-4F2K9", failed, "PC"},
		{"a chosen name", "windows", "Tower", "unused", nil, "Tower"},
		{"a chosen name with no digit", "windows", "LAPTOP-KITCHEN", "unused", nil, "LAPTOP-KITCHEN"},
		{"a chosen name that starts like a generated one", "windows", "DESKTOP-IN-ATTIC", "unused", nil, "DESKTOP-IN-ATTIC"},
		{"a generated name inside a longer one", "windows", "OLD-DESKTOP-4F2K9", "unused", nil, "OLD-DESKTOP-4F2K9"},
		{"a Mac named that way", "darwin", "LAPTOP-4F2K9", "unused", nil, "LAPTOP-4F2K9"},
		{"a Linux computer named that way", "linux", "DESKTOP-4F2K9", "unused", nil, "DESKTOP-4F2K9"},
	} {
		got := load(t, t.TempDir(), station.Lookup{GOOS: c.goos, ComputerName: says(c.computer, c.lookupErr), Hostname: says(c.hostname, nil)})
		if got.Name != c.want {
			t.Errorf("%s: Name = %q, want %q", c.what, got.Name, c.want)
		}
	}
}

func TestAWindowsPCKeepsAGeneratedLookingNameAPersonSet(t *testing.T) {
	home := t.TempDir()
	seed(t, home, `{"id":"`+storedID+`","name":"DESKTOP-4F2K9"}`)
	got := load(t, home, station.Lookup{GOOS: "windows", ComputerName: says("Tower", nil), Hostname: says("tower", nil)})
	if got.Name != "DESKTOP-4F2K9" {
		t.Errorf("Name = %q, want the stored one", got.Name)
	}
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

func TestLoadMakesTheIDOnceAndNeverStoresTheDefaultName(t *testing.T) {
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
	} else if testexe.ModeBits() && info.Mode().Perm() != 0o600 {
		t.Errorf("station.json mode = %o, want 600", info.Mode().Perm())
	}
	var file map[string]any
	if body, err := os.ReadFile(path); err != nil {
		t.Errorf("station.json: %v", err)
	} else if err := json.Unmarshal(body, &file); err != nil || len(file) != 1 || file["id"] != first.ID {
		t.Errorf("station.json = %q (%v), want only the id Load returned", body, err)
	}

	again := load(t, home, station.Lookup{ComputerName: says("Renamed Mac", nil), Hostname: says("studio.local", nil)})
	if want := (station.Identity{ID: first.ID, Name: "Renamed Mac"}); again != want {
		t.Errorf("second Load = %+v, want %+v", again, want)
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
	for _, body := range []string{"not json {", `{"id":""}`, `{"name":"Studio"}`, "", `{"id":"../x"}`, `{"id":"0123456789ABCDEF0123456789ABCDEF"}`} {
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

func TestLoadNamesAStoredIDThatHasNoNameWithoutWritingIt(t *testing.T) {
	for _, body := range []string{`{"id":"` + storedID + `"}`, `{"id":"` + storedID + `","name":""}`} {
		home := t.TempDir()
		path := seed(t, home, body)
		want := station.Identity{ID: storedID, Name: "Mac Studio"}
		if got := load(t, home, macStudio()); got != want {
			t.Errorf("Load of %q = %+v, want %+v", body, got, want)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != body {
			t.Errorf("station.json after Load of %q = %q (%v), want it unchanged", body, after, err)
		}
	}
}

func TestLoadsThatStartTogetherAgreeOnTheID(t *testing.T) {
	for range 50 {
		home := t.TempDir()
		var got [2]station.Identity
		var errs [2]error
		var wg sync.WaitGroup
		for i := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i], errs[i] = station.Load(home, macStudio())
			}()
		}
		wg.Wait()
		if errs[0] != nil || errs[1] != nil || got[0] != got[1] || load(t, home, macStudio()) != got[0] {
			t.Fatalf("two first Loads = %+v (%v), want one identity, the stored one", got, errs)
		}
	}
}
