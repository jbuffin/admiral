// Package launchorders serves the launch orders dialog. None of its GET handlers
// changes anything.
package launchorders

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/repofinder"
	"github.com/jbuffin/admiral/internal/resources"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/skillindex"
	"github.com/jbuffin/admiral/internal/sources"
	"github.com/jbuffin/admiral/internal/state"
)

type Service struct {
	Home   string // $ADMIRAL_HOME, where the fleets' crew directories live
	Config *config.Manager
	State  *state.Store
	Ships  func() []ships.Ship
	Orders ships.Orders
	// Resources is the live resource set; nil means none.
	Resources func() []resources.State
	// Installer runs Commodore's install and update; nil means the dock's own CLI.
	Installer commodore.Installer
	// Latest is the newest known version of the Commodore plugin, "" for none; nil means none.
	Latest func() string
	// FixDone is told each time a dock's fix has ended and the dock is free again.
	FixDone func(fleet, harness string)
	// StationOf is the paired station making a request, empty for any other caller.
	StationOf func(*http.Request) string

	installing sync.Mutex
	running    map[string]bool       // harness and identity pairs with an install, update or fix in flight
	fixes      map[string]*fixRecord // by fleet and harness: the last fix since Admiral started
	switching  sync.Mutex            // docks share loose skill folders, so one switch moves at a time
	using      sync.Mutex            // skill uses are read, changed and written whole
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/launch-orders/station", s.serveStation)
	mux.HandleFunc("POST /api/launch-orders/dirs", s.serveDirs)
	mux.HandleFunc("GET /api/launch-orders/skills", s.serveSkills)
	mux.HandleFunc("GET /api/launch-orders/crew", s.serveCrew)
	mux.HandleFunc("GET /api/commodore/status", s.serveCommodoreStatus)
	mux.HandleFunc("GET /api/fleets/{fleet}/commodore", s.serveFleetCommodore)
	mux.HandleFunc("POST /api/fleets/{fleet}/commodore/fix", s.serveFix)
	mux.HandleFunc("POST /api/launch-orders/commodore", s.serveCommodore)
	mux.HandleFunc("GET /api/ships/{session}/skills", s.serveShipSkills)
	mux.HandleFunc("GET /api/ships/{session}/crew/{name}/skills", s.serveShipSkills)
	mux.HandleFunc("GET /api/skill-uses", s.serveSkillUses)
	mux.HandleFunc("POST /api/skill-uses", s.serveRecordSkillUse)
}

// Connected sends nothing: the dialog asks when it opens.
func (s *Service) Connected(*server.Client) {}

type dirEntry struct {
	repofinder.Entry
	ShipsHere int `json:"ships_here"`
}

type dirsRequest struct {
	Fleet   string `json:"fleet"`
	Harness string `json:"harness"`
	Source  string `json:"source"`
	OrderID string `json:"order_id"`
	// Repo and Text are read only when there is no source: with one, the
	// server looks both up in the order.
	Repo string `json:"repo"`
	Text string `json:"text"`
}

// serveDirs is a POST only because the order's text can be long.
func (s *Service) serveDirs(w http.ResponseWriter, r *http.Request) {
	var req dirsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	if req.Source != "" {
		var lerr *launcher.Error
		if req.Text, _, req.Repo, _, _, lerr = s.Orders.Order(req.Source, req.OrderID); lerr != nil {
			writeError(w, lerr.Status, lerr.Msg)
			return
		}
	}
	cfg := s.Config.Current()
	fleet, ok := cfg.Fleet(req.Fleet)
	if !ok {
		writeError(w, http.StatusNotFound, "fleet "+req.Fleet+" not found")
		return
	}
	if _, ok := fleet.Harness(req.Harness); !ok {
		writeError(w, http.StatusBadRequest, "fleet "+fleet.Name+" has no "+req.Harness+" dock")
		return
	}
	if !fleet.CanLaunch() {
		writeError(w, http.StatusConflict, "This fleet has no search roots")
		return
	}
	entries, live, u := s.list(fleet)
	selected, reason := s.preselect(&entries, fleet, req, u)
	// A hinted repo with no checkout is cloned: the clone is the preselection.
	var clone map[string]any
	if reason != "repo" && reason != "text" {
		if repo, path, ok := launcher.CloneTarget(cfg, fleet, req.Repo, req.Text); ok {
			clone = map[string]any{"repo": repo, "path": path}
			if _, err := os.Lstat(path); err == nil {
				clone["exists"] = true // the launch would be refused: keep the old preselection
			} else {
				selected, reason = "", "clone"
			}
		}
	}

	out := make([]dirEntry, len(entries))
	for i, e := range entries {
		out[i] = dirEntry{Entry: e}
		for _, sh := range live {
			if ships.IsLive(sh.Status) && u.listed(sh.Dir) == e.Path {
				out[i].ShipsHere++
			}
		}
	}
	var sel, why *string
	if selected != "" {
		sel, why = &selected, &reason
	} else if reason == "clone" {
		why = &reason
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out, "selected": sel, "reason": why, "clone": clone})
}

