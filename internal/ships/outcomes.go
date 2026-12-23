package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

var tallyOptions = []string{sessionhost.OptNeedsCount, sessionhost.OptNeedsSecs, sessionhost.OptStopSince, sessionhost.OptSeenAlive}

// The ship writes the report, so a larger one counts as invalid.
const maxReport = 1 << 20

// Any process in a pane can set @admiral-reason, so it must match this to reach the log.
var reasonPattern = sessionhost.SafeToken

// tally's Count, Seconds and Since live in tmux session options, so a restart of
// Admiral keeps them.
type tally struct {
	Status  string
	Count   int       // needs_you records written
	Seconds float64   // how long the finished stops lasted
	Since   time.Time // when the open stop began; zero when none
	Seen    time.Time // when the pane was last seen running; zero until then
}

// An empty option value is unset.
func (t tally) options() map[string]string {
	o := map[string]string{}
	for _, n := range tallyOptions {
		o[n] = ""
	}
	if t.Count > 0 {
		o[sessionhost.OptNeedsCount] = strconv.Itoa(t.Count)
	}
	if t.Seconds > 0 {
		o[sessionhost.OptNeedsSecs] = strconv.FormatFloat(t.Seconds, 'f', 3, 64)
	}
	if !t.Since.IsZero() {
		o[sessionhost.OptStopSince] = t.Since.UTC().Format(time.RFC3339Nano)
	}
	if !t.Seen.IsZero() {
		o[sessionhost.OptSeenAlive] = t.Seen.UTC().Format(time.RFC3339Nano)
	}
	return o
}

// baseline starts from the current status, so an open stop gets no second
// needs_you; a stop that ended while Admiral was down is closed by the first advance.
func baseline(sess sessionhost.Session, now time.Time) tally {
	t := tally{Status: status(sess, now)}
	t.Count, _ = strconv.Atoi(sess.Options[sessionhost.OptNeedsCount])
	t.Seconds, _ = strconv.ParseFloat(sess.Options[sessionhost.OptNeedsSecs], 64)
	// ParseFloat takes NaN and Inf, and seconds() overflows on a huge value; JSON can't hold either.
	if math.IsNaN(t.Seconds) || math.IsInf(t.Seconds*10, 0) {
		t.Seconds = 0
	}
	t.Seen, _ = time.Parse(time.RFC3339Nano, sess.Options[sessionhost.OptSeenAlive])
	t.Seen = seenAlive(t.Seen, !ranNow(sess), now)
	if since, err := time.Parse(time.RFC3339Nano, sess.Options[sessionhost.OptStopSince]); err == nil {
		t.Since = since
		if t.Status != StatusNeedsYou {
			t.Status = StatusNeedsYou // the stop was open when Admiral stopped
		}
	} else if t.Status == StatusNeedsYou {
		t.Since, t.Count = now, max(t.Count, 1)
	}
	return t
}

// startedSinceLaunch: a hook stamped activity at or after this launch, so an earlier launch's stamp doesn't count.
func startedSinceLaunch(sess sessionhost.Session) bool {
	launched, err := time.Parse(time.RFC3339, sess.Options["launched"])
	return err == nil && !sess.Activity.IsZero() && !sess.Activity.Before(launched)
}

func reasonOf(sess sessionhost.Session) string {
	switch {
	case sess.State == "":
		if startedSinceLaunch(sess) {
			return "idle"
		}
		return "not_started"
	case reasonPattern.MatchString(sess.Reason):
		return sess.Reason
	}
	return "unknown"
}

