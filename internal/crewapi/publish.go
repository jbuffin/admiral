package crewapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/gitleaks"
)

const (
	offText      = "Crew sharing is off for this fleet. Turn it on in Preferences."
	connectText  = "Connect GitHub (github.com) for this fleet first."
	importText   = "Imported members can't be shared. Make it yours first."
	changedText  = "The member changed since the preview. Preview it again."
	fileChanged  = "The published file changed since the preview. Preview it again."
	noRepoText   = "Choose a share repo first."
	defaultRepo  = "admiral-crew"
	crewDir      = "crew"
	listingTTL   = 5 * time.Minute
	listingErrTT = 30 * time.Second
)

var (
	blobPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sumPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// resetPattern finds when GitHub says a rate limit ends, in the words gh prints.
	resetPattern = regexp.MustCompile(`(?i)(?:retry after|try again in|resets? (?:at|in))\s+[^.(\n]+`)
)

// readmeFor is the README a new share repo starts with: it names the repo and gives the ref form that imports a member.
func readmeFor(repo string) string {
	return "# " + repo + "\n\nCrew members and missions published from Admiral for Commodore and Admiral. " +
		"Each file in `crew/` is one crew member, and each file in `missions/` is one mission.\n\n" +
		"Import a crew member from the Crew page of an Admiral fleet, with its ref:\n\n" +
		"    " + repo + "/<member>\n" +
		"    " + repo + "/<member>@<tag, branch or commit>\n"
}

// commitURL is the page of a commit in a repo, built from parts Admiral validated; "" when GitHub gave no SHA.
func commitURL(repo, sha string) string {
	if sha == "" {
		return ""
	}
	return "https://github.com/" + repo + "/commit/" + sha
}

// sharedKind is a kind of file a share repo holds, one per folder.
type sharedKind struct {
	folder  string // in the share repo and in the fleet's directory
	noun    string // in commit messages: "Share <noun> <name>"
	short   string // in Make mine's 404: "a shared <short>"
	listed  string // in a listing failure: "Listing <listed>"
	changed string

	name func(http.ResponseWriter, *http.Request) (string, bool)
	// canonical is the bytes Share would commit, checked for format; it answers for itself when name can't be shared.
	canonical func(http.ResponseWriter, *sharing, string) ([]byte, bool)
	// own is the directory of the fleet's own file name; it answers for itself when there is none.
	own func(*Service, http.ResponseWriter, *http.Request, fleetCrew, string) (string, bool)
	// mentions, when set, is what the preview says the file names that its importers may not have.
	mentions func(sh *sharing, name string, data []byte) []mention

	badRef func(text string) error
	// check is the rules an imported file meets under the name stem: the text of the first it breaks, or "" with what it holds.
	check func(data []byte, stem string) (importedFile, string)
	// taken says whether anything already stands at name in the fleet.
	taken         func(c fleetCrew, name string) (bool, error)
	sidecarFailed func(w http.ResponseWriter, name string, err error)
	browseKey     string
	emptyBrowse   bool // a readable repo without the folder lists nothing, not a 404
	listsSkills   bool // its answers list missing_skills; else its preview lists warnings
	// updates is where its update checks are kept; nil when it has none.
	updates         func(*Service) *updateStore
	checksShareRepo bool // its check lists the share repo too, for the Published marks
	goneIsRemoved   bool // a readable repo without the folder has removed the files, not left them unknown
}

var members = &sharedKind{
	folder: crewDir, noun: "crew member", short: "member", listed: "the published crew",
	changed: changedText,
	name:    memberName, canonical: canonicalMember, own: (*Service).fleetFile,
	badRef: badImportRef, check: checkImportedMember, taken: fleetCrew.memberTaken,
	sidecarFailed: func(w http.ResponseWriter, _ string, err error) { refuse(w, err) },
	browseKey:     "members", listsSkills: true, checksShareRepo: true,
	updates: func(s *Service) *updateStore { return &s.updates },
}

