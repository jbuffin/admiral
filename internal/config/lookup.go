package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childproc"
)

// lookHarness finds exe by goos's rules; check is nil for a regular file this account can read and run.
func lookHarness(goos, exe, searchPath, pathext string, check func(string) error) (string, error) {
	var dirs []string
	if goos == "windows" {
		dirs = childenv.SplitWindowsPath(searchPath)
	} else {
		dirs = strings.Split(searchPath, ":")
	}
	return lookDirs(goos, exe, dirs, pathext, check)
}

// FindIn finds the harness executable exe in dirs, by the rules a fleet's is looked up with.
func FindIn(exe string, dirs []string) (string, error) {
	return lookDirs(runtime.GOOS, exe, dirs, os.Getenv("PATHEXT"), nil)
}

func lookDirs(goos, exe string, dirs []string, pathext string, check func(string) error) (string, error) {
	if check == nil {
		check = fileCheck(goos)
	}
	if goos == "windows" {
		return lookWindows(exe, dirs, pathext, check)
	}
	if path.IsAbs(exe) {
		if err := check(exe); err != nil {
			return "", fmt.Errorf("%s: %w", exe, err)
		}
		return exe, nil
	}
	if strings.Contains(exe, "/") {
		return "", fmt.Errorf("%s: must be a name or an absolute path", exe)
	}
	var why error
	for _, dir := range dirs {
		if !path.IsAbs(dir) { // a relative entry would resolve against whatever the cwd is
			continue
		}
		p := path.Join(dir, exe)
		err := check(p)
		if err == nil {
			return p, nil
		}
		if why == nil && !notThere(err) {
			why = fmt.Errorf("%s: %w", p, err)
		}
	}
	if why == nil {
		why = fmt.Errorf("%s is not on PATH: %w", exe, fs.ErrNotExist)
	}
	return "", why
}

// lookWindows never picks a batch file, but returns the one it refused beside the reason.
func lookWindows(exe string, dirs []string, pathext string, check func(string) error) (string, error) {
	var bases []string
	switch {
	case childenv.WindowsAbs(exe):
		bases = []string{exe}
	case strings.ContainsAny(exe, `\/:`):
		return "", fmt.Errorf("%s: must be a name or an absolute path", exe)
	default:
		for _, dir := range dirs {
			if childenv.WindowsAbs(dir) {
				bases = append(bases, strings.ReplaceAll(strings.TrimRight(dir, `\/`)+`\`+exe, "/", `\`))
			}
		}
	}
	var shim string
	var unusable, other error
	for _, base := range bases {
		for _, name := range childenv.WindowsNames(base, pathext) {
			switch err := check(name); {
			case err == nil && BatchError(name) == nil:
				return name, nil
			case err == nil:
				if shim == "" {
					shim = name
				}
			case unusable == nil && !notThere(err):
				unusable = fmt.Errorf("%s: %w", name, err)
			}
		}
		if other == nil && !childenv.IsProgramName(base) && check(base) == nil {
			other = fmt.Errorf("%s is not a program Windows can start: install the harness's native .exe", base)
		}
	}
	switch {
	case unusable != nil:
		return "", unusable
	case shim != "":
		return shim, BatchError(shim)
	case other != nil:
		return "", other
	}
	return "", fmt.Errorf("%s is not on PATH: %w", exe, fs.ErrNotExist)
}

// BatchError says why Windows must not start the batch file at p, and is nil for any other file.
func BatchError(p string) error {
	if !childenv.IsBatch(p) {
		return nil
	}
	// Go quotes arguments for a program's own parser, which cmd.exe does not use.
	return fmt.Errorf("%s is a batch file, and cmd.exe would read Admiral's arguments again as commands: install the harness's native .exe, or set executable to one", p)
}

func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// programMode allows Windows any non-directory: an app-execution alias is irregular and still starts.
func programMode(goos string, m fs.FileMode) bool {
	if goos == "windows" {
		return !m.IsDir()
	}
	return m.IsRegular()
}

// fileCheck's errors leave the path out, which the caller adds.
func fileCheck(goos string) func(string) error {
	return func(p string) error {
		st, err := os.Stat(p)
		if err != nil {
			return withoutPath(err)
		}
		if !programMode(goos, st.Mode()) {
			return errors.New("not a regular file")
		}
		if goos != "windows" {
			if _, ok := childproc.Executable(p); !ok {
				return fmt.Errorf("no execute permission: %w", fs.ErrPermission)
			}
			return nil
		}
		// Only a refusal counts: some programs Windows starts cannot be opened.
		f, err := os.Open(p)
		if errors.Is(err, fs.ErrPermission) {
			return withoutPath(err)
		}
		if err == nil {
			_ = f.Close()
		}
		return nil
	}
}

func withoutPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// envName is goos's spelling of a variable Admiral reads by name, in whatever case it was written.
func envName(goos, key string) string {
	if goos == "windows" {
		for _, name := range []string{"PATH", "PATHEXT"} {
			if strings.EqualFold(key, name) {
				return name
			}
		}
	}
	return key
}

// mergeEnv lays own over base; Windows matches names without case.
func mergeEnv(goos string, base []string, own map[string]string) []string {
	env := map[string][2]string{}
	set := func(k, v string) {
		id := k
		if goos == "windows" {
			id, k = strings.ToUpper(k), envName(goos, k)
		}
		env[id] = [2]string{k, v}
	}
	for _, kv := range base {
		if k, v, ok := strings.Cut(kv, "="); ok {
			set(k, v)
		}
	}
	names := make([]string, 0, len(own))
	for k := range own {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		set(k, own[k])
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		out = append(out, kv[0]+"="+kv[1])
	}
	return out
}

// ResolveError says why Resolve finds no usable executable, and is nil when it does.
func (h Harness) ResolveError() error {
	_, err := findExecutable(h.Executable, h.Env)
	return err
}

// NotStarted is missing, unless Windows refused a file that is there: then it says why.
func (h Harness) NotStarted(missing string) string {
	if why := Refused(runtime.GOOS, h.Name, h.ResolveError()); why != "" {
		return why
	}
	return missing
}

// untrustedMountPoint is Windows's ERROR_UNTRUSTED_MOUNT_POINT, which no other OS names.
const untrustedMountPoint = syscall.Errno(448)

// Refused says why goos would not start a harness's executable that is there; empty when err is not such a refusal.
func Refused(goos, harness string, err error) string {
	switch {
	case goos != "windows" || err == nil || errors.Is(err, fs.ErrNotExist):
		return ""
	case errors.Is(err, untrustedMountPoint):
		return harness + ": Windows refused the path to it (untrusted mount point), so set the fleet's executable to its real path"
	}
	return harness + " could not be started: " + err.Error()
}
