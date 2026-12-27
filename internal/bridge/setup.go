package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type SetupCommand struct {
	Exe  string
	Home string
}

// ownSession names the sessions that are not ships but open in a terminal: the setup
// terminal and each fleet's chat.
func ownSession(session string) (string, bool) {
	if session == sessionhost.SetupName {
		return "Setup", true
	}
	if fleet, ok := sessionhost.ChatFleetOfSession(session); ok && fleet != "" {
		return "Chat session", true
	}
	if session == sessionhost.ChatName {
		return "Chat session", true
	}
	return "", false
}

// standIn is underway while the session exists and gone when it ends; it never reaches the ships list.
func (s *Service) standIn(session string) (ships.Ship, bool) {
	name, own := ownSession(session)
	if s.Host == nil || !own {
		return ships.Ship{}, false
	}
	underway := ships.Ship{Session: session, Name: name, Status: ships.StatusUnderway}
	// A fleet's chat runs on its fleet's server, which the station's cache never lists.
	if s.Sockets != nil && session != sessionhost.SetupName {
		if len(s.Sockets(session)) == 0 {
			return ships.Ship{}, false
		}
		return underway, true
	}
	sessions, _ := s.Host.Snapshot()
	for _, sess := range sessions {
		// Station rows only: the setup terminal runs there.
		if sess.Socket != s.Socket {
			continue
		}
		if sess.Name == session {
			return underway, true
		}
	}
	return ships.Ship{}, false
}

func (s *Service) setupSession() (ships.Ship, bool) { return s.standIn(sessionhost.SetupName) }

func (s *Service) get(session string) (ships.Ship, bool) {
	if _, own := ownSession(session); own {
		return s.standIn(session)
	}
	return s.Ships.Get(session)
}

// The setup terminal and the chat have no needs-you state a keystroke could clear.
func (s *Service) inputSeen(session string) (ships.Ship, error) {
	if _, own := ownSession(session); own {
		if sh, ok := s.standIn(session); ok {
			return sh, nil
		}
		return ships.Ship{}, ships.ErrNotFound
	}
	return s.Ships.InputSeen(session)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// A page that lost its connection asks this to learn that setup finished meanwhile.
func (s *Service) serveSetupStatus(w http.ResponseWriter, r *http.Request) {
	_, running := s.setupSession()
	writeJSON(w, http.StatusOK, map[string]bool{"running": running})
}

// Every browser that asks joins the one running session.
func (s *Service) serveSetupStart(w http.ResponseWriter, r *http.Request) {
	if s.Unavailable != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the setup terminal cannot run, because the session host cannot be readied: " + s.Unavailable.Error()})
		return
	}
	if s.Setup == nil || s.Host == nil {
		needs := "tmux"
		if runtime.GOOS == "windows" {
			needs = "a session host"
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the setup terminal needs " + needs})
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	// Spelled out, so a tmux server that outlived an earlier Admiral hands setup none of its environment.
	path, _ := childenv.Lookup(childenv.Base(), "PATH")
	home, _ := childenv.Lookup(childenv.Base(), "HOME")
	env := []string{"ADMIRAL_HOME=" + s.Setup.Home, sessionhost.SetupTerminalEnv + "=1", "HOME=" + home, "PATH=" + path}
	// Setup writes this one into a new fleet, so it gets Admiral's or none.
	if dir, _ := childenv.Lookup(childenv.Base(), "CLAUDE_CONFIG_DIR"); dir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+dir)
	}
	if err := sessionhost.StartSetup(context.Background(), s.Host, env, []string{s.Setup.Exe, "setup"}); err != nil {
		if lerr := launcher.OutdatedRefusal(err); lerr != nil {
			writeJSON(w, lerr.Status, lerr.Body())
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start setup: " + err.Error()})
		return
	}
	// Not the request's context: the session must be known before anyone joins it.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = sessionhost.SyncStation(ctx, s.Host)
	writeJSON(w, http.StatusOK, map[string]bool{"running": true})
}
