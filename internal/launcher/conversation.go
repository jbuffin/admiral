package launcher

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// A ship launched with one of these has a session Admiral did not name, so it has no conversation.
var claudeSessionFlags = []string{"--session-id", "--resume", "-r", "--continue", "-c"}

// Copilot has no -c.
var copilotSessionFlags = []string{"--session-id", "--resume", "-r", "--continue", "--connect"}

func choosesSession(harness string, args []string) bool {
	if harness == "codex" {
		return choosesThread(args)
	}
	flags := claudeSessionFlags
	if harness == "copilot" {
		flags = copilotSessionFlags
	}
	for _, a := range args {
		if a == "--" {
			return false
		}
		name, _, _ := strings.Cut(a, "=")
		for _, f := range flags {
			if name == f {
				return true
			}
		}
	}
	return false
}

// Codex chooses a thread with a subcommand, which has to come first, or --last; its -c sets config.
func choosesThread(args []string) bool {
	if len(args) > 0 && (args[0] == "resume" || args[0] == "fork") {
		return true
	}
	for _, a := range args {
		if a == "--" {
			return false
		}
		if name, _, _ := strings.Cut(a, "="); name == "--last" {
			return true
		}
	}
	return false
}

// ProjectSlug is Claude Code's directory name for a working directory. It may shorten a long one, so readers also look a session up by id.
func ProjectSlug(dir string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, dir)
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// IsConversationID says id is one a Claude or Copilot ship can resume.
func IsConversationID(id string) bool { return conversationID.MatchString(id) }

var conversationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func checkResume(req Request, dock config.Harness) *Error {
	return checkResumeWith(req, dock, func() string { return transcriptPath(req, dock, req.ResumeConversation) })
}

// checkResumeWith is checkResume with the caller's way of finding the transcript, asked once all else has passed.
func checkResumeWith(req Request, dock config.Harness, find func() string) *Error {
	if req.ResumeConversation == "" {
		return nil
	}
	ownCheckout := req.Restricted != "" || req.eventShip() || req.StartFrom != nil
	if why := ResumeRefusal(req.Harness, req.ResumeConversation, dock.Args, req.ExtraArgs, ownCheckout); why != "" {
		return refuse(http.StatusBadRequest, "%s", why)
	}
	path := find()
	if req.Harness == "codex" && path == "" {
		return noRollout()
	}
	if !sessionhost.ValidTranscriptPath(path) {
		return refuse(http.StatusBadRequest, "the conversation to resume has no usable transcript path under the dock's %s config dir", req.Harness)
	}
	return nil
}

// ResumeRefusal is why a launch may not resume the conversation id, "" when it may; ownCheckout is a restricted, event or promoted one.
func ResumeRefusal(harness, id string, dockArgs, extraArgs []string, ownCheckout bool) string {
	valid := IsConversationID
	switch harness {
	case "claude", "copilot":
	case "codex": // its thread ids are version 7
		valid = transcriptfs.IsSessionID
	default:
		return "a " + harness + " ship cannot resume its conversation"
	}
	if !valid(id) {
		return "the conversation to resume is not a session id"
	}
	if choosesSession(harness, dockArgs) || choosesSession(harness, extraArgs) {
		return "the dock or the launch already chooses a session, so the conversation cannot be resumed"
	}
	for _, a := range slices.Concat(dockArgs, extraArgs) {
		if name, _, _ := strings.Cut(a, "="); name == "--fork-session" {
			return "--fork-session would give the resumed conversation a new id"
		}
	}
	if ownCheckout {
		return "a restricted, event or promoted launch works in its own checkout, so it cannot resume a conversation"
	}
	return ""
}

func noRollout() *Error {
	e := refuse(http.StatusBadRequest, "the conversation to resume has no rollout yet under the dock's Codex home")
	e.Cause = CauseNoConversation
	return e
}

// CanResume says why req cannot resume its conversation, nil when it can. It reads where the relaunch would run.
func (l *Launcher) CanResume(req Request) *Error {
	fleet, ok := l.Config().Fleet(req.Fleet)
	if !ok {
		return refuse(http.StatusNotFound, "fleet %q not found", req.Fleet)
	}
	dock, ok := fleet.Harness(req.Harness)
	if !ok {
		return refuse(http.StatusBadRequest, "fleet %s has no %s dock", fleet.Name, req.Harness)
	}
	if lerr := l.worktreeThere(req); lerr != nil {
		return lerr
	}
	req.Dir = l.runDir(req)
	var path string
	find := func() string { path = l.knownTranscript(req, dock); return path }
	if lerr := checkResumeWith(req, dock, find); lerr != nil {
		return lerr
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return noConversation()
	}
	return nil
}

