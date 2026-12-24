// Package autopilotgate decides whether a harness may carry autopilot mode in a fleet:
// when its guard probe passed there, or the fleet's acceptance of its risks counts.
package autopilotgate

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/standing"
)

// Refusal is the error Check returns for a harness whose guard is not proven.
type Refusal struct {
	Fleet   string // the fleet's key
	Harness string
}

func (e *Refusal) Error() string {
	return fmt.Sprintf("autopilot is not proven on %s in fleet %s: its guard probe has not passed", e.Harness, e.Fleet)
}

// AcceptanceRefusal is the error Check returns for a harness that has risks to accept and no acceptance that counts.
type AcceptanceRefusal struct {
	Fleet    string // the fleet's key
	Harness  string
	Platform string // a GOOS value
}

// The message starts with "autopilot" so the routine form puts it under what the routine does.
func (e *AcceptanceRefusal) Error() string {
	return fmt.Sprintf("autopilot is not allowed on %s in fleet %s: %s", e.Harness, e.Fleet, unaccepted(e.Harness, e.Platform))
}

// MissingAcceptance marks a refusal the fleet's acceptance would lift, for the launcher, which cannot import this package.
func (e *AcceptanceRefusal) MissingAcceptance() bool { return true }

func unaccepted(harness, platform string) string {
	place := "the Mac"
	switch platform {
	case "windows":
		place = "Windows"
	case "linux":
		place = "Linux"
	}
	return fmt.Sprintf("nobody has accepted %s's risks on %s", harness, place)
}

var platform = runtime.GOOS

// SetPlatform makes the gates read another platform's acceptance, and returns the undo. Only tests call it.
func SetPlatform(goos string) (restore func()) {
	prev := platform
	platform = goos
	return func() { platform = prev }
}

// accepted reports whether the fleet's acceptance stands in for harness's guards. A harness with no risk list has
// nothing to accept, though an empty list counts as accepted to riskaccept.
func accepted(home, fleetKey, harness string) bool {
	if len(riskaccept.Risks(harness, platform)) == 0 {
		return false
	}
	st, err := (&riskaccept.Store{Home: home}).State(fleetKey, harness, platform)
	return err == nil && st.Counts
}

// guard returns nil when the guard is Proven or acceptance stands in for it.
func guard(home, fleetKey, harness string) error {
	switch {
	case Proven(home, fleetKey, harness) || accepted(home, fleetKey, harness):
		return nil
	case len(riskaccept.Risks(harness, platform)) > 0:
		return &AcceptanceRefusal{Fleet: fleetKey, Harness: harness, Platform: platform}
	}
	return &Refusal{Fleet: fleetKey, Harness: harness}
}

// Proven reports whether the guard probe passed for harness in the fleet, against the
// last harness version detected there. It reads the store fresh each time, and an
// unreadable or corrupt store is not proven.
func Proven(home, fleetKey, harness string) bool {
	// The store may only narrow what the code allows.
	if !slices.Contains(probes.GuardHarnesses(), harness) {
		return false
	}
	return capabilities.Open(home).Proven(fleetKey, harness, capabilities.AutopilotGuard)
}

// RestrictedCapable reports whether some harness of the fleet can run a restricted ship: both
// restricted capabilities proven, plus the guard and the fleet's advisor that every restricted ship
// runs with, on a platform that has the sandbox. It reads the store fresh, and an unreadable store is not capable.
func RestrictedCapable(home string, fleet config.Fleet) bool {
	if standing.RestrictedGap(computer.GOOS()) != "" {
		return false
	}
	store := capabilities.Open(home)
	for _, h := range probes.RestrictedHarnesses() {
		if _, ok := fleet.Harness(h); !ok {
			continue
		}
		if store.Proven(fleet.Key, h, capabilities.RestrictedSandbox) && store.Proven(fleet.Key, h, capabilities.RestrictedAllow) && Proven(home, fleet.Key, h) {
			ok, _ := Advisor(fleet, store)
			return ok
		}
	}
	return false
}

// AdvisorRefusal is the error Check returns for a fleet with no judge harness, which
// every autopilot ship's advisor runs on.
type AdvisorRefusal struct {
	Fleet   string // the fleet's key
	Harness string
	Reason  string
}

func (e *AdvisorRefusal) Error() string {
	return fmt.Sprintf("autopilot is not proven on %s in fleet %s: its advisor is not proven (%s)", e.Harness, e.Fleet, e.Reason)
}

// Advisor reports whether the fleet has a judge harness to run the advisor on, and why
// not when it has none. It is computed from the store on every call and never stored: it
// depends on every harness of the fleet, so a stored row would go stale.
func Advisor(fleet config.Fleet, store *capabilities.Store) (ok bool, reason string) {
	_, err := judge.Choose(fleet, store)
	if err == nil {
		return true, ""
	}
	var none *judge.NoJudgeHarness
	if errors.As(err, &none) {
		return false, none.Reason
	}
	return false, err.Error()
}

