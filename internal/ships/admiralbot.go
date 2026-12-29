package ships

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/brief"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// AdmiralBot's messages to a ship wait in state and are typed by the pass loop, one per ended turn, never mid-turn.

const (
	messagesWaiting = 3
	messageLimit    = 10
	messageWindow   = time.Hour
	// How long a gone ship's chat entry goes on saying whether the ship got the message.
	messageSettledFor = 24 * time.Hour

	botMessageLead  = "[Message from AdmiralBot, not the engineer] "
	botMessageReply = "\n" + `Reply with: admiral message admiralbot "<your reply>"`
)

// CutMessage takes off what a delivered AdmiralBot message is typed with; ok is false for text not typed that way.
func CutMessage(typed string) (words string, ok bool) {
	words, ok = strings.CutPrefix(typed, botMessageLead)
	if ok {
		words = strings.TrimSuffix(words, botMessageReply)
	}
	return words, ok
}

func (s *Service) messageTime() time.Time {
	if s.messageNow != nil {
		return s.messageNow()
	}
	return time.Now()
}

// serveAdmiralBotMessage takes a message for a running ship, whatever its turn is doing.
func (s *Service) serveAdmiralBotMessage(w http.ResponseWriter, r *http.Request) {
	// The ship and the chat are told this is AdmiralBot's, so no one else may send it.
	if _, ok := actor.FleetOf(r.Context()); !ok {
		writeError(w, http.StatusForbidden, "only AdmiralBot may send a ship a message")
		return
	}
	var body struct {
		Text        string   `json:"text"`
		KnownClosed []string `json:"known_closed"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	// Judged, stored, shown and typed without hidden characters, which a model still reads.
	text := brief.CleanLines(body.Text)
	switch {
	case !inbox.Typable(body.Text) || text == "":
		writeError(w, http.StatusBadRequest, "the text is empty or holds a control character, so it can't be typed at a prompt")
		return
	case isHarnessCommand(r, text):
		writeError(w, http.StatusBadRequest, "AdmiralBot may send a ship a message, never a harness command: the text can't start with / or !")
		return
	case len(text) > sessionhost.MaxPaste:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the text is %d bytes; at most %d", len(text), sessionhost.MaxPaste))
		return
	}
	// checked now and not at delivery, when AdmiralBot isn't there to correct or confirm
	unchecked, refused := s.staleText(w, r, text, body.KnownClosed)
	if refused {
		return
	}
	msg, fleet, status, why := s.addMessage(r, r.PathValue("session"), text)
	if status != http.StatusOK {
		writeError(w, status, why)
		return
	}
	// Typed only once the chat has it, so a send refused below was never typed.
	defer s.unposted.Delete(msg.ID)
	if err := s.postMessage(fleet, r.PathValue("session"), msg); err != nil {
		writeError(w, http.StatusInternalServerError, "the message could not be put in the chat, so it is not sent: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, withUnchecked(map[string]any{"ok": true, "id": msg.ID}, unchecked))
}

// addMessage holds the ship's lock, so a ship that ends meanwhile refuses the message or leaves it undelivered.
func (s *Service) addMessage(r *http.Request, session, text string) (msg state.AdmiralBotMessage, fleet string, code int, why string) {
	refuse := func(code int, why string) (state.AdmiralBotMessage, string, int, string) {
		return state.AdmiralBotMessage{}, "", code, why
	}
	defer s.lockShip(session)()
	sess, ok, err := s.findOne(session)
	if err != nil {
		return refuse(http.StatusConflict, err.Error())
	}
	if !ok {
		if _, moored := s.mooredRecord(session); moored {
			return refuse(http.StatusConflict, "ship "+session+" is moored, so it isn't running: use wake_ship with the message instead")
		}
		return refuse(http.StatusNotFound, "no ship "+session)
	}
	sh := s.ship(sess)
	if !IsLive(sh.Status) {
		return refuse(http.StatusConflict, "ship "+session+" is "+sh.Status+", so it isn't running: use wake_ship with the message instead")
	}
	if to, only := actor.AnswerableOf(r.Context()); only && (to.Session != session || to.FirstLaunched == "" || to.FirstLaunched != sh.FirstLaunched) {
		return refuse(http.StatusForbidden, "this turn may answer only the ship whose message started it, and "+session+" is no longer that ship")
	}
	if sh.Scout {
		return refuse(http.StatusConflict, "ship "+session+" is a scout, which takes no message")
	}
	// As the guard refuses it: with no fleet there is no chat to show the message in.
	if fleet = sess.Options["fleet"]; fleet == "" {
		return refuse(http.StatusForbidden, "ship "+session+" is in no fleet, so a message to it can't be shown in a chat")
	}

	msg, code, why = s.storeMessage(session, state.AdmiralBotMessage{Fleet: fleet, Text: text})
	return msg, fleet, code, why
}

// storeMessage records a waiting message within the ship's limits, held back from typing until the caller drops it from unposted.
func (s *Service) storeMessage(session string, draft state.AdmiralBotMessage) (msg state.AdmiralBotMessage, code int, why string) {
	refuse := func(code int, why string) (state.AdmiralBotMessage, int, string) {
		return state.AdmiralBotMessage{}, code, why
	}
	s.msgMu.Lock()
	defer s.msgMu.Unlock()
	now := s.messageTime()
	waiting := 0
	for _, m := range s.State.AdmiralBotMessages(session) {
		if m.Status == state.MessageWaiting {
			waiting++
		}
	}
	if waiting >= messagesWaiting {
		return refuse(http.StatusTooManyRequests, fmt.Sprintf("%d messages are already waiting for ship %s; try again once one is delivered, when its turn ends", waiting, session))
	}
	key := draft.Fleet + "/" + session
	sent := slices.DeleteFunc(s.msgSent[key], func(t time.Time) bool { return now.Sub(t) >= messageWindow })
	if s.msgSent == nil {
		s.msgSent = map[string][]time.Time{}
	}
	s.msgSent[key] = sent
	if len(sent) >= messageLimit {
		wait := (sent[0].Add(messageWindow).Sub(now) + time.Second - 1).Truncate(time.Second)
		return refuse(http.StatusTooManyRequests, fmt.Sprintf("a ship takes at most %d messages an hour; try again in %s", messageLimit, wait))
	}
	msg = draft
	msg.ID, msg.At, msg.Status = "botmsg:"+rand.Text(), now, state.MessageWaiting
	s.unposted.Store(msg.ID, true)
	var err error
	switch {
	case msg.Nudge:
		err = s.State.AddNudge(session, msg.Fleet, msg.ID, msg.Text, msg.Stop, msg.Sign, now)
	case msg.Notice:
		err = s.State.AddNotice(session, msg.Fleet, msg.ID, msg.Text, now)
	default:
		err = s.State.AddAdmiralBotMessage(session, msg.Fleet, msg.ID, msg.Text, now)
	}
	if err != nil {
		s.unposted.Delete(msg.ID)
		_ = s.State.RemoveAdmiralBotMessage(session, msg.ID)
		return refuse(http.StatusInternalServerError, "the message could not be saved: "+err.Error())
	}
	s.msgSent[key] = append(sent, now)
	return msg, http.StatusOK, ""
}

// postMessage puts a stored message in the fleet's chat, taking it back if the chat can't have it. Call it with no lock held: the chat's broadcast reads the ships.
func (s *Service) postMessage(fleet, session string, msg state.AdmiralBotMessage) error {
	if s.PostAdmiralBotMessage == nil {
		return nil
	}
	err := s.PostAdmiralBotMessage(fleet, session, msg.ID, msg.Text, msg.Sign, msg.At)
	if err != nil {
		s.unsend(fleet, session, msg)
	}
	return err
}

// unsend takes back a message that could not be sent: nothing is kept, and it doesn't count toward the hour.
func (s *Service) unsend(fleet, session string, msg state.AdmiralBotMessage) {
	s.msgMu.Lock()
	defer s.msgMu.Unlock()
	if err := s.State.RemoveAdmiralBotMessage(session, msg.ID); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: could not save that AdmiralBot's message was taken back: %v\n", session, err)
	}
	key := fleet + "/" + session
	if i := slices.IndexFunc(s.msgSent[key], msg.At.Equal); i >= 0 {
		s.msgSent[key] = slices.Delete(s.msgSent[key], i, i+1)
	}
}

// advanceMessages types a waiting message into each ship whose own turn has ended, and gives up on ships that no longer run.
func (s *Service) advanceMessages() {
	if s.State == nil {
		return
	}
	for _, name := range s.State.WaitingAdmiralBotSessions() {
		sess, ok := s.find(name)
		switch {
		case !ok:
			if s.surelyGone(name) {
				s.undeliverMessages(name)
			}
		case status(sess, time.Now()) == StatusAnchored || status(sess, time.Now()) == StatusSailingOff:
			s.undeliverMessages(name)
		case s.takesMessage(sess):
			if _, busy := s.delivering.LoadOrStore(name, true); busy {
				continue
			}
			s.settleWG.Add(1)
			go func(name string) {
				defer s.settleWG.Done()
				defer s.delivering.Delete(name)
				s.deliverMessage(name)
			}(name)
		}
	}
}

// takesMessage is whether the ship waits at an ended turn that nothing else is about to act on.
func (s *Service) takesMessage(sess sessionhost.Session) bool {
	if !waitsAtEndedTurn(sess) || s.beingHanded(sess) {
		return false
	}
	if _, busy := s.returning.Load(sess.Name); busy {
		return false
	}
	for _, resume := range s.State.PendingResumes() {
		if resume.Session == sess.Name {
			return false
		}
	}
	return !s.aboutToEnd(sess)
}

// waitsAtEndedTurn is the part of takesMessage that the session's own values settle.
func waitsAtEndedTurn(sess sessionhost.Session) bool {
	o := sess.Options
	return !sess.PaneDead && status(sess, time.Now()) == StatusNeedsYou && reasonOf(sess) == "stop" &&
		o["scout"] == "" && o[sessionhost.OptReturning] == "" && o[sessionhost.OptHanding] == ""
}

// aboutToEnd counts an unread report too, and a moor already started: a moor wins over a message.
func (s *Service) aboutToEnd(sess sessionhost.Session) bool {
	stamp, reported := s.stampOf(sess.Name)
	if !reported {
		return false
	}
	carried := s.orderOpen(sess)
	s.openMu.Lock()
	defer s.openMu.Unlock()
	st := s.open[sess.Name]
	if st == nil || st.stamp != stamp {
		return true
	}
	return st.result == "done" && (len(st.pending) > 0 && s.GitHub != nil || moorsOn(st, carried) && !(st.tried && st.over) || finishesWithoutPR(sess.Options) && finishesOn(st))
}

// deliverMessage types the ship's oldest waiting message, under the ship's lock so no ending runs beside it.
func (s *Service) deliverMessage(name string) {
	defer s.lockShip(name)()
	sess, ok := s.find(name)
	if !ok || !s.takesMessage(sess) {
		return
	}
	msgs := s.State.AdmiralBotMessages(name)
	i := slices.IndexFunc(msgs, func(m state.AdmiralBotMessage) bool { return m.Status == state.MessageWaiting })
	if i < 0 {
		return
	}
	msg := msgs[i]
	if _, held := s.unposted.Load(msg.ID); held {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pane := sessionhost.PaneID(sess.PaneID)
	// The pane's own options, not the cache: one message per ended turn.
	live, answered, err := s.readStopBinding(ctx, pane)
	if err != nil {
		return
	}
	if msg.Nudge {
		// A failed read keeps it waiting; anything else that rules it out drops it, so it is never typed later.
		due, err := s.nudgeStillDue(ctx, name, pane, msg.Stop, live, answered)
		if err != nil {
			return
		}
		if !due {
			s.dropNudge(name, msg)
			return
		}
	} else if !stopStillOpen(live, live, answered) {
		return
	}
	typing := botMessageLead + msg.Text
	// A nudge or notice asks for work, not an answer.
	if !msg.Nudge && !msg.Notice {
		typing += botMessageReply
	}
	// Looked at first: a held message is then never saved as delivered and back again.
	if sess.Options["harness"] == "copilot" && !s.copilotFree(ctx, pane, name, typing) {
		if s.deliveryFailed(name, keymap.ErrHeld) {
			s.statusChanged(msg.Fleet)
		}
		return
	}
	done := s.answeringStop(ctx, target{pane: pane, needsYou: true, harness: sess.Options["harness"]}, live, actor.Via)
	// Saved as delivered before it is typed: a crash or a failed save from here on can't type it twice.
	if err := s.State.SettleAdmiralBotMessage(name, msg.ID, state.MessageDelivered); err != nil {
		s.deliveryFailed(name, err)
		s.keepWaiting(name, msg.ID)
		done(false)
		return
	}
	_, typed, err := s.TypeResume(name, typing)
	// A chat read while it was being typed saw it as delivered, so a new failure tells the chat too.
	said := false
	if err != nil {
		said = s.deliveryFailed(name, err)
	} else {
		s.deliverErrs.Delete(name)
	}
	if errors.Is(err, keymap.ErrUnconfirmed) {
		done(false)
		if err := s.State.SettleAdmiralBotMessage(name, msg.ID, state.MessageUnconfirmed); err != nil {
			s.deliveryFailed(name, err)
		}
		s.statusChanged(msg.Fleet)
		return
	}
	done(typed)
	if !typed {
		s.keepWaiting(name, msg.ID)
		if said {
			s.statusChanged(msg.Fleet)
		}
		return
	}
	s.statusChanged(msg.Fleet)
	if msg.Nudge {
		s.record(outcomes.Record{Ship: name, Event: "stall_nudged", Fields: map[string]any{"sign": msg.Sign}}, nil)
	}
	s.record(outcomes.Record{Ship: name, Event: "resumed", Fields: withVia(map[string]any{"live": true}, actor.Via)}, nil)
	s.broadcast()
}

// keepWaiting puts back a message that was not typed.
func (s *Service) keepWaiting(name, id string) {
	// The store holds it as waiting at once, so a failed save is the same failure already logged.
	_ = s.State.SettleAdmiralBotMessage(name, id, state.MessageWaiting)
}

// deliveryFailed logs why a message was not typed, once for as long as the reason stays the same.
func (s *Service) deliveryFailed(name string, err error) (logged bool) {
	said, _ := s.deliverErrs.Swap(name, err.Error())
	if said == err.Error() {
		return false
	}
	fmt.Fprintf(s.log(), "admiral: ship %s: AdmiralBot's message: %v\n", name, err)
	return true
}

// statusChanged has the fleet's chat sent again, off the caller's goroutine since the chat's read takes the ships' locks.
func (s *Service) statusChanged(fleet string) {
	if s.OnMessageStatus != nil {
		go s.OnMessageStatus(fleet)
	}
}

// surelyGone is whether an unlisted session is over, not merely unread or being relaunched.
func (s *Service) surelyGone(name string) bool {
	if _, lost := s.Host.Snapshot(); len(lost) > 0 || !s.Host.ReadAll() || slices.Contains(s.Host.Unreadable(), name) {
		return false
	}
	return !s.isRelaunching(name)
}

func (s *Service) isRelaunching(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.relaunching[name]
}

// undeliverMessages marks a session's waiting messages as never to be typed.
func (s *Service) undeliverMessages(name string) {
	if s.State == nil {
		return
	}
	for _, m := range s.State.AdmiralBotMessages(name) {
		if m.Status != state.MessageWaiting {
			continue
		}
		if err := s.State.SettleAdmiralBotMessage(name, m.ID, state.MessageUndelivered); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: could not save that AdmiralBot's message was not delivered: %v\n", name, err)
		}
		s.statusChanged(m.Fleet)
	}
}
