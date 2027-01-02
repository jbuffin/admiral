package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// target is one pane a message or an interrupt goes to: the ship's own, or a crew boat's.
type target struct {
	pane      sessionhost.PaneID
	what      string // "ship <name>" or "crew boat <name>", for messages
	exited    bool
	harness   string
	needsYou  bool
	reason    string // the pane's own hook reason, "" unless it needs you
	crew      string
	clearSeen func() error
	terminal  bool // only the pane's terminal answers its prompts
}

// notStarted: a trust dialog may be on screen, and Enter or Esc would answer it for the engineer.
func (t target) notStarted() bool { return t.needsYou && t.reason == "not_started" }

// resolve finds the ship, or its crew boat when name is set. It writes the error response itself.
func (s *Service) resolve(w http.ResponseWriter, session, name string) (target, bool) {
	sess, ok := s.find(session)
	if !ok {
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return target{}, false
	}
	// A name on two servers is refused: typing at either would be a guess.
	if _, _, err := s.findOne(session); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return target{}, false
	}
	if name == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		pane, err := s.shipPane(ctx, session)
		if err != nil {
			writeError(w, http.StatusBadGateway, "ship "+session+" could not be read: "+err.Error())
			return target{}, false
		}
		st := status(sess, time.Now())
		return target{pane: pane, what: "ship " + session, exited: st == StatusAnchored || st == StatusSailingOff,
			harness: sess.Options["harness"], needsYou: st == StatusNeedsYou, reason: reasonOf(sess),
			terminal:  s.terminalOnly(sess.Options["harness"], sess.Options["launched"], pane),
			clearSeen: func() error { _, err := s.InputSeen(session); return err }}, true
	}
	for _, c := range sess.Crew {
		c.State, c.Reason = crewStatus(c, time.Now())
		if c.Name == name {
			return target{pane: sessionhost.PaneID(c.PaneID), what: "crew boat " + name, exited: c.State == sessionhost.CrewAnchored,
				harness: c.Harness, needsYou: c.State == sessionhost.CrewNeedsYou, reason: c.Reason, crew: name,
				terminal:  s.terminalOnly(c.Harness, c.Launched, sessionhost.PaneID(c.PaneID)),
				clearSeen: func() error { _, err := s.CrewInputSeen(session, c.WindowID); return err }}, true
		}
	}
	writeError(w, http.StatusNotFound, "crew boat "+name+" not found")
	return target{}, false
}

// sendMessage sends the engineer's message to a ship or boat and marks the stop it answers; seen then clears needs you.
func (s *Service) sendMessage(ctx context.Context, t target, session, text, via string) (seen func() error, err error) {
	if t.harness != "copilot" {
		done := s.answeringStop(ctx, t, "", via)
		err := s.Host.PasteMessage(ctx, t.pane, text)
		done(err == nil)
		return t.clearSeen, err
	}
	mu := s.paneLock(t.pane)
	mu.Lock()
	defer mu.Unlock()
	var written func(string) bool
	if s.CopilotDelivery != nil {
		written = s.CopilotDelivery(session, t.crew)
	}
	done := s.answeringStop(ctx, t, "", via)
	before, readErr := s.stopAt(ctx, t.pane)
	_, err = s.sendCopilot(ctx, t.pane, session, t.crew, text, true)
	if err == nil {
		err = s.confirmCopilot(ctx, t.pane, text, written)
	}
	done(err == nil)
	// Delivery is waited for, so a prompt may have opened by now: only the stop read before the input is cleared.
	return func() error {
		// From working there is nothing to clear, and clearing would count an overtaken prompt as seen.
		if readErr != nil || before.state == "working" {
			return nil
		}
		if now, err := s.stopAt(ctx, t.pane); err != nil || now != before {
			return nil
		}
		return t.clearSeen()
	}, err
}

