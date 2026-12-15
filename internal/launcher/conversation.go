package launcher

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// A ship launched with one of these has a session Admiral did not name, so it has no conversation.
var claudeSessionFlags = []string{"--session-id", "--resume", "-r", "--continue", "-c"}

// Copilot has no -c.
var copilotSessionFlags = []string{"--session-id", "--resume", "-r", "--continue", "--connect"}

func choosesSession(harness string, args []string) bool {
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

var conversationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func checkResume(req Request, dock config.Harness) *Error {
	if req.ResumeConversation == "" {
		return nil
	}
	if req.Harness != "claude" && req.Harness != "copilot" {
		return refuse(http.StatusBadRequest, "a %s ship cannot resume its conversation", req.Harness)
	}
	if !conversationID.MatchString(req.ResumeConversation) {
		return refuse(http.StatusBadRequest, "the conversation to resume is not a session id")
	}
	if choosesSession(req.Harness, dock.Args) || choosesSession(req.Harness, req.ExtraArgs) {
		return refuse(http.StatusBadRequest, "the dock or the launch already chooses a session, so the conversation cannot be resumed")
	}
	for _, args := range [][]string{dock.Args, req.ExtraArgs} {
		for _, a := range args {
			if name, _, _ := strings.Cut(a, "="); name == "--fork-session" {
				return refuse(http.StatusBadRequest, "--fork-session would give the resumed conversation a new id")
			}
		}
	}
	if req.Restricted != "" || req.eventShip() || req.StartFrom != nil {
		return refuse(http.StatusBadRequest, "a restricted, event or promoted launch works in its own checkout, so it cannot resume a conversation")
	}
	if !sessionhost.ValidTranscriptPath(transcriptPath(req, dock, req.ResumeConversation)) {
		return refuse(http.StatusBadRequest, "the conversation to resume has no usable transcript path under the dock's %s config dir", req.Harness)
	}
	return nil
}

// transcriptPath is where a Claude Code or Copilot session of this id writes its transcript.
func transcriptPath(req Request, dock config.Harness, id string) string {
	home := config.IdentityDir(req.Harness, dock.Env)
	if req.Harness == "copilot" {
		return filepath.Join(home, "session-state", id, "events.jsonl")
	}
	return filepath.Join(home, "projects", ProjectSlug(req.Dir), id+".jsonl")
}

// conversationAnchor names a new Claude Code or Copilot session so the transcript is known before the first hook.
func conversationAnchor(req Request, dock config.Harness, now time.Time) (flags []string, pane [][2]string) {
	if (req.Harness != "claude" && req.Harness != "copilot") ||
		choosesSession(req.Harness, dock.Args) || choosesSession(req.Harness, req.ExtraArgs) {
		return nil, nil
	}
	id, flag := req.ResumeConversation, "--resume"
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
	return []string{flag, id},
		[][2]string{{"transcript", strconv.FormatInt(now.UnixNano(), 10) + " launch " + path}}
}
