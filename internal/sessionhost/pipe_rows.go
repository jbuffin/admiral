package sessionhost

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// pipeRow is a host's session as the tmux host would list it; false for one with no pane but crew boats'.
func pipeRow(s pipeproto.Session) (Session, bool) {
	out := Session{Name: s.Name, Options: map[string]string{}, Socket: pipeproto.Socket}
	if s.Name == Internal {
		return out, false
	}
	found := false
	boats := map[string]int{}
	for _, p := range s.Panes {
		out.PanePaths = append(out.PanePaths, p.Dir)
		if crew := s.Value(p, "crew-name"); crew != "" {
			if CrewName.MatchString(crew) {
				boats[crew]++
				out.Crew = append(out.Crew, pipeCrew(crew, s, p))
			}
			continue
		}
		if found {
			continue
		}
		found = true
		for _, n := range OptionNames() {
			out.Options[n] = s.Value(p, n)
		}
		out.PaneID = p.ID
		out.State, out.Reason, out.BellStamp = s.Value(p, "state"), s.Value(p, "reason"), s.Value(p, "bell")
		out.Activity = pipeActivity(s, p)
		out.PaneDead, out.ExitStatus, out.Signal = p.Dead, p.Status, p.Signal
		if p.DeadAt != 0 {
			out.DeadTime = time.Unix(p.DeadAt, 0)
		}
		if !p.Dead {
			out.Subagents = DecodeSubagents(s.Value(p, strings.TrimPrefix(SubagentsOption, Prefix)))
		}
	}
	// A name two boats claim is read for neither.
	for crew, n := range boats {
		if n > 1 {
			out.ClashedCrew = append(out.ClashedCrew, crew)
		}
	}
	slices.Sort(out.ClashedCrew)
	out.Crew = slices.DeleteFunc(out.Crew, func(c Crew) bool { return boats[c.Name] > 1 })
	slices.SortFunc(out.Crew, func(a, b Crew) int { return cmp.Compare(a.Name, b.Name) })
	return out, found
}

func pipeCrew(name string, s pipeproto.Session, p pipeproto.Pane) Crew {
	c := Crew{Session: s.Name, Name: name, Harness: s.Value(p, "harness"), Dir: s.Value(p, "dir"),
		Launched: s.Value(p, "launched"), State: CrewState(p.Dead, s.Value(p, "state")),
		PaneID: p.ID, WindowID: "@" + strconv.Itoa(p.Num), LastActivity: pipeActivity(s, p),
		Access: CrewAccessValue(s.Value(p, "access")), LaunchArgs: DecodeLaunchArgs(s.Value(p, "launch-args"))}
	if role := s.Value(p, "role"); CrewName.MatchString(role) {
		c.Role = role
	}
	if path := s.Value(p, strings.TrimPrefix(CrewTranscriptOption, Prefix)); ValidCrewTranscriptPath(path) {
		c.Transcript = path
	}
	if c.State == CrewNeedsYou {
		c.Reason = "unknown"
		if reason := s.Value(p, "reason"); SafeToken.MatchString(reason) {
			c.Reason = reason
		}
	}
	if c.State == CrewAnchored {
		c.Signal, c.ExitStatus = p.Signal, p.Status
	}
	return c
}

func pipeActivity(s pipeproto.Session, p pipeproto.Pane) time.Time {
	at, err := time.Parse(time.RFC3339, s.Value(p, strings.TrimPrefix(ActivityOption, Prefix)))
	if err != nil {
		return time.Time{}
	}
	return at
}
