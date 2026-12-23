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

func TestPackagingWindowsReleaseZips(t *testing.T) {
	dist := windowsRelease(t)

	for arch, machine := range map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64} {
		t.Run(arch, func(t *testing.T) {
			top := "admiral-" + releaseVer + "-windows-" + arch
			path := filepath.Join(dist, top+".zip")
			files := zipFiles(t, path)

			sum, err := os.ReadFile(path + ".sha256")
			if want := sha256Hex(t, path) + "  " + top + ".zip\n"; err != nil || string(sum) != want {
				t.Errorf("checksum file is %q (%v), want %q", sum, err, want)
			}
			for _, name := range []string{"admiral.exe", "LICENSE", "THIRD_PARTY_NOTICES"} {
				if len(files[top+"/"+name]) == 0 {
					t.Errorf("zip has no %s/%s; entries: %v", top, name, keys(files))
				}
			}
			bin := files[top+"/admiral.exe"]
			f, err := pe.NewFile(bytes.NewReader(bin))
			if err != nil {
				t.Fatalf("admiral.exe is not a Windows executable: %v", err)
			}
			if f.Machine != machine {
				t.Errorf("admiral.exe machine %#x, want %#x", f.Machine, machine)
			}
			if !bytes.Contains(bin, []byte(releaseVer)) {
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

func TestPackagingWindowsReleaseForOneArchitecture(t *testing.T) {
	dist := windowsRelease(t, "GOARCH=arm64")
	got, _ := filepath.Glob(filepath.Join(dist, "*.zip"))
	want := []string{filepath.Join(dist, "admiral-"+releaseVer+"-windows-arm64.zip")}
	if !slices.Equal(got, want) {
		t.Errorf("zips %v, want %v", got, want)
	}
}
