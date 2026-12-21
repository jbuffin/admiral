package commitments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
)

const (
	reasonEnded      = "the campaign ended"
	reasonUnfollowed = "stopped following"

	campaignCapName = "Ships per campaign"
)

// workCampaign is one pass over a campaign commitment. It never calls fire or the close-on-outcome helpers:
// the commitment stays open while its children launch and closes only when the campaign ends.
func (r *Runner) workCampaign(ctx context.Context, fleet string, c ledger.Commitment, now time.Time, earlier func(time.Time)) {
	if r.Campaign == nil {
		return
	}
	rd := r.Campaign(c.Trigger.Subject)
	if !rd.Found {
		r.withdraw(fleet, c, "ended")
		r.end(fleet, c, reasonUnfollowed)
		return
	}
	var launched, declined []string
	waiting := map[string]bool{}
	reasons := map[string]string{}
	for _, ch := range c.Children {
		reasons[ch.URL] = ch.Reason
		switch ch.State {
		case ledger.ChildLaunched, ledger.ChildFailed:
			launched = append(launched, ch.URL)
		case ledger.ChildDeclined:
			declined = append(declined, ch.URL)
		case ledger.ChildWaiting:
			waiting[ch.URL] = true
		}
	}
	proposing := r.Proposals != nil && r.Proposals.ChatOn(fleet)
	running := r.runningChildren(c)
	isFull := func() bool { return rd.MaxShips > 0 && running >= rd.MaxShips }
	in := campaigns.PlanInput{CampaignID: rd.ID, Campaign: rd.Campaign, Followed: rd.Followed, Launched: launched, Declined: declined, Held: !proposing || r.fleetHeld(fleet) || isFull()}
	if c.Proposal != nil {
		in.Proposed = c.Proposal.URL
	}
	plan := campaigns.Decide(in)
	switch plan.End {
	case campaigns.Ended:
		r.withdraw(fleet, c, "ended")
		r.end(fleet, c, reasonEnded)
		return
	case campaigns.Unfollowed:
		r.withdraw(fleet, c, "ended")
		r.end(fleet, c, reasonUnfollowed)
		return
	}
	events := c.ChildEvents
	if plan.Withdraw != "" {
		if r.withdraw(fleet, c, "not ready") {
			events++
		}
	} else if c.Proposal != nil && proposing {
		events += r.answerProposal(ctx, fleet, c, rd, isFull(), capText(running, rd.MaxShips), now, earlier)
		// A Yes may have just taken a slot.
		running = r.runningChildren(c)
	}
	// An open proposal needs room for its resolution.
	reserved := 0
	if c.Proposal != nil {
		reserved = 1
	}
	// held is the reason this pass's last cap or wait hold gave; the commitment records it once per change, never per child.
	held := ""
	for _, ch := range plan.Launch {
		if ctx.Err() != nil {
			return
		}
		full := isFull()
		// A waiting child is not tried while the campaign is full, so it has learned nothing new to record.
		if full && waiting[ch.URL] {
			held = capText(running, rd.MaxShips)
			continue
		}
		// A launch can record a wait and then the launch itself.
		if events+2+reserved > ledger.MaxChildEvents {
			r.tooLarge(fleet, c)
			return
		}
		// A held child makes no launch and needs no re-poll: a ship's status change wakes the next pass.
		if full {
			held = capText(running, rd.MaxShips)
			if r.Ledger.ChildWaiting(fleet, c.ID, ch.URL, "") == nil {
				events++
			}
			continue
		}
		recorded, occupies, why := r.launchChild(ctx, fleet, c, rd, ch, waiting[ch.URL], reasons[ch.URL], false, now, earlier)
		events += recorded
		if occupies {
			running++
		}
		if why != "" {
			held = why
		}
	}
	if !sameWait(c.HeldReason, held) {
		_ = r.Ledger.Held(fleet, c.ID, held)
	}
	// This pass's launches may have filled the campaign since the plan was made.
	if plan.Propose != nil && c.Proposal == nil && !isFull() {
		r.propose(ctx, fleet, c, rd.Campaign.Root.Title, *plan.Propose, events)
	}
}

