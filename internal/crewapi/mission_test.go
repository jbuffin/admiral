package crewapi_test

import (
	"errors"
	"github.com/jbuffin/admiral/internal/testexe"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
)

func TestKeepMissionCreatesTheMissionsDirectoryAndWritesTheTextOnce(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	text := validMission("sweep") + "Read every file ✓\n"
	written, err := crewapi.KeepMission(home, "work", nil, "sweep", text)
	if err != nil || !written {
		t.Fatalf("KeepMission = %v, %v, want written", written, err)
	}
	dir := filepath.Join(home, "fleets", "work", "missions")
	if b, err := os.ReadFile(filepath.Join(dir, "sweep.md")); err != nil || string(b) != text {
		t.Errorf("sweep.md = %q (%v)", b, err)
	}
	for _, d := range []string{filepath.Join(home, "fleets"), filepath.Join(home, "fleets", "work"), dir} {
		if fi, err := os.Stat(d); err != nil || testexe.ModeBits() && fi.Mode().Perm() != 0o700 {
			t.Errorf("%s = %v (%v), want mode 0700", d, fi, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("missions holds %v, want no temp file left", entries)
	}
	if written, err := crewapi.KeepMission(home, "work", nil, "sweep", text); err != nil || written {
		t.Errorf("the same text again = %v, %v, want kept without a write", written, err)
	}
}

func TestKeepMissionRefusesADifferentFileWithAMissionRefusedErrorAndLeavesIt(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, "fleets", "work", "missions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sweep.md"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	written, err := crewapi.KeepMission(home, "work", nil, "sweep", validMission("sweep"))
	var refused *crewapi.MissionRefusedError
	if written || !errors.As(err, &refused) {
		t.Fatalf("KeepMission = %v, %v, want a *MissionRefusedError", written, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "sweep.md")); string(b) != "old" {
		t.Errorf("sweep.md = %q, want it unchanged", b)
	}
}

func TestKeepMissionRefusesAnyNameOrKeyThatIsNotASafeSingleComponent(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	text := validMission("sweep")
	for _, c := range [][2]string{{"work", "../x"}, {"work", "a/b"}, {"work", "Bad"}, {"work", ""}, {"../work", "sweep"}, {"", "sweep"}, {"a/b", "sweep"}} {
		written, err := crewapi.KeepMission(home, c[0], nil, c[1], text)
		var refused *crewapi.MissionRefusedError
		if written || err == nil || errors.As(err, &refused) {
			t.Errorf("KeepMission(%q, %q) = %v, %v, want a plain error", c[0], c[1], written, err)
		}
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("home holds %v, want nothing written", entries)
	}
	if written, err := crewapi.KeepMission(home, "work", nil, "sweep", text); err != nil || !written {
		t.Errorf("a safe name and key = %v, %v, want written", written, err)
	}
}

func TestKeepMissionErrorsOnALinkOrANonDirectoryOnThePath(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(t *testing.T, home, outside string){
		"fleets is a link": func(t *testing.T, home, outside string) {
			if err := os.Symlink(outside, filepath.Join(home, "fleets")); err != nil {
				t.Fatal(err)
			}
		},
		"missions is a link": func(t *testing.T, home, outside string) {
			if err := os.MkdirAll(filepath.Join(home, "fleets", "work"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(home, "fleets", "work", "missions")); err != nil {
				t.Fatal(err)
			}
		},
		"missions is a file": func(t *testing.T, home, outside string) {
			if err := os.MkdirAll(filepath.Join(home, "fleets", "work"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "fleets", "work", "missions"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"the mission file is a link": func(t *testing.T, home, outside string) {
			dir := filepath.Join(home, "fleets", "work", "missions")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "sweep.md"), filepath.Join(dir, "sweep.md")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			home, outside := t.TempDir(), t.TempDir()
			setup(t, home, outside)
			if written, err := crewapi.KeepMission(home, "work", nil, "sweep", validMission("sweep")); written || err == nil {
				t.Errorf("KeepMission = %v, %v, want an error", written, err)
			}
			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Errorf("the link's target holds %v, want nothing written through it", entries)
			}
		})
	}
	if written, err := crewapi.KeepMission(t.TempDir(), "work", nil, "sweep", validMission("sweep")); err != nil || !written {
		t.Errorf("with no link in the path = %v, %v, want written", written, err)
	}
}

func TestKeepMissionRacersWriteOneFileAndTheRestSeeItKept(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	var wg sync.WaitGroup
	text := validMission("sweep")
	results := make([]bool, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			written, err := crewapi.KeepMission(home, "work", nil, "sweep", text)
			if err != nil {
				t.Errorf("racer %d: %v", i, err)
			}
			results[i] = written
		}()
	}
	wg.Wait()
	n := 0
	for _, w := range results {
		if w {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d racers report writing the file, want exactly one", n)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "fleets", "work", "missions", "sweep.md")); string(b) != text {
		t.Errorf("sweep.md = %q", b)
	}
}

// validMission breaks no rule of the mission format.
func validMission(name string) string {
	return "---\nname: " + name + "\npick-me-when: Pick " + name + ".\nsource-of-truth: The issue.\n" +
		"task-force: [implementer, reviewer]\nbuilder: implementer\nchecker: reviewer\n" +
		"stop-rule: CI is green.\ndelivery: A pull request.\n---\n\nRead the task.\n"
}

// wantRefusedNaming asserts a *MissionRefusedError whose message holds each of says.
func wantRefusedNaming(t *testing.T, written bool, err error, says ...string) {
	t.Helper()
	var refused *crewapi.MissionRefusedError
	if written || !errors.As(err, &refused) {
		t.Errorf("KeepMission = %v, %v, want a *MissionRefusedError", written, err)
		return
	}
	for _, s := range says {
		if !strings.Contains(refused.Msg, s) {
			t.Errorf("refusal = %q, want it to hold %q", refused.Msg, s)
		}
	}
	if strings.Contains(refused.Msg, "already answered") {
		t.Errorf("refusal = %q reads as an answered item", refused.Msg)
	}
}

func wantNothingIn(t *testing.T, home string) {
	t.Helper()
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("home holds %v, want nothing created", entries)
	}
}

func TestKeepMissionRefusesTextThatBreaksTheFormatNamingTheRuleAndCreatesNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		text string
		says []string
	}{
		"a missing field":     {strings.Replace(validMission("sweep"), "stop-rule: CI is green.\n", "", 1), []string{"stop-rule"}},
		"the builder checks":  {strings.Replace(validMission("sweep"), "checker: reviewer", "checker: implementer", 1), []string{"checker"}},
		"no frontmatter":      {"Read every file.\n", []string{"---"}},
		"another name inside": {validMission("tidy"), []string{"tidy"}},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			written, err := crewapi.KeepMission(home, "work", nil, "sweep", c.text)
			wantRefusedNaming(t, written, err, c.says...)
			wantNothingIn(t, home)
		})
	}
}

