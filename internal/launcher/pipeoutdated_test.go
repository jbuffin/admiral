package launcher_test

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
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

// outdatedOnEnsure lets the first check find no host, and has the outdated one on the pipe for the start after it.
type outdatedOnEnsure struct {
	sessionhost.SessionHost
	appear func()
}

func (h outdatedOnEnsure) Outdated(context.Context) error { return nil }

func (h outdatedOnEnsure) EnsureFleet(ctx context.Context, fleet string) error {
	h.appear()
	return h.SessionHost.EnsureFleet(ctx, fleet)
}

func TestAnOutdatedHostFirstMetWhenTheStartNeedsItRefusesAsOne(t *testing.T) {
	for name, start := range map[string]func(*launcher.Launcher, string) error{
		"launch": func(l *launcher.Launcher, work string) error {
			_, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
			return err
		},
		"chat": func(l *launcher.Launcher, _ string) error { return l.StartChat("work") },
	} {
		t.Run(name, func(t *testing.T) {
			l, ops, pipe, host, work := pipeLauncher(t)
			// The chat's wait for the first read must not meet the outdated host before the start does.
			pipe.FailDials(sessionhost.ErrNoHost)
			l.Fleets = outdatedOnEnsure{host, func() {
				pipe.Outdate("0.9.0")
				pipe.FailDials(nil)
			}}

			var lerr *launcher.Error
			if err := start(l, work); !errors.As(err, &lerr) || lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseHostOutdated || lerr.Wait != launcher.WaitHostOutdated {
				t.Fatalf("err = %v (%+v), want 409 host_outdated that waits", err, lerr)
			}
			// A chat's own directory is made ahead of the start on every host; no file may be.
			var files []string
			if err := fs.WalkDir(os.DirFS(l.Home), ".", func(path string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					files = append(files, path)
				}
				return err
			}); err != nil || len(files) != 0 || len(ops.sessions) != 0 || pipe.Starts() != 0 {
				t.Errorf("home holds %v (%v), %d sessions made, %d hosts started; want nothing", files, err, len(ops.sessions), pipe.Starts())
			}
		})
	}
}
