package editors

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestVSCodeIsFoundOnLinuxByItsCodeCommandOrItsInstallFolders(t *testing.T) {
	home := "/home/me"
	for _, c := range []struct {
		name   string
		onPath bool
		there  string
		want   bool
	}{
		{"nothing installed", false, "", false},
		{"code on PATH", true, "", true},
		{"the distro package folder", false, "/usr/share/code", true},
		{"a snap", false, "/snap/code/current", true},
		{"a flatpak", false, "/var/lib/flatpak/app/com.visualstudio.code", true},
		{"a user flatpak", false, home + "/.local/share/flatpak/app/com.visualstudio.code", true},
	} {
		d := detector{
			lookPath: func(name string) (string, error) {
				if c.onPath && name == "code" {
					return "/usr/bin/code", nil
				}
				return "", exec.ErrNotFound
			},
			isDir: func(p string) bool { return filepath.ToSlash(p) == c.there },
			home:  home,
		}
		if got := installedOnLinux(d); got != c.want {
			t.Errorf("%s: installed = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestACodeCommandOnThePathCountsAsInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Linux editor command has no extension, which Windows needs")
	}
	dir := t.TempDir()
	testexe.Write(t, filepath.Join(dir, "code"), "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", dir)
	if !installedOnLinux(realDetector()) {
		t.Error("a fake code on PATH was not found")
	}
}