// advance: a stop is one stop whatever its reason does, and one the pane's death
// ends gets no underway.
func advance(t tally, st, reason string, at time.Time) (tally, []outcomes.Record) {
	var recs []outcomes.Record
	was, is := t.Status == StatusNeedsYou, st == StatusNeedsYou
	switch {
	case is && !was:
		t.Count++
		t.Since = at
		recs = append(recs, outcomes.Record{Event: "needs_you", Fields: map[string]any{"reason": reason}})
	case was && !is:
		var waited time.Duration
		if !t.Since.IsZero() {
			waited = max(at.Sub(t.Since), 0)
		}
		t.Seconds += waited.Seconds()
		t.Since = time.Time{}
		if st == StatusUnderway {
			recs = append(recs, outcomes.Record{Event: "underway", Fields: map[string]any{"waited_s": seconds(waited.Seconds())}})
		}
	}
	t.Status = st
	return t, recs
}

func seconds(s float64) float64 { return math.Round(s*10) / 10 }

type track struct {
	tally
	saved map[string]string // the options last written to tmux
	end   *endState         // set once `ended` is queued
	seen  bool              // the host has listed the session; a launch is tracked before it does
	sock  string            // the tmux server the session was last listed on; "" until it is
	// looked is the Since of the stop the engineer has looked at; a new stop has a new Since.
	looked time.Time
}

type endState struct{ written, failed, clean, usaged, usageFailed bool }

type ending struct {
	sess  sessionhost.Session
	tally tally
	end   *endState
	owner *track
}

func (s *Service) baselineAll() {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tracks == nil {
		s.tracks = map[string]*track{}
	}
	for _, sess := range s.sessions() {
		if _, ok := s.tracks[sess.Name]; ok || !sess.IsShip() {
			continue
		}
		saved := map[string]string{}
		for _, n := range tallyOptions {
			saved[n] = sess.Options[n]
		}
		s.tracks[sess.Name] = &track{tally: baseline(sess, now), saved: saved, seen: true, sock: sess.Socket}
	}
}

func (s *Service) record(r outcomes.Record, onDone func(err error)) {
	if s.Outcomes != nil {
		s.Outcomes.Enqueue(r, onDone)
	}
}

// observe keeps gone ships while the host has lost tmux. One pass at a time, so
// Dismiss's `ended` is queued before its `dismissed`.
func (s *Service) observe(ctx context.Context) {
	s.pass.Lock()
	defer s.pass.Unlock()
	now := time.Now()
	type write struct {
		session, sock string
		opts          map[string]string
	}
	var writes []write
	var endings []ending
	var failed []sessionhost.Session
	resuming := map[string]moor.LaunchRecord{}
	for _, r := range s.launchRecords() {
		if !r.Resuming.IsZero() {
			resuming[r.Session] = r
		}
	}
	live := map[string]bool{}
	sessions, lost := s.Host.Snapshot()
	s.mu.Lock()
	for _, sess := range sessions {
		live[sess.Name] = true
		tr, ok := s.tracks[sess.Name]
		if !ok || !sess.IsShip() {
			continue
		}
		tr.seen = true
		tr.sock = sess.Socket
		if _, busy := s.relaunchingLost.Load(sess.Name); busy {
			continue
		}
		if r, ok := resuming[sess.Name]; ok && sess.PaneDead && !s.resumeStarted(ctx, sess, r) {
			failed = append(failed, sess)
			continue
		}
		at := now
		if sess.PaneDead && !endedAt(sess).IsZero() {
			at = endedAt(sess)
		}
		next, recs := advance(tr.tally, status(sess, now), reasonOf(sess), at)
		for _, r := range recs {
			r.Ship = sess.Name
			s.record(r, nil)
		}
		next.Seen = seenAlive(next.Seen, !ranNow(sess), now)
		tr.tally = next
		if sess.PaneDead && tr.end == nil && sess.Options[sessionhost.OptEnded] == "" {
			tr.end = &endState{}
			endings = append(endings, ending{sess, next, tr.end, tr})
		}
		if o := next.options(); !maps.Equal(o, tr.saved) {
			writes = append(writes, write{sess.Name, sess.Socket, o})
		}
	}
	for _, name := range s.Host.Unreadable() {
		live[name] = true
	}
	for name, tr := range s.tracks {
		// A track waits only on its own server: a lost fleet holds its ships, and the others go on.
		if !live[name] && tr.seen && !trackLost(tr, lost) {
			delete(s.tracks, name)
		}
	}
	s.mu.Unlock()
	for _, sess := range failed {
		s.failResume(ctx, sess)
	}
	if s.SeeShips != nil {
		s.SeeShips(sessions)
	}
	for _, e := range endings { // the report is read outside the lock
		s.queueEnded(e)
	}
	for _, w := range writes {
		if s.setRowOptions(ctx, w.sock, w.session, w.opts) == nil {
			s.mu.Lock()
			if tr, ok := s.tracks[w.session]; ok {
				tr.saved = w.opts
			}
			s.mu.Unlock()
		}
	}
}

