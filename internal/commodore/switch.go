package commodore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/skillindex"
)

// The values of SwitchResult.Code besides RunError's.
const (
	FailSharedCopy = "shared-copy"     // a loose copy sits in a folder another fleet reads
	FailMove       = "move-failed"     // a loose skill folder could not be renamed into the backup
	FailStillLoose = "still-loose"     // the harness plugin still does not load after the move
	FailUnknown    = "unknown-version" // Commodore's version cannot be read and it is not a loose copy
	FailInternal   = "internal"
)

// OtherDock is another fleet's dock, whose loose skill folders a switch must not change.
type OtherDock struct {
	FleetName string
	Dock      config.Harness
}

// Switch moves a dock from loose skills to the harness plugin. It moves loose skill folders into a backup and deletes nothing.
type Switch struct {
	Fleet      string
	Dock       config.Harness
	Others     []OtherDock
	BackupRoot string
	Installer  Installer
	Now        func() time.Time
	Rename     func(from, to string) error // nil is os.Rename
}

// SwitchResult is how a switch ended: Code is empty when it worked. Steps are the commands that undo a done switch, or a failed one's markdown steps to finish by hand.
type SwitchResult struct {
	State   State
	Code    string
	Message string
	Backup  string
	Steps   []string
}

type move struct {
	from, to string
	dir      skillindex.LooseDir
}

func (s Switch) Run(ctx context.Context) SwitchResult {
	var warning string
	if out, err := s.Installer.Run(ctx, s.Dock, Install); errors.Is(err, ErrAutoUpdate) {
		warning = err.Error()
	} else if err != nil {
		return s.failedRun(err, out, Install)
	}
	names, err := skillindex.PluginSkills(s.Dock.Name, s.Dock.Environ(), PluginKey(s.Dock))
	if err != nil {
		return s.failed(FailInternal, "Admiral installed the harness plugin but couldn't read its skill names, so it moved nothing: "+err.Error(), nil)
	}
	backup := filepath.Join(s.BackupRoot, s.Fleet+"-"+s.Dock.Name, s.Now().UTC().Format("20060102T150405Z"))
	moves, shared := s.plan(names, backup)
	if shared != nil {
		return *shared
	}

	rename := s.Rename
	if rename == nil {
		rename = os.Rename
	}
	for i, m := range moves {
		err := os.MkdirAll(filepath.Dir(m.to), 0o700)
		// A rename can replace what is already there, and a backup is never overwritten.
		if _, statErr := os.Lstat(m.to); err == nil && statErr == nil {
			err = fmt.Errorf("%s already exists", m.to)
		}
		if err == nil {
			err = rename(m.from, m.to)
		}
		if err != nil {
			outcome := "Nothing was changed."
			if left := putBack(moves[:i], rename); left != "" {
				outcome = left
			}
			return s.failed(FailMove, fmt.Sprintf("Admiral couldn't move `%s`: `%v`. %s", m.from, err, outcome), byHand(m.from, backup))
		}
	}

	state := Detect(s.Dock)
	if state.State != StateOK && state.State != StateOutdated {
		winner, _ := skillindex.LookupCommodore(s.Dock.Name, s.Dock.Environ(), "")
		message := "Admiral installed the harness plugin but " + s.Dock.Name + " doesn't load it, so Admiral put everything back."
		var steps []string
		if winner.Dir != "" {
			message = fmt.Sprintf("Commodore still loads as loose skills from `%s`, so Admiral put everything back.", winner.Dir)
			steps = byHand(winner.Dir, backup)
		}
		if left := putBack(moves, rename); left != "" {
			message += " " + left
		}
		return s.failed(FailStillLoose, message, steps)
	}

	res := SwitchResult{State: state, Message: warning}
	if len(moves) > 0 {
		res.Backup = backup
		for _, m := range moves {
			res.Steps = append(res.Steps, "mv "+quote(m.to)+" "+quote(m.dir.Dir)+"/")
		}
		res.Steps = append(res.Steps, inDock(s.Dock, uninstallCommand(s.Dock)))
	}
	if state.State == StateOutdated {
		if out, err := s.Installer.Run(ctx, s.Dock, Update); err != nil {
			failed := s.failedRun(err, out, Update)
			failed.Backup = res.Backup
			for _, undo := range res.Steps {
				failed.Steps = append(failed.Steps, "To undo the switch: `"+undo+"`")
			}
			return failed
		}
		res.State = Detect(s.Dock)
	}
	return res
}

