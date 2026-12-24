package chat

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// A Copilot chat runs in its own COPILOT_HOME: its transcripts are read from that home's session-state/, and the login is the engineer's.

// Screens as the real Copilot 1.0.109 TUI draws them.
var (
	// 1.0.109 offers only "1. Yes" here; older and later builds add a "remember" option.
	copilotTrustScreen    = "Confirm folder trust\nDo you trust the files in this folder?\n❯ 1. Yes\n  2. Yes, and remember this folder for future sessions\n  3. No (Esc)"
	copilotTrustOneOption = "Confirm folder trust\n❯ 1. Yes"
	copilotComposerScreen = "❯\n ← open sidebar · Interactive · Manual Approval · / commands · ? help · tab next tab    GPT-5.6 Luna"
)

const copilotChatFleets = `{"version":1,"fleets":{
	"b":{"name":"B","claude":{},"copilot":{"env":{"COPILOT_HOME":"/srv/fake-copilot-identity"}},"chat":{"harness":"copilot","model":"gpt-5.6-sol"}}}}`

const (
	copilotSessionA = "5d1f7a3e-2b4c-4e8a-9c61-3f0a7b8d9e12"
	copilotSessionB = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
)

func copilotChatHome(t *testing.T, s *Service) string {
	t.Helper()
	h := launcher.ChatCopilotHome(s.Home, "b")
	if h == "" {
		t.Fatal("launcher.ChatCopilotHome is empty")
	}
	return h
}

func copilotSessionFile(home, id string) string {
	return filepath.Join(home, "session-state", id, "events.jsonl")
}

func copilotTranscript(text string) []byte {
	return []byte(`{"type":"user.message","data":{"content":"` + text + `","messageId":"m1","turnId":"0"},"id":"e1","timestamp":"2026-11-11T20:04:15.256Z","parentId":null}
{"type":"assistant.message","data":{"messageId":"m2","content":"reply to ` + text + `","toolRequests":[],"turnId":"1"},"id":"e2","timestamp":"2026-11-11T20:04:18.608Z","parentId":"e1"}
{"type":"assistant.turn_end","data":{"turnId":"1"},"id":"e3","timestamp":"2026-11-11T20:04:18.609Z","parentId":"e2"}
`)
}

func TestACopilotChatReaderReadsSessionsFromTheChatHomeOnly(t *testing.T) {
	t.Parallel()
	s := harnessService(t, copilotChatFleets, fakeProbes{})
	own := writeAt(t, copilotSessionFile(copilotChatHome(t, s), copilotSessionA), copilotTranscript("hello"))
	got := servedFromFile(t, s, "b", own)
	if !slices.Contains(got, "user: hello") || !slices.Contains(got, "assistant: reply to hello") {
		t.Errorf("a session under the chat's home serves %v, want the exchange", got)
	}

	// The engineer's own session-state/ is not the chat's: it is refused, as a path outside the config dir is.
	eng := t.TempDir()
	theirs := writeAt(t, copilotSessionFile(eng, copilotSessionA), copilotTranscript("secret"))
	s2 := harnessService(t, strings.Replace(copilotChatFleets, "/srv/fake-copilot-identity", filepath.ToSlash(eng), 1), fakeProbes{})
	copilotChatHome(t, s2)
	if got := servedFromFile(t, s2, "b", theirs); len(got) != 0 {
		t.Errorf("a session in the engineer's session-state/ serves %v, want nothing", got)
	}
}

func TestACopilotClearRebindsTheReaderToTheNewSessionsTranscript(t *testing.T) {
	t.Parallel()
	s := harnessService(t, copilotChatFleets, fakeProbes{})
	home := copilotChatHome(t, s)
	a := writeAt(t, copilotSessionFile(home, copilotSessionA), copilotTranscript("first"))
	b := writeAt(t, copilotSessionFile(home, copilotSessionB), copilotTranscript("second"))
	if got := servedFromFile(t, s, "b", a); !slices.Contains(got, "user: first") {
		t.Fatalf("before the clear the chat serves %v, want the first session", got)
	}
	// /clear starts a new session id: the hook's option now names the new file with source "clear".
	got := servedFromFile(t, s, "b", b, "clear")
	if slices.Contains(got, "user: first") || !slices.Contains(got, "user: second") {
		t.Errorf("after /clear the chat serves %v, want only the new session's transcript", got)
	}
}

