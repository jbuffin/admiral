package crewapi

import (
	"context"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/github"
)

const (
	updateNone      = "none"
	updateAvailable = "available"
	updateRemoved   = "removed"
	updateUnknown   = "unknown"
	updateNoAccess  = "no_access"

	updateEvery = 24 * time.Hour
	// resultTTL is how long the page-open check reuses the last result.
	resultTTL = 5 * time.Minute
)

// Clock is the update checker's source of time; tests drive it by hand.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

func (s *Service) clock() Clock {
	if s.Clock != nil {
		return s.Clock
	}
	return realClock{}
}

func (s *Service) now() time.Time { return s.clock().Now() }

// updateResult is one fleet's last check of a kind: each attached file's state.
type updateResult struct {
	at     time.Time
	states map[string]string
}

// updateStore keeps each fleet's last check in memory; a restart starts with none.
type updateStore struct {
	mu  sync.Mutex
	by  map[string]updateResult
	seq int
	// setAt is the seq of each member's latest set, so a check that began earlier doesn't undo it.
	setAt map[string]map[string]int
}

// begin marks the start of a check for put.
func (u *updateStore) begin() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seq
}

func (u *updateStore) get(fleet string) (updateResult, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	res, ok := u.by[fleet]
	if ok {
		states := make(map[string]string, len(res.states))
		for k, v := range res.states {
			states[k] = v
		}
		res.states = states
	}
	return res, ok
}

// put stores a check that began at began, keeping any state set since, and returns what it stored.
func (u *updateStore) put(fleet string, at time.Time, states map[string]string, began int) map[string]string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.by == nil {
		u.by = map[string]updateResult{}
	}
	for name, seq := range u.setAt[fleet] {
		if seq <= began {
			continue
		}
		kept, ok := u.by[fleet].states[name]
		if !ok {
			delete(states, name) // forgotten since
		} else if _, checked := states[name]; checked {
			states[name] = kept
		}
	}
	u.by[fleet] = updateResult{at: at, states: states}
	return states
}

// set changes one name's state and leaves the check's age alone.
func (u *updateStore) set(fleet, name, state string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.by == nil {
		u.by = map[string]updateResult{}
	}
	res := u.by[fleet]
	states := make(map[string]string, len(res.states)+1)
	for k, v := range res.states {
		states[k] = v
	}
	states[name] = state
	u.by[fleet] = updateResult{at: res.at, states: states}
	u.mark(fleet, name)
}

// forget drops one name's state, which belongs to a file that is gone from under it.
func (u *updateStore) forget(fleet, name string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if res, ok := u.by[fleet]; ok {
		states := make(map[string]string, len(res.states))
		for k, v := range res.states {
			if k != name {
				states[k] = v
			}
		}
		u.by[fleet] = updateResult{at: res.at, states: states}
	}
	u.mark(fleet, name)
}

// mark records a change to name, under u.mu.
func (u *updateStore) mark(fleet, name string) {
	u.seq++
	if u.setAt == nil {
		u.setAt = map[string]map[string]int{}
	}
	if u.setAt[fleet] == nil {
		u.setAt[fleet] = map[string]int{}
	}
	u.setAt[fleet][name] = u.seq
}

func (u *updateStore) state(fleet, name string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if s, ok := u.by[fleet].states[name]; ok {
		return s
	}
	return updateUnknown
}

// updateStateOf is what GET crew shows: the last check's answer, never a GitHub call.
func (s *Service) updateStateOf(c fleetCrew, m crew.Member) string {
	if m.Layer != crew.LayerFleet || m.Shared == nil || m.Shared.Detached {
		return updateNone
	}
	if readSidecar(crewDir, c.crewDir(), m.Name).kind != usableSidecar {
		return updateNone
	}
	return s.updates.state(c.key, m.Name)
}

type attachedFile struct {
	name string
	side sidecarRead
}

// attachedFiles are the fleet's shared files of a kind that still follow their upstream, by name.
func attachedFiles(k *sharedKind, c fleetCrew) []attachedFile {
	dir := filepath.Join(c.home, "fleets", c.key, k.folder)
	var out []attachedFile
	for _, name := range sidecarStems(dir) {
		if side := readSidecar(k.folder, dir, name); side.kind == usableSidecar && !side.shared.Detached {
			out = append(out, attachedFile{name, side})
		}
	}
	return out
}

