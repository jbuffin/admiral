// The WinGet manifest renderer, render.sh.
package winget_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

var (
	amd64Sum = strings.Repeat("a1", 32)
	arm64Sum = strings.Repeat("b2", 32)
)

// sums is a folder holding the .sha256 files of one release, as make release writes them.
func sums(t *testing.T, amd64, arm64 string) string {
	t.Helper()
	dir := t.TempDir()
	for arch, sum := range map[string]string{"amd64": amd64, "arm64": arm64} {
		name := "admiral-1.2.3-windows-" + arch + ".zip"
		if err := os.WriteFile(filepath.Join(dir, name+".sha256"), []byte(sum+"  "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// render runs render.sh and returns the folder it was told to write, with its output.
func render(t *testing.T, version, sumsDir string, base ...string) (string, string, error) {
	t.Helper()
	testexe.NeedPOSIXShell(t)
	out := filepath.Join(t.TempDir(), "manifests")
	got, err := exec.Command("sh", append([]string{"render.sh", version, sumsDir, out}, base...)...).CombinedOutput()
	return out, string(got), err
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const installer = `# yaml-language-server: $schema=https://aka.ms/winget-manifest.installer.1.10.0.schema.json
PackageIdentifier: jbuffin.Admiral
PackageVersion: 1.2.3
MinimumOSVersion: 10.0.26100.0
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
  - RelativeFilePath: admiral\admiral.exe
    PortableCommandAlias: admiral
Dependencies:
  PackageDependencies:
    - PackageIdentifier: Git.Git
Installers:
  - Architecture: x64
    InstallerUrl: BASE/admiral-1.2.3-windows-amd64.zip
    InstallerSha256: AMD64
  - Architecture: arm64
    InstallerUrl: BASE/admiral-1.2.3-windows-arm64.zip
    InstallerSha256: ARM64
ManifestType: installer
ManifestVersion: 1.10.0
`

func TestRenderWritesTheThreeManifests(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		base string
	}{
		"the public release":  {nil, "https://github.com/jbuffin/admiral/releases/download/v1.2.3"},
		"a local test server": {[]string{"http://localhost:8000"}, "http://localhost:8000"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, out, err := render(t, "1.2.3", sums(t, amd64Sum, arm64Sum), c.args...)
			if err != nil {
				t.Fatalf("render.sh: %v\n%s", err, out)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			// winget takes the folder, so nothing else may be in it.
			want := []string{"jbuffin.Admiral.installer.yaml", "jbuffin.Admiral.locale.en-US.yaml", "jbuffin.Admiral.yaml"}
			if !slices.Equal(names, want) {
				t.Fatalf("wrote %v, want %v", names, want)
			}
			got := read(t, filepath.Join(dir, want[0]))
			if w := strings.NewReplacer("BASE", c.base, "AMD64", amd64Sum, "ARM64", arm64Sum).Replace(installer); got != w {
				t.Errorf("installer manifest:\n%s\nwant:\n%s", got, w)
			}
			for _, f := range want[1:] {
				body := read(t, filepath.Join(dir, f))
				for _, line := range []string{"PackageIdentifier: jbuffin.Admiral\n", "PackageVersion: 1.2.3\n", "ManifestVersion: 1.10.0\n"} {
					if !strings.Contains(body, line) {
						t.Errorf("%s has no %q:\n%s", f, line, body)
					}
				}
				if notes := "ReleaseNotesUrl: https://github.com/jbuffin/admiral/releases/tag/v1.2.3\n"; strings.Contains(f, "locale") && !strings.Contains(body, notes) {
					t.Errorf("%s has no %q:\n%s", f, notes, body)
				}
				if strings.Contains(body, "@") || strings.Contains(body, "## ") {
					t.Errorf("%s keeps a placeholder or a template comment:\n%s", f, body)
				}
			}
		})
	}
}

func TestRenderRefusesWhatWouldMakeABadManifest(t *testing.T) {
	good := sums(t, amd64Sum, arm64Sum)
	for name, c := range map[string]struct {
		version, sums string
		base          []string
		want          string
	}{
		"a tag for a version": {"v1.2.3", good, nil, "version"},
		"a second line":       {"1.2.3\nx", good, nil, "version"},
		"a short checksum":    {"1.2.3", sums(t, amd64Sum, "abc"), nil, "SHA-256"},
		"no checksum file":    {"1.2.3", t.TempDir(), nil, "admiral-1.2.3-windows-amd64.zip.sha256"},
		"a URL that is none":  {"1.2.3", good, []string{"localhost|x"}, "URL"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, out, err := render(t, c.version, c.sums, c.base...)
			if err == nil || !strings.Contains(out, c.want) {
				t.Fatalf("render.sh: %v, want a refusal naming %q\n%s", err, c.want, out)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Errorf("the refused run wrote %s", dir)
			}
		})
	}
}
