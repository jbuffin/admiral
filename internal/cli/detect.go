package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/pathid"
)

// Under launchd the setup terminal sees a minimal PATH, so detection also
// looks where the usual installers put commands.
var probeDirs = []string{"/opt/homebrew/bin", "/usr/local/bin", "~/.local/bin"}

// maxRootDepth is how far below ~ the search-root suggestions look.
const maxRootDepth = 3

// skipped never holds a checkout worth suggesting, or asks the Mac for
// permission to be read.
var skipped = map[string]bool{
	"Library": true, "Applications": true, "Downloads": true, "Movies": true,
	"Music": true, "Pictures": true, "Public": true, "node_modules": true,
}

// Detection never lists what is inside an identity directory. Looking for a
// harness by name only stats <dir>/<name>, so it still finds ~/.claude/local/claude.
type Detection struct {
	Home string
	Dirs []string // where executables are looked for: PATH, then the probes

	Harness  map[string]string // claude, codex, copilot → absolute path found
	Wrappers []string
	Refused  map[string]string // harness → why the one found cannot be launched
	// BatchWrappers are reported and never offered, as Admiral does not start a batch file.
	BatchWrappers []string
	Identity      []string // ~/.claude*, ~/.codex*, ~/.copilot* entries
	Suggested     []string // folders under ~ that hold git checkouts
	goos          string   // whose file-name rules the wrappers follow
}

var harnessNames = []string{"claude", "codex", "copilot"}

func linksElsewhere(e fs.DirEntry) bool {
	fi, err := e.Info()
	return err == nil && fsguard.IsLink(fi)
}

func Detect(userHome, pathEnv, admiralHome string, skip []string) Detection {
	d := Detection{Home: userHome, Harness: map[string]string{}, Refused: map[string]string{}, goos: runtime.GOOS}
	// The names first, so the scan below skips the detected identity directories too.
	if entries, err := os.ReadDir(userHome); err == nil {
		for _, e := range entries {
			if hasHarnessPrefix(strings.TrimPrefix(e.Name(), ".")) && strings.HasPrefix(e.Name(), ".") && (e.IsDir() || linksElsewhere(e)) {
				d.Identity = append(d.Identity, filepath.Join(userHome, e.Name()))
			}
		}
	}
	skip = append(append([]string{}, skip...), d.Identity...)
	// An identity folder that can't be resolved would otherwise count every folder as inside it.
	skip = slices.DeleteFunc(skip, func(id string) bool {
		_, err := pathid.Resolve(id)
		return err != nil
	})
	inside := func(p string) bool {
		for _, id := range skip {
			// A folder that can't be resolved is skipped too.
			if in, err := pathid.Inside(p, id); err != nil || in {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	var scan []string // the entries whose names may be listed, for wrappers
	add := func(dir string) {
		if strings.HasPrefix(dir, "~/") {
			dir = filepath.Join(userHome, dir[2:])
		}
		if filepath.IsAbs(dir) && !seen[dir] { // a relative entry means whatever the cwd is
			seen[dir] = true
			d.Dirs = append(d.Dirs, dir)
			if !inside(dir) {
				scan = append(scan, dir)
			}
		}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		add(dir)
	}
	for _, dir := range probeDirs {
		add(dir)
	}

	for _, h := range harnessNames {
		p, err := config.FindIn(h, d.Dirs)
		switch {
		case err == nil:
			d.Harness[h] = p
		case d.goos == "windows" && !errors.Is(err, fs.ErrNotExist):
			d.Refused[h] = err.Error()
		}
	}
	wrapper := map[string]bool{}
	for _, dir := range scan {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			stem := d.stem(e.Name())
			if slices.Contains(harnessNames, stem) || !hasHarnessPrefix(stem) {
				continue
			}
			// Executable would answer for a sibling with one of PATHEXT's extensions.
			if d.goos == "windows" && !childproc.IsProgramName(e.Name()) {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if _, ok := childproc.Executable(p); ok && !wrapper[p] {
				wrapper[p] = true
				if d.goos == "windows" && config.BatchError(p) != nil {
					d.BatchWrappers = append(d.BatchWrappers, p)
				} else {
					d.Wrappers = append(d.Wrappers, p)
				}
			}
		}
	}

	d.Suggested = suggestRoots(userHome, admiralHome, inside)
	return d
}

func hasHarnessPrefix(name string) bool {
	for _, h := range harnessNames {
		if strings.HasPrefix(name, h) {
			return true
		}
	}
	return false
}

func (d Detection) hasIdentity(dir string) bool {
	for _, id := range d.Identity {
		if id == dir {
			return true
		}
	}
	return false
}

// Lookup does not follow a symlink.
func (d Detection) Lookup(name string) (string, bool) {
	p, err := config.FindIn(name, d.Dirs)
	if err != nil {
		return "", false
	}
	return p, true
}

// stem is a command's name as typed: on Windows without its extension, in lower case.
func (d Detection) stem(name string) string {
	if d.goos != "windows" {
		return name
	}
	return strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
}

// suggestRoots skips every dot-directory, so identity directories are never entered.
func suggestRoots(userHome, admiralHome string, skip func(string) bool) []string {
	var out []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		holds := false
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") || skipped[name] {
				continue
			}
			child := filepath.Join(dir, name)
			if own, _ := pathid.Same(child, admiralHome); own || skip(child) {
				continue
			}
			if _, err := os.Lstat(filepath.Join(child, ".git")); err == nil {
				holds = true
				continue
			}
			if depth+1 < maxRootDepth {
				walk(child, depth+1)
			}
		}
		if holds && dir != userHome {
			out = append(out, dir)
		}
	}
	walk(userHome, 0)
	return out
}

func (d Detection) Report(w io.Writer) {
	for _, h := range harnessNames {
		if p, ok := d.Harness[h]; ok {
			fmt.Fprintf(w, "Harness %s: %s\n", h, p)
		} else if why, ok := d.Refused[h]; ok {
			fmt.Fprintf(w, "Harness %s: unusable: %s\n", h, why)
		} else {
			fmt.Fprintf(w, "Harness %s: not found on PATH or in %s\n", h, strings.Join(probeDirs, ", "))
		}
	}
	for _, p := range d.Wrappers {
		fmt.Fprintf(w, "Wrapper: %s\n", p)
	}
	for _, p := range d.BatchWrappers {
		fmt.Fprintf(w, "Wrapper: %s (unusable: %v)\n", p, config.BatchError(p))
	}
	for _, p := range d.Identity {
		fmt.Fprintf(w, "Identity directory: %s\n", p)
	}
	for _, p := range d.Suggested {
		fmt.Fprintf(w, "Suggested search root: %s\n", p)
	}
}

func (d Detection) WrappersOf(harness string) []string {
	var out []string
	for _, w := range d.Wrappers {
		if stem := d.stem(filepath.Base(w)); strings.HasPrefix(stem, harness+"-") {
			out = append(out, w)
		}
	}
	return out
}

func (d Detection) WrapperFor(harness, key string) (string, bool) {
	for _, w := range d.WrappersOf(harness) {
		stem := d.stem(filepath.Base(w))
		if stem == harness+"-"+key || d.goos == "windows" && strings.EqualFold(stem, harness+"-"+key) {
			return w, true
		}
	}
	return "", false
}
