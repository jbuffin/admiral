package chat

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/needcard"
	"github.com/jbuffin/admiral/internal/ships"
)

// maxFarStop caps the reason and stop id another station sends.
const maxFarStop = 300

// shipAt names a ship by the station that runs it, empty for this one.
type shipAt struct{ station, session string }

// stopPass posts a card for each ship's stop that has none, then settles the open ones whose stop has ended.
func (s *Service) stopPass(crossed []CrossedStation) {
	if s.Ships == nil {
		return
	}
	res := s.cardResolver()
	byShip := map[shipAt]ships.Ship{}
	for _, sh := range s.Ships() {
		byShip[shipAt{"", sh.Session}] = sh
		if sh.OwnerFleet(s.StationID) == sh.Fleet {
			s.postStop(res, "", sh, true)
		}
	}
	whole := map[string]bool{} // every paired station, and whether its list is whole
	for _, st := range crossed {
		whole[st.ID] = st.Whole
		if !st.Whole {
			continue
		}
		for _, far := range st.Ships {
			fleet, ok := s.farFleet(far)
			if !ok {
				continue
			}
			sh := cleanFarShip(far, fleet)
			sh.Reason = farText(sh.Reason, maxFarStop)
			byShip[shipAt{st.ID, sh.Session}] = sh
			// A rewritten stop id never matches the station's own, and a rewritten reason can't be answered.
			if id := needcard.StopIdentity(sh); id == farText(id, maxFarStop) {
				s.postStop(res, st.ID, sh, sh.Reason == far.Reason)
			}
		}
	}
	for _, id := range s.needs().openStopIDs() {
		s.settleStop(id, byShip, whole)
	}
}

// postStop posts the card of the ship's current stop unless it has one.
func (s *Service) postStop(res needcard.Resolver, station string, sh ships.Ship, answerable bool) {
	n := s.needs()
	kind, identity := needcard.StopKind(sh.Reason), needcard.StopIdentity(sh)
	id, _ := res.ForShip(sh)
	if id == "" {
		return
	}
	if station != "" {
		id = needcard.CrossedStopCardID(station, sh.Session, identity)
	}
	if _, ok := n.get(id); ok {
		return
	}
	answerable = answerable && kind != needcard.StopNotStarted && needcard.StopAnswerable(sh)
	card := map[string]any{"ship": sh.Session, "item": identity, "item_kind": kind, "answerable": answerable, "state": NeedOpen}
	if station != "" {
		card["station"] = station
	}
	if kind == needcard.StopPermission && strings.HasPrefix(sh.Reason, "permission:") {
		card["tool"] = strings.TrimPrefix(sh.Reason, "permission:")
	}
	raw, err := json.Marshal(card)
	if err != nil {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, sh.StopSince)
	if err != nil {
		at = time.Now()
	}
	// As for an Inbox card: reserved before the append, saved after it.
	if !n.reserve(id, needRec{Fleet: sh.Fleet, Session: sh.Session, Station: station, Item: identity, Created: needcard.Created(at), Kind: kind, Reason: sh.Reason, Answerable: answerable, State: NeedOpen}) {
		return
	}
	if _, err := s.history().Append(sh.Fleet, chatlog.Entry{ID: id, Kind: chatlog.KindNeedCard, Text: stopTitle(sh, kind), At: at, Card: raw}); err != nil {
		log.Printf("admiral: stop card for %s: %v", sh.Session, err)
		n.release(id)
		return
	}
	n.commit()
}

// stationName is what the paired station calls itself, or its id.
func (s *Service) stationName(id string) string {
	if s.CrossedStations != nil {
		for _, st := range s.CrossedStations() {
			if st.ID == id && st.Name != "" {
				return farText(st.Name, maxFarName)
			}
		}
	}
	return id
}

func stopTitle(sh ships.Ship, kind string) string {
	name := sh.Name
	if name == "" {
		name = sh.Session
	}
	switch kind {
	case needcard.StopPermission:
		return name + " asks to run a tool"
	case needcard.StopTurn:
		return name + " finished its turn"
	}
	return name + " has not started"
}

func (n *needStore) openStopIDs() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var ids []string
	for id, r := range n.recs {
		if r.State == NeedOpen && needcard.StopKinds[r.Kind] {
			ids = append(ids, id)
		}
	}
	return ids
}