// runCheck lists each repo the attached files of a kind came from once, and stores each file's state.
func (s *Service) runCheck(ctx context.Context, k *sharedKind, sh *sharing) map[string]string {
	store := k.updates(s)
	// Taken before the files are read, so a change made while the repos are listed outranks this check.
	began := store.begin()
	var repos []string // first-seen spelling, one per repo ignoring case
	byRepo := map[string][]attachedFile{}
	add := func(repo string) string {
		key := strings.ToLower(repo)
		if _, seen := byRepo[key]; !seen {
			byRepo[key] = nil
			repos = append(repos, repo)
		}
		return key
	}
	for _, f := range attachedFiles(k, sh.c) {
		key := add(f.side.repo)
		byRepo[key] = append(byRepo[key], f)
	}
	if k.checksShareRepo && sh.repo != "" {
		add(sh.repo)
	}
	states := map[string]string{}
	for _, repo := range repos {
		l := s.repoListing(ctx, sh.gh, sh.c.key, repo, k.folder)
		if l.err != "" {
			log.Printf("%s updates: reading %s failed: %s", k.short, repo, l.err)
		}
		for _, m := range byRepo[strings.ToLower(repo)] {
			blob, listed := l.blob(m.side.stem)
			switch {
			case l.noAccess:
				states[m.name] = updateNoAccess
			case l.folderGone && k.goneIsRemoved:
				states[m.name] = updateRemoved
			case l.err != "" || l.notFound:
				states[m.name] = updateUnknown
			case !listed:
				states[m.name] = updateRemoved
			case blob != m.side.blob:
				states[m.name] = updateAvailable
			default:
				states[m.name] = updateNone
			}
		}
	}
	// A canceled check's states are its failures, not the repos', so they are not kept.
	if ctx.Err() != nil {
		return states
	}
	return store.put(sh.c.key, s.now(), states, began)
}

// Run is the background update check: the first after a delay, then daily. It blocks until ctx ends.
func (s *Service) Run(ctx context.Context) {
	clk := s.clock()
	wait := delay.From("ADMIRAL_CREW_UPDATE_FIRST_CHECK", 2*time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-clk.After(wait):
		}
		s.checkFleets(ctx)
		wait = updateEvery
	}
}

func (s *Service) checkFleets(ctx context.Context) {
	home, err := filepath.Abs(s.Home)
	if err != nil {
		log.Printf("crew updates: %v", err)
		return
	}
	cfg := s.Config.Current()
	for _, f := range cfg.Fleets {
		gh := s.client(cfg, f.Key)
		if gh == nil {
			continue
		}
		sh := newSharing(cfg, fleetCrew{home: home, key: f.Key}, gh)
		for _, k := range []*sharedKind{members, missions} {
			s.runCheck(ctx, k, sh)
		}
	}
}

// updateRoutes registers the update check, preview and Apply routes.
func (s *Service) updateRoutes(mux *http.ServeMux) {
	s.updateKindRoutes(mux, "/api/fleets/{key}/crew", "/api/fleets/{key}/crew/members", members)
	s.updateKindRoutes(mux, "/api/fleets/{key}/missions", "/api/fleets/{key}/missions", missions)
}

func (s *Service) updateKindRoutes(mux *http.ServeMux, root, item string, k *sharedKind) {
	handle := func(pattern string, h func(*sharedKind, http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { h(k, w, r) })
	}
	handle("GET "+root+"/updates", s.serveUpdates)
	handle("POST "+item+"/{name}/update/preview", s.servePreviewUpdate)
	handle("POST "+item+"/{name}/update", s.serveApplyUpdate)
}

// serveUpdates checks the fleet as the page opens, reusing a result younger than resultTTL that covers every attached file.
func (s *Service) serveUpdates(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.importFleet(k, w, r, false)
	if !ok {
		return
	}
	attached := attachedFiles(k, sh.c)
	states := map[string]string{}
	if len(attached) > 0 {
		if sh.gh == nil {
			writeError(w, http.StatusConflict, connectText)
			return
		}
		states = s.reusableResult(k.updates(s), sh.c.key, attached)
		if states == nil {
			states = s.runCheck(r.Context(), k, sh)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"updates": states})
}

