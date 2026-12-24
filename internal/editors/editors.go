// Package editors tells a client which editors it can open a ship's folder in.
package editors

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/server"
)

// Service answers GET /api/editors. Local says whether the request comes from this machine itself;
// VSCode says whether VS Code is installed here, and is the seam tests set.
type Service struct {
	Local  func(*http.Request) bool
	VSCode func() bool
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/editors", func(w http.ResponseWriter, r *http.Request) {
		var a struct {
			Local  bool `json:"local"`
			VSCode struct {
				Installed bool `json:"installed"`
			} `json:"vscode"`
		}
		a.Local = s.Local != nil && s.Local(r)
		// A remote caller never sees whether this machine has VS Code, and the lookup is skipped for it.
		if a.Local && s.VSCode != nil {
			a.VSCode.Installed = s.VSCode()
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(a)
	})
}

func (s *Service) Connected(*server.Client) {}

var _ server.Module = (*Service)(nil)

const bundleID = "com.microsoft.VSCode"

const lookupTimeout = 2 * time.Second

// VSCodeInstalled looks for VS Code on this machine without launching or revealing anything. On a Mac: Spotlight by
// bundle id, then the two folders an app is usually dragged into. On Linux and Windows: the code command, then the
// folders it installs into.
func VSCodeInstalled() bool {
	if runtime.GOOS == "linux" {
		return installedOnLinux(realDetector())
	}
	if runtime.GOOS == "windows" {
		return installedOnWindows(realDetector())
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "mdfind", "kMDItemCFBundleIdentifier == '"+bundleID+"'")
	cmd.Env = childenv.Base()
	if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		return true
	}
	roots := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Applications"))
	}
	for _, root := range roots {
		if fi, err := os.Stat(filepath.Join(root, "Visual Studio Code.app")); err == nil && fi.IsDir() {
			return true
		}
	}
	return false
}

// detector is what the Linux and Windows lookups read, so a test can stand in for the machine.
type detector struct {
	lookPath func(string) (string, error)
	isDir    func(string) bool
	home     string
	getenv   func(string) string
}

func realDetector() detector {
	home, _ := os.UserHomeDir()
	return detector{
		lookPath: childenv.LookPath,
		isDir:    func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() },
		home:     home,
		getenv:   os.Getenv,
	}
}

// installedOnLinux covers the ways VS Code lands on Linux: the code command (deb, rpm, tarball, snap's /snap/bin),
// the distro folder, a snap and a system or user flatpak.
func installedOnLinux(d detector) bool {
	if _, err := d.lookPath("code"); err == nil {
		return true
	}
	dirs := []string{"/usr/share/code", "/snap/code/current", "/var/lib/flatpak/app/com.visualstudio.code"}
	if d.home != "" {
		dirs = append(dirs, filepath.Join(d.home, ".local/share/flatpak/app/com.visualstudio.code"))
	}
	for _, dir := range dirs {
		if d.isDir(dir) {
			return true
		}
	}
	return false
}

// installedOnWindows covers the user and system installers. code is a batch file there, looked up and never started.
func installedOnWindows(d detector) bool {
	if _, err := d.lookPath("code"); err == nil {
		return true
	}
	for _, root := range [][]string{{"LOCALAPPDATA", "Programs"}, {"ProgramFiles"}, {"ProgramFiles(x86)"}} {
		// An unset variable would leave a path relative to the working folder.
		if dir := d.getenv(root[0]); dir != "" && d.isDir(filepath.Join(dir, filepath.Join(root[1:]...), "Microsoft VS Code")) {
			return true
		}
	}
	return false
}
