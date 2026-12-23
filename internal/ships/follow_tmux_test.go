// A live ship's launch record follows the conversation its harness is in, once that conversation checks out.
package ships

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	nextID  = "6f2e8c41-1a5b-4d97-b3c0-2a9e7d4f8b21"
	laterID = "a4d09e73-52c8-4b1f-9e6a-0c7b3f2d5e84"
)

func (r *wakeRig) inConversation(t *testing.T, sh Ship, source, id string) {
	t.Helper()
	out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "set-option", "-p", "-t", "="+sh.Session+":",
		sessionhost.ConversationOption, "1700000000000000005 "+source+" "+id).CombinedOutput()
	if err != nil {
		t.Fatalf("set-option: %v: %s", err, out)
	}
}

func conversationFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *wakeRig) claudeConfigDir() string {
	return r.s.Launcher.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"]
}

// claudeTranscript is where Claude writes: its working directory has no symlinks in it, as t.TempDir has on macOS.
func (r *wakeRig) claudeTranscript(dir, id string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Join(r.claudeConfigDir(), "projects", launcher.ProjectSlug(dir), id+".jsonl")
}

func (r *wakeRig) recordOf(t *testing.T, sh Ship) moor.LaunchRecord {
	t.Helper()
	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatalf("%s has no launch record", sh.Name)
	}
	return rec
}

func (r *wakeRig) wantConversation(t *testing.T, sh Ship, id, when string) {
	t.Helper()
	if got := r.recordOf(t, sh).Conversation; got != id {
		t.Errorf("%s: %s's record holds conversation %q, want %q", when, sh.Name, got, id)
	}
}

func (r *wakeRig) rewriteRecord(t *testing.T, sh Ship, mod func(*moor.LaunchRecord)) {
	t.Helper()
	rec := r.recordOf(t, sh)
	mod(&rec)
	if err := moor.WriteLaunch(r.home, rec); err != nil {
		t.Fatal(err)
	}
}

func TestAClaudeShipsRecordFollowsAClear(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh := r.mustLaunch(t, nil)
	first := r.recordOf(t, sh)
	conversationFile(t, r.claudeTranscript(first.Dir, first.Conversation))
	conversationFile(t, r.claudeTranscript(first.Dir, nextID))
	pass, _ := r.running(t)

	r.inConversation(t, sh, "clear", nextID)
	pass()
	r.wantConversation(t, sh, nextID, "after /clear")

	r.inConversation(t, sh, "resume", first.Conversation)
	pass()
	r.wantConversation(t, sh, first.Conversation, "after resuming the launch's own conversation")
}

func TestACopilotShipsRecordFollowsAResume(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	home := t.TempDir()
	fleet := &r.s.Launcher.Config().Fleets[0]
	// The launch asks whether Copilot has a UI server; this one says no at once, where the Claude fake would hang.
	exe := filepath.Join(t.TempDir(), "copilot")
	testexe.Write(t, exe, "#!/bin/sh\ncase \"$1\" in --ui-server) exit 1;; esac\nexec '"+fleet.Harnesses[0].Executable+"' \"$@\"\n")
	fleet.Harnesses = append(fleet.Harnesses, config.Harness{Name: "copilot", Executable: exe,
		Found: true, Env: map[string]string{"COPILOT_HOME": home}})
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Harness = "copilot" })
	events := func(id string) string { return filepath.Join(home, "session-state", id, "events.jsonl") }
	conversationFile(t, events(nextID))
	pass, _ := r.running(t)

	r.inConversation(t, sh, "resume", nextID)
	pass()

	r.wantConversation(t, sh, nextID, "after /resume")
}

