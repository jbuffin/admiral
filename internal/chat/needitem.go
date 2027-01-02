package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/needcard"
)

// ErrItemAnswered is the other station saying a crossed ship's item already has its answer.
var ErrItemAnswered = errors.New("the item is already answered")

const (
	// maxFarItem is the most a station's own Inbox reads of an item.
	maxFarItem  = 1 << 20
	maxFarBody  = 64 << 10
	maxFarLabel = 1 << 10
	// cutMarker ends a proposal cut for the card, so that the cut text is never sent back as the engineer's edit.
	cutMarker = "\n[cut: edit this in the Inbox]"
)

var farItemKinds = map[string]bool{inbox.KindQuestion: true, inbox.KindReview: true, inbox.KindFindings: true}

type itemAt struct{ station, session, item, created string }

// farItem is an item as a station lists it, or false for one no station's own Inbox would show.
func farItem(raw json.RawMessage) (inbox.Item, bool) {
	var key struct {
		Session string `json:"session"`
		ID      string `json:"id"`
	}
	if len(raw) > maxFarItem || json.Unmarshal(raw, &key) != nil || !inbox.ValidID(key.ID) {
		return inbox.Item{}, false
	}
	it, err := inbox.ParseItem(raw, key.Session, key.ID)
	return it, err == nil
}

// crossedItemPass posts a card for each question, review and findings item of a crossed ship that has none, then
// settles the open ones whose station no longer lists the item.
func (s *Service) crossedItemPass(crossed []CrossedStation) {
	// The launching station never stands back from its own cards.
	res := needcard.Resolver{Configured: s.cardResolver().Configured}
	listed, whole := map[itemAt]bool{}, map[string]bool{}
	for _, st := range crossed {
		whole[st.ID] = st.ItemsWhole
		if !st.ItemsWhole {
			continue
		}
		fleets := map[string]string{}
		for _, sh := range st.Ships {
			if fleet, ok := s.farFleet(sh); ok && st.Whole {
				fleets[sh.Session] = fleet
			}
		}
		for _, raw := range st.Items {
			it, ok := farItem(raw)
			if !ok {
				continue
			}
			created := needcard.Created(it.Created)
			listed[itemAt{st.ID, it.Session, it.ID, created}] = true
			fleet, ours := fleets[it.Session]
			if !ours || !farItemKinds[it.Kind] {
				continue
			}
			it.Fleet = fleet
			if id, _ := res.ForItem(it); id == "" {
				continue
			}
			body, ok := needcard.Body(it)
			if !ok || !cleanFarBody(body) {
				continue
			}
			body["station"] = st.ID
			s.postItem(needcard.CrossedItemCardID(st.ID, it.Session, it.ID, created),
				needRec{Fleet: fleet, Session: it.Session, Station: st.ID, Item: it.ID, Kind: it.Kind, Created: created, Sig: needSig(it.Field(it.Kind)), State: NeedOpen},
				farText(title(it), maxFarTitle), it.Created, body)
		}
	}
	n := s.needs()
	for _, r := range n.openCrossedItems() {
		all, paired := whole[r.rec.Station]
		if paired && (!all || listed[itemAt{r.rec.Station, r.rec.Session, r.rec.Item, r.rec.Created}]) || n.tapping(r.rec) {
			continue
		}
		n.settle(r.id, NeedMovedOn, "")
	}
}

type openCard struct {
	id  string
	rec needRec
}

func (n *needStore) openCrossedItems() []openCard {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []openCard
	for id, r := range n.recs {
		if r.State == NeedOpen && r.Station != "" && !needcard.StopKinds[r.Kind] {
			out = append(out, openCard{id, *r})
		}
	}
	return out
}

// cleanFarBody cleans and caps another station's text in a card body, leaving the ids and labels an answer names
// whole. It is false for a body that can't be cleaned.
func cleanFarBody(body map[string]any) bool {
	raw, err := json.Marshal(body)
	if err != nil {
		return false
	}
	var tree map[string]any
	if json.Unmarshal(raw, &tree) != nil {
		return false
	}
	for k, v := range tree {
		// The card's own keys name the ship and item, by which it is answered.
		if k != "ship" && k != "item" {
			body[k] = cleanFarValue(k, v)
		}
	}
	if url, ok := body["pr_url"].(string); ok && !safeFarLink(url) {
		body["pr_url"] = ""
	}
	return true
}

func cleanFarValue(key string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = cleanFarValue(k, x)
		}
	case []any:
		for i, x := range v {
			v[i] = cleanFarValue(key, x)
		}
	case string:
		switch key {
		case "id":
			return v
		case "label", "recommended":
			return shownLabel(v)
		}
		v = stripShipText(v)
		if len(v) > maxFarBody {
			return cut(v, maxFarBody) + cutMarker
		}
		return v
	}
	return v
}

