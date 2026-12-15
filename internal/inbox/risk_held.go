package inbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/config"
)

// HeldLaunch is one unattended launch kept for the (fleet, harness, platform) until its risks are accepted.
// A Wake entry only names a feedback or return wake that retries on its own, and a NoRetry entry names a wake nothing retries; neither holds a Request.
// A Dismissed entry is what a Dismiss leaves of a launch: it holds no Request and stays so a retry of the same work does not open the item again.
type HeldLaunch struct {
	Key       string          `json:"key"`
	What      string          `json:"what"`
	At        time.Time       `json:"at"`
	Wake      bool            `json:"wake,omitempty"`
	NoRetry   bool            `json:"no_retry,omitempty"`
	Dismissed bool            `json:"dismissed,omitempty"`
	Request   json.RawMessage `json:"request,omitempty"`
}

// Replayable says the entry is a launch an Accept can run.
func (h HeldLaunch) Replayable() bool { return !h.Wake && !h.NoRetry && !h.Dismissed }

// namedHeld is how many held launches the item names before it counts the rest.
const namedHeld = 3

// heldMu serializes every read-modify-write of a held file; the store is small and local.
var heldMu sync.Mutex

// heldPath is outside the Inbox directory, so a held request is never listed as an item or served.
func heldPath(home, fleet, harness, platform string) string {
	return filepath.Join(home, "risk-held", riskItemID(fleet, harness, platform)+".json")
}

func readHeld(path string) ([]HeldLaunch, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var hs []HeldLaunch
	if err := json.Unmarshal(b, &hs); err != nil {
		return nil, err
	}
	return hs, nil
}

