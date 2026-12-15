package ships

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
)

// riskGate refuses a launch or wake whose fleet has not accepted the harness's risks on this station.
// An unattended one also leaves an Inbox item, since nobody is there to read the refusal.
// A fleet or dock the config lacks passes through to the refusal it already gets, so the gate only asks about a launch that could run.
func (s *Service) riskGate(req launcher.Request) *launcher.Error {
	if fleet, ok := s.Launcher.Config().Fleet(req.Fleet); !ok {
		return nil
	} else if _, ok := fleet.Harness(req.Harness); !ok {
		return nil
	}
	platform, counts, err := runtime.GOOS, req.Harness != "codex" && req.Harness != "copilot", error(nil)
	if s.RiskAccepted != nil {
		platform, counts, err = s.RiskAccepted(req.Fleet, req.Harness)
		if platform == "" {
			platform = runtime.GOOS
		}
	}
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: reading the risk acceptance of %s on %s: %v\n", req.Harness, req.Fleet, err)
	}
	home := s.Launcher.Home
	if counts && err == nil {
		if cerr := inbox.CloseRiskUnaccepted(home, req.Fleet, req.Harness, platform); cerr != nil {
			fmt.Fprintf(s.log(), "admiral: closing the risk acceptance item of %s on %s: %v\n", req.Harness, req.Fleet, cerr)
		}
		return nil
	}
	msg := "Nobody has accepted " + config.HarnessName(req.Harness) + "'s risks on " + riskPlace(platform) + " in this fleet"
	if unattendedRisk(req) && home != "" {
		held := inbox.RiskUnaccepted{Fleet: req.Fleet, Harness: req.Harness, Platform: platform, What: heldWhat(req), At: time.Now().UTC()}
		if _, perr := inbox.PublishRiskUnaccepted(home, held, msg); perr != nil {
			fmt.Fprintf(s.log(), "admiral: posting the risk acceptance item of %s on %s: %v\n", req.Harness, req.Fleet, perr)
		}
	}
	return &launcher.Error{Status: http.StatusConflict, Msg: msg, Cause: launcher.CauseRiskUnaccepted, Fleet: req.Fleet, Harness: req.Harness, Platform: platform}
}

func riskPlace(platform string) string {
	switch platform {
	case "darwin":
		return "this Mac"
	case "windows":
		return "this Windows PC"
	}
	return "this computer"
}

// unattendedRisk says nobody asked for this launch in the moment. A wake is classed by what woke it, never by the launch's route or its via.
func unattendedRisk(req launcher.Request) bool {
	if req.By == "feedback" || req.By == "return" {
		return true
	}
	if req.Round > 0 {
		return req.WokenVia != ""
	}
	return req.Via != "" || req.RoutineKey != "" || req.CommitmentKey != "" || req.EventURL != ""
}

// heldWhat names the held launch in the item's title.
func heldWhat(req launcher.Request) string {
	if req.Round > 0 && req.Name != "" {
		return req.Name
	}
	if t := launcher.CleanTitle(req.Title); t != "" {
		return t
	}
	if len(req.Issues) > 0 {
		if t := launcher.CleanTitle(req.Issues[0]); t != "" {
			return t
		}
	}
	if issue := commitmentIssue(req); issue != "" {
		return issue
	}
	if t := launcher.CleanTitle(req.Name); t != "" {
		return t
	}
	return "a ship"
}

// commitmentIssue is the issue a campaign child's order id ends in: <campaign>/<issue URL>, and the campaign's id may be a URL too.
func commitmentIssue(req launcher.Request) string {
	if req.CommitmentKey == "" {
		return ""
	}
	i := strings.LastIndex(req.OrderID, "http")
	if i < 0 {
		return ""
	}
	return launcher.CleanTitle(req.OrderID[i:])
}