// uses is where and when launches happened, by listed path: a stored or a ship's directory may spell it otherwise.
type uses struct {
	listed func(dir string) string // the entry's path for dir, or dir itself when none is that folder
	at     map[string]time.Time
}

func (s *Service) usesOf(entries []repofinder.Entry, live []ships.Ship) uses {
	entries = slices.Clone(entries) // the caller reorders its own
	memo := map[string]string{"": ""}
	u := uses{at: map[string]time.Time{}, listed: func(dir string) string {
		if p, ok := memo[dir]; ok {
			return p
		}
		p, listed := repofinder.Contains(entries, dir)
		if !listed {
			p = dir
		}
		memo[dir] = p
		return p
	}}
	mark := func(dir string, t time.Time) {
		if p := u.listed(dir); t.After(u.at[p]) {
			u.at[p] = t
		}
	}
	for dir, t := range s.State.DirsUsed() {
		mark(dir, t)
	}
	for _, sh := range live {
		if t, err := time.Parse(time.RFC3339, sh.Launched); err == nil {
			mark(sh.Dir, t)
		}
	}
	return u
}

func (s *Service) list(fleet config.Fleet) ([]repofinder.Entry, []ships.Ship, uses) {
	entries := repofinder.List(repofinder.FleetRoots(fleet.SearchRoots, fleet.CloneRoot))
	live := s.Ships()
	checkouts := slices.IndexFunc(entries, func(e repofinder.Entry) bool { return e.Kind != repofinder.KindCheckout })
	if checkouts < 0 {
		checkouts = len(entries)
	}
	u := s.usesOf(entries, live)
	slices.SortStableFunc(entries[:checkouts], func(a, b repofinder.Entry) int {
		return u.at[b.Path].Compare(u.at[a.Path])
	})
	return entries, live, u
}

// Dir never falls back to the dock's last directory (ADR 0009 rules 1 and 2).
func (s *Service) Dir(fleet config.Fleet, harness string, o sources.Order) (string, string) {
	if !fleet.CanLaunch() {
		return "", "fleet " + fleet.Name + " has no search roots"
	}
	text := o.Text
	if text == "" {
		text = o.Title
	}
	entries, _, u := s.list(fleet)
	dir, reason := s.preselect(&entries, fleet, dirsRequest{Fleet: fleet.Key, Harness: harness, Repo: o.Repo, Text: text}, u)
	if reason != "repo" && reason != "text" || !slices.ContainsFunc(entries, func(e repofinder.Entry) bool {
		return e.Path == dir && e.Kind == repofinder.KindCheckout
	}) {
		return "", "no checkout in fleet " + fleet.Name + " has the order's repository"
	}
	return dir, ""
}

func (s *Service) Checkout(fleet config.Fleet, dir string) bool {
	entries := repofinder.List(repofinder.FleetRoots(fleet.SearchRoots, fleet.CloneRoot))
	dir, listed := repofinder.Contains(entries, dir)
	return listed && slices.ContainsFunc(entries, func(e repofinder.Entry) bool {
		return e.Path == dir && e.Kind == repofinder.KindCheckout
	})
}

func (s *Service) preselect(entries *[]repofinder.Entry, fleet config.Fleet, req dirsRequest, u uses) (string, string) {
	matching := func(id string) []int {
		var at []int
		for i, e := range *entries {
			if slices.Contains(e.Remotes, id) {
				at = append(at, i)
			}
		}
		return at
	}
	var at []int
	reason := ""
	if id, ok := repofinder.Identity(req.Repo); ok {
		if at = matching(id); len(at) > 0 {
			reason = "repo"
		}
	}
	if reason == "" {
		for _, id := range repofinder.URLs(req.Text) {
			if at = matching(id); len(at) > 0 {
				reason = "text"
				break
			}
		}
	}
	if reason == "" {
		last := u.listed(s.State.LastDir(fleet.Key, req.Harness))
		if last == "" {
			return "", ""
		}
		for _, e := range *entries {
			if e.Path == last {
				return last, "last_used"
			}
		}
		return "", ""
	}
	if len(at) == 1 {
		return (*entries)[at[0]].Path, reason
	}
	rank := s.recency(fleet, req.Harness, u)
	slices.SortStableFunc(at, func(a, b int) int { return rank((*entries)[a].Path).compare(rank((*entries)[b].Path)) })
	best := (*entries)[at[0]].Path
	var top, rest []repofinder.Entry
	floated := map[int]bool{}
	for _, i := range at {
		if (*entries)[i].Kind == repofinder.KindCheckout {
			top = append(top, (*entries)[i])
			floated[i] = true
		}
	}
	for i, e := range *entries {
		if !floated[i] {
			rest = append(rest, e)
		}
	}
	*entries = append(top, rest...)
	return best, reason
}

