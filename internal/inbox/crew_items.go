package inbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/fsguard"
)

// The crew kinds live only in the AdmiralSession directory: Admiral writes them from a run's report, and only an answer writes to the fleet's crew.
const (
	KindCrewNotes  = "crew_notes"
	KindCrewMember = "crew_member"
)

const (
	maxNoteChars   = 300
	maxNotesPerMem = 3
	maxRoleChars   = 64
	reportVersion  = 2
	// The longest saved line a proposal can name: the date and a 64-character session name ahead of the longest edited fact.
	maxReplacesChars = len("YYYY-MM-DD (") + 64 + len("): ") + crewapi.MaxNoteText
)

// A processing proposal takes no decision; one with no status counts as checked.
const (
	statusProcessing = "processing"
	statusChecked    = "checked"
)

// FleetInfo is what the inbox knows of a configured fleet; Key is the configured one.
type FleetInfo struct{ Key, Name, Color string }

// CrewNote is a proposed note. Replaces is the whole line it takes the place of, without the dash.
type CrewNote struct {
	ID       string  `json:"id"`
	Member   string  `json:"member"`
	Role     string  `json:"role"`
	Scope    string  `json:"scope"`
	Repo     string  `json:"repo,omitempty"`
	Note     string  `json:"note"`
	Replaces *string `json:"replaces"`
	// Check is processing until a plan has the note, then covered or extends (CheckRef is a saved line), new or not_checked.
	Check     string `json:"check,omitempty"`
	CheckRef  string `json:"check_ref,omitempty"`
	CheckItem string `json:"check_item,omitempty"`
	Status    string `json:"status,omitempty"`
	// Sources are the runs that proposed the note, in the order they were added.
	Sources []NoteSource `json:"sources,omitempty"`
}

// NoteSource is a run that proposed a note of a fleet's crew notes item.
type NoteSource struct {
	Run     string `json:"run"`
	Ship    string `json:"ship"`
	RunDate string `json:"run_date"`
}

// CrewObject is the crew_notes or crew_member object of an item. Fleet is the key the run's ship was launched in.
type CrewObject struct {
	Fleet      string     `json:"fleet"`
	Ship       string     `json:"ship"`
	RunDate    string     `json:"run_date"`
	Member     string     `json:"member,omitempty"`
	Role       string     `json:"role,omitempty"`
	AdHocRun   string     `json:"ad_hoc_run,omitempty"`
	Definition string     `json:"definition,omitempty"`
	Notes      []CrewNote `json:"notes"`
	// Scopes are the merge plans of a crew_notes item.
	Scopes []CrewScope `json:"scopes,omitempty"`
	// Opened is set on a fleet's crew notes item, which runs merge into; an item without it belongs to one run.
	Opened string `json:"opened,omitempty"`
	// OverCap lists the scopes that keeping every note of a crew_notes item would take past the cap.
	OverCap []NoteScope `json:"over_cap,omitempty"`
	// Dismissed are the notes the engineer dropped one at a time, kept so a run that proposes one again adds no row.
	Dismissed []CrewNote `json:"dismissed,omitempty"`
}

// CrewRun is a ship that ended: where it was launched and what it was called.
type CrewRun struct {
	Home     string
	FleetKey string
	Fleets   func(key string) (FleetInfo, bool)
	// BuiltIns names the fleet's built-in members; an ad hoc member of one of those names is never kept.
	BuiltIns func(key string) []string
	Ship     string
	Session  string
	Launched string
	RunDate  string // the UTC date the ship ended
	// Now stamps the crew notes item, which orders it among waiting ones; nil is the wall clock.
	Now func() time.Time
}

// CrewObject is the object of a crew_notes or crew_member item.
func (it Item) CrewObject() (CrewObject, bool) {
	var o CrewObject
	if it.Kind != KindCrewNotes && it.Kind != KindCrewMember {
		return o, false
	}
	return o, json.Unmarshal(it.fields[it.Kind], &o) == nil && o.Fleet != "" && o.fromRun(it.Kind) &&
		(it.Kind == KindCrewNotes || (crew.ValidName(o.Member) && o.Definition != ""))
}

// An item a tidy opened has no ship.
func (o CrewObject) fromRun(kind string) bool {
	return kind == KindCrewNotes && o.Ship == "" && o.RunDate == "" || o.Ship != "" && validDay(o.RunDate)
}