func TestKeepMissionSaysTheFrontmatterIsAtFaultInAShortMessage(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	key := strings.Repeat("k", 30000)
	written, err := crewapi.KeepMission(home, "work", nil, "sweep", "---\n"+key+": 1\n"+key+": 2\n---\n")
	wantRefusedNaming(t, written, err, "frontmatter", "repeated key")
	if err != nil && len(err.Error()) > 500 {
		t.Errorf("refusal is %d bytes, want it capped", len(err.Error()))
	}
	wantNothingIn(t, home)
}

func TestKeepMissionRefusesInvalidTextEvenWhenTheSameFileIsAlreadyThere(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, "fleets", "work", "missions", "sweep.md")
	writeFile(t, path, "Read every file.\n")
	written, err := crewapi.KeepMission(home, "work", nil, "sweep", "Read every file.\n")
	wantRefusedNaming(t, written, err, "---")
	if got := readFile(t, path); got != "Read every file.\n" {
		t.Errorf("sweep.md = %q, want it unchanged", got)
	}
}

func TestKeepMissionSaysBuiltInOrDeviceNameBeforeItChecksTheFormat(t *testing.T) {
	t.Parallel()
	for name, says := range map[string]string{"build": "built-in", "nul": "Windows reserves"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			written, err := crewapi.KeepMission(home, "work", nil, name, "Read every file.\n")
			wantRefusedNaming(t, written, err, says)
			wantNothingIn(t, home)
		})
	}
}
