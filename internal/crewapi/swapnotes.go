package crewapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/savefile"
)

// NoteSwap turns one notes file of a member from one text into another; nil is no file.
type NoteSwap struct {
	Member string  `json:"member"`
	Repo   string  `json:"repo,omitempty"` // "<owner>/<repo>", empty for the fleet scope
	From   *string `json:"from"`
	To     *string `json:"to"`
}

// NotesChangedError lists the swaps, by index, whose file no longer holds From.
type NotesChangedError struct{ Scopes []int }

func (e *NotesChangedError) Error() string { return "the notes changed since they were read" }

// The journal is outside every crew directory, which may be shared and may hold only crew files.
const swapJournal = "crew-swap.json"

type journal struct {
	Key   string     `json:"key"`
	Swaps []NoteSwap `json:"swaps"`
}

// A test stops the process here, between one file and the next.
var afterNoteSwapWrite = func(index int) {}

// SwapNotes writes every swap under fleet key's crew directory, or none: a file that no longer holds From
// refuses them all with *NotesChangedError, and a swap a crash cut short is put back by RecoverNotes.
func SwapNotes(home, key string, swaps []NoteSwap) error {
	j := journal{Key: key, Swaps: swaps}
	if err := j.check(); err != nil {
		return err
	}
	// A filesystem that ignores case holds one file for both.
	paths := map[string]bool{}
	for _, s := range swaps {
		p := strings.ToLower(s.Member + "/" + s.Repo)
		if paths[p] {
			return fmt.Errorf("two swaps of %s's notes file for %q", s.Member, s.Repo)
		}
		paths[p] = true
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	if err := recoverNotes(home); err != nil {
		return err
	}
	var changed []int
	for i, s := range swaps {
		cur, err := j.read(home, s)
		if err != nil {
			return err
		}
		if !sameText(cur, s.From) {
			changed = append(changed, i)
		}
	}
	if len(changed) > 0 {
		return &NotesChangedError{Scopes: changed}
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	path := filepath.Join(home, swapJournal)
	if err := savefile.Write(path, raw, savefile.Options{Sync: true}); err != nil {
		return err
	}
	for i, s := range swaps {
		if sameText(s.From, s.To) {
			continue
		}
		// An edit made while the files before this one were written is the engineer's, and is kept.
		cur, err := j.read(home, s)
		if err == nil && !sameText(cur, s.From) {
			if err := j.putBack(home, swaps[:i]); err != nil {
				return err
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			return &NotesChangedError{Scopes: []int{i}}
		}
		if err != nil {
			return errors.Join(err, recoverNotes(home))
		}
		if err := j.put(home, s, s.To); err != nil {
			return errors.Join(err, recoverNotes(home))
		}
		afterNoteSwapWrite(i)
	}
	// Removing the journal is what commits the swap.
	if err := os.Remove(path); err != nil {
		return errors.Join(err, recoverNotes(home))
	}
	return nil
}

// ReadNotes is one notes file's text as SwapNotes compares it, nil when there is none.
func ReadNotes(home, key, member, repo string) (*string, error) {
	j := journal{Key: key, Swaps: []NoteSwap{{Member: member, Repo: repo}}}
	if err := j.check(); err != nil {
		return nil, err
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	if err := recoverNotes(home); err != nil {
		return nil, err
	}
	return j.read(home, j.Swaps[0])
}

// RecoverNotes puts back every file of a swap that did not finish. Call it before anything reads the notes.
func RecoverNotes(home string) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	return recoverNotes(home)
}

func recoverNotes(home string) error {
	path := filepath.Join(home, swapJournal)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var j journal
	err = json.Unmarshal(raw, &j)
	if err == nil {
		err = j.check()
	}
	if err != nil {
		return setAside(path, err)
	}
	if err := j.putBack(home, j.Swaps); err != nil {
		return err
	}
	return os.Remove(path)
}

// setAside keeps a journal no restart could read, so it stops blocking every fleet's swaps.
func setAside(path string, why error) error {
	kept := strings.TrimSuffix(path, ".json") + ".unreadable-" + strconv.FormatInt(time.Now().UnixNano(), 10) + ".json"
	if err := savefile.Rename(path, kept, nil); err != nil {
		return err
	}
	log.Printf("crew notes: the swap journal can't be read (%v); kept as %s", why, kept)
	return nil
}

// putBack restores every file that holds its swap's new text; one that holds neither was edited since.
func (j journal) putBack(home string, swaps []NoteSwap) error {
	for _, s := range swaps {
		cur, err := j.read(home, s)
		if err != nil {
			return err
		}
		if !sameText(cur, s.From) && sameText(cur, s.To) {
			if err := j.put(home, s, s.From); err != nil {
				return err
			}
		}
	}
	return nil
}

func (j journal) check() error {
	if !safeKey(j.Key) {
		return errors.New("not a fleet key")
	}
	for _, s := range j.Swaps {
		if _, _, ok := crew.SplitRepo(s.Repo); !crew.ValidName(s.Member) || (s.Repo != "" && !ok) {
			return errors.New("not a member's scope")
		}
	}
	return nil
}

// place is the directories from the home down to s's file, and the file's name.
func (j journal) place(s NoteSwap) (dirs []string, file string) {
	dirs, file = scopeFile{member: s.Member, repo: s.Repo}.location()
	return append([]string{"fleets", j.Key, "crew"}, dirs...), file
}

func (j journal) read(home string, s NoteSwap) (*string, error) {
	dirs, file := j.place(s)
	dir, ok, err := walk(home, false, dirs...)
	if err != nil || !ok {
		return nil, err
	}
	raw, found, err := readRegular(filepath.Join(dir, file))
	if err != nil || !found {
		return nil, err
	}
	text := string(raw)
	return &text, nil
}

func (j journal) put(home string, s NoteSwap, text *string) error {
	dirs, file := j.place(s)
	dir, ok, err := walk(home, text != nil, dirs...)
	if err != nil {
		return err
	}
	if text != nil {
		return writeAtomic(dir, file, []byte(*text))
	}
	if !ok {
		return nil
	}
	if err := os.Remove(filepath.Join(dir, file)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