// settleStop ends an open stop card whose ship no longer waits on that stop: answered through a ships route, settled in the terminal, or moved on.
// A card the chat's own route is answering stays open: that route settles it.
// So does one whose station is paired and has not listed everything; an unpaired station's ships are gone.
func (s *Service) settleStop(id string, byShip map[shipAt]ships.Ship, whole map[string]bool) {
	n := s.needs()
	r, ok := n.get(id)
	if !ok || r.State != NeedOpen || n.tapping(r) {
		return
	}
	if all, paired := whole[r.Station]; paired && !all {
		return
	}
	sh, listed := byShip[shipAt{r.Station, r.Session}]
	switch {
	case listed && (sh.Status == ships.StatusNeedsYou || sh.Status == ships.StatusStandingBy) && needcard.StopIdentity(sh) == r.Item && sh.Reason == r.Reason:
		// The stop still stands: a mark with no end to the stop (an Escape at an idle prompt) answers nothing.
	case listed && sh.StopAnswered != nil && sh.StopAnswered.StopID == r.Item:
		if sh.StopAnswered.Via == "admiralbot" {
			n.settle(id, NeedAnswered, AnsweredAdmiralBot)
		} else {
			n.settle(id, NeedAnswered, AnsweredInbox)
		}
	case !listed || !ships.IsLive(sh.Status):
		n.settle(id, NeedMovedOn, "")
	default:
		n.settle(id, NeedSettledTerminal, "")
	}
}

// refuseThirdStation refuses a crossed card's answer from a station that is not the ship's: relaying it would let
// that station answer a ship it did not reach itself.
func (s *Service) refuseThirdStation(w http.ResponseWriter, r *http.Request, rec needRec) bool {
	if rec.Station == "" || s.StationOf == nil {
		return false
	}
	if from := s.StationOf(r); from == "" || from == rec.Station {
		return false
	}
	writeError(w, http.StatusForbidden, "answer this on the ship's own station or on this one")
	return true
}

func (s *Service) serveStopCardAnswer(w http.ResponseWriter, r *http.Request, n *needStore, cardID string, rec needRec) {
	if s.refuseThirdStation(w, r, rec) {
		return
	}
	var req struct {
		Choice string `json:"choice"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not a valid JSON object: "+err.Error())
		return
	}
	if rec.State != NeedOpen {
		writeError(w, http.StatusConflict, "item "+rec.Item+" is already answered")
		return
	}
	switch {
	case rec.Kind == needcard.StopNotStarted:
		writeError(w, http.StatusBadRequest, "that ship has not started: answer it in its Terminal tab")
		return
	case !rec.Answerable:
		writeError(w, http.StatusBadRequest, "that prompt is answered in the terminal")
		return
	case rec.Kind == needcard.StopPermission && (req.Text != "" || req.Choice != "allow" && req.Choice != "deny"):
		writeError(w, http.StatusBadRequest, "a permission card takes a choice of allow or deny")
		return
	case rec.Kind == needcard.StopTurn && (req.Choice != "" || strings.TrimSpace(req.Text) == ""):
		writeError(w, http.StatusBadRequest, "a finished turn takes the text of its next prompt")
		return
	case rec.Station == "" && s.AnswerStop == nil, rec.Station != "" && s.AnswerCrossedStop == nil:
		writeError(w, http.StatusInternalServerError, "ships cannot be answered here")
		return
	}
	// A pass that ran during the tap left the card alone, so one more runs once it is over.
	defer s.ShipsChanged()
	n.setTapping(rec, true)
	defer n.setTapping(rec, false)
	answer := ships.StopAnswer{StopID: rec.Item, Reason: rec.Reason, Choice: req.Choice, Text: req.Text}
	var err error
	if rec.Station == "" {
		err = s.AnswerStop(r.Context(), rec.Session, answer)
	} else {
		// A browser that goes away must not cut short an answer already on its way.
		err = s.AnswerCrossedStop(context.WithoutCancel(r.Context()), rec.Station, rec.Session, answer)
	}
	var refused *ships.StopRefused
	switch {
	case err == nil:
		n.settle(cardID, NeedAnswered, AnsweredChat)
		writeJSON(w, http.StatusOK, map[string]string{"answered": rec.Item})
	case errors.Is(err, ships.ErrStopMoved), errors.Is(err, ships.ErrNotFound):
		writeError(w, http.StatusConflict, "item "+rec.Item+" is already answered")
	case errors.As(err, &refused):
		writeError(w, http.StatusBadRequest, refused.Msg)
	case errors.Is(err, keymap.ErrHeld), errors.Is(err, keymap.ErrUnconfirmed):
		writeError(w, http.StatusBadGateway, err.Error())
	case rec.Station != "":
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
