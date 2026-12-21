package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Chat questions are read the way a ship's inbox directory is, and the inbox lists the waiting ones.

const maxQuestions = 20

const questionEvery = 100 * time.Millisecond

type Question struct {
	Item   inbox.Item
	Answer json.RawMessage
}

func (q Question) MarshalJSON() ([]byte, error) {
	b, err := q.Item.MarshalJSON()
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m["answer"] = json.RawMessage("null")
	if len(q.Answer) > 0 {
		m["answer"] = q.Answer
	}
	return json.Marshal(m)
}

// None of the directories may be a link.
func (s *fleetChat) openQuestions() (*os.Root, error) {
	root, err := os.OpenRoot(s.Home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	chat, err := subDir(root, "chat")
	if err != nil {
		return nil, err
	}
	defer chat.Close()
	dir, err := subDir(chat, s.key)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return subDir(dir, "questions")
}

func subDir(root *os.Root, name string) (*os.Root, error) {
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", name)
	}
	return root.OpenRoot(name)
}

type fileKey struct {
	mod  time.Time
	size int64
}

// An invalid question file has no item, and is not read again until it changes.
type cachedQuestion struct {
	key  fileKey
	item *inbox.Item
}

type cachedAnswer struct {
	key    fileKey
	exists bool
	answer json.RawMessage
}

// Ids start with a time, so names are read newest first until maxQuestions valid ones are
// found. A file that fails is skipped and never hides another. The caller holds cmu.
func (s *fleetChat) scanQuestions() []Question {
	out := []Question{}
	dir, err := s.openQuestions()
	if err != nil {
		s.qItems, s.qAnswers = nil, nil
		return out
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return out
	}
	names, _ := f.Readdirnames(-1)
	f.Close()
	var ids []string
	here := map[string]bool{}
	for _, n := range names {
		here[n] = true
		if id, ok := strings.CutSuffix(n, ".json"); ok && inbox.ValidID(id) {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	if s.qItems == nil {
		s.qItems, s.qAnswers = map[string]cachedQuestion{}, map[string]cachedAnswer{}
	}
	for n := range s.qItems {
		if !here[n+".json"] {
			delete(s.qItems, n)
		}
	}
	for n := range s.qAnswers {
		if !here[inbox.AnswerName(n)] {
			delete(s.qAnswers, n)
		}
	}
	// Proposals sort above time ids, so they are capped on their own and never crowd out AdmiralBot's questions;
	// answered questions are capped apart from unanswered ones, which the cap on asking keeps within maxQuestions.
	var asked, answered, proposed int
	var over []string // answered questions the listing leaves out, which expiry still owes a sweep
	for _, id := range ids {
		n := &asked
		switch {
		case isProposal(id):
			n = &proposed
		case here[inbox.AnswerName(id)]:
			n = &answered
		}
		if *n == maxQuestions {
			if n == &answered {
				over = append(over, id)
			}
			continue
		}
		it := s.questionItem(dir, id)
		if it == nil {
			continue
		}
		*n++
		out = append(out, Question{Item: *it, Answer: s.answerOf(dir, id)})
	}
	s.qOver = over
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Item, out[j].Item
		if !a.Created.Equal(b.Created) {
			return a.Created.Before(b.Created)
		}
		return a.ID < b.ID
	})
	return out
}

func (s *fleetChat) questionItem(dir *os.Root, id string) *inbox.Item {
	fi, err := dir.Lstat(id + ".json")
	if err != nil {
		return nil
	}
	key := fileKey{fi.ModTime(), fi.Size()}
	if c, ok := s.qItems[id]; ok && c.key == key {
		return c.item
	}
	c := cachedQuestion{key: key}
	if it, err := inbox.ReadItem(dir, s.name(), id); err == nil && it.Kind == inbox.KindQuestion {
		c.item = &it
	}
	s.qItems[id] = c
	return c.item
}

func (s *fleetChat) answerOf(dir *os.Root, id string) json.RawMessage {
	fi, err := dir.Lstat(inbox.AnswerName(id))
	if err != nil {
		delete(s.qAnswers, id)
		return nil
	}
	key := fileKey{fi.ModTime(), fi.Size()}
	if c, ok := s.qAnswers[id]; ok && c.key == key {
		return c.answer
	}
	c := cachedAnswer{key: key, exists: true, answer: readAnswer(dir, id)}
	s.qAnswers[id] = c
	return c.answer
}

