package launchorders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
)

// The values of fixRecord.State and, beside commodore's Install and Update, of its Action.
const (
	fixRunning = "running"
	fixDone    = "done"
	fixFailed  = "failed"

	actionSwitch = "switch"
	actionNone   = "none" // nothing is run: the record only says what to do by hand
)

const codeNothingToFix = "nothing-to-fix"

// fixRecord is a dock's last fix. It is replaced, never changed, so a reader needs no lock to use one.
type fixRecord struct {
	State    string   `json:"state"`
	Action   string   `json:"action"`
	By       string   `json:"by"` // "engineer" or "AdmiralBot"
	Started  string   `json:"started"`
	Finished string   `json:"finished,omitempty"`
	Code     string   `json:"code,omitempty"`
	Message  string   `json:"message,omitempty"`
	Backup   string   `json:"backup,omitempty"`
	Steps    []string `json:"steps,omitempty"`
}

type startedFix struct {
	Harness string `json:"harness"`
	Action  string `json:"action"`
}

func (s *Service) fix(fleet, harness string) *fixRecord {
	s.installing.Lock()
	defer s.installing.Unlock()
	return s.fixes[fleet+"/"+harness]
}

func (s *Service) record(fleet, harness string, r fixRecord) {
	s.installing.Lock()
	defer s.installing.Unlock()
	if s.fixes == nil {
		s.fixes = map[string]*fixRecord{}
	}
	s.fixes[fleet+"/"+harness] = &r
}

// fixAction is what would fix the dock, or "" when it needs nothing Admiral runs.
func fixAction(d dockState, named bool) string {
	switch {
	case d.State.State == commodore.StateMissing:
		return string(commodore.Install)
	case d.State.State == commodore.StateOutdated, d.State.State == commodore.StateUpdateAvailable:
		return string(commodore.Update)
	case d.Loose:
		return actionSwitch
	// Asked for by name, an unreadable version gets a record that says what to do by hand.
	case d.State.State == commodore.StateUnknownVersion && named:
		return actionNone
	}
	return ""
}

// serveFix starts a fix on each of the fleet's docks that has an issue, or on the one named, and answers before it ends.
func (s *Service) serveFix(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Harness string `json:"harness"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeCoded(w, http.StatusBadRequest, codeBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	cfg := s.Config.Current()
	fleet, ok := cfg.Fleet(r.PathValue("fleet"))
	if !ok {
		writeCoded(w, http.StatusNotFound, codeFleetNotFound, "fleet "+r.PathValue("fleet")+" not found")
		return
	}
	docks := fleet.Harnesses
	if req.Harness != "" {
		d, ok := fleet.Harness(req.Harness)
		if !ok {
			writeCoded(w, http.StatusBadRequest, codeNoDock, "fleet "+fleet.Name+" has no "+req.Harness+" dock")
			return
		}
		docks = []config.Harness{d}
	}
	installer, err := s.installer()
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	home, err := filepath.Abs(s.Home)
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	var others []commodore.OtherDock
	for _, f := range cfg.Fleets {
		if f.Key != fleet.Key {
			for _, d := range f.Harnesses {
				others = append(others, commodore.OtherDock{FleetName: f.Name, Dock: d})
			}
		}
	}
	by := "engineer"
	if _, ok := actor.FleetOf(r.Context()); ok {
		by = "AdmiralBot"
	}

	started, busy := []startedFix{}, []string{}
	var runs []func()
	for _, dock := range docks {
		if !dock.Found {
			continue
		}
		unlock, ok := s.lock(dock)
		if !ok {
			busy = append(busy, dock.Name)
			continue
		}
		state := s.dockState(fleet, dock)
		action := fixAction(state, req.Harness != "")
		if action == "" {
			unlock()
			continue
		}
		rec := fixRecord{State: fixRunning, Action: action, By: by, Started: now()}
		s.record(fleet.Key, dock.Name, rec)
		started = append(started, startedFix{dock.Name, action})
		sw := commodore.Switch{
			Fleet: fleet.Key, Dock: dock, Others: others,
			BackupRoot: filepath.Join(home, "commodore-backup"), Installer: installer, Now: time.Now,
		}
		// The run finishes even if the client goes away, so a half-done install is not left behind.
		ctx := context.WithoutCancel(r.Context())
		runs = append(runs, func() {
			rec := s.runFix(ctx, rec, sw, state)
			rec.Finished = now()
			s.record(fleet.Key, dock.Name, rec)
			unlock()
			if rec.State == fixFailed {
				log.Printf("admiral: fixing Commodore (%s) failed on %s/%s: %s", rec.Action, fleet.Key, dock.Name, rec.Message)
			}
			if s.FixDone != nil {
				s.FixDone(fleet.Key, dock.Name)
			}
		})
	}
	switch {
	case len(started) > 0:
	case len(busy) > 0:
		writeCoded(w, http.StatusConflict, codeBusy, "Commodore is already being fixed on this dock")
		return
	default:
		writeCoded(w, http.StatusConflict, codeNothingToFix, "Commodore has nothing Admiral can fix on these docks")
		return
	}
	for _, run := range runs {
		go run()
	}
	body := map[string]any{"started": started}
	if len(busy) > 0 {
		body["busy"] = busy
	}
	writeJSON(w, http.StatusAccepted, body)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// runFix does one dock's fix and answers its final record, without the finish time.
func (s *Service) runFix(ctx context.Context, rec fixRecord, sw commodore.Switch, before dockState) fixRecord {
	rec.State = fixDone
	failed := func(code, message string, steps []string) fixRecord {
		rec.State, rec.Code, rec.Message, rec.Steps = fixFailed, code, message, steps
		return rec
	}
	if before.State.State == commodore.StateUnknownVersion && !before.Loose {
		return failed(commodore.FailUnknown,
			fmt.Sprintf("Commodore loads from `%s`, but its version can't be read, so Admiral can't tell what to fix.", before.Path),
			[]string{
				"Check that `" + before.Path + "` is the copy you mean to use.",
				"To use the harness plugin instead, move that folder out of the way and press **Install**.",
			})
	}
	if rec.Action == actionSwitch {
		s.switching.Lock()
		defer s.switching.Unlock()
		res := sw.Run(ctx)
		rec.Backup = res.Backup
		if res.Code != "" {
			return failed(res.Code, res.Message, res.Steps)
		}
		rec.Message, rec.Steps = res.Message, res.Steps
		return rec
	}
	action := commodore.Action(rec.Action)
	out, err := sw.Installer.Run(ctx, sw.Dock, action)
	if errors.Is(err, commodore.ErrAutoUpdate) {
		rec.Message = err.Error()
	} else if err != nil {
		return failed(commodore.RunFailure(sw.Dock, action, out, err))
	}
	// Only an Update promises the latest; an Install is done once Commodore is new enough.
	var latest string
	if action == commodore.Update {
		latest = before.Latest
	}
	if after := detectLoose(sw.Dock, latest); after.State.State != commodore.StateOK {
		var steps []string
		for _, c := range commodore.ByHand(sw.Dock, action) {
			steps = append(steps, "`"+c+"`")
		}
		return failed(codeInternal, "The "+rec.Action+" ran, but Commodore is still "+after.State.State+" here.", steps)
	}
	return rec
}