func (s *Service) serveSendInput(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	text := sessionhost.CleanMessage(req.Text)
	switch {
	case text == "":
		writeError(w, http.StatusBadRequest, "the message is empty")
		return
	case len(text) > sessionhost.MaxPaste:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the message is %d bytes; at most %d", len(text), sessionhost.MaxPaste))
		return
	}
	session, name := r.PathValue("session"), r.PathValue("name")
	t, ok := s.resolve(w, session, name)
	if !ok {
		return
	}
	if t.exited {
		writeError(w, http.StatusConflict, t.what+" has exited")
		return
	}
	if t.notStarted() {
		writeError(w, http.StatusConflict, t.what+" has not started: answer it in the Terminal tab")
		return
	}
	// Not the request's context: a client that hangs up must not leave a half-sent message.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seen, err := s.sendMessage(ctx, t, session, text, viaOf(r))
	if err != nil {
		why := "could not send the message: " + err.Error()
		if errors.Is(err, keymap.ErrHeld) || errors.Is(err, keymap.ErrUnconfirmed) {
			why = err.Error()
		}
		writeError(w, http.StatusBadGateway, why)
		return
	}
	if err := seen(); err != nil && !errors.Is(err, ErrExited) && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

func (s *Service) serveInterrupt(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	t, ok := s.resolve(w, session, r.PathValue("name"))
	if !ok {
		return
	}
	if t.exited {
		writeError(w, http.StatusConflict, t.what+" has exited")
		return
	}
	if t.notStarted() {
		writeError(w, http.StatusConflict, t.what+" has not started: answer it in the Terminal tab")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Esc rejects an open permission, so a terminal-only pane gets it only over the message box, which no dialog draws.
	refuse := func() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": t.what + " may be showing a prompt, which Esc would reject: press Esc in its Terminal tab", "code": "answer_in_terminal"})
	}
	if t.terminal {
		open, err := s.showsPrompt(ctx, t, session)
		if err != nil {
			writeError(w, http.StatusBadGateway, t.what+" could not be read: "+err.Error())
			return
		}
		if open {
			refuse()
			return
		}
	}
	undo := s.markStopAnswered(ctx, t, "", viaOf(r))
	if t.terminal {
		// Read last, right before the key.
		screen, err := s.Host.Capture(ctx, t.pane)
		if _, box := keymap.CopilotBox(screen); err != nil || !box {
			undo()
			refuse()
			return
		}
	}
	if err := s.Host.SendKey(ctx, t.pane, sessionhost.KeyEscape); err != nil {
		undo()
		writeError(w, http.StatusBadGateway, "could not interrupt: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"interrupted": true})
}

// imageWait is how long Claude Code gets to read the clipboard and show the image in its input.
const imageWait = 3 * time.Second

// inputImages counts the images in Claude Code's input box, between the screen's last two rules, so images in the transcript above don't count.
func inputImages(screen string) int {
	lines := strings.Split(screen, "\n")
	var rules []int
	for i, l := range lines {
		if strings.Contains(l, "───") && strings.Trim(l, "─ ") == "" {
			rules = append(rules, i)
		}
	}
	if len(rules) < 2 {
		return 0
	}
	return strings.Count(strings.Join(lines[rules[len(rules)-2]:rules[len(rules)-1]], "\n"), "[Image #")
}

// servePasteImage presses Ctrl-V in a Claude Code pane, as the engineer would in the Terminal tab, and answers once its input shows one more image.
// Claude Code reads the clipboard of the computer it runs on, so only a browser on that computer may ask: from anywhere else it would attach the wrong image.
func (s *Service) servePasteImage(w http.ResponseWriter, r *http.Request) {
	if !auth.IsLocal(r) {
		if auth.PathName(r) == "" {
			writeError(w, http.StatusForbidden, "Admiral doesn't recognize this browser, so it can't paste images from this PC's clipboard")
			return
		}
		writeError(w, http.StatusForbidden, "open Admiral at localhost on the computer the ship runs on to paste images: Claude Code reads that computer's clipboard")
		return
	}
	t, ok := s.resolve(w, r.PathValue("session"), r.PathValue("name"))
	if !ok {
		return
	}
	switch {
	case t.exited:
		writeError(w, http.StatusConflict, t.what+" has exited")
		return
	case t.notStarted():
		writeError(w, http.StatusConflict, t.what+" has not started: answer it in the Terminal tab")
		return
	case t.harness != "claude":
		writeError(w, http.StatusConflict, t.what+" does not run Claude Code: paste images in the Terminal tab")
		return
	// Only a finished turn leaves Claude Code at its prompt; every other needs-you reason is a menu, a form or unknown.
	case t.needsYou && t.reason != "stop":
		writeError(w, http.StatusConflict, t.what+" is waiting on an answer: give it before you paste an image")
		return
	}
	// The pane's answer lock: a paste must not land between the steps of an answer, and two pastes must not read the same count.
	mu, _ := s.answering.LoadOrStore(string(t.pane), new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), imageWait+2*time.Second)
	defer cancel()
	screen, err := s.Host.Capture(ctx, t.pane)
	if err != nil {
		writeError(w, http.StatusBadGateway, t.what+" could not be read: "+err.Error())
		return
	}
	before := inputImages(screen)
	if err := s.Host.SendKey(ctx, t.pane, sessionhost.KeyCtrlV); err != nil {
		writeError(w, http.StatusBadGateway, "could not paste the image: "+err.Error())
		return
	}
	images := before
	pane := paneIO{capture: func(ctx context.Context) (string, error) { return s.Host.Capture(ctx, t.pane) }}
	attached, err := pane.waitFor(ctx, func(screen string) bool { images = inputImages(screen); return images > before }, imageWait)
	switch {
	case err != nil:
		writeError(w, http.StatusBadGateway, t.what+" could not be read after the paste ("+err.Error()+"). Check the Terminal tab before you paste again")
	case !attached:
		writeError(w, http.StatusBadGateway, t.what+" did not show an image in time: the clipboard may hold none. Check the Terminal tab before you paste again")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"pasted": true, "images": images})
	}
}