func (s *Service) reusableResult(store *updateStore, fleet string, attached []attachedFile) map[string]string {
	res, ok := store.get(fleet)
	if !ok || s.now().Sub(res.at) >= resultTTL {
		return nil
	}
	out := map[string]string{}
	for _, f := range attached {
		state, have := res.states[f.name]
		if !have {
			return nil
		}
		if state == updateUnknown || state == updateNoAccess {
			return nil // a failed or unreadable listing is worth asking again
		}
		out[f.name] = state
	}
	return out
}

// attachedFor answers for a file that has no usable upstream to update from or whose fleet has no github.com client.
func (s *Service) attachedFor(k *sharedKind, w http.ResponseWriter, sh *sharing, name string) (sidecarRead, bool) {
	side := readSidecar(k.folder, filepath.Join(sh.c.home, "fleets", sh.c.key, k.folder), name)
	switch {
	case side.kind == noSidecar:
		writeError(w, http.StatusNotFound, notImportedText(k, name))
	case side.kind == unusableSide:
		writeError(w, http.StatusConflict, "The sidecar of "+name+" can't be used: "+side.problem+". Nothing changed.")
	case side.shared.Detached:
		writeError(w, http.StatusConflict, editedText(side.repo))
	case sh.gh == nil:
		writeError(w, http.StatusConflict, connectText)
	default:
		return side, true
	}
	return side, false
}

func notImportedText(k *sharedKind, name string) string {
	return name + " is not an imported " + k.short + ", so it has no updates."
}

func editedText(repo string) string {
	return "Edited here, so it no longer gets updates from " + repo + "."
}

// readUpdate reads the upstream file at commit, its tag and the bytes as the local name, checking each as import does.
// wantSum, when set, must match the raw upstream bytes.
func (s *Service) readUpdate(k *sharedKind, w http.ResponseWriter, ctx context.Context, sh *sharing, side sidecarRead, name, commit, wantSum string) (file github.File, data []byte, found importedFile, tag string, ok bool) {
	owner, repo, _ := strings.Cut(side.repo, "/")
	file, ok = readShared(w, ctx, sh.gh, owner, repo, side.path, commit, side.path, wantSum)
	if !ok {
		return file, nil, found, "", false
	}
	found, problem := k.check(file.Bytes, side.stem)
	if problem != "" {
		writeError(w, http.StatusUnprocessableEntity, problem)
		return file, nil, found, "", false
	}
	tag, err := sh.gh.TagAt(ctx, owner, repo, commit)
	if err != nil {
		ghFailed(w, "Reading the tags of "+side.repo, side.repo, err)
		return file, nil, found, "", false
	}
	data = file.Bytes
	if name != side.stem {
		data = renamed(data, name)
		if found, problem = k.check(data, name); problem != "" {
			writeError(w, http.StatusUnprocessableEntity, problem)
			return file, nil, found, "", false
		}
	}
	return file, data, found, usableTag(tag), true
}