// publishRoutes registers a kind's sharing routes: root holds the repo and its published files, item one of the fleet's files.
func (s *Service) publishRoutes(mux *http.ServeMux, root, item string, k *sharedKind) {
	handle := func(pattern string, h func(*sharedKind, http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { h(k, w, r) })
	}
	handle("GET "+root+"/sharing", s.serveSharing)
	mux.HandleFunc("POST "+root+"/sharing/repo", s.serveShareRepo)
	handle("POST "+item+"/share/preview", s.servePreview)
	handle("POST "+item+"/share", s.serveShare)
	handle("POST "+item+"/make-mine", s.serveMakeMine)
	handle("GET "+root+"/published/{name}", s.servePublished)
	handle("DELETE "+root+"/published/{name}", s.serveUnpublish)
}

// sharing is what one publish request works on.
type sharing struct {
	c     fleetCrew
	fleet config.Fleet
	gh    *github.Client
	repo  string // <owner>/<name>, empty when the fleet has none
	owner string
	name  string
}

func newSharing(cfg *config.Config, c fleetCrew, gh *github.Client) *sharing {
	fleet, _ := cfg.Fleet(c.key)
	sh := &sharing{c: c, fleet: fleet, gh: gh, repo: fleet.CrewSharing.ShareRepo}
	sh.owner, sh.name, _ = strings.Cut(sh.repo, "/")
	return sh
}

// shareFleet resolves the fleet and its GitHub client. needOn refuses a fleet with sharing off; it answers for itself when it can't continue.
func (s *Service) shareFleet(w http.ResponseWriter, r *http.Request, needOn bool) (*sharing, bool) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return nil, false
	}
	cfg := s.Config.Current()
	sh := newSharing(cfg, c, s.client(cfg, c.key))
	if needOn && !sh.fleet.CrewSharing.Enabled {
		writeError(w, http.StatusForbidden, offText)
		return nil, false
	}
	if sh.gh == nil {
		writeError(w, http.StatusConflict, connectText)
		return nil, false
	}
	return sh, true
}

// client is the fleet's GitHub client when it is for github.com, else nil.
func (s *Service) client(cfg *config.Config, fleet string) *github.Client {
	if s.GitHub == nil {
		return nil
	}
	if gh := s.GitHub(cfg, fleet); gh != nil && gh.Host() == github.DefaultHost {
		return gh
	}
	return nil
}

// needRepo answers 409 when the fleet has no share repo.
func (sh *sharing) needRepo(w http.ResponseWriter) bool {
	if sh.repo == "" {
		writeError(w, http.StatusConflict, noRepoText)
		return false
	}
	return true
}

// ghFailed answers a failed GitHub call: step names what Admiral was doing.
func ghFailed(w http.ResponseWriter, step, repo string, err error) {
	var signIn *github.SignInError
	switch status := github.HTTPStatus(err); {
	case errors.As(err, &signIn):
		msg := step + " failed: " + signIn.Message
		if signIn.Detail != "" {
			msg += " (" + signIn.Detail + ")"
		}
		writeError(w, http.StatusBadGateway, msg+". Reconnect GitHub for this fleet and try again.")
	case github.RateLimited(err):
		msg := "GitHub's rate limit stopped " + step + " on " + repo + "."
		if when := resetPattern.FindString(err.Error()); when != "" {
			msg += " GitHub says: " + when + "."
		}
		writeError(w, http.StatusTooManyRequests, msg+" Try again later.")
	case status == http.StatusUnauthorized:
		writeError(w, http.StatusBadGateway, step+" failed: GitHub refused the sign-in. Reconnect GitHub for this fleet and try again.")
	case status == http.StatusNotFound:
		writeError(w, http.StatusNotFound, step+" failed: "+repo+" not found.")
	default:
		writeError(w, http.StatusBadGateway, step+" failed: "+err.Error())
	}
}

// repoProblem says why a share repo can't be published to, or "" when it can.
func repoProblem(info github.RepoInfo) string {
	switch {
	case info.Archived:
		return "is archived"
	case !info.Pushable:
		return "doesn't let you push to it"
	}
	return ""
}