// ranNow says the pane's process is running, not dead and not a death tmux has yet to collect.
func ranNow(sess sessionhost.Session) bool { return !sess.PaneDead && !sess.Unreaped }

// seenAlive moves the last-seen-running stamp to now once a second has passed since it was set, so a ship costs a
// tmux write a second at most; a dead pane keeps its stamp.
func seenAlive(prev time.Time, dead bool, now time.Time) time.Time {
	if dead || (!prev.IsZero() && now.Sub(prev) < time.Second) {
		return prev
	}
	return now
}

// endedAt is when the ship's process ended, zero when unknown. A death tmux collected only when Admiral signaled it
// is dated at the signal, which counts the time Admiral was away as the ship's run, so the later of the ship's last
// hook and the last time Admiral saw it running stands in.
func endedAt(sess sessionhost.Session) time.Time {
	if !sess.ReapedLate {
		return sess.DeadTime
	}
	last := sess.Activity
	if seen, err := time.Parse(time.RFC3339Nano, sess.Options[sessionhost.OptSeenAlive]); err == nil && seen.After(last) {
		last = seen
	}
	if last.After(sess.DeadTime) {
		return sess.DeadTime
	}
	return last
}

// queueEnded marks the ship in tmux once `ended` is written, so no later start
// writes it again. A failed write sets end.failed, which lets Dismiss queue it again.
func (s *Service) queueEnded(e ending) {
	sess, t, end, owner := e.sess, e.tally, e.end, e.owner
	name := sess.Name
	s.setLaunchEnded(name, true) // the record, not the log or the track, is what detection reads
	var code, sig any
	if sess.Signal != "" {
		sig = signalName(sess.Signal)
	} else {
		code = sess.ExitStatus
	}
	var duration any
	if l, err := time.Parse(time.RFC3339, sess.Options["launched"]); err == nil && !endedAt(sess).IsZero() {
		duration = max(seconds(endedAt(sess).Sub(l).Seconds()), 0)
	}
	if !exitedCleanly(sess) {
		s.endRound(sess, "anchored")
	}
	report := s.readReport(name)
	s.writeCrewItems(sess, report)
	s.proposeAllowRules(sess, report)
	s.queueUsage(sess, end)
	kept, failed := s.keepFindings(sess)
	fields := map[string]any{
		"exit_code": code, "signal": sig, "duration_s": duration,
		"needs_you_count": t.Count, "needs_you_s": seconds(t.Seconds), "report": report, "findings": kept,
	}
	if failed {
		fields["result"] = outcomes.ResultFailed
	}
	s.record(outcomes.Record{Ship: name, Event: "ended", Fields: fields}, func(err error) {
		if err != nil {
			s.mu.Lock()
			end.failed = true
			s.mu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		merr := s.setRowOptions(ctx, sess.Socket, name, map[string]string{sessionhost.OptEnded: "1"})
		s.mu.Lock()
		end.written = true
		killed := end.clean
		clean := end.clean
		s.mu.Unlock()
		// A killed ship's session is usually gone by now. Without the marker the
		// next start writes `ended` a second time.
		if merr != nil && !killed && !errors.Is(merr, sessionhost.ErrNoSession) {
			fmt.Fprintf(s.log(), "admiral: ship %s: its ended marker cannot be set: %v\n", name, merr)
		}
		if clean {
			s.removeShipFiles(name, owner)
		}
	})
}

// retryEnded does nothing while the first write is still pending.
func (s *Service) retryEnded(sess sessionhost.Session) {
	s.mu.Lock()
	tr := s.tracks[sess.Name]
	if tr == nil || tr.end == nil || !(tr.end.failed || tr.end.usageFailed) {
		s.mu.Unlock()
		return
	}
	// Only the write that failed is queued again: a lone `usage` must not add a second `ended`.
	usageOnly := !tr.end.failed
	tr.end.failed = false
	e := ending{sess, tr.tally, tr.end, tr}
	s.mu.Unlock()
	if usageOnly {
		s.queueUsage(sess, e.end)
		return
	}
	s.queueEnded(e)
}

// killShip kills whether or not the log works, but removes the files only once
// `ended` is in the log. Dismiss must run observe first, so that tr.end exists to be set.
func (s *Service) killShip(ctx context.Context, name string, keepInbox bool) error {
	// With no one row there is no server to name, and a kill by name alone could end another session.
	sess, found, err := s.findOne(name)
	if err != nil {
		return err
	}
	if !found {
		return ErrNotFound
	}
	marked := sess.Options[sessionhost.OptEnded] != ""
	kept := keepInbox && s.keepInbox(sess)
	s.mu.Lock()
	tr := s.tracks[name] // before the kill, so a pass can't prune it from under us
	s.mu.Unlock()
	defer s.holdKill(name)()
	flagged := s.setLaunchEnded(name, true)
	if err := s.Host.KillTarget(ctx, sessionhost.Target{Session: name, Socket: sess.Socket}); err != nil {
		s.setLaunchEnded(name, flagged)
		if kept {
			_ = s.State.DropInbox(name)
		}
		return err
	}
	// Here, so a ship that takes the name before the next pass gets none of them. A relaunch is the same ship.
	if !s.isRelaunching(name) {
		s.undeliverMessages(name)
	}
	s.dropLaunch(name)
	s.mu.Lock()
	clean := marked
	if tr != nil && tr.end != nil {
		if clean = tr.end.written; !clean {
			tr.end.clean = true
		}
	}
	s.mu.Unlock()
	if clean {
		s.removeShipFiles(name, tr)
	}
	return nil
}

// keepInbox looks at the inbox again once the record is down: an answer that
// landed in between has found no record to clear.
func (s *Service) keepInbox(sess sessionhost.Session) bool {
	home, _, _, ok := s.shipFiles(sess.Name)
	if !ok || !inbox.Waiting(home, sess.Name) {
		return false
	}
	o := sess.Options
	rec := state.KeptShip{Name: o["name"], Fleet: o["fleet"], FleetName: o["fleet-name"], FleetColor: o["fleet-color"], Harness: o["harness"]}
	if err := s.State.KeepInbox(sess.Name, rec); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its inbox cannot be kept: %v\n", sess.Name, err)
		return false
	}
	if !inbox.Waiting(home, sess.Name) {
		_ = s.State.DropInbox(sess.Name)
		return false
	}
	return true
}