// A lower tier is more recent.
type use struct {
	tier int
	at   time.Time
}

func (a use) compare(b use) int {
	switch {
	case a.tier != b.tier:
		return a.tier - b.tier
	case a.at.After(b.at):
		return -1
	case b.at.After(a.at):
		return 1
	}
	return 0
}

func (s *Service) recency(fleet config.Fleet, harness string, u uses) func(string) use {
	last := func(h string) string { return u.listed(s.State.LastDir(fleet.Key, h)) }
	return func(dir string) use {
		latest := u.at[dir]
		switch {
		case !latest.IsZero():
			return use{0, latest}
		case last(harness) == dir:
			return use{1, time.Time{}}
		}
		for _, h := range fleet.Harnesses {
			if h.Name != harness && last(h.Name) == dir {
				return use{2, time.Time{}}
			}
		}
		return use{3, time.Time{}}
	}
}

func (s *Service) serveSkills(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cfg := s.Config.Current()
	fleet, ok := cfg.Fleet(q.Get("fleet"))
	if !ok {
		writeError(w, http.StatusNotFound, "fleet "+q.Get("fleet")+" not found")
		return
	}
	dock, ok := fleet.Harness(q.Get("harness"))
	if !ok {
		writeError(w, http.StatusBadRequest, "fleet "+fleet.Name+" has no "+q.Get("harness")+" dock")
		return
	}
	if !fleet.CanLaunch() {
		writeError(w, http.StatusConflict, "This fleet has no search roots")
		return
	}
	// Project skill folders are read only inside a listed directory.
	dir, listed := repofinder.Contains(repofinder.List(repofinder.FleetRoots(fleet.SearchRoots, fleet.CloneRoot)), q.Get("dir"))
	if !listed {
		writeError(w, http.StatusBadRequest, "directory "+q.Get("dir")+" is not a checkout or search root of fleet "+fleet.Name)
		return
	}
	found := skillindex.List(dock.Name, dock.Environ(), dir)
	type skill struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	list := make([]skill, len(found))
	for i, sk := range found {
		list[i] = skill{sk.Name, sk.Description}
	}
	cmd := struct {
		Found bool   `json:"found"`
		Name  string `json:"name"`
		// Reason is why this computer can't run the Commodore found.
		Reason string `json:"reason,omitempty"`
		answerState
	}{answerState: detectAnswer(dock, "")} // no latest: the launch dialog never offers an update for being behind
	cmd.Name, cmd.Found = skillindex.FindCommodore(dock.Name, dock.Environ(), dir)
	// FindCommodore answers "" when it finds nothing, so Name needs no reset.
	cmd.Reason = commodore.RefusalFor(dock, dir)
	writeJSON(w, http.StatusOK, map[string]any{"mark": skillindex.Mark(dock.Name), "skills": list, "commodore": cmd})
}

// answerState is looseState as a skills read or an install answers it: the extra fields only when the version can't be read.
type answerState struct {
	commodore.State
	Loose bool   `json:"loose,omitempty"`
	Path  string `json:"path,omitempty"`
}

func detectAnswer(d config.Harness, latest string) answerState {
	l := detectLoose(d, latest)
	if l.State.State != commodore.StateUnknownVersion {
		l.Path = ""
	}
	return answerState(l)
}

// serveCommodoreStatus reads Commodore's state on every dock of every fleet; it installs nothing.
type dockState struct {
	Fleet     string `json:"fleet"`
	FleetName string `json:"fleet_name"`
	Harness   string `json:"harness"`
	// Found is false when the dock's executable is not on this machine, so Commodore cannot be installed there.
	Found bool `json:"executable_found"`
	looseState
	Fix *fixRecord `json:"fix,omitempty"`
}

// looseState is a dock's Commodore state, and whether it loads from a plain skill folder rather than the harness plugin.
type looseState struct {
	commodore.State
	// Loose is true when Commodore loads from a plain commodore skill folder.
	Loose bool   `json:"loose"`
	Path  string `json:"path,omitempty"`
}