// checkRepo reads the share repo's settings and answers for a repo that can't be published to.
func (sh *sharing) checkRepo(w http.ResponseWriter, ctx context.Context, step string) (github.RepoInfo, bool) {
	info, err := sh.gh.Repo(ctx, sh.owner, sh.name)
	var moved *github.MovedError
	switch {
	case errors.As(err, &moved):
		writeError(w, http.StatusConflict, "The share repo "+sh.repo+" moved to "+moved.To+". Choose another repo.")
		return info, false
	case github.HTTPStatus(err) == http.StatusNotFound:
		writeNoAccess(w, sh.repo)
		return info, false
	case err != nil:
		ghFailed(w, step, sh.repo, err)
		return info, false
	}
	if why := repoProblem(info); why != "" {
		writeError(w, http.StatusConflict, "The share repo "+sh.repo+" "+why+". Choose another repo.")
		return info, false
	}
	return info, true
}

// boolField reads a JSON body field that must be a bool; named is the field's name in the 400 it answers when it isn't.
func boolField(w http.ResponseWriter, raw json.RawMessage, named string, required bool) (value, ok bool) {
	if raw == nil && !required {
		return false, true
	}
	// A JSON null unmarshals into a bool without error, so it is refused by hand.
	if err := json.Unmarshal(raw, &value); raw == nil || string(raw) == "null" || err != nil {
		if required {
			writeError(w, http.StatusBadRequest, named+" must come from a preview")
		} else {
			writeError(w, http.StatusBadRequest, named+" must be true or false")
		}
		return false, false
	}
	return value, true
}

// fetchRepoListing reads a repo's folder afresh and caches the answer. A missing folder is an empty listing marked notFound.
func (s *Service) fetchRepoListing(ctx context.Context, gh *github.Client, fleet, repo, folder string) (listing, error) {
	owner, name, _ := strings.Cut(repo, "/")
	entries, err := gh.ListDir(ctx, owner, name, folder)
	l := listing{}
	if github.HTTPStatus(err) == http.StatusNotFound {
		entries, err = nil, nil
		l.notFound = true
		_, rerr := gh.Repo(ctx, owner, name)
		l.folderGone = rerr == nil
		if github.HTTPStatus(rerr) == http.StatusNotFound {
			l.notFound, l.noAccess = false, true
		}
	}
	l.entries = entries
	if err != nil {
		l.err = err.Error()
	}
	// A canceled request's failure says nothing about the repo, so the next request reads it again.
	if ctx.Err() == nil {
		s.listings.put(s.now(), fleet, repo, folder, l)
	}
	return l, err
}

// repoListing is a repo's cached listing of folder, read afresh when there is none or it is stale.
func (s *Service) repoListing(ctx context.Context, gh *github.Client, fleet, repo, folder string) listing {
	if l, ok := s.listings.get(s.now(), fleet, repo, folder); ok {
		return l
	}
	l, _ := s.fetchRepoListing(ctx, gh, fleet, repo, folder)
	return l
}

// fetchListing reads the share repo's folder afresh and caches the answer.
func (s *Service) fetchListing(ctx context.Context, sh *sharing, folder string) (listing, error) {
	return s.fetchRepoListing(ctx, sh.gh, sh.c.key, sh.repo, folder)
}

// publishedListing is the cached listing, read afresh unless the request is a non-engineer actor's, which never calls GitHub.
func (s *Service) publishedListing(ctx context.Context, sh *sharing, folder string) (listing, bool) {
	if sh.repo == "" {
		return listing{}, false
	}
	if l, ok := s.listings.get(s.now(), sh.c.key, sh.repo, folder); ok {
		return l, true
	}
	if _, bot := actor.FleetOf(ctx); bot {
		return listing{}, false
	}
	l, _ := s.fetchListing(ctx, sh, folder)
	return l, true
}