// AdvisorStatus is the Advisor row's state: not checked until some harness of the fleet
// has a stored judge result, then passed (naming the judge harness) or failed with the
// reason. The gate refuses in every state but passed.
func AdvisorStatus(fleet config.Fleet, store *capabilities.Store) (capabilities.Status, string) {
	choice, err := judge.Choose(fleet, store)
	if err == nil {
		return capabilities.Passed, "the fleet's judge harness is " + choice.Name
	}
	for _, h := range fleet.Harnesses {
		snap, _ := store.Snapshot(fleet.Key, h.Name)
		for _, id := range []capabilities.ID{capabilities.JudgeNoTools, capabilities.JudgeNoNetwork} {
			if snap.States[id].Result != nil {
				_, reason := Advisor(fleet, store)
				return capabilities.Failed, reason
			}
		}
	}
	return capabilities.NotChecked, ""
}

// Check returns nil when the guard is Proven, or accepted risks stand in for it, and the fleet has an advisor.
// Otherwise it returns a *Refusal or *AcceptanceRefusal (guard first) or an *AdvisorRefusal. It posts one Inbox
// notice for a *Refusal or *AdvisorRefusal, unless an open one already says the same; a missing acceptance has its
// own Inbox item, which the launch posts.
func Check(home string, fleet config.Fleet, harness string) error {
	err := CheckQuiet(home, fleet, harness)
	var unproven *Refusal
	var advisor *AdvisorRefusal
	switch {
	case errors.As(err, &unproven):
		title := fmt.Sprintf("Couldn't launch unattended on %s: guard not proven", titleCase(harness))
		body := fmt.Sprintf("Fleet %s (%s): the guard probe has not passed for %s, so autopilot is not allowed there. Run the capability check for it, then launch again.", fleet.Name, fleet.Key, harness)
		postOnce(home, title, body)
	case errors.As(err, &advisor):
		title := fmt.Sprintf("Couldn't launch unattended on %s: advisor not proven", titleCase(harness))
		body := fmt.Sprintf("Fleet %s (%s): no harness in the fleet is proven for judge calls, so the advisor has nothing to run on and autopilot is not allowed. %s. Run the capability check, then launch again.", fleet.Name, fleet.Key, advisor.Reason)
		postOnce(home, title, body)
	}
	return err
}

// CheckQuiet is Check without the Inbox notice, for a launch whose refusal is shown another way.
func CheckQuiet(home string, fleet config.Fleet, harness string) error {
	if err := guard(home, fleet.Key, harness); err != nil {
		return err
	}
	if ok, reason := Advisor(fleet, capabilities.Open(home)); !ok {
		return &AdvisorRefusal{Fleet: fleet.Key, Harness: harness, Reason: reason}
	}
	return nil
}

func postOnce(home, title, body string) {
	if !noticeOpen(home, title, body) {
		// The refusal stands whether or not the notice lands.
		_, _ = inbox.WriteNotice(home, title, body)
	}
}

func noticeOpen(home, title, body string) bool {
	for _, it := range inbox.OpenNotices(home) {
		var t string
		if raw := it.Field("title"); raw != nil {
			t = strings.Trim(string(raw), `"`)
		}
		if t == title && it.NoticeBody() == body {
			return true
		}
	}
	return false
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) + s[n:]
}

// ScoutRefusal is the error CheckScout returns for a harness that neither its guards nor acceptance let scout.
type ScoutRefusal struct {
	Fleet   string // the fleet's key
	Name    string // the fleet's name
	Harness string
	Reason  string
	// Platform is the GOOS whose acceptance is missing, and empty when there is nothing to accept.
	Platform string
}

// MissingAcceptance is AcceptanceRefusal's, for a scout.
func (e *ScoutRefusal) MissingAcceptance() bool { return e.Platform != "" }

func (e *ScoutRefusal) Error() string {
	return fmt.Sprintf("a scout cannot run on %s in fleet %s (%s): %s", e.Harness, e.Name, e.Fleet, e.Reason)
}

// ScoutProven reports whether a scout may run on harness in the fleet: the scout guard probe and the autopilot
// guard probe both passed against the last version detected there, since a scout runs in autopilot, or the fleet's
// accepted risks stand in for both.
func ScoutProven(home, fleetKey, harness string) bool {
	return CheckScout(home, config.Fleet{Key: fleetKey}, harness) == nil
}

// CheckScout returns nil when ScoutProven, and a *ScoutRefusal saying what is missing otherwise.
// It posts no Inbox notice: the caller that asked for the scout shows the refusal.
func CheckScout(home string, fleet config.Fleet, harness string) error {
	var reason string
	switch {
	case !slices.Contains(probes.ScoutGuardHarnesses(), harness):
		reason = "no scout guard for " + harness
	case !capabilities.Open(home).Proven(fleet.Key, harness, capabilities.ScoutGuard):
		reason = "the scout guard probe has not passed"
	case !Proven(home, fleet.Key, harness):
		reason = "the autopilot guard probe has not passed"
	}
	if reason == "" || accepted(home, fleet.Key, harness) {
		return nil
	}
	refusal := &ScoutRefusal{Fleet: fleet.Key, Name: fleet.Name, Harness: harness, Reason: reason}
	if len(riskaccept.Risks(harness, platform)) > 0 {
		refusal.Reason, refusal.Platform = unaccepted(harness, platform), platform
	}
	return refusal
}
