// The reads, the batched write and OpenFromEnv that the hook, the CLI, chat and the live-usage loop use.
package sessionhost

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// tmuxRun runs the real tmux on sock and gives its output without the trailing newline.
func tmuxRun(t *testing.T, tmux, sock string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

// newPane starts an idle session and gives its pane.
func newPane(t *testing.T, tmux, sock, session string) PaneID {
	t.Helper()
	return PaneID(tmuxRun(t, tmux, sock, "new-session", "-d", "-s", session, "-P", "-F", "#{pane_id}", "cat"))
}

func setLocale(t *testing.T, lcAll string) {
	t.Helper()
	for _, name := range []string{"LANG", "LC_ALL", "LC_CTYPE"} {
		t.Setenv(name, "") // restores the variable after the test
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if lcAll != "" {
		t.Setenv("LC_ALL", lcAll)
	}
}

var locales = []struct{ name, lcAll string }{{"no locale set", ""}, {"the C locale", "C"}}

// The hook and the status line write with no -u, so Ops may write with it only if tmux stores the same bytes.
func TestAnOptionValueIsStoredTheSameWithAndWithoutTheLeadingUTF8Flag(t *testing.T) {
	const value = `{"transcript_path":"/Users/é/日本/ü — .jsonl"}`
	tmux := needTmux(t)
	for _, locale := range locales {
		t.Run(locale.name, func(t *testing.T) {
			setLocale(t, locale.lcAll)
			_, sock := tmuxRig(t, tmux)
			pane := string(newPane(t, tmux, sock, "probe"))
			run := func(args ...string) string {
				t.Helper()
				out, err := exec.Command(tmux, args...).Output()
				if err != nil {
					t.Fatalf("tmux %v: %v", args, err)
				}
				return string(out)
			}
			run("-S", sock, "set-option", "-p", "-t", pane, "@admiral-plain", value)
			run("-u", "-S", sock, "set-option", "-p", "-t", pane, "@admiral-utf8", value)
			plain := run("-u", "-S", sock, "show-options", "-pqv", "-t", pane, "@admiral-plain")
			utf8 := run("-u", "-S", sock, "show-options", "-pqv", "-t", pane, "@admiral-utf8")
			if plain != value+"\n" || utf8 != value+"\n" {
				t.Errorf("stored without -u %q and with it %q, want %q from both", plain, utf8, value)
			}
		})
	}
}

// The reads must keep values intact when Admiral runs with no UTF-8 locale.
func TestPaneReadsKeepNonASCIIValuesWithNoUTF8Locale(t *testing.T) {
	const value = "café — ü 日本"
	tmux := needTmux(t)
	for _, locale := range locales {
		t.Run(locale.name, func(t *testing.T) {
			setLocale(t, locale.lcAll)
			_, sock := tmuxRig(t, tmux)
			ops, ctx := OpenAt(tmux, sock), context.Background()
			pane := newPane(t, tmux, sock, "ship")
			if err := ops.SetPaneBatches(ctx, []PaneBatch{{Pane: pane, Options: []Option{{Name: "name", Value: value}}}}); err != nil {
				t.Fatalf("SetPaneBatches: %v", err)
			}
			if got, err := ops.ReadOwnOption(ctx, pane, "name"); err != nil || got != value {
				t.Errorf("ReadOwnOption = %q, %v; want %q", got, err, value)
			}
			if got, err := ops.ReadOptions(ctx, PaneTarget(pane), []string{"name"}); err != nil || got["name"] != value {
				t.Errorf("ReadOptions = %q, %v; want %q", got["name"], err, value)
			}
			tmuxRun(t, tmux, sock, "-u", "set-option", "-t", "ship", "@admiral-name", value)
			sessions, err := ops.ReadSessions(ctx)
			if err != nil || len(sessions) != 1 || sessions[0].Options["name"] != value {
				t.Errorf("ReadSessions = %+v, %v; want the one session named %q", sessions, err, value)
			}
		})
	}
}

func TestSetPaneBatchesWritesEveryPaneInOneTmuxInvocation(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	dir, sock := tmuxRig(t, tmux)
	own, lead := newPane(t, tmux, sock, "own"), newPane(t, tmux, sock, "lead")
	log, wrapper := filepath.Join(dir, "calls"), filepath.Join(dir, "tmux")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\nexec '" + tmux + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	err := OpenAt(wrapper, sock).SetPaneBatches(context.Background(), []PaneBatch{
		{Pane: own, Options: []Option{{Name: "activity", Value: "now"}, {Name: "reason", Value: "stop", IfUnset: true}}},
		{Pane: lead, Options: []Option{{Name: "state", Value: "needs_you"}, {Name: "crew-held", Unset: true}}},
		{Pane: own, CrewOnly: true, Options: []Option{{Name: "crew-transcript", Value: "/t/x.jsonl"}}},
	})

	if err != nil {
		t.Fatalf("SetPaneBatches: %v", err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.Contains(line, "@admiral-") {
			writes = append(writes, line)
		}
	}
	if len(writes) != 1 {
		t.Fatalf("tmux calls that write = %q, want one", writes)
	}
	at := 0
	for _, name := range []string{"@admiral-activity", "@admiral-reason", "@admiral-state", "@admiral-crew-held", "@admiral-crew-transcript"} {
		i := strings.Index(writes[0][at:], name)
		if i < 0 {
			t.Fatalf("call %q lacks %s after the writes before it", writes[0], name)
		}
		at += i + len(name)
	}
}

// The hook's state write moves from StateCall to the state-rule options; a pane must read the same after either.
func TestSetPaneBatchesWithStateOptionsLeavesThePaneAsTodaysCallDoes(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	for name, tc := range map[string]struct {
		reason  string
		ifUnset bool
		state   string
		had     string // the reason the pane held before
	}{
		"needs_you over an old reason":    {"permission:Bash", false, "needs_you", "stop"},
		"a first-writer reason that lost": {"stop", true, "needs_you", "question"},
		"a first-writer reason that won":  {"stop", true, "needs_you", ""},
		"working clears the reason":       {"", false, "working", "stop"},
		"idle":                            {"", false, "idle", "stop"},
		"no state, only the reason":       {"question", false, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, sock := tmuxRig(t, tmux)
			today, moved := newPane(t, tmux, sock, "today"), newPane(t, tmux, sock, "moved")
			for _, p := range []PaneID{today, moved} {
				tmuxRun(t, tmux, sock, "set-option", "-p", "-t", string(p), "@admiral-crew-held", "1")
				if tc.had != "" {
					tmuxRun(t, tmux, sock, "set-option", "-p", "-t", string(p), "@admiral-reason", tc.had)
				}
			}
			tmuxRun(t, tmux, sock, Join(StateCall(string(today), tc.reason, tc.ifUnset, tc.state), UnsetPaneCall(string(today), CrewHeldOption))...)

			err := OpenAt(tmux, sock).SetPaneBatches(context.Background(), []PaneBatch{
				{Pane: moved, Options: append(StateOptions(tc.reason, tc.ifUnset, tc.state), UnsetOptions("crew-held")...)}})

			if err != nil {
				t.Fatalf("SetPaneBatches: %v", err)
			}
			for _, option := range []string{"@admiral-state", "@admiral-reason", "@admiral-stop-id", "@admiral-crew-held"} {
				read := func(p PaneID) string { return tmuxRun(t, tmux, sock, "show-options", "-pqv", "-t", string(p), option) }
				want, got := read(today), read(moved)
				// A stop id is minted per write, so only its presence can match.
				if option == "@admiral-stop-id" {
					want, got = strconv.FormatBool(want != ""), strconv.FormatBool(got != "")
				}
				if got != want {
					t.Errorf("%s = %q, want %q as today's call leaves it", option, got, want)
				}
			}
		})
	}
}