// publishedNames is the names the share repo's folder holds, empty when there is no repo or it can't be read.
func (s *Service) publishedNames(r *http.Request, c fleetCrew, folder string) map[string]bool {
	out := map[string]bool{}
	sh := newSharing(s.Config.Current(), c, nil)
	if sh.gh = s.client(s.Config.Current(), c.key); sh.gh == nil || sh.repo == "" {
		return out
	}
	if l, ok := s.publishedListing(r.Context(), sh, folder); ok && l.err == "" {
		for _, e := range l.entries {
			out[strings.TrimSuffix(e.Name, ".md")] = true
		}
	}
	return out
}

type sharingView struct {
	CrewSharing struct {
		Enabled   bool     `json:"enabled"`
		ShareRepo string   `json:"share_repo"`
		Sources   []string `json:"sources"`
	} `json:"crew_sharing"`
	Connected      bool     `json:"connected"`
	Login          string   `json:"login"`
	LoginError     string   `json:"login_error"`
	Repo           any      `json:"repo"`
	Published      []string `json:"published"`
	PublishedError string   `json:"published_error"`
}

type repoView struct {
	Exists   bool   `json:"exists"`
	Private  bool   `json:"private"`
	Archived bool   `json:"archived"`
	Pushable bool   `json:"pushable"`
	Error    string `json:"error"`
}

// serveSharing answers a page's sharing state; a GitHub failure goes in a field, never in the status.
func (s *Service) serveSharing(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	cfg := s.Config.Current()
	gh := s.client(cfg, c.key)
	sh := newSharing(cfg, c, gh)
	view := sharingView{Published: []string{}}
	view.CrewSharing.Enabled = sh.fleet.CrewSharing.Enabled
	view.CrewSharing.ShareRepo = sh.repo
	view.CrewSharing.Sources = append([]string{}, sh.fleet.CrewSharing.Sources...)
	if gh == nil {
		writeJSON(w, http.StatusOK, view)
		return
	}
	view.Connected = true
	login, err := gh.Login(r.Context())
	view.Login = login
	if err != nil {
		view.LoginError = err.Error()
	}
	if sh.repo != "" {
		info, err := gh.Repo(r.Context(), sh.owner, sh.name)
		switch {
		case github.HTTPStatus(err) == http.StatusNotFound:
			view.Repo = map[string]bool{"exists": false}
		case err != nil:
			view.Repo = repoView{Error: err.Error()}
		default:
			view.Repo = repoView{Exists: true, Private: info.Private, Archived: info.Archived, Pushable: info.Pushable}
		}
		if l, ok := s.publishedListing(r.Context(), sh, k.folder); ok {
			view.PublishedError = l.err
			if l.noAccess {
				view.PublishedError = noAccessText(sh.repo)
			}
			for _, e := range l.entries {
				view.Published = append(view.Published, strings.TrimSuffix(e.Name, ".md"))
			}
		}
	}
	writeJSON(w, http.StatusOK, view)
}