func validDay(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func itemHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

type reportNote struct {
	Member   string  `json:"member"`
	Role     string  `json:"role"`
	Scope    string  `json:"scope"`
	Repo     *string `json:"repo"`
	Note     string  `json:"note"`
	Replaces *string `json:"replaces"`
	AdHoc    bool    `json:"ad-hoc"`
}

type reportCast struct {
	Member string `json:"member"`
	Role   string `json:"role"`
	AdHoc  bool   `json:"ad_hoc"`
}

func plainLine(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= maxRoleChars && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// checkedNote gives a proposed note's trimmed text, or why a run of that date and ship can't have proposed it.
func checkedNote(n reportNote, runDate, ship string) (note, fault string) {
	note = strings.TrimSpace(n.Note)
	switch {
	case !crew.ValidName(n.Member) || !plainLine(n.Role):
		return "", fmt.Sprintf("member %q or role %q is not valid", n.Member, n.Role)
	case n.Role == crew.FixChecker:
		return "", "the fix checker has no memory"
	case n.Scope != "fleet" && n.Scope != "repo":
		return "", fmt.Sprintf("a note of %s has the scope %q", n.Member, n.Scope)
	case n.Scope == "repo" && (n.Repo == nil || !repoOK(*n.Repo)):
		return "", fmt.Sprintf("a note of %s has no valid repo", n.Member)
	case note == "" || utf8.RuneCountInString(note) > maxNoteChars || !crew.ValidNote("- "+runDate+" ("+ship+"): "+note):
		return "", fmt.Sprintf("a note of %s is empty, over %d characters or has characters that can't be shown", n.Member, maxNoteChars)
	case n.Replaces != nil && utf8.RuneCountInString(*n.Replaces) > maxReplacesChars:
		return "", fmt.Sprintf("a note of %s replaces a line over %d characters", n.Member, maxReplacesChars)
	case n.Replaces != nil && !crew.ValidNote("- "+*n.Replaces):
		return "", fmt.Sprintf("a note of %s replaces something that is not a note line", n.Member)
	}
	return note, ""
}

// WriteCrewItems turns the crew proposals of a run's report into Inbox items, and writes nothing to the fleet's crew.
// The report is the ship's own output, so each entry is checked and a bad one skipped alone. A second call for the same
// run writes nothing new.
func WriteCrewItems(run CrewRun, report []byte) error {
	if run.FleetKey == "" || run.Fleets == nil {
		return nil
	}
	fleet, ok := run.Fleets(run.FleetKey)
	if !ok || fleet.Key == "" || !filepath.IsLocal(fleet.Key) || strings.ContainsRune(fleet.Key, filepath.Separator) {
		return nil
	}
	var r struct {
		Version int               `json:"version"`
		Cast    []json.RawMessage `json:"cast"`
		Notes   []json.RawMessage `json:"notes"`
	}
	if json.Unmarshal(report, &r) != nil || r.Version != reportVersion {
		return nil
	}
	skip := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "admiral: ship %s: crew proposal skipped: %s\n", run.Ship, fmt.Sprintf(format, args...))
	}
	fact := func(n reportNote) (string, bool) {
		note, fault := checkedNote(n, run.RunDate, run.Ship)
		if fault != "" {
			skip("%s", fault)
		}
		return note, fault == ""
	}

	perMember := map[string]int{}
	var shared []CrewNote
	adHocNotes := map[string][]CrewNote{}
	var adHocOrder []string
	adHocRole := map[string]string{}
	castAdHoc := map[string]bool{}
	addAdHoc := func(member, role string) {
		if _, ok := adHocRole[member]; !ok {
			adHocRole[member] = role
			adHocOrder = append(adHocOrder, member)
		}
	}
	for _, raw := range r.Cast {
		var c reportCast
		if json.Unmarshal(raw, &c) != nil || !c.AdHoc {
			continue
		}
		if !crew.ValidName(c.Member) || !plainLine(c.Role) || c.Role == crew.FixChecker {
			skip("cast member %q is not valid", c.Member)
			continue
		}
		addAdHoc(c.Member, c.Role)
		castAdHoc[c.Member] = true
	}
	for _, raw := range r.Notes {
		var n reportNote
		if json.Unmarshal(raw, &n) != nil {
			skip("a note is not an object of the schema")
			continue
		}
		text, ok := fact(n)
		if !ok {
			continue
		}
		if perMember[n.Member]++; perMember[n.Member] > maxNotesPerMem {
			skip("%s proposed more than %d notes", n.Member, maxNotesPerMem)
			continue
		}
		c := CrewNote{Member: n.Member, Role: n.Role, Scope: n.Scope, Note: text, Replaces: n.Replaces}
		if n.Scope == "repo" {
			c.Repo = *n.Repo
		}
		if n.AdHoc || castAdHoc[n.Member] {
			addAdHoc(n.Member, n.Role)
			adHocNotes[n.Member] = append(adHocNotes[n.Member], c)
		} else {
			shared = append(shared, c)
		}
	}

	var errs []error
	title := func(format string, args ...any) string { return fmt.Sprintf(format, args...) }
	if len(shared) > 0 {
		source := NoteSource{Run: itemHash(run.Session, run.Launched), Ship: run.Ship, RunDate: run.RunDate}
		for i := range shared {
			shared[i].Sources = []NoteSource{source}
		}
		now := run.Now
		if now == nil {
			now = time.Now
		}
		errs = append(errs, mergeCrewNotes(run.Home, fleet, source.Run, now, shared))
	}
	var builtIns []string
	if run.BuiltIns != nil {
		builtIns = run.BuiltIns(run.FleetKey)
	}
	for _, member := range adHocOrder {
		if slices.Contains(builtIns, member) || fleetMemberExists(run.Home, fleet.Key, member) {
			skip("%s is already a standing member, so an ad hoc one of that name is dropped", member)
			continue
		}
		def, runID, ok := readAdHocDefinition(run.Home, fleet.Key, member)
		if !ok {
			skip("no usable ad hoc file for %s, so its notes are dropped", member)
			continue
		}
		notes := adHocNotes[member]
		if notes == nil {
			notes = []CrewNote{}
		}
		for i := range notes {
			notes[i].ID = "n" + strconv.Itoa(i+1)
		}
		errs = append(errs, publishAdmiralItem(run.Home, "crew-member-"+itemHash(run.Session, run.Launched, member), map[string]any{
			"kind": KindCrewMember, "title": title("Keep ad hoc member %s?", member),
			KindCrewMember: CrewObject{Fleet: fleet.Key, Ship: run.Ship, RunDate: run.RunDate, Member: member, Role: adHocRole[member], AdHocRun: runID, Definition: def, Notes: notes},
		}))
	}
	errs = append(errs, writeMissionItems(run, fleet, report, skip))
	return errors.Join(errs...)
}