// capText is the reason a full campaign gives; the commitment records it once per change of text, so a count that moves costs no per-child event.
func capText(running, max int) string {
	return fmt.Sprintf("%s: %d of %d running", campaignCapName, running, max)
}

// runningChildren counts this campaign's ships that hold one of its slots, With-you ones included.
func (r *Runner) runningChildren(c ledger.Commitment) int {
	urls := map[string]bool{}
	for _, ch := range c.Children {
		urls[ch.URL] = true
	}
	// A Yes in this pass has launched a child the commitment read at the start does not show as launched.
	if c.Proposal != nil {
		urls[c.Proposal.URL] = true
	}
	n := 0
	for url := range urls {
		if r.running(c.ID, url) {
			n++
		}
	}
	return n
}

func (r *Runner) running(commitment, url string) bool {
	ship, ok := r.Ships.Holder("commitment:" + commitment + ":" + url)
	return ok && isRunning(ship.Status)
}

func isRunning(status string) bool {
	return status == "underway" || status == "needs_you" || status == "standing_by"
}

// fleetHeld reports whether a With-you child is being worked or asked about in the fleet, across all its campaign commitments.
func (r *Runner) fleetHeld(fleet string) bool {
	list, err := r.Ledger.Commitments(fleet)
	if err != nil {
		return true
	}
	for _, o := range list {
		if o.Trigger.Kind != ledger.TriggerCampaign {
			continue
		}
		if o.Proposal != nil {
			return true
		}
		for _, ch := range o.Children {
			if ch.State != ledger.ChildLaunched || ch.Mode != ledger.ModeWithYou {
				continue
			}
			if r.running(o.ID, ch.URL) {
				return true
			}
		}
	}
	return false
}

// propose asks the engineer about a With-you child; events is how many child events the commitment holds.
func (r *Runner) propose(ctx context.Context, fleet string, c ledger.Commitment, campaign string, ch campaigns.Child, events int) {
	if ctx.Err() != nil {
		return
	}
	// The proposal and its resolution each record an event.
	if events+2 > ledger.MaxChildEvents {
		r.tooLarge(fleet, c)
		return
	}
	n := 1
	for _, k := range c.Children {
		if k.URL == ch.URL {
			n = k.Proposals + 1
		}
	}
	sum := sha256.Sum256([]byte(ch.URL))
	p := Proposal{ID: fmt.Sprintf("campaign-%s-%s-%d", c.ID, hex.EncodeToString(sum[:2]), n), Title: fmt.Sprintf("Start %s with you? (%s)", childName(ch), campaign), Child: ch.URL}
	if r.Proposals.Propose(fleet, p) != nil {
		return
	}
	if r.Ledger.ChildProposed(fleet, c.ID, ch.URL, p.ID) != nil {
		r.Proposals.Withdraw(fleet, p.ID)
	}
}

func childName(ch campaigns.Child) string {
	if ch.Title == "" {
		return ch.URL
	}
	return ch.Title
}

func (r *Runner) tooLarge(fleet string, c ledger.Commitment) {
	if !c.Shown && r.post(fleet, c, OutcomeTooLarge, "", "this campaign has too many children to work on unattended; start the rest by hand") == nil {
		_ = r.Ledger.MarkShown(fleet, c.ID)
	}
}

// withdraw removes the commitment's open question and records why; it reports whether it recorded an event.
func (r *Runner) withdraw(fleet string, c ledger.Commitment, reason string) bool {
	if c.Proposal == nil || r.Proposals == nil {
		return false
	}
	r.Proposals.Withdraw(fleet, c.Proposal.QuestionID)
	return r.Ledger.ChildWithdrawn(fleet, c.ID, c.Proposal.URL, reason) == nil
}