func TestAClearOnTheSamePathServesWhatWasWrittenAfterTheSizeTheHookMeasured(t *testing.T) {
	t.Parallel()
	s := harnessService(t, copilotChatFleets, fakeProbes{})
	path := writeAt(t, copilotSessionFile(copilotChatHome(t, s), copilotSessionA), copilotTranscript("first"))
	turn := func(text, n string) []byte {
		ids := strings.NewReplacer(`"e1"`, `"e1`+n+`"`, `"e2"`, `"e2`+n+`"`, `"e3"`, `"e3`+n+`"`, `"m1"`, `"m1`+n+`"`, `"m2"`, `"m2`+n+`"`)
		return []byte(ids.Replace(string(copilotTranscript(text))))
	}
	appendTo := func(b []byte) int64 {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(b); err != nil {
			t.Fatal(err)
		}
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	fc := s.chat("b")
	fc.mu.Lock()
	defer fc.mu.Unlock()
	served := func(raw string) []string {
		t.Helper()
		fc.transcriptChangedLocked(raw)
		fc.followLocked()
		var out []string
		for _, m := range fc.st.served() {
			out = append(out, m.Role+": "+m.Text)
		}
		return out
	}
	if got := served("1 startup " + path); !slices.Contains(got, "user: first") {
		t.Fatalf("before the clear the chat serves %v, want the first turn", got)
	}
	// The hook measured the file at the clear; the next turn landed before Admiral read the option.
	atClear := appendTo(nil)
	appendTo(turn("second", "b"))
	if got := served(fmt.Sprintf("2,%d clear %s", atClear, path)); slices.Contains(got, "user: first") || !slices.Contains(got, "user: second") {
		t.Errorf("after a clear measured at %d bytes the chat serves %v, want only the turn written after it", atClear, got)
	}
	// A stamp with no size skips the whole file as it is when Admiral reads the option.
	appendTo(turn("third", "c"))
	if got := served("3 clear " + path); len(got) != 0 {
		t.Errorf("after a clear with no size the chat serves %v, want nothing", got)
	}
}

func TestACopilotResetRecordsTheChatHomeSessionsUsageUnderCopilot(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "outcomes")
	w := outcomes.New(dir, t.Logf)
	t.Cleanup(w.Close)
	s := harnessService(t, copilotChatFleets, fakeProbes{})
	s.Outcomes = w
	home := copilotChatHome(t, s)
	b, err := os.ReadFile("../usage/testdata/copilot-recorded.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	session := writeAt(t, copilotSessionFile(home, copilotSessionA), b)

	s.chat("b").recordReset("copilot", session, home, "b", "")

	rec := waitForUsage(t, dir)
	if rec["harness"] != "copilot" {
		t.Errorf("usage harness = %v, want copilot", rec["harness"])
	}
	// usage.ParseCopilot: the recorded shutdown's input is 4 and its cache writes are 35732.
	tokens, _ := rec["tokens"].(map[string]any)
	if tokens["input"] != 4.0 || tokens["cache_write"] != 35732.0 {
		t.Errorf("usage tokens = %v, want the shutdown's totals (4 input, 35732 cache writes)", tokens)
	}
}

func TestACopilotChatWithNoTranscriptIsReadyOnceItsComposerShows(t *testing.T) {
	t.Parallel()
	s := harnessService(t, copilotChatFleets, fakeProbes{})
	copilotChatHome(t, s)
	fc := s.chat("b")
	cases := []struct {
		name, screen string
		ready        bool
		msg          string
	}{
		{"folder trust dialog", copilotTrustScreen, false, CopilotTrustFolder},
		{"folder trust dialog with only Yes", copilotTrustOneOption, false, CopilotTrustFolder},
		{"still starting", "", false, NotStarted},
		{"composer", copilotComposerScreen, true, ""},
	}
	for _, c := range cases {
		fc.mu.Lock()
		fc.st.opts.screen = c.screen
		ready, msg := fc.notStartedLocked()
		fc.mu.Unlock()
		if ready != c.ready || msg != c.msg {
			t.Errorf("%s: ready=%v msg=%q, want ready=%v msg=%q", c.name, ready, msg, c.ready, c.msg)
		}
		fc.mu.Lock()
		note, terminal := fc.noteLocked()
		fc.mu.Unlock()
		if note != c.msg || terminal != !c.ready {
			t.Errorf("%s: note=%q needsTerminal=%v, want %q and %v", c.name, note, terminal, c.msg, !c.ready)
		}
	}
	if CopilotTrustFolder == "" || CopilotTrustFolder == NotStarted {
		t.Errorf("CopilotTrustFolder = %q, want a message that says what to do on the trust dialog", CopilotTrustFolder)
	}
}

func TestASignedOutCopilotChatOnLinuxShowsTheProbesLoginHint(t *testing.T) {
	t.Parallel()
	engineer := t.TempDir()
	if err := os.WriteFile(filepath.Join(engineer, "config.json"), []byte(`{"loggedInUsers":[{"login":"someone"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	const signedOut = "You are not logged in. Run /login to log in.\n"
	want := NotStarted + ": " + launcher.CopilotLoginHint("linux", engineer, signedOut)
	if want == NotStarted+": " {
		t.Fatal("the probe's hint is empty for this config, so the test would prove nothing")
	}
	for _, c := range []struct {
		name, goos, screen, msg string
	}{
		{"signed out on Linux", "linux", signedOut, want},
		{"signed out on a Mac", "darwin", signedOut, NotStarted},
		{"composer on Linux", "linux", copilotComposerScreen, ""},
	} {
		if _, msg := copilotReady(c.screen, c.goos, engineer); msg != c.msg {
			t.Errorf("%s: message = %q, want %q", c.name, msg, c.msg)
		}
	}
}
