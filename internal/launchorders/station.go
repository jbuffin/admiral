package launchorders

import (
	"net/http"
	"slices"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/resources"
)

// Another station reads this view, so it carries no env, args or paths.
type stationFleet struct {
	Key        string        `json:"key"`
	Name       string        `json:"name"`
	Color      string        `json:"color"`
	Ink        string        `json:"ink"`
	ColorIndex *int          `json:"color_index,omitempty"`
	Owners     []string      `json:"owners"`
	CanLaunch  bool          `json:"can_launch"`
	Reason     string        `json:"reason,omitempty"`
	Docks      []stationDock `json:"docks"`
}

type stationDock struct {
	Harness         string   `json:"harness"`
	ExecutableFound bool     `json:"executable_found"`
	Models          []string `json:"models"`
	ModelsSource    string   `json:"models_source"`
	AutopilotReady  bool     `json:"autopilot_ready"`
	AutopilotReason string   `json:"autopilot_reason,omitempty"`
}

func (s *Service) serveStation(w http.ResponseWriter, _ *http.Request) {
	cfg := s.Config.Current()
	fleets := []stationFleet{}
	for _, f := range cfg.Fleets {
		out := stationFleet{Key: f.Key, Name: f.Name, Color: f.Color, Ink: f.Ink, ColorIndex: f.ColorIndex,
			Owners: append([]string{}, f.Owners...), Docks: []stationDock{}}
		switch {
		case !f.CanLaunch():
			out.Reason = "This fleet has no search roots"
		case !slices.ContainsFunc(f.Harnesses, func(h config.Harness) bool { return h.Found }):
			out.Reason = "No dock in this fleet has its executable"
		default:
			out.CanLaunch = true
		}
		for _, h := range f.Harnesses {
			models, listed := cfg.ModelsFor(f.Key, h.Name)
			dock := stationDock{Harness: h.Name, ExecutableFound: h.Found, Models: models, ModelsSource: "built_in"}
			if listed {
				dock.ModelsSource = "listed"
			}
			// Quiet: reading a view must not post an Inbox notice.
			if err := autopilotgate.CheckQuiet(s.Home, f, h.Name); err != nil {
				dock.AutopilotReason = err.Error()
			} else {
				dock.AutopilotReady = true
			}
			out.Docks = append(out.Docks, dock)
		}
		fleets = append(fleets, out)
	}
	held := []resources.State{}
	if s.Resources != nil {
		held = s.Resources()
	}
	writeJSON(w, http.StatusOK, map[string]any{"fleets": fleets, "resources": held})
}