// plan lists the loose skill folders to move, or the failure when Commodore's sits in a folder another fleet reads.
func (s Switch) plan(names []string, backup string) ([]move, *SwitchResult) {
	var others []reach
	for _, o := range s.Others {
		for _, d := range skillindex.LooseDirs(o.Dock.Name, o.Dock.Environ()) {
			others = append(others, reach{o.FleetName, resolved(d.Dir)})
			entries, _ := os.ReadDir(d.Dir)
			for _, e := range entries {
				for _, p := range linkedPaths(filepath.Join(d.Dir, e.Name())) {
					others = append(others, reach{o.FleetName, p})
				}
			}
		}
	}
	var moves, blocked []move
	var fleets []string
	var seen []string
	for _, d := range skillindex.LooseDirs(s.Dock.Name, s.Dock.Environ()) {
		key := resolved(d.Dir)
		if slices.ContainsFunc(seen, func(k string) bool {
			same, err := pathid.Same(k, key)
			return k == key || err == nil && same
		}) {
			continue
		}
		seen = append(seen, key)
		var here []move
		for _, name := range names {
			from := filepath.Join(d.Dir, name)
			if fi, err := os.Lstat(from); err != nil || !(fi.IsDir() || fsguard.IsLink(fi)) {
				continue
			}
			here = append(here, move{from, filepath.Join(backup, d.Label, name), d})
		}
		readers := readersOf(others, key)
		switch {
		case len(readers) == 0:
			moves = append(moves, here...)
		case slices.ContainsFunc(here, func(m move) bool { return filepath.Base(m.from) == "commodore" }):
			blocked = append(blocked, here...)
			for _, f := range readers {
				if !slices.Contains(fleets, f) {
					fleets = append(fleets, f)
				}
			}
		}
	}
	if len(blocked) == 0 {
		return moves, nil
	}
	var folders, commands []string
	for i := 0; i < len(blocked); {
		d, to := blocked[i].dir, backup
		var froms []string
		for ; i < len(blocked) && blocked[i].dir == d; i++ {
			froms = append(froms, quote(blocked[i].from))
		}
		// Two shared folders hold the same names, so each gets its own place.
		if len(folders) > 0 {
			to = filepath.Join(backup, d.Label)
		}
		folders = append(folders, "`"+d.Dir+"`")
		commands = append(commands, "mkdir -p "+quote(to)+" && mv "+strings.Join(froms, " ")+" "+quote(to)+"/")
	}
	who := "the fleet `" + fleets[0] + "` also reads"
	if len(fleets) > 1 {
		who = "the fleets `" + strings.Join(fleets, "`, `") + "` also read"
	}
	res := s.failed(FailSharedCopy,
		fmt.Sprintf("Commodore is loose in %s, which %s, so Admiral won't move it from here.", strings.Join(folders, " and "), who),
		[]string{
			"In a terminal, move the package's loose skills out of that folder: `" + strings.Join(commands, " && ") + "`",
			"Close this sheet and open it again. Then press **Switch to plugin** on each of those fleets, or ask each fleet's AdmiralBot.",
		})
	return nil, &res
}

func (s Switch) failed(code, message string, steps []string) SwitchResult {
	return SwitchResult{State: Detect(s.Dock), Code: code, Message: message, Steps: steps}
}

func (s Switch) failedRun(err error, output string, a Action) SwitchResult {
	code, message, steps := RunFailure(s.Dock, a, output, err)
	return s.failed(code, message, steps)
}

// RunFailure is a failed run's code, its message with the end of the output, and the commands that do the same by hand, as markdown.
func RunFailure(dock config.Harness, a Action, output string, err error) (code, message string, steps []string) {
	code = FailCommand
	var run *RunError
	if errors.As(err, &run) {
		code = run.Code
	}
	message = err.Error()
	if tail := LastLines(output, 20); tail != "" {
		message += "\n" + tail
	}
	for _, c := range ByHand(dock, a) {
		steps = append(steps, "`"+c+"`")
	}
	return code, message, steps
}

func byHand(path, backup string) []string {
	return []string{
		"Move it by hand: `mkdir -p " + quote(backup) + " && mv " + quote(path) + " " + quote(backup) + "/`",
		"Then press **Switch to plugin** again.",
	}
}

// putBack undoes moves, last first, and says what stayed in the backup.
func putBack(moves []move, rename func(from, to string) error) string {
	var left []string
	for i := len(moves) - 1; i >= 0; i-- {
		m := moves[i]
		if _, err := os.Lstat(m.to); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := rename(m.to, m.from); err != nil {
			left = append(left, "`"+m.to+"`")
		}
	}
	if len(left) == 0 {
		return ""
	}
	return "Admiral couldn't put these back, so they are still in the backup: " + strings.Join(left, ", ") + "."
}

// reach is a path another fleet's dock loads through: a loose folder, or a step of a link in one.
type reach struct{ fleet, path string }

// readersOf names the fleets that load through the folder or something in it.
func readersOf(others []reach, folder string) []string {
	var fleets []string
	for _, r := range others {
		if reaches(r.path, folder) && !slices.Contains(fleets, r.fleet) {
			fleets = append(fleets, r.fleet)
		}
	}
	return fleets
}

// reaches says whether path is folder or an entry in it, a link included. A folder that can't be resolved counts as
// reached, so nothing is moved from under it.
func reaches(path, folder string) bool {
	if same, err := pathid.Same(path, folder); err == nil && same {
		return true
	}
	// The parent, so that a link which lives in the folder is not followed out of it.
	in, err := pathid.Inside(filepath.Dir(path), folder)
	return err != nil || in
}

// linkedPaths lists every path a link passes through to its target, since moving any of them breaks it.
func linkedPaths(path string) []string {
	var out []string
	// The bound ends a link loop.
	for range 40 {
		target, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(resolved(filepath.Dir(path)), target)
		}
		path = filepath.Join(resolved(filepath.Dir(target)), filepath.Base(target))
		out = append(out, path)
	}
	return out
}

// resolved is a folder's path with its links followed, so two ways to one folder compare equal.
func resolved(dir string) string {
	if p, err := pathid.Resolve(dir); err == nil {
		return p
	}
	return filepath.Clean(dir)
}

// quote leaves a plain path as it is and single-quotes one a shell would split or expand.
func quote(p string) string {
	plain := func(r rune) bool {
		return r == '/' || r == '.' || r == '-' || r == '_' || r == '+' || r == '@' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	if strings.IndexFunc(p, func(r rune) bool { return !plain(r) }) < 0 {
		return p
	}
	return singleQuote(p)
}

func singleQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func uninstallCommand(dock config.Harness) string {
	if dock.Name == "codex" {
		return "codex plugin remove " + PluginKey(dock)
	}
	return dock.Name + " plugin uninstall " + PluginKey(dock)
}