func signalName(sig string) string { return strings.TrimPrefix(strings.ToUpper(sig), "SIG") }

func (s *Service) shipFiles(session string) (home, report, inbox string, ok bool) {
	home, err := filepath.Abs(s.Launcher.Home)
	if err != nil {
		return "", "", "", false
	}
	report, inbox, ok = launcher.ShipFiles(home, session)
	return home, report, inbox, ok
}

// removeShipFiles skips while a launch is under way, since it may be reusing the
// name. The checks and deletes share one hold of s.mu, so a later launch waits.
func (s *Service) removeShipFiles(session string, owner *track) {
	home, _, _, ok := s.shipFiles(session)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if tr := s.tracks[session]; s.launching > 0 || (tr != nil && tr != owner) { // a pruned track is the dying ship's
		return
	}
	if sess, running := s.find(session); running && !sess.PaneDead {
		return
	}
	if _, kept := s.State.KeptInbox(session); kept { // an item waits for its answer
		return
	}
	launcher.RemoveShipFiles(home, session)
}

func (s *Service) readReport(session string) json.RawMessage {
	raw, problem := s.loadReport(session)
	if problem != "" {
		fmt.Fprintf(s.log(), "admiral: ship %s: %s\n", session, problem)
	}
	return raw
}

// loadReport reads the report through the guards and returns what was wrong with it instead of logging, so a caller can log once.
func (s *Service) loadReport(session string) (raw json.RawMessage, problem string) {
	_, path, _, ok := s.shipFiles(session)
	if !ok {
		return nil, ""
	}
	// The ship wrote it: never follow a link, never wait on a pipe.
	f, err := fsguard.OpenNoFollow(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Sprintf("its report file cannot be read: %v", err)
		}
		return nil, ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, "its report file is not a regular file"
	}
	b, err := io.ReadAll(io.LimitReader(f, maxReport+1))
	switch {
	case err != nil:
		return nil, fmt.Sprintf("its report file cannot be read: %v", err)
	case len(b) > maxReport:
		return nil, fmt.Sprintf("its report is larger than %d bytes, so it is left out of the log", maxReport)
	case !json.Valid(b):
		return nil, "its report is not valid JSON, so it is left out of the log"
	}
	return json.RawMessage(b), ""
}

