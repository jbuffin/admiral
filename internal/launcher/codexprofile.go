package launcher

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	admiralhome "github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/pelletier/go-toml/v2"
)

// A var for tests; Windows reads it from the token.
var userProfile = admiralhome.UserProfile

var codexFolderFlags = []flagRule{{names: []string{"--add-dir"}}, {names: []string{"-C", "--cd"}}}

// What Windows runs programs from, or holds them: refused though they are inside the profile. A profile may lack any.
var (
	appDataFolders  = []string{"AppData", "AppData/Local", "AppData/Roaming"}
	appDataPrograms = "AppData/Local/Programs"
)

// codexFolderValue is a folder Codex is given; from names the argument, "" for the launch folder.
type codexFolderValue struct{ path, from string }

// codexProfileRefusal keeps Windows Codex out of the profile folder, the folders holding it and AppData's
// program folders: its sandbox is given lasting write access under the folders it is given. An empty dir
// is a clone not made yet.
func codexProfileRefusal(goos, profile, dir string, args []string) error {
	if goos != "windows" {
		return nil
	}
	if profile == "" {
		return errors.New("Codex was not launched: Admiral can't find your profile folder, so it can't tell whether the launch stays inside it")
	}
	if i := slices.Index(args, "--"); i >= 0 {
		args = args[:i]
	}
	// A profile's rules can name any folder, and can extend each other, so they are not read.
	if codexSets(args, "default_permissions") || codexSets(args, "permissions") {
		return errors.New("Codex was not launched: Admiral can't check Codex permission profiles. Remove default_permissions and permissions from the dock's or the launch's arguments")
	}
	folders, err := codexArgFolders(args)
	if err != nil {
		return err
	}
	if dir != "" {
		folders = append([]codexFolderValue{{path: dir}}, folders...)
	}
	for _, f := range folders {
		if err := codexFolderRefusal(profile, f); err != nil {
			return err
		}
	}
	return nil
}

func codexFolderRefusal(profile string, f codexFolderValue) error {
	subject, advice := f.path, "Use a checkout elsewhere in your profile folder"
	if f.from != "" {
		subject, advice = f.path+" (from "+f.from+")", "Remove or change "+f.from+" in the dock's or the launch's arguments"
	}
	path, sep := f.path, string(filepath.Separator)
	switch {
	case f.from == "":
	case path == "~":
		path = profile
	case strings.HasPrefix(path, "~/"), strings.HasPrefix(path, `~\`):
		// Not filepath.Join, which would drop a .. before the link ahead of it is followed.
		path = profile + sep + path[2:]
	case !filepath.IsAbs(path):
		// Codex may resolve it against a folder Admiral does not know: -C, or a worktree made later.
		return fmt.Errorf("Codex was not launched: %s is not a whole path, so Admiral can't tell which folder it is. %s", subject, advice)
	}
	cannot := func(err error) error {
		return fmt.Errorf("Codex was not launched: Admiral can't check %s against your profile folder (%w). %s", subject, err, advice)
	}
	holds, err := pathid.Inside(profile, path)
	if err != nil {
		return cannot(err)
	}
	if holds {
		return fmt.Errorf("Codex was not launched: %s is your profile folder or holds it, and Codex's sandbox can be given lasting write access to AppData from there. %s", subject, advice)
	}
	refused, err := pathid.Inside(path, profile+sep+filepath.FromSlash(appDataPrograms))
	for _, folder := range appDataFolders {
		if refused || err != nil && !errors.Is(err, fs.ErrNotExist) {
			break
		}
		refused, err = pathid.Same(path, profile+sep+filepath.FromSlash(folder))
	}
	// path resolved above, so a folder that is not there is the profile's.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return cannot(err)
	}
	if refused {
		return fmt.Errorf("Codex was not launched: %s is a part of AppData that Codex's sandbox must not be given write access to. %s", subject, advice)
	}
	return nil
}

// codexArgFolders are the folders args give Codex to work in.
func codexArgFolders(args []string) ([]codexFolderValue, error) {
	var folders []codexFolderValue
	for i := 0; i < len(args); i++ {
		rule, value, joined := matchRule(codexFolderFlags, args[i])
		if rule == nil {
			continue
		}
		name := rule.names[0]
		for _, n := range rule.names[1:] {
			if strings.HasPrefix(args[i], n) {
				name = n
			}
		}
		if !joined && i+1 < len(args) {
			i++
			value = args[i]
		}
		if value == "" {
			return nil, fmt.Errorf("Codex was not launched: %s names no folder. Remove or change %s in the dock's or the launch's arguments", name, name)
		}
		folders = append(folders, codexFolderValue{value, name})
	}
	roots, err := codexWritableRoots(args)
	return slices.Concat(folders, roots), err
}

// codexWritableRoots are every sandbox_workspace_write.writable_roots, as a dotted key or in the whole
// table: which of two Codex keeps depends on how it reads a quoted key, so all are judged.
func codexWritableRoots(args []string) ([]codexFolderValue, error) {
	const table, key = "sandbox_workspace_write", "writable_roots"
	unreadable := errors.New("Codex was not launched: Admiral can't read " + table + "." + key + " to check it. Remove it from the dock's or the launch's arguments, or write it as a list of folders")
	var roots []codexFolderValue
	for _, c := range codexConfigArgs(args) {
		var parsed struct {
			V []string `toml:"v"`
		}
		var whole struct {
			V struct {
				WritableRoots []string `toml:"writable_roots"`
			} `toml:"v"`
		}
		switch c.key {
		case table + "." + key:
			if toml.Unmarshal([]byte("v="+c.value), &parsed) != nil {
				return nil, unreadable
			}
		case table:
			if toml.Unmarshal([]byte("v="+c.value), &whole) != nil {
				return nil, unreadable
			}
		}
		for _, path := range append(parsed.V, whole.V.WritableRoots...) {
			roots = append(roots, codexFolderValue{path, key})
		}
	}
	return roots, nil
}
