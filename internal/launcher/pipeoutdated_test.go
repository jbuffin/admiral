package launcher_test

import (
	"errors"
	"net/http"
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestAnOutdatedHostRefusesLaunchChatAndCrewAndWritesNothing(t *testing.T) {
	for name, start := range map[string]func(*launcher.Launcher, string) error{
		"launch": func(l *launcher.Launcher, work string) error {
			_, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
			return err
		},
		"chat": func(l *launcher.Launcher, _ string) error { return l.StartChat("work") },
		"crew": func(l *launcher.Launcher, work string) error {
			return l.LaunchCrew(launcher.CrewRequest{Session: "alpha", Name: "scribe", Dir: work})
		},
	} {
		t.Run(name, func(t *testing.T) {
			l, ops, pipe, _, work := pipeLauncher(t)
			pipe.Outdate("0.9.0")

			var lerr *launcher.Error
			if err := start(l, work); !errors.As(err, &lerr) || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseHostOutdated {
				t.Fatalf("err = %v (%+v), want 409 host_outdated", err, lerr)
			}
			if made, err := os.ReadDir(l.Home); err != nil || len(made) != 0 || len(ops.sessions) != 0 || pipe.Starts() != 0 {
				t.Errorf("home holds %v, %d sessions made, %d hosts started; want nothing", made, len(ops.sessions), pipe.Starts())
			}
		})
	}
}
