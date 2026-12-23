//go:build packaging

package e2e

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPackagingVersionFlag(t *testing.T) {
	out, errOut, code := run(t, runOpts{env: hermeticEnv(t)}, binaryPath(t), "--version")
	if code != 0 {
		t.Fatalf("admiral --version exit %d, want 0\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if !versionLine.MatchString(out) && !strings.HasPrefix(out, "admiral dev") {
		t.Fatalf("admiral --version printed %q, want \"admiral <version> (<commit>)\"", out)
	}
}

func TestPackagingS1_ReleaseTarball(t *testing.T) {
	r := theRelease(t)

	var want []string
	for _, g := range r.targets {
		want = append(want, filepath.Base(g.tarball))
	}
	want = append(want, "install.sh")
	for _, g := range r.targets {
		want = append(want, filepath.Base(g.sha))
	}
	got, _ := filepath.Glob(filepath.Join(r.dir, "*"))
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("DIST holds %v, want exactly %v on %s", got, want, runtime.GOOS)
	}

	for _, g := range r.targets {
		t.Run(g.goos+"-"+g.goarch, func(t *testing.T) {
			sumFile, err := os.ReadFile(g.sha)
			if err != nil {
				t.Fatalf("no checksum file next to the tarball: %v", err)
			}
			want := sha256Hex(t, g.tarball) + "  " + filepath.Base(g.tarball) + "\n"
			if string(sumFile) != want {
				t.Fatalf("checksum file is %q, want %q", sumFile, want)
			}
			if _, err := exec.LookPath("sha256sum"); err == nil {
				check := exec.Command("sha256sum", "-c", filepath.Base(g.sha))
				check.Dir = r.dir
				if out, err := check.CombinedOutput(); err != nil {
					t.Errorf("sha256sum -c %s: %v\n%s", filepath.Base(g.sha), err, out)
				}
			}
		})
	}
	for _, g := range r.targets {
		if g.err != "" {
			t.Errorf("%s: %s", g, g.err)
			continue
		}
		entries := tarEntries(t, g.tarball)
		for _, name := range []string{"admiral", "LICENSE", "THIRD_PARTY_NOTICES"} {
			if entries[g.topDir+"/"+name] == nil {
				t.Errorf("%s tarball has no %s/%s; entries: %v", g, g.topDir, name, keys(entries))
			}
		}
		if len(entries) != 4 {
			t.Errorf("%s tarball has %d entries, want the directory and three files: %v", g, len(entries), keys(entries))
		}
		for name := range entries {
			if strings.Contains(name, "/plugins/") {
				t.Errorf("tarball still ships %s: no plugin ships with Admiral", name)
			}
		}
		if h := entries[g.topDir+"/admiral"]; h != nil && h.Mode&0o111 != 0o111 {
			t.Errorf("%s tarball binary mode is %o, want executable", g, h.Mode)
		}
		for name, h := range entries {
			if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
				t.Errorf("%s entry %q carries the builder's owner (%d:%d %q:%q)", g, name, h.Uid, h.Gid, h.Uname, h.Gname)
			}
			if !strings.HasPrefix(name, g.topDir) {
				t.Errorf("%s entry %q is outside %s/", g, name, g.topDir)
			}
			if strings.Contains(name, "logos/official") || strings.Contains(name, "node_modules") {
				t.Errorf("entry %q must not be in a shared release", name)
			}
		}
	}

	script, _ := os.ReadFile(filepath.Join(repoRoot, "packaging", "install.sh"))
	if got, err := os.ReadFile(filepath.Join(r.dir, "install.sh")); err != nil || string(got) != string(script) {
		t.Errorf("DIST/install.sh is not a copy of packaging/install.sh (%v)", err)
	}
}

// checkBinaryFormat reports the binary's machine as a problem string, or "".
func checkBinaryFormat(g releaseTarget, bin string) string {
	switch g.goos {
	case "darwin":
		f, err := macho.Open(bin)
		if err != nil {
			return "not Mach-O: " + err.Error()
		}
		defer f.Close()
		if f.Cpu != macho.CpuArm64 {
			return "is " + f.Cpu.String() + ", want arm64"
		}
	case "linux":
		f, err := elf.Open(bin)
		if err != nil {
			return "not ELF: " + err.Error()
		}
		defer f.Close()
		want := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[g.goarch]
		if f.Machine != want {
			return "is " + f.Machine.String() + ", want " + want.String()
		}
	}
	return ""
}