// answerFile is all of an answer file that reaches a browser.
type answerFile struct {
	Version  int                             `json:"version"`
	ID       string                          `json:"id"`
	Kind     string                          `json:"kind"`
	Answered string                          `json:"answered,omitempty"`
	Answers  map[string]inbox.QuestionAnswer `json:"answers"`
	Note     string                          `json:"note,omitempty"`
}

// readAnswer refuses a link, a file that is not regular, one over 1 MiB, or choices that are
// not a label or a list of labels.
func readAnswer(dir *os.Root, id string) json.RawMessage {
	name := inbox.AnswerName(id)
	fi, err := dir.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := fsguard.OpenNoFollowIn(dir, name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, inbox.MaxItem+1))
	if err != nil || len(b) > inbox.MaxItem {
		return nil
	}
	var a answerFile
	if json.Unmarshal(b, &a) != nil || a.Answers == nil {
		return nil
	}
	for _, q := range a.Answers {
		var one string
		var many []string
		c := strings.TrimSpace(string(q.Choice))
		if c != "" && c != "null" && json.Unmarshal(q.Choice, &one) != nil && json.Unmarshal(q.Choice, &many) != nil {
			return nil
		}
	}
	out, err := json.Marshal(a)
	if err != nil {
		return nil
	}
	return out
}

// The directory is read under cmu, not under mu. A fresh read also removes the questions that have expired.
func (s *fleetChat) questions(fresh bool) []Question {
	qs, scanned := s.cachedQuestions(fresh)
	if scanned && s.expire(qs) {
		qs, _ = s.cachedQuestions(true)
	}
	return qs
}

func (s *fleetChat) cachedQuestions(fresh bool) ([]Question, bool) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	scanned := fresh || s.qs == nil || time.Since(s.qAt) >= questionEvery
	if scanned {
		s.qs, s.qAt = s.scanQuestions(), time.Now()
	}
	return append([]Question{}, s.qs...), scanned
}

// questionLife is how long a question stays, counted from when it was asked or, once answered, from its answer.
const questionLife = 7 * 24 * time.Hour

// expire removes the questions past their life and reports whether it removed any. A campaign proposal is the runner's.
func (s *fleetChat) expire(qs []Question) bool {
	now := s.now()
	var gone []string
	for _, q := range qs {
		if isProposal(q.Item.ID) {
			continue
		}
		from := q.Item.Created
		if len(q.Answer) > 0 {
			var a answerFile
			if json.Unmarshal(q.Answer, &a) == nil {
				if at, err := time.Parse(time.RFC3339, a.Answered); err == nil {
					from = at
				}
			}
		}
		if !now.Before(from.Add(questionLife)) {
			gone = append(gone, q.Item.ID)
		}
	}
	s.cmu.Lock()
	over := s.qOver
	s.cmu.Unlock()
	s.qmu.Lock()
	dir, err := s.openQuestions()
	if err != nil {
		s.qmu.Unlock()
		return false
	}
	for _, id := range over {
		var a answerFile
		if json.Unmarshal(readAnswer(dir, id), &a) != nil {
			continue
		}
		if at, err := time.Parse(time.RFC3339, a.Answered); err == nil && !now.Before(at.Add(questionLife)) {
			gone = append(gone, id)
		}
	}
	if len(gone) == 0 {
		dir.Close()
		s.qmu.Unlock()
		return false
	}
	{
		s.record(Snapshot{Questions: qs})
		for _, id := range gone {
			s.dropQuestionFiles(dir, id)
		}
		dir.Close()
	}
	s.qmu.Unlock()
	return true
}

