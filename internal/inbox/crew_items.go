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
	"github.com/jbuffin/admiral/internal/crewplan"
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
	// MoreWaiting is how many of the fleet's proposals no item has room for. It is served, never saved.
	MoreWaiting int `json:"more_waiting,omitempty"`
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
		_, err := mergeCrewNotes(run.Home, fleet, now, crewMerge{run: source.Run, notes: shared})
		errs = append(errs, err)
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

// crewMerge is what a merge puts on the fleet's open item. A run already named there adds nothing; run is empty for
// what is carried over from an answered item or tidied. pull also brings what waits in the fleet's crew state, which a
// merge onto an open item otherwise leaves, since only an answer, dismiss or removal makes room.
type crewMerge struct {
	run     string
	notes   []CrewNote
	tidies  []NoteScope
	pull    bool
	folding bool
	undone  bool // proposals an undo gives back wait again, though a copy of one was dismissed here
}

// mergeCrewNotes puts proposals on the fleet's open crew notes item, or opens one dated by now, and gives its id.
func mergeCrewNotes(home string, fleet FleetInfo, now func() time.Time, m crewMerge) (string, error) {
	// Two runs ending together must not each find no open item, and an answer must not land on a half-merged one.
	proposalMu.Lock()
	defer proposalMu.Unlock()
	return mergeCrewNotesLocked(home, fleet, now, m)
}