// knownTranscript is transcriptPath that searches Codex's tree for a rollout once: the ship list asks on every pass.
// The launch itself searches again.
func (l *Launcher) knownTranscript(req Request, dock config.Harness) string {
	if req.Harness != "codex" {
		return transcriptPath(req, dock, req.ResumeConversation)
	}
	key := config.IdentityDir(req.Harness, dock.Env) + "\x00" + req.ResumeConversation
	if known, ok := l.rollouts.Load(key); ok {
		if _, err := os.Stat(known.(string)); err == nil {
			return known.(string)
		}
	}
	path := transcriptPath(req, dock, req.ResumeConversation)
	if path != "" {
		l.rollouts.Store(key, path)
	}
	return path
}

func wantsWorktree(req Request) bool {
	return req.Restricted == "" && !req.eventShip() && req.StartFrom == nil && !req.Scout
}

// runDir is where a relaunch of req runs, as the harness names it: the session's worktree when it has one.
func (l *Launcher) runDir(req Request) string {
	if wantsWorktree(req) && req.Session != "" {
		if home, err := filepath.Abs(l.Home); err == nil {
			if wt, ok := WorktreeOf(home, req.Session); ok {
				return resolvedDir(wt)
			}
		}
	}
	return resolvedDir(req.Dir)
}

// worktreeThere refuses to run a ship that had a worktree in its checkout instead.
func (l *Launcher) worktreeThere(req Request) *Error {
	if !req.InWorktree {
		return nil
	}
	if home, err := filepath.Abs(l.Home); err == nil && HasWorktree(home, req.Session) {
		return nil
	}
	return refuse(http.StatusBadRequest, "the ship's worktree is not there any more, so it cannot run in it")
}

// resolvedDir is dir as a harness started in it names it, or dir when it cannot be resolved.
func resolvedDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

func noConversation() *Error {
	e := refuse(http.StatusBadRequest, "the conversation to resume is not there any more")
	e.Cause = CauseNoConversation
	return e
}

// anchorLaunch is conversationAnchor, refusing a resume whose rollout went away since the check: it would start a new conversation.
func anchorLaunch(req Request, dock config.Harness, now time.Time) (flags []string, pane [][2]string, lerr *Error) {
	flags, pane = conversationAnchor(req, dock, now)
	if req.Harness == "codex" && req.ResumeConversation != "" && len(flags) == 0 {
		return nil, nil, noRollout()
	}
	return flags, pane, nil
}

// The resume check and the launch anchor share this, so what passes is what gets bound.
func transcriptPath(req Request, dock config.Harness, id string) string {
	home := config.IdentityDir(req.Harness, dock.Env)
	if req.Harness == "codex" {
		path, _ := transcriptfs.FindCodexRollout(home, id)
		return path
	}
	return ConversationPath(req.Harness, home, req.Dir, id)
}

// ResumePath is ConversationPath for a harness that is already running in dir, or resuming in it: it names its project after the real directory.
func ResumePath(harness, configDir, dir, id string) string {
	return ConversationPath(harness, configDir, resolvedDir(dir), id)
}

// ConversationPath is where a Claude ship running in dir, or a Copilot ship, keeps conversation id under its config dir.
func ConversationPath(harness, configDir, dir, id string) string {
	if harness == "copilot" {
		return filepath.Join(configDir, "session-state", id, "events.jsonl")
	}
	return filepath.Join(configDir, "projects", ProjectSlug(dir), id+".jsonl")
}

// conversationAnchor names a new Claude Code or Copilot session, or the one a ship resumes, so the transcript is
// known before the first hook. A new Codex ship cannot be told its thread id.
func conversationAnchor(req Request, dock config.Harness, now time.Time) (flags []string, pane [][2]string) {
	codex := req.Harness == "codex"
	if (req.Harness != "claude" && req.Harness != "copilot" && !codex) || (codex && req.ResumeConversation == "") ||
		choosesSession(req.Harness, dock.Args) || choosesSession(req.Harness, req.ExtraArgs) {
		return nil, nil
	}
	id, flag := req.ResumeConversation, "--resume"
	if codex {
		flag = "resume"
	}
	if id == "" {
		var err error
		if id, err = newUUID(); err != nil {
			return nil, nil
		}
		flag = "--session-id"
	}
	path := transcriptPath(req, dock, id)
	if !sessionhost.ValidTranscriptPath(path) {
		return nil, nil
	}
	flags = []string{flag, id}
	if codex { // Codex would otherwise ask which directory to resume in
		flags = append(flags, "-c", `tui.resume_cwd="session"`)
	}
	return flags, [][2]string{{"transcript", strconv.FormatInt(now.UnixNano(), 10) + " launch " + path}}
}