func TestPackagingS1_BinariesAreStampedAndBuiltForTheirTarget(t *testing.T) {
	r := theRelease(t)
	head, _, _ := run(t, runOpts{dir: repoRoot}, "git", "rev-parse", "HEAD")
	head = strings.TrimSpace(head)

	checkStamp := func(t *testing.T, g releaseTarget, bin string) {
		t.Helper()
		if !g.runnable() {
			b, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(releaseVer)) {
				t.Errorf("%s binary does not contain the version %q", g, releaseVer)
			}
			return
		}
		out, errOut, code := run(t, runOpts{env: hermeticEnv(t)}, bin, "--version")
		m := versionLine.FindStringSubmatch(out)
		if code != 0 || m == nil {
			t.Fatalf("%s binary: --version exit %d, stdout %q, stderr %q; want \"admiral %s (<commit>)\"", g, code, out, errOut, releaseVer)
		}
		if m[1] != releaseVer {
			t.Errorf("%s binary reports version %q, want %q", g, m[1], releaseVer)
		}
		if !strings.HasPrefix(head, m[2]) {
			t.Errorf("%s binary reports commit %q, which is not a prefix of HEAD %s", g, m[2], head)
		}
	}

	for _, g := range r.targets {
		t.Run(g.goos+"-"+g.goarch, func(t *testing.T) {
			g.must(t)
			bin := filepath.Join(g.extract, g.topDir, "admiral")
			if why := checkBinaryFormat(g, bin); why != "" {
				t.Errorf("%s tarball binary %s", g, why)
			}
			checkStamp(t, g, bin)
			if g.goos == "darwin" {
				if _, errOut, code := run(t, runOpts{}, "codesign", "-v", bin); code != 0 {
					t.Errorf("codesign -v the %s tarball binary: exit %d: %s", g, code, errOut)
				}
			}
		})
	}

	t.Run("BIN", func(t *testing.T) {
		g := nativeTarget()
		if why := checkBinaryFormat(g, r.bin); why != "" {
			t.Errorf("BIN %s", why)
		}
		checkStamp(t, g, r.bin)
		if g.goos == "darwin" {
			if _, errOut, code := run(t, runOpts{}, "codesign", "-v", r.bin); code != 0 {
				t.Errorf("codesign -v BIN: exit %d: %s", code, errOut)
			}
		}
	})
}

