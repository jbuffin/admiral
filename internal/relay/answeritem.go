package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/inbox"
)

// ErrItemAnswered is an answer to an item that already has one.
var ErrItemAnswered = errors.New("the item is already answered")

// AnswerItem sends action on a ship's item to the station that runs the ship, once: a failure is never sent again.
// It returns that station's reply; a failure names the station and says why.
func (r *Relay) AnswerItem(ctx context.Context, station, session, item, action string, body []byte) ([]byte, error) {
	w := &captured{header: http.Header{}}
	paired, ok := r.station(w, station)
	if !ok {
		return nil, w.failure()
	}
	// The other item routes are not answers, and a "." or ".." segment would reach another route.
	i := slices.IndexFunc(itemRoutes, func(route stationRoute) bool { return route.name == action })
	if i < 0 || !slices.Contains([]string{"answer", "submit", "discard", "findings"}, action) ||
		slices.Contains([]string{"", ".", ".."}, session) || strings.HasPrefix(session, "_") || slices.Contains([]string{"", ".", ".."}, item) {
		return nil, errors.New("not an answer to a ship's item")
	}
	route := itemRoutes[i]
	// The chat holds the tap while gh runs, and an answer captures a pane per question.
	route.slow = true
	status, _, answer, ok := r.call(w, ctx, paired, route, route.method, "/api/v1/inbox/"+url.PathEscape(session)+"/"+url.PathEscape(item)+"/"+action, body)
	if !ok {
		return nil, w.failure()
	}
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return answer, nil
	}
	var refusal struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(answer, &refusal)
	answered := status == http.StatusConflict && refusal.Error == inbox.ItemAnsweredSays(item)
	_ = json.Unmarshal(namedRefusal(paired.Name, status, answer), &refusal)
	if answered {
		return nil, fmt.Errorf("%s: %w", refusal.Error, ErrItemAnswered)
	}
	return nil, errors.New(refusal.Error)
}