func (s *Service) servePreviewUpdate(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.importFleet(k, w, r, false)
	if !ok {
		return
	}
	name, ok := k.name(w, r)
	if !ok {
		return
	}
	side, ok := s.attachedFor(k, w, sh, name)
	if !ok {
		return
	}
	owner, repo, _ := strings.Cut(side.repo, "/")
	ctx := r.Context()
	info, err := sh.gh.Repo(ctx, owner, repo)
	if github.HTTPStatus(err) == http.StatusNotFound {
		writeNoAccess(w, side.repo)
		return
	}
	if err != nil {
		ghFailed(w, "Reading "+side.repo, side.repo, err)
		return
	}
	commit, err := sh.gh.ResolveCommit(ctx, owner, repo, info.DefaultBranch)
	if err != nil {
		notFoundIn(w, "Reading "+side.repo, side.repo, "The branch "+info.DefaultBranch, err)
		return
	}
	file, data, found, tag, ok := s.readUpdate(k, w, ctx, sh, side, name, commit, "")
	if !ok {
		return
	}
	var tagOut any
	if tag != "" {
		tagOut = tag
	}
	out := map[string]any{
		"name": name, "repo": side.repo, "path": side.path,
		"current_bytes": string(side.member), "current_sha256": sumOf(side.member),
		"bytes": string(data), "sha256": sumOf(file.Bytes), "commit": commit, "tag": tagOut, "blob": file.Blob,
		"up_to_date": file.Blob == side.blob, "card": found.card, "scan": s.scan(ctx, sh, data),
	}
	if k.listsSkills {
		out["missing_skills"] = missingSkills(sh.fleet, r.URL.Query().Get("harness"), found.skills)
	} else {
		out["warnings"] = found.warnings
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) serveApplyUpdate(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.importFleet(k, w, r, false)
	if !ok {
		return
	}
	name, ok := k.name(w, r)
	if !ok {
		return
	}
	var body struct {
		Commit        string `json:"commit"`
		SHA256        string `json:"sha256"`
		CurrentSHA256 string `json:"current_sha256"`
	}
	if !decode(w, r, &body) {
		return
	}
	switch {
	case !blobPattern.MatchString(body.Commit):
		writeError(w, http.StatusBadRequest, "commit must come from a preview")
		return
	case !sumPattern.MatchString(body.SHA256):
		writeError(w, http.StatusBadRequest, "sha256 must come from a preview")
		return
	case !sumPattern.MatchString(body.CurrentSHA256):
		writeError(w, http.StatusBadRequest, "current_sha256 must come from a preview")
		return
	}
	side, ok := s.attachedFor(k, w, sh, name)
	if !ok {
		return
	}
	file, data, found, tag, ok := s.readUpdate(k, w, r.Context(), sh, side, name, body.Commit, body.SHA256)
	if !ok {
		return
	}

	writeMu.Lock()
	defer writeMu.Unlock()
	dir, exists, err := walk(sh.c.home, false, "fleets", sh.c.key, k.folder)
	if err != nil {
		refuseImport(w, unsafePath(err))
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, notImportedText(k, name))
		return
	}
	now := readSidecar(k.folder, dir, name)
	switch {
	case now.kind != usableSidecar:
		writeError(w, http.StatusConflict, "The sidecar of "+name+" changed since the preview. Preview it again.")
		return
	case now.shared.Detached:
		writeError(w, http.StatusConflict, editedText(now.repo))
		return
	case !strings.EqualFold(now.repo, side.repo) || now.path != side.path || now.stem != side.stem,
		sumOf(now.member) != body.CurrentSHA256:
		writeJSON(w, http.StatusConflict, map[string]any{"error": k.changed, "kind": "changed"})
		return
	}
	if err := writeAtomic(dir, name+".md", data); err != nil {
		refuse(w, err)
		return
	}
	var tagPtr *string
	if tag != "" {
		tagPtr = &tag
	}
	err = writeSidecar(dir, name, Sidecar{Version: 1, Host: github.DefaultHost, Repo: now.repo, Path: now.path, UpstreamName: now.stem,
		Commit: body.Commit, Tag: tagPtr, UpstreamBlob: file.Blob, ContentSHA256: sumOf(data), ImportedAt: now.at,
		UpdatedAt: s.now().UTC().Format("2006-01-02T15:04:05Z")})
	if err != nil {
		msg := "Updating " + name + " failed: " + err.Error() + "; nothing changed."
		if rerr := writeAtomic(dir, name+".md", now.member); rerr != nil {
			msg = "Updating " + name + " failed: " + err.Error() + ", and putting its file back failed: " + rerr.Error() + ". Check " + name + ".md."
		}
		writeError(w, http.StatusInternalServerError, msg)
		return
	}
	k.updates(s).set(sh.c.key, name, updateNone)
	out := map[string]any{"name": name, "commit": body.Commit, "tag": tagPtr}
	if k.listsSkills {
		out["missing_skills"] = missingSkills(sh.fleet, r.URL.Query().Get("harness"), found.skills)
	}
	writeJSON(w, http.StatusOK, out)
}