// beforeCrewNotesWrite is a test seam: it runs once the writer has chosen its item and not yet checked for an answer.
var beforeCrewNotesWrite func(dir, id string)

// mergeCrewNotes puts proposals on the fleet's open crew notes item, or opens one. A run already named there adds
// nothing; run is empty for proposals carried over from an answered item. An item it opens is dated by now.
func mergeCrewNotes(home string, fleet FleetInfo, run string, now func() time.Time, notes []CrewNote) error {
	// Two runs ending together must not each find no open item, and an answer must not land on a half-merged one.
	proposalMu.Lock()
	defer proposalMu.Unlock()
	return mergeCrewNotesLocked(home, fleet, run, now, false, notes)
}

// mergeCrewNotesLocked is mergeCrewNotes for a caller that holds proposalMu. Proposals the item has no room for wait
// in the fleet's overflow, and with none given it moves those that now fit.
func mergeCrewNotesLocked(home string, fleet FleetInfo, run string, now func() time.Time, folding bool, notes []CrewNote) error {
	dir := filepath.Join(home, "inbox", AdmiralSession)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	state, err := readCrewState(home, fleet.Key)
	if err != nil {
		return err
	}
	id, created, obj := openCrewNotesItem(dir, fleet.Key)
	if run != "" && slices.ContainsFunc(slices.Concat(obj.Notes, obj.Dismissed, state.Overflow), func(n CrewNote) bool { return hasRun(n, run) }) {
		return nil
	}
	waiting := slices.Concat(state.Overflow, notes)
	if len(waiting) == 0 {
		return nil
	}
	for attempt := 0; ; attempt++ {
		at := now().UTC()
		if id == "" {
			opened := at.Format(time.RFC3339Nano)
			id, created = newCrewNotesID(dir, fleet.Key, opened), at.Format(time.RFC3339)
			obj = CrewObject{Fleet: fleet.Key, Opened: opened, Notes: []CrewNote{}}
		}
		item := func(o CrewObject) ([]byte, error) {
			return json.Marshal(map[string]any{"version": 1, "id": id, "kind": KindCrewNotes, "created": created,
				"title": "Crew notes for " + fleet.Name, KindCrewNotes: o})
		}
		next := state
		touched, rest, err := addNotes(&obj, &next, waiting, item)
		if err != nil {
			return err
		}
		// A folded item stays as it was until all of it fits.
		if folding && len(rest) > 0 {
			return fmt.Errorf("inbox: the proposals of run %s would take the crew notes item past %d bytes, so none were added", run, maxItem)
		}
		if beforeCrewNotesWrite != nil {
			beforeCrewNotesWrite(dir, id)
		}
		if _, err := os.Lstat(filepath.Join(dir, answerName(id))); err == nil && attempt == 0 {
			id, obj = "", CrewObject{} // answered meanwhile: these proposals go on a new item
			continue
		} else if err == nil {
			return nil
		}
		// Overflow is written before the item and shrunk after it, so a crash repeats a proposal and loses none.
		next.Overflow = state.Overflow
		if len(rest) > 0 {
			next.Overflow = waiting
		}
		if err := writeCrewState(home, fleet.Key, next); err != nil {
			return err
		}
		if len(touched) > 0 {
			b, err := item(obj)
			if err != nil {
				return err
			}
			if err := writeQueuedCrewNotes(home, fleet.Key, id, b, touched, at, folding || run == ""); err != nil {
				return err
			}
		}
		next.Overflow = rest
		return writeCrewState(home, fleet.Key, next)
	}
}