func TestReadSessionsMatchesReadOnce(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	ops, ctx := OpenAt(tmux, sock), context.Background()

	none, err := ops.ReadSessions(ctx)
	if err != nil || len(none) != 0 {
		t.Fatalf("ReadSessions with no server = %+v, %v; want none and no error", none, err)
	}
	newPane(t, tmux, sock, "zulu")
	newPane(t, tmux, sock, "alpha")
	tmuxRun(t, tmux, sock, "set-option", "-t", "alpha", "@admiral-name", "Alpha")
	tmuxRun(t, tmux, sock, "new-window", "-d", "-t", "alpha:", "cat")
	tmuxRun(t, tmux, sock, "set-option", "-w", "-t", "alpha:1", "@admiral-crew-name", "scout")

	want, err := ReadOnce(tmux, sock)
	if err != nil || len(want) != 2 {
		t.Fatalf("ReadOnce = %+v, %v; want two sessions", want, err)
	}
	for i := range want {
		want[i].Socket = sock // Ops says which server a row is from
	}
	got, err := ops.ReadSessions(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ReadSessions = %+v, %v; want %+v as ReadOnce reads it", got, err, want)
	}
}

func TestReadLivePanesThroughOpsMatchesTheServersRead(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	ops, ctx := OpenAt(tmux, sock), context.Background()

	if none, err := ops.ReadLivePanes(ctx); err != nil || len(none) != 0 {
		t.Fatalf("ReadLivePanes with no server = %+v, %v; want none and no error", none, err)
	}
	status, transcript := newPane(t, tmux, sock, "claude-ship"), newPane(t, tmux, sock, "copilot-ship")
	newPane(t, tmux, sock, "quiet")
	tmuxRun(t, tmux, sock, "set-option", "-t", "claude-ship", "@admiral-harness", "claude")
	long := `{"session_id":"é` + strings.Repeat("x", MaxStatuslineRead+100)
	tmuxRun(t, tmux, sock, "-u", "set-option", "-p", "-t", string(status), StatuslineOption, long)
	tmuxRun(t, tmux, sock, "-u", "set-option", "-p", "-t", string(transcript), TranscriptOption, "1 startup /t/日本.jsonl")
	boat := tmuxRun(t, tmux, sock, "new-window", "-d", "-t", "quiet:", "-P", "-F", "#{pane_id}", "cat")
	tmuxRun(t, tmux, sock, "set-option", "-w", "-t", boat, "@admiral-crew-name", "scout")
	tmuxRun(t, tmux, sock, "set-option", "-p", "-t", boat, StatuslineOption, "a boat's")

	want, err := NewServer(tmux, sock).ReadLivePanes(ctx)
	if err != nil || len(want) != 2 {
		t.Fatalf("Server.ReadLivePanes = %+v, %v; want the two panes with a status line or a transcript", want, err)
	}
	got, err := ops.ReadLivePanes(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Ops.ReadLivePanes = %+v, %v; want %+v", got, err, want)
	}
}