func TestPackagingS1_SharedBuildHasPlaceholdersAndNotices(t *testing.T) {
	r := theRelease(t)

	bin, err := os.ReadFile(r.bin)
	if err != nil {
		t.Fatal(err)
	}
	// -trimpath: no build path, and so no user name, in a shared binary. home+"/" because
	// a root home (/root) is a prefix of Go's own os/root.go.
	home, _ := os.UserHomeDir()
	if bytes.Contains(bin, []byte("/Users/")) || (home != "" && bytes.Contains(bin, []byte(home+"/"))) {
		t.Errorf("the release binary contains a local path (/Users/ or %s)", home)
	}
	for _, letters := range []string{"Cl", "Co", "Cx"} {
		if !regexp.MustCompile("[\"'`]" + letters + "[\"'`]").Match(bin) {
			t.Errorf("the embedded UI has no %q placeholder letters", letters)
		}
	}
	// The symbol ids are built as `logo-${harness}`, so only the unknown one is a literal.
	if !strings.Contains(string(bin), "logo-unknown") {
		t.Errorf("the embedded UI has no logo symbol ids")
	}

	var wants []string
	// Every production package in the lockfile, transitive ones included.
	lockData, err := os.ReadFile(filepath.Join(repoRoot, "web", "package-lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Packages map[string]struct {
			Dev         bool `json:"dev"`
			DevOptional bool `json:"devOptional"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(lockData, &lock); err != nil {
		t.Fatal(err)
	}
	for k, p := range lock.Packages {
		if name, ok := strings.CutPrefix(k, "node_modules/"); ok && !p.Dev && !p.DevOptional {
			wants = append(wants, name)
		}
	}
	if !slices.Contains(wants, "@preact/signals-core") {
		t.Fatalf("the lockfile should list @preact/signals-core as a production package; derived %v", wants)
	}
	wants = append(wants, "go1.", "Octicons")
	fonts, _ := filepath.Glob(filepath.Join(repoRoot, "web", "public", "licenses", "OFL-*.txt"))
	if len(fonts) == 0 {
		t.Fatal("no OFL license files under web/public/licenses/")
	}
	for _, f := range fonts {
		b, _ := os.ReadFile(f)
		wants = append(wants, strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0]))
	}
	if len(wants) < 8 {
		t.Fatalf("expected at least 8 notice subjects, derived %v", wants)
	}
	for _, g := range r.targets {
		if g.err != "" {
			t.Errorf("%s: %s", g, g.err)
			continue
		}
		notices, err := os.ReadFile(filepath.Join(g.extract, g.topDir, "THIRD_PARTY_NOTICES"))
		if err != nil {
			t.Fatal(err)
		}
		text := string(notices)
		for _, w := range wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s THIRD_PARTY_NOTICES does not mention %q", g, w)
			}
		}
		checkModuleNotices(t, g, text)
		var copied strings.Builder
		for _, sec := range strings.Split("\n"+text, "\n-- ")[1:] {
			header, body, _ := strings.Cut(sec, "\n")
			if i := strings.Index(body, "\n== "); i >= 0 {
				body = body[:i]
			}
			if strings.HasPrefix(header, "internal/conpty/") {
				copied.WriteString(body)
			}
			if len(strings.TrimSpace(body)) < 40 {
				t.Errorf("%s THIRD_PARTY_NOTICES entry %q has no license text", g, header)
			}
		}
		// Code copied into this repo is in no module list: the seed's MIT text and Go's BSD text are entries of their own.
		for _, holder := range []string{"Charmbracelet", "The Go Authors"} {
			if !strings.Contains(copied.String(), holder) {
				t.Errorf("%s THIRD_PARTY_NOTICES has no internal/conpty/ entry with the license of %s", g, holder)
			}
		}
	}
}

// The expected modules come from the shipped binary itself, never from notices.sh's own query.
func checkModuleNotices(t *testing.T, g releaseTarget, notices string) {
	t.Helper()
	info, err := buildinfo.ReadFile(filepath.Join(g.extract, g.topDir, "admiral"))
	if err != nil {
		t.Fatalf("%s: %v", g, err)
	}
	if len(info.Deps) == 0 {
		t.Fatalf("%s binary records no module dependencies", g)
	}
	_, section, _ := strings.Cut(notices, "\n== Go modules ==\n")
	section, _, _ = strings.Cut(section, "\n== ")
	var listed, linked []string
	for _, line := range strings.Split(section, "\n") {
		if m, ok := strings.CutPrefix(line, "-- "); ok {
			listed = append(listed, m)
		}
	}
	for _, d := range info.Deps {
		linked = append(linked, d.Path+" "+d.Version)
	}
	for _, m := range linked {
		if !slices.Contains(listed, m) {
			t.Errorf("%s THIRD_PARTY_NOTICES does not list %q, which the binary links", g, m)
		}
	}
	for _, m := range listed {
		if !slices.Contains(linked, m) {
			t.Errorf("%s THIRD_PARTY_NOTICES lists %q, which the binary does not link", g, m)
		}
	}
}

// A symlinked file and a folder that is a symlink count as logos too.
func TestPackagingS1_OfficialLogosRefuseTheRelease(t *testing.T) {
	refused := func(t *testing.T, extra ...string) {
		t.Helper()
		dist := filepath.Join(t.TempDir(), "dist")
		args := append([]string{"release", "VERSION=" + releaseVer, "DIST=" + dist, "BIN=" + filepath.Join(t.TempDir(), "admiral")}, extra...)
		cmd := exec.Command("make", args...)
		cmd.Dir = repoRoot
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("make release succeeded with official logos present:\n%s", tail(string(out), 800))
		}
		if !strings.Contains(strings.ToLower(string(out)), "official") {
			t.Errorf("make release failed without naming the official logos:\n%s", tail(string(out), 800))
		}
		if m, _ := filepath.Glob(filepath.Join(dist, "*")); len(m) > 0 {
			t.Errorf("make release wrote %v despite refusing", m)
		}
	}
	withLogo := func(t *testing.T) string {
		d := filepath.Join(t.TempDir(), "official")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "claude.svg"), []byte("<svg/>"), 0o644); err != nil {
			t.Fatal(err)
		}
		return d
	}
	t.Run("file", func(t *testing.T) { refused(t, "OFFICIAL_LOGOS="+withLogo(t)) })
	t.Run("symlinked file", func(t *testing.T) {
		real := withLogo(t)
		d := filepath.Join(t.TempDir(), "official")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(real, "claude.svg"), filepath.Join(d, "claude.svg")); err != nil {
			t.Fatal(err)
		}
		refused(t, "OFFICIAL_LOGOS="+d)
	})
	t.Run("symlinked folder", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "official")
		if err := os.Symlink(withLogo(t), link); err != nil {
			t.Fatal(err)
		}
		refused(t, "OFFICIAL_LOGOS="+link)
	})
}

// make release with an empty version is refused, not built as admiral--darwin.
func TestPackagingS1_EmptyVersionRefusesTheRelease(t *testing.T) {
	dist := filepath.Join(t.TempDir(), "dist")
	cmd := exec.Command("make", "release", "VERSION=", "DIST="+dist, "BIN="+filepath.Join(t.TempDir(), "admiral"))
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "VERSION is empty") {
		t.Fatalf("make release VERSION= should fail saying VERSION is empty: %v\n%s", err, tail(string(out), 600))
	}
}

// One version rule: a v-prefixed version (a v0.1.0 tag) is released as 0.1.0, in
// the tarball name and in --version, so install.sh's URL and the formula agree.
func TestPackagingS1_ALeadingVIsDropped(t *testing.T) {
	if len(officialLogoFiles()) > 0 {
		t.Skip("web/logos/official/ holds personal logos")
	}
	tmp := t.TempDir()
	dist, bin := filepath.Join(tmp, "dist"), filepath.Join(tmp, "admiral")
	cmd := exec.Command("make", "release", "VERSION=v9.8.7-test", "DIST="+dist, "BIN="+bin)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make release VERSION=v9.8.7-test: %v\n%s", err, tail(string(out), 1200))
	}
	for _, g := range releaseSet() {
		name := "admiral-9.8.7-test-" + g.goos + "-" + g.goarch + ".tar.gz"
		if _, err := os.Stat(filepath.Join(dist, name)); err != nil {
			got, _ := filepath.Glob(filepath.Join(dist, "*"))
			t.Errorf("no %s; DIST holds %v", name, got)
		}
	}
	out, _, code := run(t, runOpts{env: hermeticEnv(t)}, bin, "--version")
	if m := versionLine.FindStringSubmatch(out); code != 0 || m == nil || m[1] != "9.8.7-test" {
		t.Errorf("--version printed %q (exit %d), want version 9.8.7-test without the v", out, code)
	}
}

// A tarball packed on a Mac must carry no extended attributes: GNU tar on Linux warns about each Apple one it cannot read.
func TestPackagingTarballCarriesNoExtendedAttributes(t *testing.T) {
	dist := t.TempDir()
	stage := filepath.Join(dist, "admiral-0.0.0-test")
	if err := os.Mkdir(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(stage, "LICENSE")
	if err := os.WriteFile(file, []byte("license\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plant := []string{"setfattr", "-n", "user.admiral.test", "-v", "x", file}
	if runtime.GOOS == "darwin" {
		plant = []string{"xattr", "-w", "com.example.admiral-test", "x", file}
	}
	if out, err := exec.Command(plant[0], plant[1:]...).CombinedOutput(); err != nil {
		t.Skipf("cannot plant an extended attribute here, so the check would pass for nothing: %v: %s", err, out)
	}

	if out, err := exec.Command("sh", filepath.Join(repoRoot, "packaging", "make-tarball.sh"), dist, "admiral-0.0.0-test").CombinedOutput(); err != nil {
		t.Fatalf("make-tarball.sh: %v\n%s", err, out)
	}
	for name, h := range tarEntries(t, filepath.Join(dist, "admiral-0.0.0-test.tar.gz")) {
		if strings.HasPrefix(filepath.Base(name), "._") {
			t.Errorf("%s is an AppleDouble entry", name)
		}
		for k := range h.PAXRecords {
			if strings.HasPrefix(k, "LIBARCHIVE.") || strings.HasPrefix(k, "SCHILY.") || strings.Contains(strings.ToLower(k), "xattr") {
				t.Errorf("%s carries the extended header %q", name, k)
			}
		}
	}
}