// answerProposal acts on the engineer's answer to the open proposal and returns how many child events it recorded.
func (r *Runner) answerProposal(ctx context.Context, fleet string, c ledger.Commitment, rd campaigns.Read, full bool, capReason string, now time.Time, earlier func(time.Time)) int {
	url := c.Proposal.URL
	switch r.Proposals.Reply(fleet, c.Proposal.QuestionID) {
	case ProposalNo:
		if r.Ledger.ChildDeclined(fleet, c.ID, url) != nil {
			return 0
		}
		r.Proposals.Withdraw(fleet, c.Proposal.QuestionID)
		return 1
	case ProposalGone:
		if r.Ledger.ChildWithdrawn(fleet, c.ID, url, "question removed") != nil {
			return 0
		}
		return 1
	case ProposalYes:
		i := slices.IndexFunc(rd.Campaign.Ready, func(n *campaigns.Node) bool { return n.URL == url })
		if i < 0 {
			return 0
		}
		n := rd.Campaign.Ready[i]
		// A full campaign keeps the answer; a ship change wakes the next pass. A ship already holding the child takes no new slot.
		if _, held := r.Ships.Holder("commitment:" + c.ID + ":" + url); full && !held {
			r.holdProposal(fleet, c, capReason)
			return 0
		}
		events, _, why := r.launchChild(ctx, fleet, c, rd, campaigns.Child{Campaign: rd.ID, URL: n.URL, Title: n.Title, Skill: n.Skill}, false, "", true, now, earlier)
		// A wait or a cancel keeps the answer and says why; anything recorded settles the proposal.
		if events > 0 {
			r.Proposals.Withdraw(fleet, c.Proposal.QuestionID)
		} else if why != "" {
			r.holdProposal(fleet, c, why)
		}
		return events
	}
	return 0
}

// holdProposal records why the engineer's Yes has not started its child, unless the proposal already says so.
func (r *Runner) holdProposal(fleet string, c ledger.Commitment, reason string) {
	if sameWait(c.Proposal.Held, reason) {
		return
	}
	_ = r.Ledger.ProposalHeld(fleet, c.ID, c.Proposal.URL, reason)
}

// launchChild launches one child, a Without-you child in autopilot or a With-you child the engineer said Yes to.
// It returns how many child events it recorded, whether the child's ship now takes one of the campaign's slots,
// and the reason a cap or wait holds the launch ("" when none does).
func (r *Runner) launchChild(ctx context.Context, fleet string, c ledger.Commitment, rd campaigns.Read, ch campaigns.Child, wasWaiting bool, heldFor string, withYou bool, now time.Time, earlier func(time.Time)) (int, bool, string) {
	key := "commitment:" + c.ID + ":" + ch.URL
	mode := ledger.ModeWithoutYou
	if withYou {
		mode = ledger.ModeWithYou
	}
	if held, ok := r.Ships.Holder(key); ok {
		return r.childLaunched(fleet, c, ch.URL, held, mode), isRunning(held.Status), ""
	}
	o := rd.Orders[ch.URL]
	skill := launcher.Skill{Kind: ch.Skill.Kind, Name: ch.Skill.Name}
	if skill.Kind == "" {
		skill.Kind = "none"
	}
	req := launcher.Request{
		Fleet: fleet, Harness: c.Harness, Clone: true, CloneRepo: o.CloneRepo,
		Skill:  skill,
		Source: config.ReservedSourceKey, OrderID: rd.ID + "/" + ch.URL, Text: o.Text,
		Via: c.Via, CommitmentKey: key, Autopilot: !withYou, QuietGate: !withYou,
		// To AdmiralBot a ship of another fleet is only that fleet, so a refusal's text names no foreign ship.
		ByFleet: fleet,
	}
	// The launcher runs this under its lock, so a cancel that lands before it launches nothing.
	cancelled := false
	req.Before = func(string) error {
		if r.open(fleet, c.ID) {
			return nil
		}
		cancelled = true
		return errors.New("the commitment was canceled")
	}
	ship, lerr := r.Ships.Launch(ctx, req)
	switch {
	case lerr != nil && cancelled:
		return 0, false, ""
	case lerr != nil && lerr.Wait != "":
		earlier(now.Add(pollEvery))
		why := waitReason(lerr)
		// The reason belongs to the commitment; the child records only that it waits, and drops a reason of its own it carried.
		return r.holdChild(fleet, c, ch.URL, wasWaiting, heldFor, "", withYou), false, why
	case lerr != nil && lerr.Cause == launcher.CauseRiskUnaccepted:
		// The gate's Inbox item is the only notice; the child starts on a later tick once the risks are accepted.
		earlier(now.Add(pollEvery))
		return 0, false, ""
	case lerr != nil && lerr.Cause == launcher.CauseIssueHeld && lerr.HeldStation != "":
		// The child stays launchable: it goes out once the other station's claim is gone.
		earlier(now.Add(pollEvery))
		what := "issue"
		if strings.HasPrefix(lerr.Msg, "this PR ") {
			what = "PR"
		}
		why := "Another station holds this " + what + ": " + lerr.HeldStation
		if withYou {
			return 0, false, why
		}
		return r.holdChild(fleet, c, ch.URL, wasWaiting, heldFor, why, withYou), false, ""
	case lerr != nil:
		// The child is recorded as failed so it is never retried; the engineer can start it by hand.
		if r.postChild(fleet, c, OutcomeCantRun, ch.URL, "", lerr.Msg) != nil {
			return 0, false, ""
		}
		if r.Ledger.ChildFailed(fleet, c.ID, ch.URL, lerr.Msg) != nil {
			return 0, false, ""
		}
		return 1, false, ""
	}
	return r.childLaunched(fleet, c, ch.URL, ship, mode), true, ""
}

