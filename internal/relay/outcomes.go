package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// A thousand records of one ship, each well under 8 KiB.
const maxOutcomes = 8 << 20

// Outcomes is the outcome-log records the station with id keeps of ship, oldest first. The station answers only the
// records of ships this station launched there across a link; the answer is untrusted and only ever judged.
func (r *Relay) Outcomes(ctx context.Context, id, ship string) ([]json.RawMessage, error) {
	station, ok := r.paired(id)
	switch {
	case !ok:
		return nil, errors.New("no such station")
	case station.Token == "":
		return nil, errors.New(station.Name + " hasn't finished joining")
	}
	timeout := r.Timeout
	if timeout == 0 {
		timeout = forwardTimeout
	}
	ctx, cancel := r.deadline(ctx, timeout)
	defer cancel()
	target := strings.TrimSuffix(station.URL, "/") + "/api/v1/outcomes?limit=1000&ship=" + url.QueryEscape(ship)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+station.Token)
	resp, err := stationClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", station.Name, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOutcomes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxOutcomes {
		return nil, errors.New(station.Name + " answered with too much")
	}
	var answer struct {
		Outcomes []json.RawMessage `json:"outcomes"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("%s answered: %w", station.Name, err)
	}
	return answer.Outcomes, nil
}