func TestAConversationThatFailsTheChecksKeepsTheLastGoodOne(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.moored(t, 1) // before the launches, so neither draws its name
	sh, other := r.mustLaunch(t, nil), r.mustLaunch(t, nil)
	dir := r.recordOf(t, sh).Dir
	write := func(id string) { conversationFile(t, r.claudeTranscript(dir, id)) }
	write(nextID)

	const (
		version7  = "01a2622a-36f0-7ac1-bbd7-7cee05503ed6"
		noFile    = "c1f4a8d2-7b39-4e05-a6d1-93e8b2c47f50"
		symlinked = "d83b5f16-0e4a-42c9-8f7d-6a1c9e3b0d72"
		elsewhere = "e59a2c74-8d61-4a3f-b0e5-17f4d9a62c38"
		recorded  = "f27d9b05-3c8e-4d12-9a4b-58e0c6f1a7d3"
		moored    = "0a9d7c31-6f24-4b58-8e1a-c4d2f5b93e60"
		boat      = "1b8e6d42-9035-4c67-af2b-d5e306a4c871"
		ownBoat   = "2c7f5e53-a146-4d79-b03c-e6f417b5d982"
	)
	write(version7)
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	conversationFile(t, outside)
	if err := os.Symlink(outside, r.claudeTranscript(dir, symlinked)); err != nil {
		t.Fatal(err)
	}
	conversationFile(t, r.claudeTranscript("/another/project", elsewhere))
	write(recorded)
	if err := moor.WriteLaunch(r.home, moor.LaunchRecord{
		Record: moor.Record{Name: "Ghost", Session: "ghost", Fleet: "work", Harness: "claude"},
		Dir:    dir, Conversation: recorded, Status: StatusLost,
	}); err != nil {
		t.Fatal(err)
	}
	write(moored)
	if err := moor.AppendRound(r.home, "Saltpaw", moor.Round{SessionID: moored, Fleet: "work", Transcript: r.claudeTranscript(dir, moored)}); err != nil {
		t.Fatal(err)
	}
	for session, id := range map[string]string{other.Session: boat, sh.Session: ownBoat} {
		write(id)
		r.tmux(t, "new-window", "-d", "-t", "="+session+":", "-n", "mate", "sh", "-c", "sleep 600", "sh", "--session-id", id)
		r.tmux(t, "set-option", "-w", "-t", "="+session+":mate", "@admiral-crew-name", "mate")
	}
	// The other ship moves on, so only its start command still names the id it launched with.
	started := r.recordOf(t, other).Conversation
	write(started)
	write(laterID)

	pass, _ := r.running(t)
	r.inConversation(t, other, "clear", laterID)
	pass()
	r.wantConversation(t, other, laterID, "the other ship after /clear")

	for _, c := range []struct{ name, id string }{
		{"not a version 4 id", version7},
		{"a path for an id", "../" + nextID},
		{"no transcript", noFile},
		{"a symlinked transcript", symlinked},
		{"a transcript only in another project", elsewhere},
		{"an id another launch record holds", recorded},
		{"an id another ship was started with", started},
		{"an id a moored ship's round names", moored},
		{"an id another ship's crew boat was started with", boat},
		{"an id the ship's own crew boat was started with", ownBoat},
	} {
		r.inConversation(t, sh, "clear", nextID)
		pass()
		r.wantConversation(t, sh, nextID, "before "+c.name)

		r.inConversation(t, sh, "resume", c.id)
		pass()
		r.wantConversation(t, sh, nextID, c.name)
	}
}

func TestAConversationWithNoTranscriptYetIsTakenOnceItIsWritten(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh := r.mustLaunch(t, nil)
	first := r.recordOf(t, sh)
	pass, _ := r.running(t)

	r.inConversation(t, sh, "clear", nextID)
	pass()
	r.wantConversation(t, sh, first.Conversation, "with no transcript")

	conversationFile(t, r.claudeTranscript(first.Dir, nextID))
	pass()
	r.wantConversation(t, sh, nextID, "once the transcript is written")
}

func TestAWorktreeShipsConversationIsLookedForInItsWorktreesProject(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh := r.mustLaunch(t, nil)
	if err := os.MkdirAll(filepath.Join(r.home, "worktrees", sh.Session), 0o755); err != nil {
		t.Fatal(err)
	}
	made, ok := launcher.WorktreeOf(r.home, sh.Session)
	if !ok {
		t.Fatal("the rig made no worktree")
	}
	// A worktree ship runs in the real path, which is what Claude names its project after.
	worktree, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	conversationFile(t, r.claudeTranscript(worktree, nextID))
	conversationFile(t, r.claudeTranscript(r.recordOf(t, sh).Dir, laterID))
	pass, _ := r.running(t)

	r.inConversation(t, sh, "clear", nextID)
	pass()
	r.wantConversation(t, sh, nextID, "a transcript in the worktree's project")

	r.inConversation(t, sh, "resume", laterID)
	pass()
	r.wantConversation(t, sh, nextID, "a transcript in the checkout's project only")
}