// dropQuestionFiles removes a question and its answer, first logging an answer the engineer gave so the chat's card keeps it. The caller holds qmu.
func (s *fleetChat) dropQuestionFiles(dir *os.Root, id string) {
	if labels := answerLabels(readAnswer(dir, id)); labels != "" {
		_, e := s.history().Append(s.key, chatlog.Entry{ID: answeredPrefix + id, Kind: chatlog.KindAnswer, Text: labels})
		s.noteLogErr(e)
	}
	_ = dir.Remove(id + ".json")
	_ = dir.Remove(inbox.AnswerName(id))
}

// proposalPrefix marks a question Admiral itself asks about a campaign child: the runner owns it, so it
// stays out of the Inbox, out of what a reset waits on, and survives a new chat.
const proposalPrefix = "campaign-"

func isProposal(id string) bool { return strings.HasPrefix(id, proposalPrefix) }

// unanswered is whether any of AdmiralBot's own questions is still open; a proposal is the runner's.
func unanswered(qs []Question) bool {
	for _, q := range qs {
		if len(q.Answer) == 0 && !isProposal(q.Item.ID) {
			return true
		}
	}
	return false
}

// callWaiting is whether an ask_question call is waiting on a question that is still unanswered: only such a question
// holds the chat as waiting, and an asynchronous one waits in the Inbox without holding anything.
func (s *fleetChat) callWaiting(qs []Question) bool {
	if !unanswered(qs) {
		return false
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for _, q := range qs {
		if len(q.Answer) == 0 && !isProposal(q.Item.ID) && s.waiters[q.Item.ID] > 0 {
			return true
		}
	}
	return false
}

// waitOn registers a call that is waiting on the question until the returned func runs. The generation lets a call
// tell that an Interrupt or New chat has forgotten it since.
func (s *fleetChat) waitOn(id string) (release func(), gen uint64) {
	s.wmu.Lock()
	if s.waiters == nil {
		s.waiters = map[string]int{}
	}
	s.waiters[id]++
	gen = s.wgen
	s.wmu.Unlock()
	return func() {
		s.wmu.Lock()
		defer s.wmu.Unlock()
		if s.wgen != gen {
			return
		}
		if s.waiters[id] > 1 {
			s.waiters[id]--
		} else {
			delete(s.waiters, id)
		}
	}, gen
}

// dropWaiters forgets every waiting call: the turn that asked is over, so a caller still polling holds nothing.
func (s *fleetChat) dropWaiters() {
	s.wmu.Lock()
	s.waiters = nil
	s.wgen++
	s.wmu.Unlock()
}

// WithdrawQuestions ends what a new chat session for the fleet leaves behind, as it starts: the answered questions go
// and the unanswered ones stay in the Inbox. It then renders the brief the session's SessionStart will read.
func (s *Service) WithdrawQuestions(key string) {
	fc := s.chat(key)
	fc.withdrawAndRender(fc.harness())
}

// withdrawAndRender renders the brief for a session of the harness that will read it.
func (s *fleetChat) withdrawAndRender(harness string) {
	s.withdraw()
	if harness == "claude" {
		s.renderBrief(s.tickInputs())
	}
}

func (s *fleetChat) withdraw() {
	s.dropWaiters()
	s.qmu.Lock()
	// A second pass after the first: a question answered while the listing was being removed goes too.
	s.removeAnswered()
	s.removeAnswered()
	s.qmu.Unlock()
	s.cmu.Lock()
	s.qs, s.qAt = nil, time.Time{}
	s.cmu.Unlock()
	s.questionsChanged()
}

// removeAnswered removes every answered question, as the old chat's cards. An unanswered one is the engineer's to answer or dismiss.
func (s *fleetChat) removeAnswered() {
	dir, err := s.openQuestions()
	if err != nil {
		return
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return
	}
	names, _ := f.Readdirnames(-1)
	f.Close()
	here := map[string]bool{}
	for _, n := range names {
		here[n] = true
	}
	for _, n := range names {
		id, ok := strings.CutSuffix(n, ".json")
		if !ok || !inbox.ValidID(strings.TrimSuffix(id, ".answer")) {
			continue
		}
		if base, isAnswer := strings.CutSuffix(id, ".answer"); isAnswer {
			_ = dir.Remove(n)
			_ = dir.Remove(base + ".json")
		} else if here[inbox.AnswerName(id)] {
			_ = dir.Remove(n)
		}
	}
}

// RemoveQuestion dismisses a chat question from the Inbox: it is removed and AdmiralBot is sent no turn.
func (s *Service) RemoveQuestion(session, id string) error {
	key, ok := sessionhost.ChatFleetOfSession(session)
	if !ok || !inbox.ValidID(id) {
		return inbox.ErrNotFound
	}
	fc, err := s.chatFor(key)
	switch {
	case err == nil:
	case err.Status == http.StatusNotFound:
		return inbox.ErrNotFound
	default:
		return &inbox.RefusedError{Msg: err.Msg}
	}
	fc.qmu.Lock()
	dir, derr := fc.openQuestions()
	if derr != nil {
		fc.qmu.Unlock()
		return inbox.ErrNotFound
	}
	_, serr := dir.Lstat(id + ".json")
	if serr == nil && !isProposal(id) {
		fc.dropQuestionFiles(dir, id)
	} else {
		serr = inbox.ErrNotFound
	}
	dir.Close()
	fc.qmu.Unlock()
	if serr != nil {
		return inbox.ErrNotFound
	}
	fc.questions(true)
	fc.broadcast()
	return nil
}

// WaitingQuestions are the unanswered questions of every fleet whose chat is on, as inbox items.
func (s *Service) WaitingQuestions() []inbox.Item {
	cfg := s.Config()
	var out []inbox.Item
	for _, fc := range s.onFleets() {
		f, _ := cfg.Fleet(fc.key)
		for _, q := range fc.questions(false) {
			if len(q.Answer) > 0 || isProposal(q.Item.ID) {
				continue
			}
			it := q.Item
			it.Name, it.Fleet, it.FleetName, it.FleetColor = "AdmiralBot", fc.key, f.Name, f.Color
			out = append(out, it)
		}
	}
	return out
}

// AnswerQuestion is the one way a chat question is answered, from the chat or from the Inbox. A
// session that is not a configured fleet's chat has no such question, and a fleet whose chat is
// off is refused as the chat's own route refuses it.
func (s *Service) AnswerQuestion(session, id string, req inbox.QuestionRequest) error {
	key, ok := sessionhost.ChatFleetOfSession(session)
	if !ok {
		return inbox.ErrNotFound
	}
	fc, err := s.chatFor(key)
	switch {
	case err == nil:
		return fc.answer(id, req)
	case err.Status == http.StatusNotFound:
		return inbox.ErrNotFound
	default:
		return &inbox.RefusedError{Msg: err.Msg}
	}
}

// answer writes no outcome record: the chat is not a ship. A question AdmiralBot asked queues an Answer turn, under qmu so
// a waiting call that reads the answer finds the turn already queued and can drop it.
func (s *fleetChat) answer(id string, req inbox.QuestionRequest) error {
	s.qmu.Lock()
	err := func() error {
		dir, err := s.openQuestions()
		if err != nil {
			return inbox.ErrNotFound
		}
		defer dir.Close()
		var asked inbox.Item
		err = inbox.WriteAnswerFile(dir, s.name(), id, inbox.KindQuestion, func(it inbox.Item) (any, error) {
			asked = it
			return inbox.BuildQuestionAnswer(it, req)
		})
		if err != nil || isProposal(id) {
			return err
		}
		if raw := readAnswer(dir, id); raw != nil {
			if qerr := s.queueAnswerTurn(asked, raw); qerr != nil {
				log.Printf("admiral: chat %s: answer turn for %s: %v", s.key, id, qerr)
			}
		}
		return nil
	}()
	s.qmu.Unlock()
	if err == nil {
		s.questions(true)
		s.broadcast()
	}
	return err
}

func (s *fleetChat) serveAnswer(w http.ResponseWriter, r *http.Request) {
	var req inbox.QuestionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	err := s.answer(r.PathValue("id"), req)
	var bad *inbox.InvalidError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"answered": true})
	case errors.Is(err, inbox.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such chat question")
	case errors.Is(err, inbox.ErrAnswered):
		writeError(w, http.StatusConflict, "the chat question is already answered")
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, bad.Msg)
	default:
		writeError(w, http.StatusInternalServerError, "could not write the answer: "+err.Error())
	}
}