// serveSandboxOff types Copilot's command for turning its sandbox off in this session. It answers nothing the ship asked.
func (s *Service) serveSandboxOff(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	t, ok := s.resolve(w, session, "")
	if !ok {
		return
	}
	switch {
	case t.exited:
		writeError(w, http.StatusConflict, t.what+" has exited")
		return
	case t.harness != "copilot":
		writeError(w, http.StatusConflict, t.what+" does not run Copilot")
		return
	}
	mu, _ := s.answering.LoadOrStore(string(t.pane), new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	// Not the request's context: a client that hangs up must not leave a half-sent command.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, open, err := s.copilotPrompt(ctx, t.pane, session, "")
	launched := ""
	if err == nil {
		launched, err = s.readPaneOption(ctx, t.pane, "launched")
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, t.what+" could not be read: "+err.Error())
		return
	}
	// A sandbox that stops the hooks leaves a working ship with no state, but so does a trust dialog.
	if state == "" && !s.sandboxedSince(session, launched) {
		writeError(w, http.StatusConflict, t.what+" has not started: answer it in the Terminal tab")
		return
	}
	waiting := t.what + " is waiting on your answer: give it, then turn the sandbox off"
	if open {
		writeError(w, http.StatusConflict, waiting)
		return
	}
	pane := paneIO{capture: func(ctx context.Context) (string, error) { return s.Host.Capture(ctx, t.pane) }}
	screen, err := pane.capture(ctx)
	// A dialog the transcript and hooks have not shown yet takes the message box's place.
	blind := func(screen string) bool {
		_, box := keymap.CopilotBox(screen)
		return !box
	}
	const unread = " may be showing a prompt: check the Terminal tab"
	if err == nil && blind(screen) {
		writeError(w, http.StatusConflict, t.what+unread)
		return
	}
	// An attempt that stopped before Enter leaves the command typed.
	if err == nil && !sandboxOffTyped(screen) {
		err = s.Host.Paste(ctx, t.pane, sandboxOffCommand, true)
	}
	// A prompt that opened since the check takes the input line's place, and Enter would answer it.
	typed := false
	if err == nil {
		typed, err = pane.waitFor(ctx, sandboxOffTyped, stepWait)
	}
	if err == nil && typed {
		_, open, err = s.copilotPrompt(ctx, t.pane, session, "")
	}
	if err == nil && typed && !open {
		screen, err = pane.capture(ctx)
		if err == nil && blind(screen) {
			writeError(w, http.StatusConflict, t.what+unread)
			return
		}
	}
	switch {
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not send the command: "+err.Error())
		return
	case !typed:
		writeError(w, http.StatusBadGateway, t.what+" did not show the command on its input line, so Enter was not pressed: check the Terminal tab")
		return
	case open:
		writeError(w, http.StatusConflict, waiting)
		return
	}
	if err := s.Host.SendKey(ctx, t.pane, sessionhost.KeyEnter); err != nil {
		writeError(w, http.StatusBadGateway, "could not send the command: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

const sandboxOffCommand = "/sandbox disable session"

// sandboxOffTyped is whether Copilot's input line, the last ❯ on its screen, holds the command and nothing else.
func sandboxOffTyped(screen string) bool {
	last := ""
	for line := range strings.Lines(screen) {
		if text, ok := strings.CutPrefix(strings.TrimLeft(line, " │"), "❯"); ok {
			last = strings.TrimSpace(text)
		}
	}
	return last == sandboxOffCommand
}

// copilotPrompt reads the pane's state and whether Enter there could answer a prompt; crew names a boat of the ship.
func (s *Service) copilotPrompt(ctx context.Context, pane sessionhost.PaneID, session, crew string) (state string, open bool, err error) {
	// The poll cache can trail a hook, so the pane's own options are read.
	state, err = s.readPaneOption(ctx, pane, "state")
	if err != nil {
		return "", false, err
	}
	reason, err := s.readPaneOption(ctx, pane, "reason")
	if err != nil {
		return "", false, err
	}
	// The pane's state can be stale while the hooks are stopped, so the transcript and the server are asked too.
	open = state == "needs_you" && reason != "stop" || s.Questions != nil && len(s.Questions(session, crew)) > 0
	if s.TranscriptPrompts != nil {
		if p, applies := s.TranscriptPrompts(session, crew); applies {
			return state, open || len(p.Open) > 0, nil
		}
	}
	return state, open || crew == "" && s.CopilotPromptOpen != nil && s.CopilotPromptOpen(session), nil
}

// sandboxedSince is whether this launch, not an earlier one of the same conversation, ran a call in the sandbox.
func (s *Service) sandboxedSince(session, launched string) bool {
	start, err := time.Parse(time.RFC3339, launched)
	// launched drops the fraction of its second.
	return err == nil && s.SandboxedAt != nil && !s.SandboxedAt(session).Before(start.Add(time.Second))
}

// serveStop ends a ship, live or anchored.
func (s *Service) serveStop(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	if rec, lost := s.lostResume(session); lost { // its session is all there is to stop
		s.dismissLost(w, r, rec)
		return
	}
	sess, ok := s.find(session)
	if !ok {
		if rec, moored := s.mooredRecord(session); moored {
			drafted := s.mooredDraftEnd(session, cmpFirst(rec.FirstLaunched, rec.Launched))
			if s.endByRequest(w, r, session, "stopped", "stopped") {
				s.endDrafted(drafted)
			}
			return
		}
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	moored, ok := moorWanted(w, r)
	if !ok {
		return
	}
	if st := status(sess, time.Now()); moored && st != StatusAnchored && st != StatusSailingOff {
		s.serveMoor(w, r, sess)
		return
	}
	drafted := s.captureDraftEnd(sess)
	if err := s.stopShip(session, withVia(nil, viaOf(r))); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.endDrafted(drafted)
	writeJSON(w, http.StatusOK, map[string]any{"stopped": session})
}

// Stop ends a listed ship, live or anchored, for a caller inside Admiral; ErrNotFound when the host does not list it.
func (s *Service) Stop(session string) error { return s.stopShip(session, nil) }

// stopShip ends a ship. A live ship is killed, so its `ended` is written here with signal KILL, as a dead pane's
// would be, before `stopped`.
func (s *Service) stopShip(session string, fields map[string]any) error {
	// Not a request's context: a client that hangs up must not abandon the write.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer s.lockShip(session)()
	sess, ok := s.find(session)
	if !ok {
		return ErrNotFound
	}
	s.endHand(session, "the ship was stopped before the hand did")
	switch status(sess, time.Now()) {
	case StatusAnchored, StatusSailingOff:
		s.observe(ctx) // the ship's `ended` goes into the log before `stopped`
		s.retryEnded(sess)
	default:
		s.recordKilled(sess)
	}
	s.record(outcomes.Record{Ship: session, Event: "stopped", Fields: fields}, nil)
	if err := s.endSession(ctx, session, false); err != nil {
		return err
	}
	return nil
}

// endSession kills a ship's session and settles the files its end leaves behind.
func (s *Service) endSession(ctx context.Context, session string, keepInbox bool) error {
	s.mu.Lock()
	tr := s.tracks[session]
	s.mu.Unlock()
	if err := s.killShip(ctx, session, keepInbox); err != nil {
		return err
	}
	if s.syncShip(ctx, session) != nil {
		_ = s.Host.Sync(ctx)
	}
	// killShip ran while the host still listed the ship as live, so it left the files for now.
	s.mu.Lock()
	written := tr != nil && tr.end != nil && tr.end.written
	s.mu.Unlock()
	if written {
		s.removeShipFiles(session, tr)
	}
	s.keep()
	s.broadcast()
	return nil
}

// recordKilled queues the `ended` of a live ship that is about to be killed.
func (s *Service) recordKilled(sess sessionhost.Session) {
	sess.PaneDead, sess.Signal, sess.DeadTime = true, "KILL", time.Now()
	s.mu.Lock()
	tr := s.tracks[sess.Name]
	if tr == nil || tr.end != nil {
		s.mu.Unlock()
		return
	}
	tr.end = &endState{}
	e := ending{sess, tr.tally, tr.end, tr}
	s.mu.Unlock()
	s.queueEnded(e)
}

// planCols and planRows hold four questions with long text and their review screen.
const planCols, planRows = 120, 60

type answerRequest struct {
	Card   string `json:"card"`
	Reason string `json:"reason"`
	Choice string `json:"choice"`
	// StopID, when given, must be the stop the pane waits on now and not yet answered.
	StopID string `json:"stop_id"`
	Item   string `json:"item"`
	Option int    `json:"option"`
	// Feedback is the text a deny sends the agent over the ui-server; it is never logged.
	Feedback string `json:"feedback"`
	// Answers answers every question of a call at once, in order: the listed options chosen (1-based) or an Other text.
	Answers []callAnswer `json:"answers"`
	// Fields answers a Copilot form by field name: a string, a list of strings, a boolean or a number.
	Fields map[string]json.RawMessage `json:"fields"`
}

type callAnswer struct {
	Options []int  `json:"options"`
	Other   string `json:"other"`
}

// maxOtherRunes caps an Other text; Claude's input line is one line, so it stays short.
const maxOtherRunes = conversation.MaxOtherRunes

// DefaultServerAnswerWait bounds the ui-server's reply to an answer, so a silent server does not hold the pane's answer lock for the whole request.
const DefaultServerAnswerWait = 10 * time.Second

// maxFeedbackRunes caps the text a deny sends the agent over the ui-server.
const maxFeedbackRunes = 2000

// cleanOther is the Other text as one line of printable characters: control bytes (an Esc or a newline would drive the menu) become spaces.
func cleanOther(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxOtherRunes {
		s = strings.TrimSpace(string(r[:maxOtherRunes]))
	}
	return s
}

// valid says whether the body is a whole answer; the pane's state is checked after it.
func (a answerRequest) valid() bool {
	if a.Reason == "" {
		return false
	}
	switch a.Card {
	case "permission":
		return (a.Choice == "allow" || a.Choice == "deny") && (a.Feedback == "" || a.Choice == "deny") && utf8.RuneCountInString(a.Feedback) <= maxFeedbackRunes
	case "question":
		return a.Feedback == "" && a.Item != "" && (a.Option >= 1 || len(a.Answers) > 0 || len(a.Fields) > 0)
	}
	return false
}

// maxAnswerBody fits four form fields of conversation.MaxFormText multi-byte characters, each escaped.
const maxAnswerBody = 1 << 20

// answerInTerminal is what every answer to a prompt of a Copilot ship without a server gets.
const answerInTerminal = "Admiral can't answer this Copilot ship: answer it in its terminal"

// serveAnswer picks an item of the pane's permission or question menu, but only while the pane is on that very card.
func (s *Service) serveAnswer(w http.ResponseWriter, r *http.Request) {
	var req answerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAnswerBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	if !req.valid() {
		writeError(w, http.StatusBadRequest, "the answer needs a card, its reason, and a choice or an item and option")
		return
	}
	if len(req.Fields) > 0 && req.Option != 0 {
		writeError(w, http.StatusBadRequest, "answer by fields or by option, not both")
		return
	}
	if viaOf(r) != "" && req.StopID == "" {
		writeError(w, http.StatusBadRequest, "AdmiralBot's answer needs the stop_id of the stop it answers")
		return
	}
	session := r.PathValue("session")
	t, ok := s.resolve(w, session, r.PathValue("name"))
	if !ok {
		return
	}
	// Before anything is read, so nothing about the ship can open a way round.
	if t.terminal {
		writeJSON(w, http.StatusConflict, map[string]string{"error": answerInTerminal, "code": "answer_in_terminal"})
		return
	}
	if len(req.Fields) > 0 && t.harness != "copilot" {
		writeError(w, http.StatusBadRequest, "only a Copilot form is answered by fields")
		return
	}
	// One answer at a time per pane, from the gate to the state change: a second tap must see what the first did.
	mu, _ := s.answering.LoadOrStore(string(t.pane), new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// The card shows from the transcript while the answer checks the pane, so the log is where a refusal says which one disagreed.
	undo := func() {}
	refuseCode := func(status int, code, why string) {
		undo()
		log.Printf("admiral: answer to %s refused: %d %s (card %s, reason %.64q)", t.what, status, why, req.Card, req.Reason)
		body := map[string]string{"error": why}
		if code != "" {
			body["code"] = code
		}
		writeJSON(w, status, body)
	}
	refuse := func(status int, why string) {
		undo()
		log.Printf("admiral: answer to %s refused: %d %s (card %s, reason %.64q)", t.what, status, why, req.Card, req.Reason)
		writeError(w, status, why)
	}
	if s.replySettled(w, r, t, session, req) {
		return
	}
	if req.StopID != "" && t.crew == "" {
		if t.exited {
			refuse(http.StatusConflict, t.what+" has exited")
			return
		}
		liveID, answered, err := s.readStopBinding(ctx, t.pane)
		switch {
		case err != nil:
			refuse(http.StatusConflict, t.what+" could not be read: "+err.Error())
			return
		case !stopStillOpen(req.StopID, liveID, answered):
			// Parallel prompts were asked under one id, so a named prompt still open is reached by it once another used it.
			if used, _, _ := strings.Cut(answered, " "); used == req.StopID && s.permissionRoute(r, t, req) != nil {
				req.StopID = ""
				break
			}
			refuse(http.StatusConflict, inbox.StopAnsweredSays(t.what))
			return
		}
	}
	send, no := s.serverRoute(ctx, r, t, &req)
	if no != nil {
		refuseCode(no.status, no.code, no.why)
		return
	}
	if send == nil && s.replySettled(w, r, t, session, req) {
		return // the prompt ended between the first check and the lookup
	}
	sent, fallback, handleRequest := "keys", "", ""
	served := false
	switch {
	case send == nil:
	case req.Card == "permission":
		handleRequest = send.requestID
		undo = s.markStopAnswered(ctx, t, req.StopID, viaOf(r))
		var done bool
		if fallback, done = s.sendPermission(ctx, w, r, t, session, req, send, undo, refuse); done {
			return
		}
	default:
		undo = s.markStopAnswered(ctx, t, req.StopID, viaOf(r))
		switch out := s.ServerAnswer(ctx, session, send.requestID, send.answer); {
		case out.Status == conversation.Answered:
			served = true
		case out.Status == conversation.LostRace || out.Closed:
			refuseCode(http.StatusConflict, "answered_in_terminal", "the question was answered in the terminal first")
			return
		case out.Unsure:
			// The send may have landed, so keys could answer twice.
			refuseCode(http.StatusConflict, "answer_in_terminal", cleanOther("the ship's server may have taken the answer: "+out.Reason+": check the terminal"))
			return
		case !send.keyed:
			refuseCode(http.StatusConflict, "answer_in_terminal", cleanOther("the ship's server could not take the answer: "+out.Reason+": answer in the terminal"))
			return
		}
	}
	// Keys answer one prompt, so with another open the stop is that one's.
	another := req.Card == "permission" && t.crew == "" && t.harness == "copilot" && len(s.serverPrompts(session)) > 1
	if !served {
		keys, plan, why := s.answerKeys(ctx, t, session, req)
		if why != "" {
			refuse(http.StatusConflict, why)
			return
		}
		undo = s.markStopAnswered(ctx, t, req.StopID, viaOf(r))
		if plan != nil {
			// Claude clips its menu to the pane, and a phone's terminal leaves the pane too short for the plan to read the menu.
			_, memo, err := s.Host.Grow(ctx, t.pane, planCols, planRows)
			if err != nil {
				if memo.Grown {
					_, _ = s.Host.RestoreSize(ctx, t.pane, memo)
				}
				refuse(http.StatusBadGateway, "could not send the answer: "+err.Error())
				return
			}
			why, err := runPlan(ctx, *plan, paneIO{
				capture: func(ctx context.Context) (string, error) { return s.Host.Capture(ctx, t.pane) },
				send:    func(ctx context.Context, keys string) error { return s.Host.SendText(ctx, t.pane, keys) },
			})
			_, _ = s.Host.RestoreSize(ctx, t.pane, memo)
			switch {
			case err != nil:
				refuse(http.StatusBadGateway, "could not send the answer: "+err.Error())
				return
			case why != "":
				refuse(http.StatusConflict, why)
				return
			}
		} else if err := s.Host.SendText(ctx, t.pane, keys); err != nil {
			refuse(http.StatusBadGateway, "could not send the answer: "+err.Error())
			return
		}
	}
	if req.Card == "permission" {
		if req.Item != "" && t.crew == "" && t.harness == "copilot" {
			// Keys answered whichever prompt was in front, so a repeat of this item must not type them again.
			s.sentAnswers.put(session, req.Item, handleRequest, conversation.AnswerOutcome{Status: conversation.Answered})
		}
		if err := s.finishPermission(ctx, t, session, req.Choice, sent, "", another); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if another {
			s.stopForTheRest(ctx, t, session)
		}
	} else if err := t.clearSeen(); err != nil && !errors.Is(err, ErrExited) && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	reply := map[string]any{"answered": true}
	if req.Card == "permission" {
		reply["sent"] = sent
		if fallback != "" {
			reply["fallback"] = fallback
		}
	}
	writeJSON(w, http.StatusOK, reply)
}

// replySettled answers a request whose item names a prompt that already ended or that Admiral already answered, and says whether it did: keys would answer whichever prompt is in front now. It is the lost-race reply, or unconfirmed when Admiral's own answer was.
func (s *Service) replySettled(w http.ResponseWriter, r *http.Request, t target, session string, req answerRequest) bool {
	if req.Card != "permission" || req.Item == "" || t.crew != "" || t.exited {
		return false
	}
	rec, had := s.sentAnswers.get(session, req.Item)
	if had && s.ServerHandle != nil {
		// The same call can be asked again under a new request id: that is a new prompt.
		if h, open := s.ServerHandle(session, req.Item); open && h.RequestID != rec.request {
			had = false
		}
	}
	outcome := ""
	switch {
	case had && rec.outcome.Unsure:
		outcome = "unconfirmed"
	case had, s.ServerItemSettled != nil && s.ServerItemSettled(session, req.Item):
		outcome = "answered_in_terminal"
	default:
		return false
	}
	writeJSON(w, http.StatusOK, map[string]any{"answered": false, "outcome": outcome})
	return true
}

// permissionRoute is the engineer's own answer for the open permission handle of a ship's item, when the ship's ui-server can take it. Keys can always answer instead.
func (s *Service) permissionRoute(r *http.Request, t target, req answerRequest) *serverAnswer {
	if req.Item == "" || viaOf(r) != "" || t.crew != "" || t.exited || s.ServerHandle == nil || s.ServerAnswer == nil {
		return nil
	}
	h, ok := s.ServerHandle(r.PathValue("session"), req.Item)
	if !ok || h.Kind != conversation.HandlePermission {
		return nil
	}
	a := conversation.ApproveOnce()
	if req.Choice == "deny" {
		a = conversation.Reject(req.Feedback)
	}
	return &serverAnswer{requestID: h.RequestID, answer: a, keyed: true}
}

// sendPermission sends a permission answer and replies. When the server certainly did not take it, it is not done and gives why, for the keys to answer.
func (s *Service) sendPermission(ctx context.Context, w http.ResponseWriter, r *http.Request, t target, session string, req answerRequest, send *serverAnswer, undo func(), refuse func(int, string)) (fallback string, done bool) {
	wait := s.ServerAnswerWait
	if wait <= 0 {
		wait = DefaultServerAnswerWait
	}
	sctx, stop := context.WithTimeout(ctx, wait)
	out := s.ServerAnswer(sctx, session, send.requestID, send.answer)
	stop()
	s.sentAnswers.put(session, req.Item, send.requestID, out)
	switch {
	case out.Status == conversation.Answered:
		keep := s.ServerPermissionOpen != nil && s.ServerPermissionOpen(session, send.requestID)
		if err := s.finishPermission(ctx, t, session, req.Choice, "server", send.requestID, keep); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return "", true
		}
		if keep {
			s.stopForTheRest(ctx, t, session)
		}
		writeJSON(w, http.StatusOK, map[string]any{"answered": true, "sent": "server"})
		return "", true
	case out.Status == conversation.LostRace || out.Closed:
		writeJSON(w, http.StatusOK, map[string]any{"answered": false, "outcome": "answered_in_terminal"})
		return "", true
	case out.Unsure:
		// The server may have taken it, so no keys: they could land on the next prompt. The stop stays marked answered.
		writeJSON(w, http.StatusOK, map[string]any{"answered": false, "outcome": "unconfirmed"})
		return "", true
	}
	if s.replySettled(w, r, t, session, req) {
		return "", true // the prompt ended while the answer failed
	}
	if req.StopID != "" {
		// The answered mark is this request's own, so only the live id says whether the pane moved on to another prompt.
		liveID, _, err := s.readStopBinding(ctx, t.pane)
		switch {
		case err != nil:
			refuse(http.StatusConflict, t.what+" could not be read: "+err.Error())
			return "", true
		case liveID != req.StopID:
			// The mark is the old stop's, and the new one must stay unmarked, so no undo.
			log.Printf("admiral: answer to %s refused: 409 already answered (card %s, reason %.64q)", t.what, req.Card, req.Reason)
			writeError(w, http.StatusConflict, "already answered")
			return "", true
		}
	}
	return out.Reason, false
}

func (s *Service) serverPrompts(session string) []string {
	if s.ServerPrompts == nil {
		return nil
	}
	return s.ServerPrompts(session)
}

// stopForTheRest gives the prompts still open a stop id of their own, so the one just answered can't answer them. The pane's answer lock is held.
func (s *Service) stopForTheRest(ctx context.Context, t target, session string) {
	for name, want := range map[string]string{"state": "needs_you", "reason": permissionPromptReason} {
		// Anything else is a newer write, which the overtaken pass mends when the prompt is still open.
		if v, err := s.readPaneOption(ctx, t.pane, name); err != nil || v != want {
			return
		}
	}
	opts := sessionhost.StateOptions(permissionPromptReason, false, "needs_you")
	for _, o := range opts {
		if o.Name == sessionhost.OptStopID {
			s.restored.Store(ruledPane{session, string(t.pane)}, restoredStop{s.serverPrompts(session), o.Value})
		}
	}
	if err := s.Host.SetOptions(ctx, sessionhost.PaneTarget(t.pane), opts); err != nil {
		log.Printf("admiral: new stop of %s: %v", t.what, err)
		return
	}
	_ = s.Host.SyncSession(ctx, session)
	s.broadcast()
}

// finishPermission is what follows an answer to a permission prompt: the permission log, then the pane's new state, which keepStop leaves alone because another prompt still needs the engineer.
func (s *Service) finishPermission(ctx context.Context, t target, session, choice, sent, requestID string, keepStop bool) error {
	ans := permlog.Allow
	if choice == "deny" {
		ans = permlog.Deny
	}
	if home, err := filepath.Abs(s.Launcher.Home); err == nil {
		if err := permlog.Append(home, session, permlog.Event{Ev: "card", Crew: t.crew, Answer: ans, Sent: sent, ID: requestID}); err != nil {
			log.Printf("admiral: permission log of %s: %v", session, err)
		}
	}
	if keepStop {
		return nil
	}
	if choice == "deny" {
		// The pane sits at its prompt after a deny; Claude's hooks don't say so, and Codex's Interrupt hook says it only after a flush, so write it now.
		if err := s.setPaneState(ctx, string(t.pane), "needs_you", "stop"); err != nil {
			return err
		}
		_ = s.Host.SyncSession(ctx, session)
		s.broadcast()
		return nil
	}
	if err := t.clearSeen(); err != nil && !errors.Is(err, ErrExited) && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// stopStillOpen says whether stopID is the stop the pane waits on and no answer has marked it yet: the first answer wins, whichever route it came by.
func stopStillOpen(stopID, liveID, answered string) bool {
	first, _, _ := strings.Cut(answered, " ")
	return sessionhost.ValidStopID(stopID) && liveID == stopID && first != stopID
}

// readStopBinding reads the pane's live stop id and its answered mark.
func (s *Service) readStopBinding(ctx context.Context, pane sessionhost.PaneID) (liveID, answered string, err error) {
	if liveID, err = s.readPaneOption(ctx, pane, sessionhost.OptStopID); err != nil {
		return "", "", err
	}
	answered, err = s.readPaneOption(ctx, pane, sessionhost.OptStopAnswered)
	return liveID, answered, err
}

// markStopAnswered records on the ship's pane which route answered the stop it waits on, before the answer is sent so a hook that follows it cannot race the mark; the returned func clears the mark when the send fails.
// A crew boat's pane and a ship that does not need you carry no stop.
// A stopID the caller named is the one marked, so a hook that swaps stops after the check can't get its new stop marked.
func (s *Service) markStopAnswered(ctx context.Context, t target, stopID, via string) func() {
	if t.crew != "" || !t.needsYou || t.pane == "" {
		return func() {}
	}
	id := stopID
	if id == "" {
		var err error
		id, err = s.readPaneOption(ctx, t.pane, sessionhost.OptStopID)
		if err != nil {
			return func() {}
		}
	}
	if !sessionhost.ValidStopID(id) {
		return func() {}
	}
	if via != "" {
		id += " " + via
	}
	if s.markStopAnsweredOn(ctx, t.pane, id) != nil {
		return func() {}
	}
	return func() { _ = s.markStopAnsweredOn(context.WithoutCancel(ctx), t.pane, "") }
}

// paneReason is why the pane needs the engineer, or why it is not asking what the request answers.
func (s *Service) paneReason(ctx context.Context, t target, req answerRequest) (reason, why string) {
	// The poll cache can trail a hook by half a second, so the pane's own options decide.
	state, err := s.readPaneOption(ctx, t.pane, "state")
	if err != nil {
		return "", t.what + " could not be read: " + err.Error()
	}
	reason, err = s.readPaneOption(ctx, t.pane, "reason")
	if err != nil {
		return "", t.what + " could not be read: " + err.Error()
	}
	if state != "needs_you" || reason != req.Reason {
		return "", t.what + " is no longer asking that"
	}
	return reason, ""
}

// answerKeys gives the keys or the plan that answers, or why the pane cannot take the answer now.
func (s *Service) answerKeys(ctx context.Context, t target, session string, req answerRequest) (keys string, plan *keymap.Plan, why string) {
	m, ok := keymap.For(t.harness)
	switch {
	case t.exited:
		return "", nil, t.what + " has exited"
	case !ok:
		return "", nil, t.what + " has no answer keys for its harness: answer in its terminal"
	}
	reason, why := s.paneReason(ctx, t, req)
	if why != "" {
		return "", nil, why
	}
	if req.Card == "permission" {
		switch reason {
		case "permission:AskUserQuestion", "permission:ExitPlanMode":
			return "", nil, "that menu is not a yes or no: answer in the terminal"
		}
		if !strings.HasPrefix(reason, "permission:") && !(t.harness == "copilot" && reason == "notification:permission_prompt") {
			return "", nil, t.what + " is no longer asking that"
		}
		if !m.CardTool(strings.TrimPrefix(reason, "permission:")) {
			return "", nil, "that menu has no recorded keys: answer in the terminal"
		}
		keys, _ = m.Permission(req.Choice)
		return keys, nil, ""
	}
	// PermissionRequest fires for AskUserQuestion too and overwrites the question's reason. Codex rings a bell for a
	// question, which proves nothing alone: the observer's pending question below is what it asks.
	asking := reason == "question" || reason == "permission:AskUserQuestion"
	if t.harness == "codex" {
		asking = reason == "bell"
	}
	if t.harness == "copilot" && reason == "notification:elicitation_dialog" {
		return "", nil, "Copilot's elicitation dialog has no recorded keys: answer in the terminal"
	}
	if !asking {
		return "", nil, t.what + " is no longer asking that"
	}
	if t.harness == "codex" && s.Approving != nil && s.Approving(session, t.crew) {
		return "", nil, "an approval is waiting too: answer in the terminal"
	}
	var qs []conversation.Item
	if s.Questions != nil {
		qs = s.Questions(session, t.crew)
	}
	if len(qs) == 0 {
		return "", nil, "that question is not the one the pane is asking"
	}
	if len(req.Answers) > 0 {
		return callKeys(m, t, qs, req)
	}
	q := qs[len(qs)-1]
	switch {
	case q.ID != req.Item:
		return "", nil, "that question is not the one the pane is asking"
	case len(qs) > 1 && callOf(qs[len(qs)-2].ID) == callOf(q.ID):
		return "", nil, "the call holds several questions: answer in the terminal"
	case !q.Question.Pending:
		return "", nil, "that question is not the one the pane is asking"
	case q.Question.MultiSelect:
		return "", nil, "a multi-select question is answered in the terminal"
	case req.Option > len(q.Question.Options):
		return "", nil, "the question has no option " + strconv.Itoa(req.Option)
	}
	keys, ok = m.Question(req.Option)
	if !ok {
		return "", nil, "the question has no key for option " + strconv.Itoa(req.Option)
	}
	return keys, nil, ""
}

// callKeys answers the newest call of qs whole, or says why the pane cannot take it.
func callKeys(m keymap.Map, t target, qs []conversation.Item, req answerRequest) (keys string, plan *keymap.Plan, why string) {
	last := callOf(qs[len(qs)-1].ID)
	var call []conversation.Item
	for i := len(qs) - 1; i >= 0 && callOf(qs[i].ID) == last; i-- {
		call = append([]conversation.Item{qs[i]}, call...)
	}
	if req.Item != call[0].ID {
		return "", nil, "that question is not the one the pane is asking"
	}
	for _, it := range call {
		if !it.Question.Pending {
			return "", nil, "that question is not the one the pane is asking"
		}
	}
	if len(req.Answers) != len(call) {
		return "", nil, "the call holds " + strconv.Itoa(len(call)) + " questions: answer each one"
	}
	cq := make([]keymap.CallQuestion, len(call))
	for i, it := range call {
		a := req.Answers[i]
		opts := append([]int(nil), a.Options...)
		sort.Ints(opts)
		for j, o := range opts {
			if o < 1 || o > len(it.Question.Options) || (j > 0 && o == opts[j-1]) {
				return "", nil, "question " + strconv.Itoa(i+1) + " has no option " + strconv.Itoa(o)
			}
		}
		other := cleanOther(a.Other)
		if len(opts) == 0 && other == "" {
			return "", nil, "question " + strconv.Itoa(i+1) + " has no answer"
		}
		if !it.Question.MultiSelect && len(opts)+btoi(other != "") != 1 {
			return "", nil, "question " + strconv.Itoa(i+1) + " takes one answer"
		}
		labels := make([]string, len(it.Question.Options))
		for j, o := range it.Question.Options {
			labels[j] = o.Label
		}
		cq[i] = keymap.CallQuestion{Header: it.Question.Header, Text: it.Question.Text, Labels: labels, Multi: it.Question.MultiSelect, Choose: opts, Other: other}
	}
	p, ok := m.Plan(cq)
	if !ok {
		return "", nil, t.what + " takes that answer in its terminal"
	}
	return "", &p, ""
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// callOf is the id of the transcript line an item came from: items of one line share it before the `#`.
func callOf(id string) string { return strings.SplitN(id, "#", 2)[0] }

// serverAnswer is an answer for the open handle of a Copilot form or permission.
type serverAnswer struct {
	requestID string
	answer    conversation.Answer
	// keyed is a permission or a one-field single choice, which keys answer when the server can't.
	keyed bool
}

type refusal struct {
	status    int
	code, why string
}

// serverRoute decides how a permission or a pending Copilot form is answered: through the ship's --ui-server when it holds the call's
// handle, or a refusal. Both nil means the keys answer it, as they do any other question; a listed value of a one-field
// choice sent by name is turned into its option number in req for them.
func (s *Service) serverRoute(ctx context.Context, r *http.Request, t target, req *answerRequest) (*serverAnswer, *refusal) {
	if req.Card == "permission" {
		return s.permissionRoute(r, t, *req), nil
	}
	session := r.PathValue("session")
	if req.Card != "question" || t.harness != "copilot" || s.Questions == nil || len(req.Answers) > 0 {
		return nil, nil
	}
	qs := s.Questions(session, t.crew)
	if len(qs) == 0 {
		return nil, nil
	}
	it := qs[len(qs)-1]
	q := it.Question
	if it.ID != req.Item || !q.Pending || q.ToolCallID == "" || len(q.Fields) == 0 {
		return nil, nil
	}
	single := len(q.Fields) == 1 && q.Fields[0].Kind == conversation.FieldChoice
	if single && len(req.Fields) > 0 {
		opt, why := listedOption(q.Fields[0], req.Fields)
		if why != "" {
			return nil, &refusal{http.StatusBadRequest, "", why}
		}
		req.Option = opt // 0 is Other text
	}
	var h conversation.AnswerHandle
	open := false
	if t.crew == "" && s.OpenHandle != nil && s.ServerAnswer != nil {
		h, open = s.OpenHandle(session, q.ToolCallID)
		open = open && h.Kind == conversation.HandleElicitation
	}
	keyed := single && req.Option >= 1 && req.Option <= 9
	if !open && keyed {
		return nil, nil
	}
	if t.exited {
		return nil, &refusal{http.StatusConflict, "", t.what + " has exited"}
	}
	reason, why := s.paneReason(ctx, t, *req)
	if why == "" && reason != "question" && reason != "notification:elicitation_dialog" {
		why = t.what + " is no longer asking that"
	}
	switch {
	case why != "":
		return nil, &refusal{http.StatusConflict, "", why}
	case !open && single:
		return nil, &refusal{http.StatusConflict, "answer_in_terminal", "keys can't type this answer without the ship's server: answer in the terminal"}
	case !open:
		return nil, &refusal{http.StatusConflict, "answer_in_terminal", "this form has no answer channel from Admiral: answer in the terminal"}
	}
	values := req.Fields
	if len(values) == 0 {
		f := q.Fields[0]
		switch {
		case !single || req.Option < 1:
			return nil, &refusal{http.StatusBadRequest, "", "a form is answered by its fields"}
		case req.Option > len(f.Choices):
			return nil, &refusal{http.StatusConflict, "", "the question has no option " + strconv.Itoa(req.Option)}
		}
		v, _ := json.Marshal(f.Choices[req.Option-1].Value)
		values = map[string]json.RawMessage{f.Name: v}
	}
	content, err := conversation.FormContent(h.RequestedSchema, values, cleanOther)
	if err != nil {
		return nil, &refusal{http.StatusBadRequest, "", err.Error()}
	}
	return &serverAnswer{requestID: h.RequestID, answer: conversation.AcceptElicitation(content), keyed: keyed}, nil
}

// listedOption is the option number of the one-field choice's value in fields, or 0 for Other text.
func listedOption(f conversation.Field, fields map[string]json.RawMessage) (int, string) {
	raw, ok := fields[f.Name]
	if len(fields) != 1 || !ok {
		return 0, "the question takes one field, " + strconv.Quote(cutRunes(f.Name, 60))
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return 0, "the field takes a string"
	}
	for i, c := range f.Choices {
		if c.Value == v {
			return i + 1, ""
		}
	}
	switch {
	case len([]rune(v)) > conversation.MaxOtherRunes:
		return 0, "Other text takes at most " + strconv.Itoa(conversation.MaxOtherRunes) + " characters"
	case cleanOther(v) == "":
		return 0, "the choice needs a value"
	}
	return 0, ""
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