func detectLoose(d config.Harness, latest string) looseState {
	c, detected := skillindex.LookupCommodore(d.Name, d.Environ(), "")
	return looseState{State: commodore.StateOf(c, detected, latest, computer.GOOS()), Loose: detected && c.Plugin == "" && c.Name == "commodore", Path: c.Dir}
}

func (s *Service) latest() string {
	if s.Latest == nil {
		return ""
	}
	return s.Latest()
}

func (s *Service) dockState(f config.Fleet, d config.Harness) dockState {
	// The record is read first, so a fix reported done never carries the state from before it.
	fix := s.fix(f.Key, d.Name)
	return dockState{
		Fleet: f.Key, FleetName: f.Name, Harness: d.Name, Found: d.Found,
		looseState: detectLoose(d, s.latest()),
		Fix:        fix,
	}
}

func (s *Service) serveCommodoreStatus(w http.ResponseWriter, r *http.Request) {
	docks := []dockState{}
	for _, f := range s.Config.Current().Fleets {
		for _, d := range f.Harnesses {
			docks = append(docks, s.dockState(f, d))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"docks": docks})
}

func (s *Service) serveFleetCommodore(w http.ResponseWriter, r *http.Request) {
	f, ok := s.Config.Current().Fleet(r.PathValue("fleet"))
	if !ok {
		writeCoded(w, http.StatusNotFound, codeFleetNotFound, "fleet "+r.PathValue("fleet")+" not found")
		return
	}
	docks := []dockState{}
	for _, d := range f.Harnesses {
		docks = append(docks, s.dockState(f, d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"docks": docks})
}

// lock takes the dock for one run. Fleets can share one identity, and its settings and plugin cache take one writer at a time.
func (s *Service) lock(dock config.Harness) (unlock func(), ok bool) {
	key := dock.Name + " " + commodore.Identity(dock)
	s.installing.Lock()
	defer s.installing.Unlock()
	if s.running[key] {
		return nil, false
	}
	if s.running == nil {
		s.running = map[string]bool{}
	}
	s.running[key] = true
	return func() {
		s.installing.Lock()
		defer s.installing.Unlock()
		delete(s.running, key)
	}, true
}

func (s *Service) installer() (commodore.Installer, error) {
	if s.Installer != nil {
		return s.Installer, nil
	}
	home, err := filepath.Abs(s.Home)
	if err != nil {
		return nil, err
	}
	return &commodore.Runner{Home: home, Timeout: commodore.InstallTimeout}, nil
}

// The codes of the commodore route's refusals, beside commodore's Fail* codes for a run that failed.
const (
	codeBadRequest      = "bad-request"
	codeFleetNotFound   = "fleet-not-found"
	codeNoDock          = "no-dock"
	codeBusy            = "busy"
	codeNothingToUpdate = "nothing-to-update"
	codeInternal        = "internal"
)

func writeCoded(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

// commodoreDone is the answer to a run that worked: the dock's new state, the plugin version it now has, and the
// commands to run by hand when the state is still not ok.
type commodoreDone struct {
	answerState
	Version  string   `json:"version,omitempty"`
	Warning  string   `json:"warning,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

// serveCommodore installs or updates Commodore as a plugin in a dock's own identity.
// Every answer but a plain 200 carries a code, so the page can say what happened and what to do next.
func (s *Service) serveCommodore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Fleet   string `json:"fleet"`
		Harness string `json:"harness"`
		Action  string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeCoded(w, http.StatusBadRequest, codeBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	fleet, ok := s.Config.Current().Fleet(req.Fleet)
	if !ok {
		writeCoded(w, http.StatusNotFound, codeFleetNotFound, "fleet "+req.Fleet+" not found")
		return
	}
	dock, ok := fleet.Harness(req.Harness)
	if !ok {
		writeCoded(w, http.StatusBadRequest, codeNoDock, "fleet "+fleet.Name+" has no "+req.Harness+" dock")
		return
	}
	action := commodore.Action(req.Action)
	if action != commodore.Install && action != commodore.Update {
		writeCoded(w, http.StatusBadRequest, codeBadRequest, `action must be "install" or "update"`)
		return
	}
	unlock, ok := s.lock(dock)
	if !ok {
		writeCoded(w, http.StatusConflict, codeBusy, "Commodore is already being installed or updated on this dock")
		return
	}
	defer unlock()

	// Read once, so every answer to this request is judged against the same version.
	latest := s.latest()
	before := detectAnswer(dock, latest)
	// An unreadable version may be too old to run on Windows, so Update stays open for it.
	unreadable := computer.GOOS() == "windows" && before.State.State == commodore.StateUnknownVersion
	if action == commodore.Update && !unreadable && before.State.State != commodore.StateOutdated && before.State.State != commodore.StateUpdateAvailable {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "Commodore is " + before.State.State + " here, so there is nothing to update",
			"code":  codeNothingToUpdate,
			"state": before,
		})
		return
	}
	installer, err := s.installer()
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	// The run finishes even if the client goes away, so a half-done install is not left behind.
	out, err := installer.Run(context.WithoutCancel(r.Context()), dock, action)
	done := commodoreDone{answerState: detectAnswer(dock, latest), Version: commodore.Version(dock)}
	if errors.Is(err, commodore.ErrAutoUpdate) {
		log.Printf("admiral: Commodore installed on %s/%s: %v", fleet.Key, dock.Name, err)
		done.Warning = err.Error()
		err = nil
	}
	if err != nil {
		code, command := commodore.FailCommand, ""
		var re *commodore.RunError
		if errors.As(err, &re) {
			code, command = re.Code, re.Command
		}
		body := map[string]any{
			"error":    err.Error(),
			"code":     code,
			"output":   commodore.LastLines(out, 20),
			"commands": commodore.ByHand(dock, action),
			"state":    done.State,
		}
		if command != "" {
			body["command"] = command
		}
		writeJSON(w, http.StatusBadGateway, body)
		return
	}
	if done.State.State != commodore.StateOK {
		done.Commands = commodore.ByHand(dock, action)
	}
	writeJSON(w, http.StatusOK, done)
}

// serveShipSkills lists the skills a ship's or boat's message box offers: its
// own harness's, read in its own checkout, which may be a worktree the launch
// dialog never lists.
func (s *Service) serveShipSkills(w http.ResponseWriter, r *http.Request) {
	session, boat := r.PathValue("session"), r.PathValue("name")
	var sh ships.Ship
	found := false
	for _, x := range s.Ships() {
		if x.Session == session {
			sh, found = x, true
			break
		}
	}
	harness, dir := sh.Harness, sh.Dir
	if found && boat != "" {
		found = false
		for _, b := range sh.Crew {
			if b.Name == boat {
				harness, dir, found = b.Harness, b.Dir, true
				break
			}
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	environ := childenv.Base()
	if fleet, ok := s.Config.Current().Fleet(sh.Fleet); ok {
		if dock, ok := fleet.Harness(harness); ok {
			environ = dock.Environ()
		}
	}
	list := skillindex.List(harness, environ, dir)
	if list == nil {
		list = []skillindex.Skill{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"mark": skillindex.Mark(harness), "skills": list})
}

// serveCrew lists the members a launch could pin. Without a dir, the repo layer is left out.
func (s *Service) serveCrew(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cfg := s.Config.Current()
	fleet, ok := cfg.Fleet(q.Get("fleet"))
	if !ok {
		writeError(w, http.StatusNotFound, "fleet "+q.Get("fleet")+" not found")
		return
	}
	dock, ok := fleet.Harness(q.Get("harness"))
	if !ok {
		writeError(w, http.StatusBadRequest, "fleet "+fleet.Name+" has no "+q.Get("harness")+" dock")
		return
	}
	if !fleet.CanLaunch() {
		writeError(w, http.StatusConflict, "This fleet has no search roots")
		return
	}
	dir := ""
	if q.Get("dir") != "" {
		var listed bool
		dir, listed = repofinder.Contains(repofinder.List(repofinder.FleetRoots(fleet.SearchRoots, fleet.CloneRoot)), q.Get("dir"))
		if !listed {
			writeError(w, http.StatusBadRequest, "directory "+q.Get("dir")+" is not a checkout or search root of fleet "+fleet.Name)
			return
		}
	}
	home, err := filepath.Abs(s.Home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res := crew.Resolve(launcher.CrewLayers(home, fleet.Key, dock.Name, dock.Environ(), dir))
	type member struct {
		Name       string  `json:"name"`
		Role       string  `json:"role"`
		PickMeWhen string  `json:"pick-me-when"`
		Layer      string  `json:"layer"`
		Harness    *string `json:"harness"`
	}
	members := []member{}
	if res.Exit == 0 {
		for _, m := range res.Members {
			members = append(members, member{m.Name, m.Role, m.PickMeWhen, m.Layer, m.Harness})
		}
	}
	orEmpty := func(d []crew.Diagnostic) []crew.Diagnostic {
		if d == nil {
			return []crew.Diagnostic{}
		}
		return d
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": members, "warnings": orEmpty(res.Warnings), "errors": orEmpty(res.Errors)})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
