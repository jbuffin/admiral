package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/textsafe"
)

// Chat is what only the station holding AdmiralBot's chat can do for its launch on another one; *ships.Service is one.
type Chat interface {
	ClosedLinks(ctx context.Context, fleet string, texts, known []string) (*launcher.Error, []launcher.UncheckedURL)
	PostChatLaunch(req launcher.Request, ship launcher.ChatShip)
}

// The chat stores and shows these, and the other station chose them.
const (
	maxChatName  = 100
	maxChatTitle = 200
)

// botLaunch is AdmiralBot's launch as it asked for it, before any of it is changed for the other station.
type botLaunch struct {
	req       launcher.Request
	unchecked []launcher.UncheckedURL
}

// botAsks reads AdmiralBot's launch in fleet and checks its links, as this station's own launch route does, or writes the refusal.
func (r *Relay) botAsks(w http.ResponseWriter, ctx context.Context, fleet string, body []byte) (*botLaunch, bool) {
	if r.Chat == nil {
		writeError(w, http.StatusServiceUnavailable, "this station can't launch on another station from the chat yet")
		return nil, false
	}
	var sent struct {
		launcher.Request
		KnownClosed []string `json:"known_closed"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return nil, false
	}
	bot := &botLaunch{req: sent.Request}
	bot.req.Fleet = fleet
	// an order launch carries its source's item, not text AdmiralBot wrote
	if bot.req.Source == "" && bot.req.OrderID == "" {
		refused, unchecked := r.Chat.ClosedLinks(ctx, fleet, append([]string{bot.req.Text}, bot.req.Issues...), sent.KnownClosed)
		if refused != nil {
			writeJSON(w, refused.Status, refused.Body())
			return nil, false
		}
		bot.unchecked = unchecked
	}
	return bot, true
}

// botAnswer posts the chat line for a ship that started, and is the answer AdmiralBot gets.
func (r *Relay) botAnswer(bot *botLaunch, station string, status int, answer []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(answer, &fields) != nil || fields == nil {
		return answer
	}
	// The session would name a ship AdmiralBot is told only the fleet of.
	dropKeys(fields, "held_by")
	answer, _ = json.Marshal(fields)
	if status != http.StatusCreated {
		return answer
	}
	if len(bot.unchecked) > 0 {
		answer = withField(answer, "unchecked_urls", bot.unchecked)
	}
	var started struct {
		Ship struct {
			Session       string `json:"session"`
			Name          string `json:"name"`
			Title         string `json:"title"`
			Launched      string `json:"launched"`
			FirstLaunched string `json:"first_launched"`
		} `json:"ship"`
	}
	if json.Unmarshal(answer, &started) != nil || !launcher.IsSessionName(started.Ship.Session) {
		return answer
	}
	got := started.Ship
	ship := launcher.ChatShip{Session: got.Session, Name: chatText(got.Name, maxChatName), Station: station}
	if at := cmp.Or(got.FirstLaunched, got.Launched); isStamp(at) {
		ship.FirstLaunched = at
	}
	// A freeform ship's title is its prompt's first line, which the line's text already shows.
	if bot.req.Source != "" {
		ship.Title = chatText(got.Title, maxChatTitle)
	}
	r.Chat.PostChatLaunch(bot.req, ship)
	return answer
}

// chatText is another station's text on one line, cut to max runes.
func chatText(s string, max int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if textsafe.Hidden(r) {
			return ' '
		}
		return r
	}, s))
	if runes := []rune(s); len(runes) > max {
		return string(runes[:max-1]) + "…"
	}
	return s
}

func isStamp(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}