// unsetEnv removes a variable for the rest of the test.
func unsetEnv(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

// Every case sets TMUX or TMUX_TMPDIR, so none can reach the engineer's own tmux server.
func TestOpenFromEnvReachesTheServerTheEnvironmentNames(t *testing.T) {
	tmux := needTmux(t)
	// defaultSock is where tmux itself puts its socket under dir.
	defaultSock := func(t *testing.T, dir string) string {
		d := filepath.Join(dir, "tmux-"+strconv.Itoa(os.Getuid()))
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(d, "default")
	}
	for name, setup := range map[string]func(t *testing.T) (sock string){
		"TMUX names the socket": func(t *testing.T) string {
			_, sock := tmuxRig(t, tmux)
			elsewhere, _ := tmuxRig(t, tmux)
			t.Setenv("TMUX", sock+",4242,0")
			t.Setenv("TMUX_TMPDIR", elsewhere)
			return sock
		},
		"TMUX is empty": func(t *testing.T) string {
			dir, _ := tmuxRig(t, tmux)
			sock := defaultSock(t, dir)
			t.Setenv("TMUX_TMPDIR", dir)
			t.Setenv("TMUX", "")
			t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })
			return sock
		},
		"TMUX is unset": func(t *testing.T) string {
			dir, _ := tmuxRig(t, tmux)
			sock := defaultSock(t, dir)
			t.Setenv("TMUX_TMPDIR", dir)
			unsetEnv(t, "TMUX")
			t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })
			return sock
		},
	} {
		t.Run(name, func(t *testing.T) {
			sock := setup(t)
			pane := newPane(t, tmux, sock, "ship")
			tmuxRun(t, tmux, sock, "set-option", "-p", "-t", string(pane), "@admiral-name", "set by tmux")
			t.Setenv("TMUX_PANE", string(pane))

			ops, got, err := OpenFromEnv()

			if err != nil || got != pane {
				t.Fatalf("OpenFromEnv = pane %q, %v; want pane %q", got, err, pane)
			}
			ctx := context.Background()
			if v, err := ops.ReadOwnOption(ctx, pane, "name"); err != nil || v != "set by tmux" {
				t.Errorf("read %q, %v; want what the server at %s holds", v, err, sock)
			}
			if err := ops.SetPaneBatches(ctx, []PaneBatch{{Pane: pane, Options: []Option{{Name: "state", Value: "working"}}}}); err != nil {
				t.Fatalf("SetPaneBatches: %v", err)
			}
			if v := tmuxRun(t, tmux, sock, "show-options", "-pqv", "-t", string(pane), "@admiral-state"); v != "working" {
				t.Errorf("the server holds state %q, want the write", v)
			}
		})
	}
}

// A hook that finds no server must still open: it reports nothing and fails nothing.
func TestOpenFromEnvOpensWithNoServerAndItsCallsFail(t *testing.T) {
	dir, _ := tmuxRig(t, needTmux(t))
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "%99")

	ops, pane, err := OpenFromEnv()

	if err != nil || pane != "%99" {
		t.Fatalf("OpenFromEnv = pane %q, %v; want %%99 and no error", pane, err)
	}
	if err := ops.SetPaneBatches(context.Background(), []PaneBatch{{Pane: pane, Options: []Option{{Name: "state", Value: "working"}}}}); err == nil {
		t.Error("a write with no server succeeded")
	}
}
