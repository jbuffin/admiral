package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// serveMerge is the engineer's Merge act on a moored ship; the poll merges the same way for a ship with auto-merge on.
func (s *Service) serveMerge(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	var body struct {
		UpTo string `json:"upTo"`
		PR   string `json:"pr"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	merging, method, refused := s.merge(r.Context(), session, mergeTarget{upTo: body.UpTo, pr: body.PR})
	if refused != nil {
		writeError(w, refused.status, refused.msg)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"merged": merging, "method": method})
}

// mergeTarget is what one merge is asked to land.
type mergeTarget struct {
	upTo, pr string
	auto     bool                   // asked by the poll, not the engineer's click
	seen     map[string]moor.Status // the polled statuses an auto attempt was started on
}

// mergeRefusal is why nothing was confirmed merged, as the Merge route answers it.
type mergeRefusal struct {
	status int
	msg    string
	quiet  bool // the poll logs nothing: it passes by itself, or is logged already
}

func refuseMerge(status int, msg string) ([]string, string, *mergeRefusal) {
	return nil, "", &mergeRefusal{status: status, msg: msg}
}

func refuseQuietly(status int, msg string) ([]string, string, *mergeRefusal) {
	return nil, "", &mergeRefusal{status: status, msg: msg, quiet: true}
}

// merge is the one way a moored ship's pull requests are merged.
func (s *Service) merge(ctx context.Context, session string, t mergeTarget) ([]string, string, *mergeRefusal) {
	if !s.startMerge(session) {
		return refuseQuietly(http.StatusConflict, "a merge or branch update of ship "+session+" is already under way")
	}
	defer s.endMerge(session)
	if !s.startWaking(session) {
		return refuseQuietly(http.StatusConflict, "ship "+session+" is waking")
	}
	defer s.endWaking(session) // a wake waits out the merge
	// Read after both slots are held, so a wake that just finished can't leave a stale record.
	rec, ok := s.mooredRecord(session)
	if !ok {
		if _, live := s.find(session); live {
			return refuseQuietly(http.StatusConflict, "ship "+session+" is not moored, and only a moored ship can be merged")
		}
		return refuseQuietly(http.StatusNotFound, "ship "+session+" not found")
	}
	if t.auto && !s.autoMerges(rec, s.campaignSwitches(rec.Fleet)) { // turned off since the poll looked
		return refuseQuietly(http.StatusConflict, "ship "+session+" has auto-merge off")
	}
	// From here rec holds only the ship's own pull requests: one it reviews is never merged.
	mixed := len(rec.Reviewing) > 0
	rec.PRs, rec.Reviewing = ownPRs(rec), nil
	if mixed && len(rec.PRs) == 0 {
		return refuseMerge(http.StatusConflict, "ship "+session+" reviews a pull request, and a review ship does not merge it")
	}
	if t.upTo != "" && !slices.Contains(rec.PRs, t.upTo) {
		return refuseMerge(http.StatusBadRequest, "upTo is not one of ship "+session+"'s pull requests")
	}
	if t.pr != "" && !slices.Contains(rec.PRs, t.pr) {
		return refuseMerge(http.StatusBadRequest, "pr is not one of ship "+session+"'s pull requests")
	}
	var gh moor.GitHub
	if s.GitHub != nil {
		gh = s.GitHub(rec.Fleet)
	}
	if gh == nil {
		return refuseMerge(http.StatusConflict, "the fleet has no GitHub source to merge with")
	}
	// The PRs that were checked are the PRs that get merged: only the client's own host, and the argv URL is rebuilt from the parts.
	for _, pr := range rec.PRs {
		if host, _, _, ok := moor.ParsePR(pr); !ok || !strings.EqualFold(host, gh.Host()) {
			return refuseMerge(http.StatusUnprocessableEntity, "the pull request is not on the fleet's GitHub host, so it is not merged")
		}
	}

	if t.auto {
		var left []string
		for _, pr := range rec.PRs {
			pointedAt, err := s.launchedOn(ctx, gh, session, pr)
			if err != nil {
				return refuseMerge(http.StatusBadGateway, "cannot read the pull request's stack on GitHub, so nothing is merged: "+err.Error())
			}
			if pointedAt {
				left = append(left, pr)
			}
		}
		rec.PRs = without(rec.PRs, left)
		if slices.Contains(left, t.pr) || len(left) > 0 && len(rec.PRs) == 0 {
			return refuseMerge(http.StatusConflict, "auto-merge leaves the pull request: "+launchedOnWhy)
		}
		mixed = mixed || len(left) > 0 // what is left may sit on one that was dropped
	}

	// What gets merged, and as what: the one PR, one PR of independent PRs, or GitHub's stack.
	merging, stackNumber, stacked := rec.PRs, 0, false
	if len(rec.PRs) > 1 || mixed {
		shape, err := moor.ReadShape(ctx, gh, rec.PRs)
		if err != nil {
			return refuseMerge(http.StatusBadGateway, "cannot read how the pull requests relate on GitHub, so nothing is merged: "+err.Error())
		}
		switch shape.Kind {
		case moor.ShapeStacked:
			if t.pr != "" {
				return refuseMerge(http.StatusConflict, "these pull requests are one stack on GitHub, and a stack merges whole, so name no pr")
			}
			if t.upTo != "" && t.upTo != shape.PRs[len(shape.PRs)-1] {
				return refuseMerge(http.StatusBadRequest, "Merge up to is not available; the whole stack merges")
			}
			stackNumber, stacked = shape.StackNumber, true
		case moor.ShapeIndependent:
			if t.pr == "" && len(rec.PRs) > 1 {
				return refuseMerge(http.StatusConflict, "these pull requests are independent, so name the one to merge with pr")
			}
			if t.pr != "" {
				merging = []string{t.pr}
			}
		case moor.ShapeChained:
			return refuseMerge(http.StatusConflict, "these pull requests are chained but not a stack on GitHub; stack it on GitHub first, then merge")
		default:
			return refuseMerge(http.StatusConflict, "these pull requests are neither one GitHub stack nor independent of each other, so they are not merged")
		}
	}

	// The last poll may be minutes old: look again before any gh merge runs.
	fresh, err := gh.PullRequests(ctx, merging)
	if err != nil {
		return refuseMerge(http.StatusBadGateway, "cannot check the pull request before merging: "+err.Error())
	}
	if stacked {
		s.checkStackBase(ctx, rec.Fleet, gh, rec, fresh)
	}
	open := 0
	for _, url := range merging {
		st, found := fresh[url]
		if stacked && found && st.State != "OPEN" {
			continue // a stack whose lower layers already merged still merges the rest
		}
		open++
		if t.auto && !s.openedByShip(session, st) {
			return refuseMerge(http.StatusConflict, "the pull request is not one the ship opened, so auto-merge leaves it")
		}
		if !landable(st, found) {
			return refuseMerge(http.StatusConflict, "the pull request is short of Admiral's merge bar: GitHub would refuse it, or a check is failing or running")
		}
	}
	if open == 0 {
		return refuseMerge(http.StatusConflict, "no pull request of the stack is open, so there is nothing to merge")
	}
	_, repo, number, _ := moor.ParsePR(merging[0])
	method, err := s.mergeMethod(ctx, gh, rec.Fleet, repo)
	if err != nil {
		return refuseMerge(http.StatusBadGateway, err.Error())
	}

	if stacked { // gh stack merge cannot pin heads, so they are read once more right before it
		again, err := gh.PullRequests(ctx, merging)
		if err != nil {
			return refuseMerge(http.StatusBadGateway, "cannot check the pull request before merging: "+err.Error())
		}
		for _, url := range merging {
			if now, found := again[url]; !found || now.Head != fresh[url].Head {
				return refuseMerge(http.StatusConflict, "a pull request of the stack got a new commit while Admiral was checking it, so nothing is merged")
			}
		}
	}

	// The merge outlives a client that hangs up: stopping gh midway would leave its result unknown.
	if stacked {
		err = gh.MergeStack(context.WithoutCancel(ctx), repo, stackNumber, method)
	} else {
		err = gh.MergePR(context.WithoutCancel(ctx), "https://"+gh.Host()+"/"+repo+"/pull/"+number, method, fresh[merging[0]].Head)
	}
	if err != nil && t.auto { // noted before the slots are released, so no poll slips in between
		s.noteAutoFailed(session, merging, t.seen)
	}
	switch {
	case errors.Is(err, moor.ErrMergeTimeout):
		s.RefreshMoored() // it may have merged
		return refuseQuietly(http.StatusGatewayTimeout, err.Error())
	case err != nil:
		s.forgetMergeMethods(rec.Fleet, repo, method) // a repo that stopped allowing the method is learned again
		what := "pull request " + number
		if stacked {
			what = "stack " + strconv.Itoa(stackNumber)
		}
		fmt.Fprintf(s.log(), "admiral: ship %s: merging %s failed: %s\n", session, what, strings.Join(strings.Fields(strings.Map(noControl, err.Error())), " "))
		return refuseQuietly(http.StatusBadGateway, err.Error())
	}
	fields := map[string]any{"prs": merging, "method": method}
	if t.auto {
		fields["auto"] = true
	}
	s.record(outcomes.Record{Ship: session, Event: "merged", Fields: fields}, nil)
	s.RefreshMoored()
	return merging, method, nil
}

// repoMethods is what GitHub says of a repository: its default merge method and the methods it allows, in the order merge, squash, rebase.
type repoMethods struct {
	def     string
	allowed []string
}

// effectiveMethod is the method a merge of the fleet's repository uses: the one the fleet saved when GitHub allows it, else GitHub's default.
func effectiveMethod(cfg *config.Config, fleet, repo string, rm repoMethods) string {
	if f, ok := cfg.Fleet(fleet); ok {
		for saved, method := range f.MergeMethods {
			if strings.EqualFold(saved, repo) && slices.Contains(rm.allowed, method) {
				return method
			}
		}
	}
	return rm.def
}

// mergeMethod is the method a merge of the repository uses, from the cache or else asked of GitHub.
func (s *Service) mergeMethod(ctx context.Context, gh moor.GitHub, fleet, repo string) (string, error) {
	s.mooredMu.Lock()
	rm, ok := s.mergeMethods[methodKey(fleet, repo)]
	s.mooredMu.Unlock()
	if !ok {
		def, allowed, err := gh.DefaultMergeMethod(ctx, repo)
		if err != nil {
			return "", err
		}
		rm = repoMethods{def: def, allowed: allowed}
		s.setMergeMethods(fleet, repo, rm)
	}
	return effectiveMethod(s.Launcher.Config(), fleet, repo, rm), nil
}

func (s *Service) startMerge(session string) bool {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if s.merging[session] {
		return false
	}
	if s.merging == nil {
		s.merging = map[string]bool{}
	}
	s.merging[session] = true
	return true
}

func (s *Service) endMerge(session string) {
	s.mooredMu.Lock()
	delete(s.merging, session)
	s.mooredMu.Unlock()
}

func (s *Service) mergeGuarded(h http.Handler) http.Handler {
	if s.MergeGuard == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusForbidden, "merging is not available")
		})
	}
	return s.MergeGuard(h)
}

// noControl turns a control character into a space, so a gh message cannot write one into the log.
func noControl(r rune) rune {
	if unicode.IsControl(r) {
		return ' '
	}
	return r
}

// serveUpdateBranch is the engineer's Update branch act: gh merges the PR's base into its head. Like Merge, it runs only on this request.
func (s *Service) serveUpdateBranch(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	var body struct {
		PR string `json:"pr"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	if !s.startMerge(session) {
		writeError(w, http.StatusConflict, "a merge or branch update of ship "+session+" is already under way")
		return
	}
	defer s.endMerge(session)
	if !s.startWaking(session) {
		writeError(w, http.StatusConflict, "ship "+session+" is waking")
		return
	}
	defer s.endWaking(session)
	rec, ok := s.mooredRecord(session)
	if !ok {
		if _, live := s.find(session); live {
			writeError(w, http.StatusConflict, "ship "+session+" is not moored, and only a moored ship's branch can be updated")
			return
		}
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	if len(rec.Reviewing) > 0 {
		writeError(w, http.StatusConflict, "ship "+session+" reviews a pull request, and a review ship does not update its branch")
		return
	}
	if !slices.Contains(rec.PRs, body.PR) {
		writeError(w, http.StatusBadRequest, "pr is not one of ship "+session+"'s pull requests")
		return
	}
	var gh moor.GitHub
	if s.GitHub != nil {
		gh = s.GitHub(rec.Fleet)
	}
	if gh == nil {
		writeError(w, http.StatusConflict, "the fleet has no GitHub source to update the branch with")
		return
	}
	host, repo, number, ok := moor.ParsePR(body.PR)
	if !ok || !strings.EqualFold(host, gh.Host()) {
		writeError(w, http.StatusUnprocessableEntity, "the pull request is not on the fleet's GitHub host, so its branch is not updated")
		return
	}
	url := "https://" + gh.Host() + "/" + repo + "/pull/" + number

	fresh, err := gh.PullRequests(r.Context(), []string{body.PR})
	if err != nil {
		writeError(w, http.StatusBadGateway, "cannot check the pull request before updating its branch: "+err.Error())
		return
	}
	if st, found := fresh[body.PR]; !found || st.State != "OPEN" || st.MergeState != "BEHIND" {
		writeError(w, http.StatusConflict, "the pull request is not behind its base, so there is no branch to update")
		return
	}
	detail, err := gh.PullRequestDetail(r.Context(), body.PR)
	if err != nil {
		writeError(w, http.StatusBadGateway, "cannot read the pull request before updating its branch: "+err.Error())
		return
	}
	if detail.Stack != nil {
		writeError(w, http.StatusConflict, "the pull request is a layer of a GitHub stack, which is fixed as a stack, so its branch is not updated")
		return
	}

	// Like a merge, the update outlives a client that hangs up: stopping gh midway would leave its result unknown.
	err = gh.UpdateBranch(context.WithoutCancel(r.Context()), url)
	switch {
	case errors.Is(err, moor.ErrMergeTimeout):
		s.RefreshMoored()
		writeError(w, http.StatusGatewayTimeout, err.Error())
		return
	case err != nil:
		fmt.Fprintf(s.log(), "admiral: ship %s: updating the branch of pull request %s failed: %s\n", session, number, strings.Join(strings.Fields(strings.Map(noControl, err.Error())), " "))
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.RefreshMoored()
	writeJSON(w, http.StatusAccepted, map[string]any{"updated": true})
}
