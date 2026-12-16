package transcriptfs_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/transcriptfs"
)

func TestSessionIDForACodexRollout(t *testing.T) {
	const thread = "01a2622a-36f0-7ac1-bbd7-7cee05503ed6"
	const name = "rollout-2026-12-16T10-00-00-" + thread + ".jsonl"
	for path, want := range map[string]string{
		"/home/first last/.codex/sessions/2026/12/16/" + name:                                                                      thread,
		`C:\Users\First Last\.codex\sessions\2026\12\16\` + name:                                                                   thread,
		"/home/u/.codex/sessions/2026/12/16/rollout-2026-12-16T10-00-00-" + thread + "_01a2622a-9999-7ac1-bbd7-7cee05503ed6.jsonl": thread,
		"/home/u/.codex/sessions/2026/12/16/notes-" + thread + ".jsonl":                                                            "",
	} {
		got, ok := transcriptfs.SessionIDFor("codex", path)
		if ok != (want != "") || ok && got != want {
			t.Errorf("SessionIDFor(codex, %q) = %q, %v, want %q, %v", path, got, ok, want, want != "")
		}
	}
}
