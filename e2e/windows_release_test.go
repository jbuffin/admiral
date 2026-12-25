//go:build packaging

package e2e

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// windowsRelease runs `make release GOOS=windows` into a fresh DIST and returns it.
// GOOS is a make argument: the Go environment alone picks no release target.
func windowsRelease(t *testing.T, args ...string) string {
	t.Helper()
	if len(officialLogoFiles()) > 0 {
		t.Skip("web/logos/official/ holds personal logos: the shared release build needs a checkout without them")
	}
	tmp := t.TempDir()
	dist := filepath.Join(tmp, "dist")
	args = append([]string{"release", "GOOS=windows", "VERSION=" + releaseVer, "DIST=" + dist, "BIN=" + filepath.Join(tmp, "admiral")}, args...)
	cmd := exec.CommandContext(testCtx(t), "make", args...)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make %v: %v\n%s", args, err, tail(string(out), 1500))
	}
	return dist
}

func zipFiles(t *testing.T, path string) map[string][]byte {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("no readable zip: %v", err)
	}
	defer z.Close()
	got := map[string][]byte{}
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[f.Name] = b
	}
	return got
}

func isProgram(t *testing.T, bin []byte, name string, machine, subsystem uint16) {
	t.Helper()
	f, err := pe.NewFile(bytes.NewReader(bin))
	if err != nil {
		t.Errorf("%s is not a Windows executable: %v", name, err)
		return
	}
	if f.Machine != machine {
		t.Errorf("%s machine %#x, want %#x", name, f.Machine, machine)
	}
	header, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || header.Subsystem != subsystem {
		t.Errorf("%s does not have subsystem %d: %+v", name, subsystem, f.OptionalHeader)
	}
}

func TestPackagingWindowsReleaseZips(t *testing.T) {
	dist := windowsRelease(t)

	for arch, machine := range map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64} {
		t.Run(arch, func(t *testing.T) {
			name := "admiral-" + releaseVer + "-windows-" + arch
			path := filepath.Join(dist, name+".zip")
			files := zipFiles(t, path)

			sum, err := os.ReadFile(path + ".sha256")
			if want := sha256Hex(t, path) + "  " + name + ".zip\n"; err != nil || string(sum) != want {
				t.Errorf("checksum file is %q (%v), want %q", sum, err, want)
			}
			for _, file := range []string{"admiral.exe", "admiralw.exe", "LICENSE", "THIRD_PARTY_NOTICES"} {
				if len(files["admiral/"+file]) == 0 {
					t.Errorf("zip has no admiral/%s; entries: %v", file, keys(files))
				}
			}
			isProgram(t, files["admiral/admiral.exe"], "admiral.exe", machine, pe.IMAGE_SUBSYSTEM_WINDOWS_CUI)
			// The GUI subsystem keeps the logon task from opening a console window.
			isProgram(t, files["admiral/admiralw.exe"], "admiralw.exe", machine, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
			if !bytes.Contains(files["admiral/admiral.exe"], []byte(releaseVer)) {
				t.Errorf("admiral.exe does not contain the version %q", releaseVer)
			}
		})
	}

	script, err := os.ReadFile(filepath.Join(repoRoot, "packaging", "install.ps1"))
	if err != nil {
		t.Fatalf("no installer to publish: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dist, "install.ps1")); err != nil || !bytes.Equal(got, script) {
		t.Errorf("DIST/install.ps1 is not a copy of packaging/install.ps1 (%v)", err)
	}
}

// make runs a recipe line that names $(MAKE) even under -n, and the release loop is one line.
func TestPackagingWindowsReleaseDryRunBuildsNothing(t *testing.T) {
	tmp := t.TempDir()
	dist := filepath.Join(tmp, "dist")
	cmd := exec.CommandContext(testCtx(t), "make", "-n", "release", "GOOS=windows", "VERSION="+releaseVer, "DIST="+dist, "BIN="+filepath.Join(tmp, "bin", "admiral"))
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make -n release: %v\n%s", err, tail(string(out), 1500))
	}
	if made, _ := os.ReadDir(tmp); len(made) != 0 {
		t.Errorf("make -n release wrote %v", made)
	}
}

func TestPackagingWindowsReleaseForOneArchitecture(t *testing.T) {
	bin := t.TempDir()
	// BIN_TARGET stands in for an arm64 Windows machine, whose source build keeps both programs.
	dist := windowsRelease(t, "GOARCH=arm64", "BIN_TARGET=windows/arm64", "BIN="+filepath.Join(bin, "admiral"))
	for name, subsystem := range map[string]uint16{"admiral.exe": pe.IMAGE_SUBSYSTEM_WINDOWS_CUI, "admiralw.exe": pe.IMAGE_SUBSYSTEM_WINDOWS_GUI} {
		built, err := os.ReadFile(filepath.Join(bin, name))
		if err != nil {
			t.Errorf("no %s beside BIN: %v", name, err)
			continue
		}
		isProgram(t, built, name, pe.IMAGE_FILE_MACHINE_ARM64, subsystem)
	}
	got, _ := filepath.Glob(filepath.Join(dist, "*.zip"))
	want := []string{filepath.Join(dist, "admiral-"+releaseVer+"-windows-arm64.zip")}
	if !slices.Equal(got, want) {
		t.Errorf("zips %v, want %v", got, want)
	}
}