// serveShareRepo creates the share repo, or adopts an existing one, and saves it as the fleet's.
func (s *Service) serveShareRepo(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.shareFleet(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Repo        string `json:"repo"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Owner       string `json:"owner"`
		Preview     bool   `json:"preview"`
		// Private is read by hand so a value that isn't a bool is a 400 naming it.
		Private json.RawMessage `json:"private"`
	}
	if !decode(w, r, &body) {
		return
	}
	ctx := r.Context()
	if body.Preview {
		s.previewReadme(w, body.Owner, body.Name)
		return
	}
	if body.Repo != "" {
		if !github.ValidRepo(body.Repo) {
			writeError(w, http.StatusBadRequest, body.Repo+" is not <owner>/<name>")
			return
		}
		sh.repo = body.Repo
		sh.owner, sh.name, _ = strings.Cut(body.Repo, "/")
		if _, ok := sh.checkRepo(w, ctx, "Checking the share repo"); !ok {
			return
		}
		s.saveShareRepo(w, sh.c.key, body.Repo)
		return
	}
	if body.Name == "" {
		body.Name = defaultRepo
	}
	if !github.ValidSegment(body.Name) {
		writeError(w, http.StatusBadRequest, body.Name+" is not a repository name")
		return
	}
	private, ok := boolField(w, body.Private, "private", false)
	if !ok {
		return
	}
	full, err := sh.gh.CreateRepo(ctx, body.Name, body.Description, private)
	if github.HTTPStatus(err) == http.StatusUnprocessableEntity {
		s.nameTaken(ctx, w, sh, body.Name)
		return
	}
	if err != nil {
		ghFailed(w, "Creating the share repo", body.Name, err)
		return
	}
	owner, name, _ := strings.Cut(full, "/")
	if _, err := sh.gh.PutFile(ctx, owner, name, "README.md", "Add README", []byte(readmeFor(full)), ""); err != nil {
		ghFailed(w, "Adding the README to "+full, full, err)
		return
	}
	s.saveShareRepo(w, sh.c.key, full)
}

// previewReadme answers the README a new repo of that name would start with, without calling GitHub.
func (s *Service) previewReadme(w http.ResponseWriter, owner, name string) {
	if name == "" {
		name = defaultRepo
	}
	if !github.ValidSegment(owner) || !github.ValidSegment(name) {
		writeError(w, http.StatusBadRequest, "owner and name must be GitHub names")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"readme": readmeFor(owner + "/" + name)})
}

// nameTaken answers a create that GitHub refused: offers the account's own repo of that name when it can be used.
func (s *Service) nameTaken(ctx context.Context, w http.ResponseWriter, sh *sharing, name string) {
	login, err := sh.gh.Login(ctx)
	if err != nil {
		ghFailed(w, "Creating the share repo", name, err)
		return
	}
	full := login + "/" + name
	info, err := sh.gh.Repo(ctx, login, name)
	switch {
	case github.HTTPStatus(err) == http.StatusNotFound:
		writeError(w, http.StatusConflict, "GitHub refused to create "+full+". Choose another name.")
	case err != nil:
		ghFailed(w, "Checking "+full, full, err)
	case repoProblem(info) != "":
		writeError(w, http.StatusConflict, full+" already exists and "+repoProblem(info)+". Choose another name.")
	default:
		writeJSON(w, http.StatusConflict, map[string]string{"error": full + " already exists. Use it, or choose another name.", "use_existing": full})
	}
}

func (s *Service) saveShareRepo(w http.ResponseWriter, fleet, repo string) {
	raw, _ := json.Marshal(repo)
	err := s.Config.SetFleetFields(fleet, config.FleetFields{CrewSharing: map[string]json.RawMessage{"share_repo": raw}})
	switch {
	case errors.Is(err, config.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]string{"share_repo": repo})
	}
}

// shareable is name's canonical file after the privacy checks, or the answer to give for one that can't be published.
func shareable(k *sharedKind, w http.ResponseWriter, sh *sharing, name string) ([]byte, bool) {
	data, ok := k.canonical(w, sh, name)
	if !ok {
		return nil, false
	}
	home, _ := os.UserHomeDir()
	paths := PublishPaths{AdmiralHome: sh.c.home, Home: home, CloneRoot: sh.fleet.CloneRoot, SearchRoots: sh.fleet.SearchRoots}
	if ref := CheckPublish(data, paths); ref != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": ref.Message, "check": ref.Check, "line": ref.Line})
		return nil, false
	}
	return data, true
}

func canonicalMember(w http.ResponseWriter, sh *sharing, name string) ([]byte, bool) {
	res := crew.Resolve(sh.c.layers(true))
	var found *crew.Member
	for i := range res.Members {
		if res.Members[i].Name == name {
			found = &res.Members[i]
		}
	}
	if found == nil {
		writeError(w, http.StatusNotFound, "crew member "+name+" not found")
		return nil, false
	}
	present, err := SidecarPresent(sh.c.crewDir(), name)
	switch {
	case err != nil:
		refuse(w, err)
		return nil, false
	case found.Layer != crew.LayerFleet:
		writeError(w, http.StatusConflict, "Built-in members can't be shared.")
		return nil, false
	case present || found.Shared != nil:
		writeError(w, http.StatusConflict, importText)
		return nil, false
	}
	data := CanonicalMemberBytes(*found)
	if _, ferr := crew.CheckFile(data, name); ferr != nil {
		writeError(w, http.StatusUnprocessableEntity, ferr.Message)
		return nil, false
	}
	return data, true
}

func (s *Service) scan(ctx context.Context, sh *sharing, data []byte) gitleaks.Result {
	return gitleaks.Runner{Env: sh.fleet.Environ(), Timeout: s.ScanTimeout}.Scan(ctx, data)
}

// scanRefusal answers a scan that found a secret or failed, with the rules and lines but never the text.
func scanRefusal(w http.ResponseWriter, res gitleaks.Result) {
	msg := "The secret scan failed: " + res.Error
	if res.State == gitleaks.Hit {
		var found []string
		for _, f := range res.Findings {
			found = append(found, fmt.Sprintf("%s on line %d", f.Rule, f.Line))
		}
		msg = "The secret scan found " + strings.Join(found, ", ") + ". Remove it and preview again."
	}
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": msg, "scan": res})
}

func sumOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Service) servePreview(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.shareFleet(w, r, true)
	if !ok || !sh.needRepo(w) {
		return
	}
	name, ok := k.name(w, r)
	if !ok {
		return
	}
	data, ok := shareable(k, w, sh, name)
	if !ok {
		return
	}
	ctx := r.Context()
	info, ok := sh.checkRepo(w, ctx, "Checking the share repo")
	if !ok {
		return
	}
	l, err := s.fetchListing(ctx, sh, k.folder)
	if err != nil {
		ghFailed(w, "Listing "+k.listed, sh.repo, err)
		return
	}
	out := map[string]any{"name": name, "path": k.folder + "/" + name + ".md", "repo": sh.repo, "private": info.Private, "bytes": string(data), "sha256": sumOf(data), "replaces_blob": nil}
	if _, replaces := l.blob(name); replaces {
		old, err := sh.gh.ReadFile(ctx, sh.owner, sh.name, k.folder+"/"+name+".md")
		switch {
		case errors.Is(err, github.ErrTooLarge):
			writeError(w, http.StatusUnprocessableEntity, "The published "+name+" is over 64 KiB, so Admiral won't show what it replaces.")
			return
		case github.HTTPStatus(err) == http.StatusNotFound:
			// Removed since the listing: this is a new file after all.
		case err != nil:
			ghFailed(w, "Reading the published "+name, sh.repo, err)
			return
		default:
			out["replaces_blob"] = old.Blob
			out["published_bytes"] = string(old.Bytes)
		}
	}
	if k.mentions != nil {
		out["mentions"] = k.mentions(sh, name, data)
	}
	res := s.scan(ctx, sh, data)
	out["scan"] = res
	if res.State == gitleaks.Hit || res.State == gitleaks.Failed {
		scanRefusal(w, res)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) serveShare(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.shareFleet(w, r, true)
	if !ok || !sh.needRepo(w) {
		return
	}
	name, ok := k.name(w, r)
	if !ok {
		return
	}
	var body struct {
		SHA256         string  `json:"sha256"`
		Repo           string  `json:"repo"`
		ReplacesBlob   *string `json:"replaces_blob"`
		SkipSecretScan bool    `json:"skip_secret_scan"`
		// Private is read by hand so a missing or non-bool value is a 400 naming it.
		Private json.RawMessage `json:"private"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !sumPattern.MatchString(body.SHA256) || (body.ReplacesBlob != nil && !blobPattern.MatchString(*body.ReplacesBlob)) {
		writeError(w, http.StatusBadRequest, "sha256 and replaces_blob must come from a preview")
		return
	}
	seen, ok := boolField(w, body.Private, "private", true)
	if !ok {
		return
	}
	if body.Repo != sh.repo {
		writeError(w, http.StatusConflict, "The share repo changed since the preview. Preview it again.")
		return
	}
	data, ok := shareable(k, w, sh, name)
	if !ok {
		return
	}
	ctx := r.Context()
	info, ok := sh.checkRepo(w, ctx, "Checking the share repo")
	if !ok {
		return
	}
	if info.Private != seen {
		writeError(w, http.StatusConflict, "The share repo's visibility changed since the preview. Preview it again.")
		return
	}
	if sumOf(data) != body.SHA256 {
		writeError(w, http.StatusConflict, k.changed)
		return
	}
	res := s.scan(ctx, sh, data)
	usable := res.State != gitleaks.Missing && res.State != gitleaks.TooOld
	switch {
	case body.SkipSecretScan && usable:
		writeError(w, http.StatusBadRequest, "skip_secret_scan is only for a missing or too old gitleaks")
		return
	case res.State == gitleaks.Hit || res.State == gitleaks.Failed:
		scanRefusal(w, res)
		return
	case !usable && !body.SkipSecretScan:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "No secret scan ran. Install gitleaks: " + res.Install, "scan": res})
		return
	}
	blob := ""
	if body.ReplacesBlob != nil {
		blob = *body.ReplacesBlob
	}
	sha, err := sh.gh.PutFile(ctx, sh.owner, sh.name, k.folder+"/"+name+".md", "Share "+k.noun+" "+name, data, blob)
	s.listings.invalidate(sh.c.key, sh.repo, k.folder)
	if status := github.HTTPStatus(err); status == http.StatusConflict || status == http.StatusUnprocessableEntity {
		writeError(w, http.StatusConflict, fileChanged)
		return
	} else if err != nil {
		if github.HTTPStatus(err) != http.StatusNotFound || !repoUnreadable(w, ctx, sh.gh, sh.owner, sh.name) {
			ghFailed(w, "Sharing "+name, sh.repo, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "repo": sh.repo, "path": k.folder + "/" + name + ".md", "commit_url": commitURL(sh.repo, sha)})
}