// writeQueuedCrewNotes queues the item's plan before writing it, so no item is left processing with nothing to plan it.
// Proposals carried or folded have waited already, so their plans are made at once.
func writeQueuedCrewNotes(home, fleetKey, id string, b []byte, scopes []string, at time.Time, atOnce bool) error {
	crewQueueMu.Lock()
	defer crewQueueMu.Unlock()
	entry := readQueueEntry(home, fleetKey, id)
	entry.arrive(scopes, at)
	if atOnce {
		for _, scope := range scopes {
			entry.set(scope, queuedScope{First: at, Now: true})
		}
	}
	if err := writeQueueEntry(home, fleetKey, id, entry); err != nil {
		return err
	}
	return allowrules.WriteFile(filepath.Join(home, "inbox", AdmiralSession, id+".json"), b)
}

// newCrewNotesID is an id no item or answer has yet, so two items opened in one instant stay two.
func newCrewNotesID(dir, fleetKey, opened string) string {
	id := "crew-notes-" + itemHash(fleetKey, opened)
	for n := 1; ; n++ {
		_, item := os.Lstat(filepath.Join(dir, id+".json"))
		_, answer := os.Lstat(filepath.Join(dir, answerName(id)))
		if errors.Is(item, fs.ErrNotExist) && errors.Is(answer, fs.ErrNotExist) {
			return id
		}
		id = "crew-notes-" + itemHash(fleetKey, opened, strconv.Itoa(n))
	}
}

// openCrewNotesItem finds the fleet's newest crew notes item that runs merge into and has no answer file.
func openCrewNotesItem(dir, fleetKey string) (id, created string, obj CrewObject) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	var newest time.Time
	for _, it := range scanShip(root, AdmiralSession) {
		if o, ok := it.CrewObject(); ok && it.Kind == KindCrewNotes && o.Fleet == fleetKey && o.Opened != "" && !it.Created.Before(newest) {
			id, created, obj, newest = it.ID, it.Created.UTC().Format(time.RFC3339), o, it.Created
		}
	}
	return
}

// Plans grow an item past its proposals, so proposals stop at half the read cap.
const maxProposalBytes = maxItem / 2