// holdChild records that a child waits, with a reason of its own only when the hold is about that child; it returns the events recorded.
// A child already waiting for the same reason records nothing, and a With-you child keeps its answer on the open proposal, which a waiting event would clear.
func (r *Runner) holdChild(fleet string, c ledger.Commitment, url string, wasWaiting bool, heldFor, reason string, withYou bool) int {
	if withYou || (wasWaiting && sameWait(heldFor, reason)) {
		return 0
	}
	if r.Ledger.ChildWaiting(fleet, c.ID, url, reason) != nil {
		return 0
	}
	return 1
}

// waitReason is the text a held launch shows: the station cap's own message names the cap and its count, which the generic wait text does not.
func waitReason(lerr *launcher.Error) string {
	if lerr.Cause == launcher.CauseCap && lerr.Msg != "" {
		return lerr.Msg
	}
	return lerr.Wait
}

func (r *Runner) childLaunched(fleet string, c ledger.Commitment, url string, ship ShipRef, mode string) int {
	// The ship exists, so the child is recorded even when its card cannot be written: otherwise the next pass launches again.
	if err := r.postChild(fleet, c, OutcomeLaunched, url, ship.Session, ""); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: commitment %s launched %s but its chat card cannot be written: %v\n", c.ID, ship.Session, err)
	}
	if r.Ledger.ChildLaunchedAs(fleet, c.ID, url, ship.Session, mode) != nil {
		return 0
	}
	return 1
}

func (r *Runner) postChild(fleet string, c ledger.Commitment, outcome, url, ship, why string) error {
	sum := sha256.Sum256([]byte(url))
	id := "commitment-" + c.ID + "-" + outcome + "-" + hex.EncodeToString(sum[:4])
	return r.Cards.PostCard(fleet, Card{ID: id, Commitment: c.ID, Text: c.Text, Outcome: outcome, Ship: ship, Why: why, Child: url})
}

func (r *Runner) end(fleet string, c ledger.Commitment, why string) {
	if r.post(fleet, c, OutcomeEnded, "", why) == nil {
		_ = r.Ledger.Done(fleet, c.ID, why)
	}
}
