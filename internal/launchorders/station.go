package launchorders

import (
	"errors"
	"net/http"
	"slices"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/capabilities"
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
	// NeedsAcceptance is true only when accepting the harness's risks would make the dock ready.
	NeedsAcceptance bool `json:"autopilot_needs_acceptance,omitempty"`
}

// executablesFound looks each dock's executable up now, as a launch does, not as the config loaded.
func executablesFound(f config.Fleet) []bool {
	found := make([]bool, len(f.Harnesses))
	for i, h := range f.Harnesses {
		_, found[i] = h.Resolve()
	}
	return found
}

// launchRefusal is why f cannot launch a ship, and empty when it can.
func launchRefusal(f config.Fleet, found []bool) string {
	switch {
	case !f.CanLaunch():
		return "This fleet has no search roots"
	case !slices.Contains(found, true):
		return "No dock in this fleet has its executable"
	}
	return ""
}

// ReadyToLaunch is whether f has search roots and, right now, a dock with its executable.
func ReadyToLaunch(f config.Fleet) bool { return launchRefusal(f, executablesFound(f)) == "" }

func (s *Service) serveStation(w http.ResponseWriter, _ *http.Request) {
	cfg := s.Config.Current()
	fleets := []stationFleet{}
	for _, f := range cfg.Fleets {
		out := stationFleet{Key: f.Key, Name: f.Name, Color: f.Color, Ink: f.Ink, ColorIndex: f.ColorIndex,
			Owners: append([]string{}, f.Owners...), Docks: []stationDock{}}
		found := executablesFound(f)
		out.Reason = launchRefusal(f, found)
		out.CanLaunch = out.Reason == ""
		for i, h := range f.Harnesses {
			models, listed := cfg.ModelsFor(f.Key, h.Name)
			dock := stationDock{Harness: h.Name, ExecutableFound: found[i], Models: models, ModelsSource: "built_in"}
			if listed {
				dock.ModelsSource = "listed"
			}
			// Quiet: reading a view must not post an Inbox notice.
			if err := autopilotgate.CheckQuiet(s.Home, f, h.Name); err != nil {
				dock.AutopilotReason = err.Error()
				var unaccepted *autopilotgate.AcceptanceRefusal
				if errors.As(err, &unaccepted) {
					// The gate stops at the guard, so it has not asked about the advisor yet.
					dock.NeedsAcceptance, _ = autopilotgate.Advisor(f, capabilities.Open(s.Home))
				}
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