// addNotes adds each proposal's runs to the row that already says it, or gives it a row of its own while the item has
// room. It returns the scopes it added to and the proposals there was no room for.
func addNotes(obj *CrewObject, state *crewState, notes []CrewNote, item func(CrewObject) ([]byte, error)) (touched []string, rest []CrewNote, err error) {
	b, err := item(*obj)
	if err != nil {
		return nil, nil, err
	}
	size := len(b)
	used := map[string]bool{}
	for _, row := range slices.Concat(obj.Notes, obj.Dismissed) {
		used[row.ID] = true
		state.LastID = max(state.LastID, idNumber(row.ID))
	}
	for _, n := range notes {
		// A dismissed note stays dismissed on this item: its new runs go on the dismissed row.
		if at := slices.IndexFunc(obj.Dismissed, func(row CrewNote) bool { return keyOf(row) == keyOf(n) }); at >= 0 {
			obj.Dismissed[at].Sources = withRuns(obj.Dismissed[at].Sources, n.Sources)
			continue
		}
		// An id stays with its proposal for life, so a new one is taken only when there is none to keep.
		if n.ID == "" || used[n.ID] {
			state.LastID++
			n.ID = "n" + strconv.Itoa(state.LastID)
		}
		n.Sources = slices.Clone(n.Sources)
		n.Check, n.CheckRef, n.CheckItem, n.Status = checkProcessing, "", "", statusProcessing
		if at := slices.IndexFunc(obj.Notes, func(row CrewNote) bool { return keyOf(row) == keyOf(n) }); at >= 0 {
			obj.Notes[at].Sources = withRuns(obj.Notes[at].Sources, n.Sources)
			touched = append(touched, obj.working(obj.Notes[at]))
			continue
		}
		row, err := json.Marshal(n)
		if err != nil {
			return nil, nil, err
		}
		if size+len(row) > maxProposalBytes && len(obj.Notes) > 0 {
			rest = append(rest, n)
			continue
		}
		size += len(row) + 1
		used[n.ID] = true
		if obj.Ship == "" {
			first := originOf(CrewObject{}, n)
			obj.Ship, obj.RunDate = first.Ship, first.RunDate
		}
		obj.Notes = append(obj.Notes, n)
		touched = append(touched, obj.working(n))
	}
	return touched, rest, nil
}

func withRuns(have, more []NoteSource) []NoteSource {
	for _, source := range more {
		if !slices.ContainsFunc(have, func(s NoteSource) bool { return s.Run == source.Run }) {
			have = append(have, source)
		}
	}
	return have
}

func idNumber(id string) int {
	k, _ := strconv.Atoi(strings.TrimPrefix(id, "n"))
	return k
}

func hasRun(n CrewNote, run string) bool {
	return slices.ContainsFunc(n.Sources, func(s NoteSource) bool { return s.Run == run })
}

// originOf is the earliest run that proposed the note, the first added on a tie; a note with no sources is the item's.
func originOf(o CrewObject, n CrewNote) NoteSource {
	if len(n.Sources) == 0 {
		return NoteSource{Ship: o.Ship, RunDate: o.RunDate}
	}
	return slices.MinFunc(n.Sources, func(a, b NoteSource) int { return strings.Compare(a.RunDate, b.RunDate) })
}

func fleetMemberExists(home, fleetKey, member string) bool {
	_, err := os.Lstat(filepath.Join(home, "fleets", fleetKey, "crew", member+".md"))
	return err == nil
}

func repoOK(slug string) bool {
	_, _, ok := crew.SplitRepo(slug)
	return ok
}

// readAdHocDefinition reads the ad hoc file the way the resolver does: no link in the path, a regular file, at most
// the size cap, and a member that says ad-hoc: true.
func readAdHocDefinition(home, fleetKey, member string) (text, runID string, ok bool) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	dir := root
	for _, part := range []string{"fleets", fleetKey, "crew", "ad-hoc"} {
		next, err := realDir(dir, part)
		if err != nil {
			return "", "", false
		}
		defer next.Close()
		dir = next
	}
	name := member + ".md"
	if fi, err := dir.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		return "", "", false
	}
	f, err := fsguard.OpenNoFollowIn(dir, name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", "", false
	}
	b, err := io.ReadAll(io.LimitReader(f, 65536+1))
	if err != nil || len(b) > 65536 || !utf8.Valid(b) {
		return "", "", false
	}
	m, ferr := crew.CheckAdHoc(b, member)
	if ferr != nil {
		return "", "", false
	}
	if m.AdHocRun != nil {
		runID = *m.AdHocRun
	}
	return string(b), runID, true
}

// publishAdmiralItem writes the item once: an item or answer already there for id is left as it is.
func publishAdmiralItem(home, id string, fields map[string]any) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("inbox: %q is not an item id", id)
	}
	dir := filepath.Join(home, "inbox", AdmiralSession)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, answerName(id))); err == nil {
		return nil
	}
	item := map[string]any{"version": 1, "id": id, "created": time.Now().UTC().Format(time.RFC3339)}
	for k, v := range fields {
		item[k] = v
	}
	b, err := json.Marshal(item)
	if err != nil {
		return err
	}
	tmp, err := writeTemp(dir, ".item-*", b)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	// A link fails when the item exists, so an item is never replaced.
	if err := os.Link(tmp, filepath.Join(dir, id+".json")); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