// crossedItem is the card's item as its station lists it now. It writes the refusal when there is none.
func (s *Service) crossedItem(w http.ResponseWriter, rec needRec) (inbox.Item, bool) {
	if s.CrossedStations != nil {
		for _, st := range s.CrossedStations() {
			if st.ID != rec.Station || !st.ItemsWhole {
				continue
			}
			for _, raw := range st.Items {
				if it, ok := farItem(raw); ok && it.Session == rec.Session && it.ID == rec.Item && rec.sameItem(it) {
					return it, true
				}
			}
			writeError(w, http.StatusConflict, "item "+rec.Item+" is already answered")
			return inbox.Item{}, false
		}
	}
	writeError(w, http.StatusBadGateway, s.stationName(rec.Station)+" is offline or has not listed its items")
	return inbox.Item{}, false
}

// shownLabel is an option's label as a crossed card shows it.
func shownLabel(s string) string { return cut(stripShipText(s), maxFarLabel) }

// rawLabels gives each chosen option back the label the ship's station knows it by. It is false when the card showed
// two options alike, so the choice names neither.
func rawLabels(it inbox.Item, req inbox.QuestionRequest) bool {
	var q struct {
		Questions []needcard.Question `json:"questions"`
	}
	if json.Unmarshal(it.Field(inbox.KindQuestion), &q) != nil {
		return true
	}
	known := true
	for _, question := range q.Questions {
		a, ok := req.Answers[question.ID]
		if !ok || string(a.Choice) == "null" {
			continue
		}
		raw := func(shown string) string {
			var named []string
			for _, o := range question.Options {
				if (o.Label == shown || shownLabel(o.Label) == shown) && !slices.Contains(named, o.Label) {
					named = append(named, o.Label)
				}
			}
			if len(named) == 1 {
				return named[0]
			}
			known = known && len(named) == 0
			return shown
		}
		var one string
		var many []string
		switch {
		case json.Unmarshal(a.Choice, &one) == nil:
			a.Choice, _ = json.Marshal(raw(one))
		case json.Unmarshal(a.Choice, &many) == nil:
			for i := range many {
				many[i] = raw(many[i])
			}
			a.Choice, _ = json.Marshal(many)
		default:
			continue
		}
		req.Answers[question.ID] = a
	}
	return known
}

func (s *Service) serveCrossedItemAnswer(w http.ResponseWriter, r *http.Request, n *needStore, cardID string, rec needRec) {
	if s.refuseThirdStation(w, r, rec) {
		return
	}
	body, choice, ok := readTap(w, r, rec)
	if !ok {
		return
	}
	if s.AnswerCrossedItem == nil {
		writeError(w, http.StatusInternalServerError, "ships cannot be answered here")
		return
	}
	it, ok := s.crossedItem(w, rec)
	if !ok {
		return
	}
	if choice != nil {
		if body = choiceOf(w, it, choice); body == nil {
			return
		}
	}
	action, req, err := cardAction(rec.Kind, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "the request is not a valid JSON object: "+err.Error())
		return
	}
	switch req := req.(type) {
	case inbox.QuestionRequest:
		// A one-tap choice already names the label by its place.
		if choice == nil && !rawLabels(it, req) {
			writeError(w, http.StatusBadRequest, "two options read the same on this card: answer it in the Inbox")
			return
		}
	case inbox.FindingsRequest:
		if slices.ContainsFunc(req.Cards, func(c inbox.CardDecision) bool {
			return c.Proposal != nil && strings.Contains(c.Proposal.Content, cutMarker)
		}) {
			writeError(w, http.StatusBadRequest, "that proposal is too long to edit here: edit it in the Inbox")
			return
		}
	}
	if action == "discard" {
		req = struct{}{}
	}
	raw, err := json.Marshal(req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// A pass that ran during the tap left the card alone, so one more runs once it is over.
	defer s.ShipsChanged()
	n.setTapping(rec, true)
	defer n.setTapping(rec, false)
	// A browser that goes away must not cut short an answer already on its way.
	reply, err := s.AnswerCrossedItem(context.WithoutCancel(r.Context()), rec.Station, rec.Session, rec.Item, action, raw)
	switch {
	case errors.Is(err, ErrItemAnswered):
		writeError(w, http.StatusConflict, "item "+rec.Item+" is already answered")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, farText(err.Error(), maxFarTitle*2))
		return
	}
	n.settle(cardID, NeedAnswered, AnsweredChat)
	out := map[string]any{"answered": rec.Item}
	if rec.Kind == inbox.KindReview {
		var said struct {
			Action        string `json:"action"`
			InvalidTarget bool   `json:"invalid_target"`
		}
		if json.Unmarshal(reply, &said) == nil {
			out["action"] = farText(said.Action, maxFarName)
			if said.InvalidTarget {
				out["invalid_target"] = true
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