// writeCrewItems turns the crew proposals of a ship's report into Inbox items. A failure is logged and never holds up the ended record.
func (s *Service) writeCrewItems(sess sessionhost.Session, report []byte) {
	if len(report) == 0 || sess.Options["fleet"] == "" {
		return
	}
	day := time.Now().UTC()
	if !sess.DeadTime.IsZero() {
		day = sess.DeadTime.UTC()
	}
	run := inbox.CrewRun{
		Home: s.Launcher.Home, FleetKey: sess.Options["fleet"], Ship: sess.Name, Session: sess.Name,
		Launched: sess.Options["launched"], RunDate: day.Format("2006-01-02"),
		BuiltIns: func(key string) []string {
			f, ok := s.Launcher.Config().Fleet(key)
			if !ok {
				return nil
			}
			return crewapi.BuiltInNames(f)
		},
		Fleets: func(key string) (inbox.FleetInfo, bool) {
			f, ok := s.Launcher.Config().Fleet(key)
			return inbox.FleetInfo{Key: f.Key, Name: f.Name, Color: f.Color}, ok
		},
	}
	if err := inbox.WriteCrewItems(run, report); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: crew items were not written: %v\n", sess.Name, err)
	}
	if s.KickCrewCheck != nil {
		s.KickCrewCheck()
	}
}

// viaOf is the stamp for what a request writes: "admiralbot" when AdmiralBot made it, else none.
func viaOf(r *http.Request) string {
	if _, ok := actor.FleetOf(r.Context()); ok {
		return actor.Via
	}
	return ""
}

// withVia adds the stamp to a record's fields; the engineer's records stay as they were.
func withVia(fields map[string]any, via string) map[string]any {
	if via == "" {
		return fields
	}
	if fields == nil {
		fields = map[string]any{}
	}
	fields["via"] = via
	return fields
}

func viaOfCtx(ctx context.Context) string {
	if _, ok := actor.FleetOf(ctx); ok {
		return actor.Via
	}
	return ""
}

// trackLost says the track's server is lost; a track not yet listed on any server waits while any is lost.
func trackLost(tr *track, lost map[string]bool) bool {
	if tr.sock == "" {
		return len(lost) > 0
	}
	return lost[tr.sock]
}
