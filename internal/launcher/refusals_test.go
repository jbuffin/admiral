package launcher

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/standing"
)

func TestLaunchRefusals(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	file := filepath.Join(work, "afile")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "claude") // found when the config loaded, removed since
	claude := func(exe string) []config.Harness {
		return []config.Harness{{Name: "claude", Executable: exe, Found: true}}
	}
	cfg := &config.Config{Fleets: []config.Fleet{
		{Key: "work", Name: "Work", SearchRoots: []string{work}, Harnesses: claude(testexe.Program())},
		{Key: "nosearch", Name: "No Search", Harnesses: claude(testexe.Program())},
		{Key: "vanish", Name: "Vanish", SearchRoots: []string{work}, Harnesses: claude(gone)},
	}}
	l := &Launcher{Config: func() *config.Config { return cfg }, Home: t.TempDir(), Tmux: "tmux"}
	for _, c := range []struct {
		name, fleet, harness, dir string
		status                    int
		msg                       string
	}{
		{"a missing directory", "work", "claude", filepath.Join(work, "gone"), http.StatusBadRequest, "gone"},
		{"a file, not a directory", "work", "claude", file, http.StatusBadRequest, file},
		{"an unknown fleet", "nope", "claude", work, http.StatusNotFound, "nope"},
		{"a harness the fleet has no dock for", "work", "codex", work, http.StatusBadRequest, "codex"},
		{"a fleet with no search roots", "nosearch", "claude", work, http.StatusBadRequest, "search roots"},
		{"an executable gone since the config loaded", "vanish", "claude", work, http.StatusBadRequest, "not found"},
	} {
		_, err := l.Launch(Request{Fleet: c.fleet, Harness: c.harness, Dir: c.dir, Skill: Skill{Kind: "none"}})
		if le, ok := err.(*Error); !ok || le.Status != c.status || !strings.Contains(le.Msg, c.msg) {
			t.Errorf("%s: Launch = %v, want %d naming %q", c.name, err, c.status, c.msg)
		}
	}
}

func TestLaunchRefusesAConversationToResumeItCannotKeep(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	cfg := &config.Config{Fleets: []config.Fleet{
		{Key: "work", Name: "Work", SearchRoots: []string{work}, Harnesses: []config.Harness{
			{Name: "claude", Executable: testexe.Program(), Found: true},
			{Name: "copilot", Executable: testexe.Program(), Found: true},
		}},
		{Key: "continued", Name: "Continued", SearchRoots: []string{work}, Harnesses: []config.Harness{
			{Name: "claude", Executable: testexe.Program(), Found: true, Args: []string{"--continue"}},
			{Name: "copilot", Executable: testexe.Program(), Found: true, Args: []string{"--continue"}},
		}},
		{Key: "relative", Name: "Relative", SearchRoots: []string{work}, Harnesses: []config.Harness{
			{Name: "claude", Executable: testexe.Program(), Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": "relative/claude"}},
			{Name: "copilot", Executable: testexe.Program(), Found: true, Env: map[string]string{"COPILOT_HOME": "relative/copilot"}},
		}},
		{Key: "forked", Name: "Forked", SearchRoots: []string{work}, Harnesses: []config.Harness{
			{Name: "claude", Executable: testexe.Program(), Found: true, Args: []string{"--fork-session"}},
			{Name: "copilot", Executable: testexe.Program(), Found: true, Args: []string{"--fork-session"}},
		}},
	}}
	home := t.TempDir()
	for _, c := range []struct {
		name, fleet, harness, resume, msg string
		restricted                        standing.Restricted
	}{
		{"an id that is not a version 4 uuid", "work", "claude", "not-a-uuid", "session id", ""},
		{"a dock that chooses a session", "continued", "claude", id, "session", ""},
		{"a dock that forks the session", "forked", "claude", id, "fork", ""},
		{"a Claude config dir that is not absolute", "relative", "claude", id, "transcript", ""},
		{"a restricted launch", "work", "claude", id, "checkout", standing.Investigate},
		{"a Copilot id that is not a version 4 uuid", "work", "copilot", "../escape", "session id", ""},
		{"a Copilot dock that chooses a session", "continued", "copilot", id, "already chooses a session", ""},
		{"a Copilot dock that forks the session", "forked", "copilot", id, "fork", ""},
		{"a Copilot home that is not absolute", "relative", "copilot", id, "transcript", ""},
		{"a restricted Copilot launch", "work", "copilot", id, "checkout", standing.Investigate},
	} {
		_, err := CheckSpec(cfg, home, Request{Fleet: c.fleet, Harness: c.harness, Dir: work, Skill: Skill{Kind: "none"}, ResumeConversation: c.resume, Restricted: c.restricted})
		if err == nil || err.Status != http.StatusBadRequest || !strings.Contains(strings.ToLower(err.Msg), c.msg) {
			t.Errorf("%s: CheckSpec = %v, want 400 naming %q", c.name, err, c.msg)
		} else if c.harness == "copilot" && strings.Contains(err.Msg, "Claude") {
			t.Errorf("%s: CheckSpec = %v, want no word of Claude for a Copilot ship", c.name, err)
		}
	}
}
