package ships

// An ended ship's crew proposals are queued for the check job, never checked by the outcome write.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestTheOutcomeWriteQueuesCrewProposalsAndRunsNoCheck(t *testing.T) {
	for _, wired := range []bool{true, false} {
		t.Run(map[bool]string{true: "kick wired", false: "no kick wired"}[wired], func(t *testing.T) {
			home := t.TempDir()
			memory := filepath.Join(home, "fleets", "work", "crew", "memory", "bosun")
			if err := os.MkdirAll(memory, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(memory, "fleet.md"), []byte("- 2026-09-01 (run-old): the build needs make\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			job := &inbox.Service{Home: home, Hub: server.NewHub(), JudgeCrew: func(context.Context, string, string) {
				t.Error("the outcome write ran the check")
			}}
			cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work"}}}
			s := &Service{Launcher: &launcher.Launcher{Home: home, Config: func() *config.Config { return cfg }}}
			kicks := 0
			if wired {
				s.KickCrewCheck = func() { kicks++; job.KickCrewCheck() }
			}

			s.writeCrewItems(sessionhost.Session{Name: "saltpaw", Options: map[string]string{"fleet": "work", "launched": "2026-11-10T09:00:00Z"}},
				[]byte(`{"version":2,"notes":[{"member":"bosun","role":"implementer","scope":"fleet","repo":null,"note":"the build needs make","replaces":null,"ad-hoc":false}]}`))

			label := func() string {
				files, _ := filepath.Glob(filepath.Join(home, "inbox", inbox.AdmiralSession, "crew-notes-*.json"))
				if len(files) != 1 {
					t.Fatalf("crew notes items = %v, want one", files)
				}
				b, err := os.ReadFile(files[0])
				if err != nil {
					t.Fatal(err)
				}
				var it struct {
					CrewNotes struct {
						Notes []struct{ Check string }
					} `json:"crew_notes"`
				}
				if err := json.Unmarshal(b, &it); err != nil || len(it.CrewNotes.Notes) != 1 {
					t.Fatalf("item = %s (%v), want one note", b, err)
				}
				return it.CrewNotes.Notes[0].Check
			}
			if got := label(); got != "processing" {
				t.Errorf("check after the outcome write = %q, want processing", got)
			}
			if wired && kicks != 1 {
				t.Errorf("the job was kicked %d times, want once", kicks)
			}
			job.JudgeCrew = nil
			job.CheckCrewQueue(context.Background())
			if got := label(); got != "covered" {
				t.Errorf("check after the job = %q, want covered", got)
			}
		})
	}
}