// mergeCrewNotesLocked is mergeCrewNotes for a caller that holds proposalMu.
func mergeCrewNotesLocked(home string, fleet FleetInfo, now func() time.Time, m crewMerge) (string, error) {
	dir := filepath.Join(home, "inbox", AdmiralSession)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	state, err := loadCrewState(home, fleet.Key)
	if err != nil {
		return "", err
	}
	id, created, obj := openCrewNotesItem(dir, fleet.Key)
	if m.run != "" && slices.ContainsFunc(slices.Concat(obj.Notes, obj.Dismissed, state.Overflow), func(n CrewNote) bool { return hasRun(n, m.run) }) {
		return id, nil
	}
	for attempt := 0; ; attempt++ {
		at := now().UTC()
		fresh := id == ""
		pull := m.pull || fresh
		waiting, tidies := slices.Clone(m.notes), m.tidies
		canonicalRepos(home, fleet.Key, obj, state, waiting, nil)
		next := state
		next.Overflow = slices.Clone(state.Overflow)
		joined := false
		if pull {
			waiting, tidies = slices.Concat(state.Overflow, waiting), slices.Concat(state.Tidies, m.tidies)
			next.Overflow, next.Tidies = nil, nil
		} else {
			waiting = slices.DeleteFunc(waiting, func(n CrewNote) bool {
				at := slices.IndexFunc(next.Overflow, func(row CrewNote) bool { return keyOf(row) == keyOf(n) })
				if at >= 0 {
					next.Overflow[at].Sources, joined = withRuns(slices.Clone(next.Overflow[at].Sources), n.Sources), true
				}
				return at >= 0
			})
		}
		tidies = slices.Clone(tidies)
		canonicalRepos(home, fleet.Key, obj, state, waiting, tidies)
		if len(waiting) == 0 && len(tidies) == 0 {
			if joined {
				return id, writeCrewState(home, fleet.Key, next)
			}
			return id, nil
		}
		if fresh {
			opened := at.Format(time.RFC3339Nano)
			id, created = newCrewNotesID(dir, fleet.Key, opened), at.Format(time.RFC3339)
			obj = CrewObject{Fleet: fleet.Key, Opened: opened, Notes: []CrewNote{}}
		}
		item := func(o CrewObject) ([]byte, error) {
			return json.Marshal(map[string]any{"version": 1, "id": id, "kind": KindCrewNotes, "created": created,
				"title": "Crew notes for " + fleet.Name, KindCrewNotes: o})
		}
		touched, rest, skipped, err := addNotes(&obj, &next, waiting, m.undone, item)
		if err != nil {
			return "", err
		}
		marked, queued, err := addTidies(home, &obj, tidies, item)
		if err != nil {
			return "", err
		}
		// A folded item stays as it was until all of it fits.
		if m.folding && (len(rest) > 0 || skipped) {
			return "", fmt.Errorf("inbox: the proposals of run %s would take the crew notes item past %d bytes, so none were added", m.run, maxItem)
		}
		next.Overflow = dedupeNotes(slices.Concat(next.Overflow, rest))
		next.Tidies = dedupeScopes(slices.Concat(next.Tidies, queued))
		if fresh && len(obj.Notes) == 0 && len(obj.Scopes) == 0 {
			return "", writeCrewState(home, fleet.Key, next)
		}
		if beforeCrewNotesWrite != nil {
			beforeCrewNotesWrite(dir, id)
		}
		if _, err := os.Lstat(filepath.Join(dir, answerName(id))); err == nil && attempt == 0 {
			id, obj = "", CrewObject{} // answered meanwhile: these proposals go on a new item
			continue
		} else if err == nil {
			return id, nil
		}
		// The crew state is written before the item and shrunk after it, so a crash repeats a proposal and loses none.
		before := state
		before.LastID, before.Tidies = next.LastID, dedupeScopes(slices.Concat(state.Tidies, queued))
		if len(rest) > 0 {
			before.Overflow = dedupeNotes(slices.Concat(state.Overflow, waiting))
		}
		if err := writeCrewState(home, fleet.Key, before); err != nil {
			return "", err
		}
		touched = append(touched, marked...)
		// An item that only gained waiting proposals is written too, so the page hears of them.
		if len(touched) > 0 || len(rest) > 0 {
			b, replan, err := fitCrewItem(&obj, item)
			if err != nil {
				return "", err
			}
			if touched = append(touched, replan...); len(touched) > 0 {
				err = writeQueuedCrewNotes(home, fleet.Key, id, b, touched, at, m.folding || m.run == "")
			} else {
				err = writeCrewItem(home, id, b)
			}
			if err != nil {
				return "", err
			}
		}
		return id, writeCrewState(home, fleet.Key, next)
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
	return writeCrewItem(home, id, b)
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

// Plans grow an item past its proposals, so proposals stop at half the read cap. Sources may fill it further, short of
// itemReserve, which the scopes' states and the warnings still need.
const (
	maxProposalBytes = maxItem / 2
	itemReserve      = 16 << 10
)

// addNotes adds each proposal's runs to the row that already says it, or gives it a row of its own while the item has
// room, measured without plans, which can be made again. It returns the scopes it added to, the proposals there was no
// room for, and whether a row is missing runs it had no room for.
func addNotes(obj *CrewObject, state *crewState, notes []CrewNote, undone bool, item func(CrewObject) ([]byte, error)) (touched []string, rest []CrewNote, skipped bool, err error) {
	size, err := bareSize(*obj, item)
	if err != nil {
		return nil, nil, false, err
	}
	used := map[string]bool{}
	for _, row := range slices.Concat(obj.Notes, obj.Dismissed) {
		used[row.ID] = true
		state.LastID = max(state.LastID, idNumber(row.ID))
	}
	grow := func(row *CrewNote, more []NoteSource) bool {
		all := withRuns(slices.Clone(row.Sources), more)
		if len(all) == len(row.Sources) {
			return false
		}
		delta := jsonSize(all) - jsonSize(row.Sources)
		if size+delta > maxItem-itemReserve {
			skipped = true
			return false
		}
		size += delta
		row.Sources = all
		return true
	}
	for _, n := range notes {
		// A dismissed note stays dismissed on this item: its new runs go on the dismissed row.
		if at := slices.IndexFunc(obj.Dismissed, func(row CrewNote) bool { return keyOf(row) == keyOf(n) }); at >= 0 {
			if !undone {
				grow(&obj.Dismissed[at], n.Sources)
				continue
			}
			n.Sources = withRuns(slices.Clone(n.Sources), obj.Dismissed[at].Sources)
			delete(used, obj.Dismissed[at].ID)
			obj.Dismissed = slices.Delete(obj.Dismissed, at, at+1)
		}
		if at := slices.IndexFunc(obj.Notes, func(row CrewNote) bool { return keyOf(row) == keyOf(n) }); at >= 0 {
			if grow(&obj.Notes[at], n.Sources) {
				touched = append(touched, obj.working(obj.Notes[at]))
			}
			continue
		}
		// An id stays with its proposal for life, so a new one is taken only when there is none to keep.
		if n.ID == "" || used[n.ID] {
			state.LastID++
			n.ID = "n" + strconv.Itoa(state.LastID)
		}
		state.LastID = max(state.LastID, idNumber(n.ID))
		n.Sources = slices.Clone(n.Sources)
		n.Check, n.CheckRef, n.CheckItem, n.Status = checkProcessing, "", "", statusProcessing
		cost := rowSize(obj, n)
		if size+cost > maxProposalBytes && len(obj.Notes) > 0 {
			rest = append(rest, n)
			continue
		}
		size += cost
		used[n.ID] = true
		if obj.Ship == "" {
			first := originOf(CrewObject{}, n)
			obj.Ship, obj.RunDate = first.Ship, first.RunDate
		}
		obj.Notes = append(obj.Notes, n)
		touched = append(touched, obj.working(n))
	}
	return touched, rest, skipped, nil
}

// addTidies marks each scope that still has something to tidy, and gives those the item has no room for.
func addTidies(home string, obj *CrewObject, tidies []NoteScope, item func(CrewObject) ([]byte, error)) (marked []string, queued []NoteScope, err error) {
	if len(tidies) == 0 {
		return nil, nil, nil
	}
	size, err := bareSize(*obj, item)
	if err != nil {
		return nil, nil, err
	}
	for _, scope := range dedupeScopes(tidies) {
		if len(savedNotes(home, obj.Fleet, scope)) < 2 && !slices.ContainsFunc(obj.Notes, func(n CrewNote) bool { return scopeOf(n) == scope }) {
			continue
		}
		if !obj.has(scope) {
			cost := jsonSize(CrewScope{ID: scopeID(scope), Member: scope.Member, Scope: scope.Scope, Repo: scope.Repo, State: scopeWorking, Tidy: true})
			if size+cost > maxItem-itemReserve {
				queued = append(queued, scope)
				continue
			}
			size += cost
		}
		sc := obj.scope(scope, "")
		sc.Tidy, sc.State = true, scopeWorking
		marked = append(marked, sc.ID)
	}
	return marked, queued, nil
}

func (o CrewObject) has(scope NoteScope) bool {
	return slices.ContainsFunc(o.Scopes, func(sc CrewScope) bool { return sc.noteScope() == scope })
}

// rowSize is what a row of its own adds to the item, with its scope when it is the first of one.
func rowSize(o *CrewObject, n CrewNote) int {
	size := jsonSize(n) + 1
	if !o.has(scopeOf(n)) {
		size += jsonSize(CrewScope{ID: scopeID(scopeOf(n)), Member: n.Member, Role: n.Role, Scope: n.Scope, Repo: n.Repo,
			State: scopeWorking, Limit: crew.NoteCap, Changes: []crewplan.Change{}}) + 1
	}
	return size
}

func jsonSize(v any) int {
	b, _ := json.Marshal(v)
	return len(b)
}

func bareSize(o CrewObject, item func(CrewObject) ([]byte, error)) (int, error) {
	o.Scopes, o.Notes = slices.Clone(o.Scopes), slices.Clone(o.Notes)
	o.dropPlans()
	b, err := item(o)
	return len(b), err
}

// dropPlans takes every plan off the item, to be made again, and gives the scopes that had one.
func (o *CrewObject) dropPlans() (dropped []string) {
	for i := range o.Scopes {
		sc := &o.Scopes[i]
		if sc.Base == "" && sc.Plan == "" && len(sc.Changes) == 0 {
			continue
		}
		dropped = append(dropped, sc.ID)
		o.replan(sc)
	}
	return dropped
}

// replan takes the scope's plan off and sets its proposals processing again.
func (o *CrewObject) replan(sc *CrewScope) {
	sc.State, sc.Error, sc.Basis, sc.Plan, sc.Base = scopeWorking, "", "", "", ""
	sc.Before, sc.After, sc.Changes = 0, 0, []crewplan.Change{}
	for j := range o.Notes {
		if n := &o.Notes[j]; scopeOf(*n) == sc.noteScope() {
			n.Check, n.CheckRef, n.CheckItem, n.Status = checkProcessing, "", "", statusProcessing
		}
	}
}

// fitCrewItem marshals the item, without its plans if it would pass the read cap with them.
func fitCrewItem(o *CrewObject, item func(CrewObject) ([]byte, error)) (b []byte, replan []string, err error) {
	if b, err = item(*o); err != nil || len(b) <= maxItem {
		return b, nil, err
	}
	replan = o.dropPlans()
	b, err = item(*o)
	return b, replan, err
}

// writeCrewItem is the only write of a crew notes item: one past the read cap would leave the inbox with every
// proposal in it.
func writeCrewItem(home, id string, b []byte) error {
	if len(b) > maxItem {
		return fmt.Errorf("inbox: crew notes item %s would pass %d bytes", id, maxItem)
	}
	return allowrules.WriteFile(filepath.Join(home, "inbox", AdmiralSession, id+".json"), b)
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
