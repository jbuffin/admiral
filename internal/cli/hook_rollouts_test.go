package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestASessionStartRecordsACodexRolloutWithASpaceInItsPath(t *testing.T) {
	bin := t.TempDir()
	// A tmux whose pane runs Codex and has no rollouts yet.
	testexe.Write(t, filepath.Join(bin, "tmux"), "#!/bin/sh\ncase \"$*\" in *display-message*) echo '%1|codex';; esac\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, k := range []string{"TMUX", "TMUX_PANE", "ADMIRAL_SESSION_HOST"} {
		t.Setenv(k, "")
	}
	t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
	t.Setenv("ADMIRAL_PANE", "%1")
	const path = "/home/First Last/.codex/sessions/2026/12/16/rollout-2026-12-16T10-00-00-01a2622a-36f0-7ac1-bbd7-7cee05503ed6.jsonl"

	_, pane, err := sessionhost.OpenFromEnv(nil)
	if err != nil {
		t.Fatal(err)
	}

	got := argv("%1", rolloutsCall(string(pane), "SessionStart", hookPayload{TranscriptPath: path}))

	if len(got) != 6 || got[4] != sessionhost.RolloutsOption || !slices.Equal(sessionhost.ParseRollouts(got[5]), []string{path}) {
		t.Errorf("call = %q, want the rollouts option holding %q", got, path)
	}
}