func (s *Service) servePublished(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.shareFleet(w, r, false)
	if !ok || !sh.needRepo(w) {
		return
	}
	name, ok := k.name(w, r)
	if !ok {
		return
	}
	file, err := sh.gh.ReadFile(r.Context(), sh.owner, sh.name, k.folder+"/"+name+".md")
	switch {
	case github.HTTPStatus(err) == http.StatusNotFound:
		if !repoUnreadable(w, r.Context(), sh.gh, sh.owner, sh.name) {
			writeError(w, http.StatusNotFound, name+" is not published in "+sh.repo)
		}
	case errors.Is(err, github.ErrTooLarge):
		writeError(w, http.StatusUnprocessableEntity, "The published "+name+" is over 64 KiB, so Admiral won't show it.")
	case err != nil:
		ghFailed(w, "Reading the published "+name, sh.repo, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"name": name, "repo": sh.repo, "bytes": string(file.Bytes), "blob": file.Blob})
	}
}

func (s *Service) serveUnpublish(k *sharedKind, w http.ResponseWriter, r *http.Request) {
	sh, ok := s.shareFleet(w, r, false)
	if !ok || !sh.needRepo(w) {
		return
	}
	name, ok := k.name(w, r)
	if !ok {
		return
	}
	var body struct {
		Blob string `json:"blob"`
		Repo string `json:"repo"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !blobPattern.MatchString(body.Blob) {
		writeError(w, http.StatusBadRequest, "blob must be the published file's blob from its GET")
		return
	}
	if body.Repo != sh.repo {
		writeError(w, http.StatusConflict, "The share repo changed since you looked. Reload and try again.")
		return
	}
	sha, err := sh.gh.DeleteFile(r.Context(), sh.owner, sh.name, k.folder+"/"+name+".md", "Unpublish "+k.noun+" "+name, body.Blob)
	s.listings.invalidate(sh.c.key, sh.repo, k.folder)
	switch status := github.HTTPStatus(err); {
	case status == http.StatusConflict || status == http.StatusUnprocessableEntity:
		writeError(w, http.StatusConflict, "The published file changed since you looked. Reload and try again.")
	case status == http.StatusNotFound && repoUnreadable(w, r.Context(), sh.gh, sh.owner, sh.name):
	case err != nil:
		ghFailed(w, "Unpublishing "+name, sh.repo, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"name": name, "repo": sh.repo, "commit_url": commitURL(sh.repo, sha)})
	}
}