func TestAShipInASymlinkedCheckoutFollowsAClear(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh := r.mustLaunch(t, nil)
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(r.recordOf(t, sh).Dir, link); err != nil {
		t.Fatal(err)
	}
	r.rewriteRecord(t, sh, func(rec *moor.LaunchRecord) { rec.Dir = link })
	conversationFile(t, r.claudeTranscript(link, nextID))
	pass, _ := r.running(t)

	r.inConversation(t, sh, "clear", nextID)
	pass()

	r.wantConversation(t, sh, nextID, "a checkout reached through a symlink")
}

func TestARecordResumeWouldRefuseIsNotFollowed(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	cases := []struct {
		name, id string
		args     []string
		mod      func(*moor.LaunchRecord)
		sh       Ship
		kept     string
	}{
		{name: "restricted", id: "1d5e9a37-4b82-4c6f-9013-a7f2e8d4b6c9", mod: func(rec *moor.LaunchRecord) { rec.Restricted = true }},
		{name: "event", id: "2e6fab48-5c93-4d70-a124-b803f9e5c7da", mod: func(rec *moor.LaunchRecord) { rec.Event = true }},
		{name: "promoted", id: "3f70bc59-6da4-4e81-b235-c9140af6d8eb", mod: func(rec *moor.LaunchRecord) { rec.Promoted = true }},
		{name: "forked at launch", id: "4081cd6a-7eb5-4f92-8346-da251b07e9fc", args: []string{"--fork-session"}},
		{name: "chose its own session", id: "5192de7b-8fc6-40a3-9457-eb362c18fa0d", args: []string{"--continue"}},
	}
	for i, c := range cases {
		cases[i].sh = r.mustLaunch(t, func(q *launcher.Request) { q.ExtraArgs = slices.Clone(c.args) })
		if c.mod != nil {
			r.rewriteRecord(t, cases[i].sh, c.mod)
		}
		rec := r.recordOf(t, cases[i].sh)
		cases[i].kept = rec.Conversation
		conversationFile(t, r.claudeTranscript(rec.Dir, c.id))
	}
	control := r.mustLaunch(t, nil)
	conversationFile(t, r.claudeTranscript(r.recordOf(t, control).Dir, nextID))
	pass, _ := r.running(t)

	for _, c := range cases {
		r.inConversation(t, c.sh, "clear", c.id)
	}
	r.inConversation(t, control, "clear", nextID)
	pass()

	r.wantConversation(t, control, nextID, "the ordinary ship beside them")
	for _, c := range cases {
		r.wantConversation(t, c.sh, c.kept, c.name)
	}
}

func TestABackfilledRecordIsNotFollowedForAShipInItsOwnCheckout(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	evented, plain := r.mustLaunch(t, nil), r.mustLaunch(t, nil)
	// An event or promoted ship runs in a clone of its own under Admiral's checkouts, which its dir option names.
	clone := filepath.Join(r.home, "checkouts", evented.Session)
	if err := os.MkdirAll(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "set-option", "-t", "="+evented.Session+":",
		"@admiral-dir", clone).CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v: %s", err, strings.TrimSpace(string(out)))
	}
	checkout := r.recordOf(t, plain).Dir
	conversationFile(t, r.claudeTranscript(clone, laterID))
	conversationFile(t, r.claudeTranscript(checkout, nextID))
	for _, sh := range []Ship{evented, plain} {
		if err := moor.RemoveLaunch(r.home, sh.Name); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	pass, _ := r.running(t)
	pass()
	was := r.recordOf(t, evented).Conversation

	r.inConversation(t, evented, "clear", laterID)
	r.inConversation(t, plain, "clear", nextID)
	pass()

	r.wantConversation(t, plain, nextID, "a backfilled ordinary ship")
	r.wantConversation(t, evented, was, "a backfilled ship in its own checkout")
}