func writeHeld(path string, hs []HeldLaunch) error {
	if len(hs) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(hs)
	if err != nil {
		return err
	}
	tmp, err := writeTemp(filepath.Dir(path), ".held-*", b)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func sortHeld(hs []HeldLaunch) {
	slices.SortStableFunc(hs, func(a, b HeldLaunch) int { return a.At.Compare(b.At) })
}

// HoldLaunch keeps h, replacing the entry with its Key, and opens or refreshes the item so it names every held launch; a Dismissed item opens again for a launch it did not already hold.
func HoldLaunch(home string, r RiskUnaccepted, h HeldLaunch, message string) error {
	if r.Fleet == "" || r.Harness == "" || r.Platform == "" {
		return errors.New("inbox: a held launch needs a fleet, a harness and a platform")
	}
	heldMu.Lock()
	defer heldMu.Unlock()
	path := heldPath(home, r.Fleet, r.Harness, r.Platform)
	hs, err := readHeld(path)
	if err != nil {
		return err
	}
	dismissed := false
	if i := slices.IndexFunc(hs, func(o HeldLaunch) bool { return o.Key == h.Key }); i >= 0 {
		if dismissed = hs[i].Dismissed; dismissed {
			h = HeldLaunch{Key: h.Key, What: h.What, At: h.At, Dismissed: true}
		}
		hs[i] = h
	} else {
		hs = append(hs, h)
	}
	sortHeld(hs)
	if err := writeHeld(path, hs); err != nil {
		return err
	}
	if dismissed {
		return nil
	}
	return refreshRiskItem(home, r, hs, message)
}

// HeldLaunches are the launches held for the key, oldest first.
func HeldLaunches(home, fleet, harness, platform string) ([]HeldLaunch, error) {
	heldMu.Lock()
	defer heldMu.Unlock()
	hs, err := readHeld(heldPath(home, fleet, harness, platform))
	return slices.DeleteFunc(hs, func(h HeldLaunch) bool { return h.Dismissed }), err
}

// ReleaseHeld removes the named entries and refreshes the item's names.
func ReleaseHeld(home, fleet, harness, platform string, keys ...string) error {
	heldMu.Lock()
	defer heldMu.Unlock()
	path := heldPath(home, fleet, harness, platform)
	hs, err := readHeld(path)
	if err != nil || len(hs) == 0 {
		return err
	}
	kept := slices.DeleteFunc(slices.Clone(hs), func(h HeldLaunch) bool { return slices.Contains(keys, h.Key) })
	if err := writeHeld(path, kept); err != nil {
		return err
	}
	return refreshOpenRiskItem(home, fleet, harness, platform, kept)
}

// dropHeld forgets the requests held for the key, as a Dismiss does, and remembers their keys.
func dropHeld(home, fleet, harness, platform string) error {
	heldMu.Lock()
	defer heldMu.Unlock()
	path := heldPath(home, fleet, harness, platform)
	hs, err := readHeld(path)
	if err != nil || len(hs) == 0 {
		return err
	}
	marks := make([]HeldLaunch, 0, len(hs))
	for _, h := range hs {
		marks = append(marks, HeldLaunch{Key: h.Key, What: h.What, At: h.At, Dismissed: true})
	}
	return writeHeld(path, marks)
}

// names splits the held entries into the launches the item names, how many more there are, the wakes that retry on their own and the wakes nothing retries.
func names(hs []HeldLaunch) (held []string, more int, waiting, notRetried []string) {
	for _, h := range hs {
		switch {
		case h.Dismissed:
		case h.Wake:
			waiting = append(waiting, h.What)
		case h.NoRetry:
			notRetried = append(notRetried, h.What)
		case len(held) < namedHeld:
			held = append(held, h.What)
		default:
			more++
		}
	}
	return held, more, waiting, notRetried
}

func withNames(r RiskUnaccepted, hs []HeldLaunch) RiskUnaccepted {
	r.Held, r.HeldMore, r.Waiting, r.NotRetried = names(hs)
	if len(r.Held) > 0 {
		r.What = r.Held[0]
	}
	return r
}

func riskFields(r RiskUnaccepted, message string) map[string]any {
	f := map[string]any{
		"kind":             KindRiskUnaccepted,
		"title":            "Couldn't launch " + r.What + " on " + config.HarnessName(r.Harness),
		"body":             message,
		KindRiskUnaccepted: r,
	}
	if !r.At.IsZero() {
		f["created"] = r.At.UTC().Format(time.RFC3339)
	}
	return f
}

// refreshRiskItem writes the item afresh, so it names the held launches and a Dismissed one opens again.
func refreshRiskItem(home string, r RiskUnaccepted, hs []HeldLaunch, message string) error {
	r = withNames(r, hs)
	id := riskItemID(r.Fleet, r.Harness, r.Platform)
	if !idPattern.MatchString(id) {
		return errors.New("inbox: " + id + " is not an item id")
	}
	if err := os.MkdirAll(filepath.Join(home, "inbox", AdmiralSession), 0o700); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(home, "inbox", AdmiralSession, answerName(id))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return replaceAdmiralItem(home, id, riskFields(r, message))
}

// refreshOpenRiskItem renames an item that is open; a closed or Dismissed one stays so.
func refreshOpenRiskItem(home, fleet, harness, platform string, hs []HeldLaunch) error {
	id := riskItemID(fleet, harness, platform)
	if !idPattern.MatchString(id) {
		return nil
	}
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return nil
	}
	defer dir.Close()
	if Answered(dir, id) {
		return nil
	}
	it, err := readItem(dir, AdmiralSession, id)
	if err != nil {
		return nil
	}
	r, ok := it.RiskUnaccepted()
	if !ok {
		return nil
	}
	var message string
	_ = json.Unmarshal(it.fields["body"], &message)
	return replaceAdmiralItem(home, id, riskFields(withNames(r, hs), message))
}

// replaceAdmiralItem writes the item over any one already there.
func replaceAdmiralItem(home, id string, fields map[string]any) error {
	dir := filepath.Join(home, "inbox", AdmiralSession)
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
	if err := os.Rename(tmp, filepath.Join(dir, id+".json")); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
