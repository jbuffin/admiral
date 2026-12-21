//go:build packaging

package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// installEnv is what install.sh sees: a temp HOME, the given PATH, a temp
// PREFIX and the release tarball. Nothing of the engineer's.
type installRun struct {
	home, prefix, tarball string
	path                  string
	env                   []string // extra variables: the test seams (ADMIRAL_OS_RELEASE, ADMIRAL_RELEASES_URL)
}

func (r installRun) run(t *testing.T) (stdout, stderr string, code int) {
	t.Helper()
	env := []string{
		"HOME=" + r.home,
		"PATH=" + r.path,
		"PREFIX=" + r.prefix,
		"ADMIRAL_TARBALL=" + r.tarball,
		"SHELL=/bin/sh",
	}
	env = append(env, r.env...)
	return run(t, runOpts{dir: r.home, env: env}, "/bin/sh", filepath.Join(repoRoot, "packaging", "install.sh"))
}

// systemPath is a PATH of the macOS system tools (symlinked from /bin and
// /usr/bin) without tmux, plus any extra directories first.
func systemPath(t *testing.T, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, src := range []string{"/bin", "/usr/bin"} {
		ents, _ := os.ReadDir(src)
		for _, e := range ents {
			n := e.Name()
			if strings.HasPrefix(n, "python") || n == "tmux" || n == "brew" || n == "sudo" || n == "bwrap" || n == "socat" || n == "unshare" {
				continue
			}
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				continue
			}
			_ = os.Symlink(filepath.Join(src, n), filepath.Join(dir, n))
		}
	}
	return strings.Join(append(append([]string{}, extra...), dir), ":")
}

// copyRelease copies the tarball and its checksum into a fresh folder so a
// test can tamper with its copy.
func copyRelease(t *testing.T, r release) (tarball string) {
	t.Helper()
	dir := t.TempDir()
	tarball = filepath.Join(dir, filepath.Base(r.tarball))
	for _, p := range [][2]string{{r.tarball, tarball}, {r.sha, tarball + ".sha256"}} {
		b, err := os.ReadFile(p[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p[1], b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tarball
}

func fakeDeps(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"tmux", "python3", "bwrap", "socat"} {
		writeExec(t, filepath.Join(dir, n), "#!/bin/sh\nexit 0\n")
	}
	return dir
}

func TestPackagingS3_InstallsFromATarball(t *testing.T) {
	rel := theRelease(t)
	script, err := os.ReadFile(filepath.Join(repoRoot, "packaging", "install.sh"))
	if err != nil {
		t.Fatalf("no install script: %v", err)
	}
	if regexp.MustCompile(`(?m)^\s*sudo\b`).Match(script) {
		t.Error("install.sh must never use sudo")
	}

	home, prefix := t.TempDir(), filepath.Join(t.TempDir(), "prefix")
	r := installRun{home: home, prefix: prefix, tarball: copyRelease(t, rel),
		path: systemPath(t, fakeDeps(t), filepath.Join(prefix, "bin"))}
	out, errOut, code := r.run(t)
	if code != 0 {
		t.Fatalf("install.sh exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	bin := filepath.Join(prefix, "bin", "admiral")
	v, _, vcode := run(t, runOpts{env: hermeticEnv(t)}, bin, "--version")
	if vcode != 0 || !strings.HasPrefix(v, "admiral "+releaseVer+" (") {
		t.Fatalf("installed binary --version: exit %d, %q", vcode, v)
	}
	if strings.Contains(out+errOut, "brew install") || strings.Contains(strings.ToLower(out+errOut), "warning") {
		t.Errorf("install with tmux and PREFIX/bin on PATH should be quiet, got:\n%s%s", out, errOut)
	}
	if ents, _ := os.ReadDir(home); len(ents) > 0 {
		t.Errorf("install.sh wrote into HOME: %v", ents)
	}
}

func TestPackagingS3_RefusesATamperedTarball(t *testing.T) {
	rel := theRelease(t)
	tarball := copyRelease(t, rel)
	f, err := os.OpenFile(tarball, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("tampered")
	f.Close()

	prefix := filepath.Join(t.TempDir(), "prefix")
	r := installRun{home: t.TempDir(), prefix: prefix, tarball: tarball, path: systemPath(t, fakeDeps(t))}
	_, errOut, code := r.run(t)
	if code == 0 {
		t.Fatal("install.sh accepted a tarball that does not match its checksum")
	}
	if !strings.Contains(strings.ToLower(errOut), "checksum") {
		t.Errorf("stderr should say the checksum failed, got %q", errOut)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "admiral")); err == nil {
		t.Error("a binary was installed from a tampered tarball")
	}
}

func TestPackagingS3_WarnsAboutMissingDependenciesAndPath(t *testing.T) {
	rel := theRelease(t)
	prefix := filepath.Join(t.TempDir(), "prefix")
	r := installRun{home: t.TempDir(), prefix: prefix, tarball: copyRelease(t, rel), path: systemPath(t)}
	out, errOut, code := r.run(t)
	if code != 0 {
		t.Fatalf("missing dependencies must warn, not fail: exit %d\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "admiral")); err != nil {
		t.Errorf("binary not installed: %v", err)
	}
	for _, want := range []string{"tmux", "brew install tmux", filepath.Join(prefix, "bin"), "PATH"} {
		if runtime.GOOS == "linux" && want == "brew install tmux" {
			want = "install tmux" // the distro's own command; covered per distro below
		}
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

// arm64 is decided by sysctl, not uname: Rosetta says x86_64 and installs;
// an Intel Mac is refused.
func TestPackagingS3_ChecksArm64WithSysctl(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sysctl and Rosetta are a Mac's; the Linux architecture check is TestPackagingS3_LinuxRefusesAnArchitectureItHasNoTarballFor")
	}
	rel := theRelease(t)
	for _, tc := range []struct {
		name, sysctl string
		ok           bool
	}{{"rosetta", "1", true}, {"intel", "0", false}} {
		t.Run(tc.name, func(t *testing.T) {
			fake := t.TempDir()
			writeExec(t, filepath.Join(fake, "uname"), "#!/bin/sh\ncase \"$1\" in -m) echo x86_64;; *) exec /usr/bin/uname \"$@\";; esac\n")
			writeExec(t, filepath.Join(fake, "sysctl"), "#!/bin/sh\necho "+tc.sysctl+"\n")
			prefix := filepath.Join(t.TempDir(), "prefix")
			r := installRun{home: t.TempDir(), prefix: prefix, tarball: copyRelease(t, rel), path: systemPath(t, fake, fakeDeps(t))}
			_, errOut, code := r.run(t)
			_, statErr := os.Stat(filepath.Join(prefix, "bin", "admiral"))
			if tc.ok && (code != 0 || statErr != nil) {
				t.Errorf("an arm64 Mac under Rosetta must install: exit %d, %v, %s", code, statErr, errOut)
			}
			if !tc.ok && (code == 0 || statErr == nil || !strings.Contains(errOut, "arm64")) {
				t.Errorf("an Intel Mac must be refused naming arm64: exit %d, stderr %q", code, errOut)
			}
		})
	}
}

// linuxTarget is the linux/amd64 tarball make release builds on every host.
func linuxTarget(t *testing.T, rel release) releaseTarget {
	t.Helper()
	for _, g := range rel.targets {
		if g.goos == "linux" && g.goarch == "amd64" {
			g.must(t)
			return g
		}
	}
	t.Fatal("make release built no linux/amd64 tarball")
	return releaseTarget{}
}

func copyTarget(t *testing.T, g releaseTarget) string {
	t.Helper()
	dir := t.TempDir()
	tarball := filepath.Join(dir, filepath.Base(g.tarball))
	for _, p := range [][2]string{{g.tarball, tarball}, {g.sha, tarball + ".sha256"}} {
		b, err := os.ReadFile(p[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p[1], b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tarball
}

// asLinux is a PATH whose uname says Linux on the given machine type, so the
// Linux half of the script runs on any host.
func asLinux(t *testing.T, machine string, deps ...string) string {
	t.Helper()
	fake := t.TempDir()
	writeExec(t, filepath.Join(fake, "uname"), "#!/bin/sh\ncase \"$1\" in -s) echo Linux;; -m) echo "+machine+";; *) exec /usr/bin/uname \"$@\";; esac\n")
	return systemPath(t, append([]string{fake}, deps...)...)
}

func osRelease(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "os-release")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return "ADMIRAL_OS_RELEASE=" + p
}

func TestPackagingS3_LinuxInstallsFromATarballAndNeedsNoSudo(t *testing.T) {
	g := linuxTarget(t, theRelease(t))
	sudoLog := filepath.Join(t.TempDir(), "sudo.log")
	fake := t.TempDir()
	writeExec(t, filepath.Join(fake, "sudo"), "#!/bin/sh\necho \"$@\" >> "+sudoLog+"\n")
	prefix := filepath.Join(t.TempDir(), "prefix")
	r := installRun{home: t.TempDir(), prefix: prefix, tarball: copyTarget(t, g),
		path: asLinux(t, "x86_64", fake, fakeDeps(t), filepath.Join(prefix, "bin"))}
	out, errOut, code := r.run(t)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "admiral")); err != nil {
		t.Errorf("binary not installed: %v", err)
	}
	if strings.Contains(strings.ToLower(out+errOut), "warning") {
		t.Errorf("an install with every dependency should be quiet, got:\n%s%s", out, errOut)
	}
	if _, err := os.Stat(sudoLog); err == nil {
		t.Error("install.sh ran sudo")
	}
}

func TestPackagingS3_LinuxPrintsTheInstallCommandForEachMissingDependency(t *testing.T) {
	g := linuxTarget(t, theRelease(t))
	distros := map[string]struct{ release, cmd string }{
		"debian": {"ID=ubuntu\nID_LIKE=debian\n", "sudo apt install %s"},
		"fedora": {"ID=fedora\n", "sudo dnf install %s"},
		"arch":   {"ID=arch\n", "sudo pacman -S %s"},
		"other":  {"ID=plan9\n", "package manager"},
	}
	pkgs := map[string]string{"tmux": "tmux", "python3": "python3", "bwrap": "bubblewrap", "socat": "socat"}
	for dname, d := range distros {
		for missing, pkg := range pkgs {
			t.Run(dname+"/"+missing, func(t *testing.T) {
				deps := t.TempDir()
				for n := range pkgs {
					if n != missing {
						writeExec(t, filepath.Join(deps, n), "#!/bin/sh\nexit 0\n")
					}
				}
				prefix := filepath.Join(t.TempDir(), "prefix")
				r := installRun{home: t.TempDir(), prefix: prefix, tarball: copyTarget(t, g),
					path: asLinux(t, "x86_64", deps, filepath.Join(prefix, "bin")), env: []string{osRelease(t, d.release)}}
				_, errOut, code := r.run(t)
				if code != 0 {
					t.Fatalf("a missing dependency must warn, not fail: exit %d\n%s", code, errOut)
				}
				want := d.cmd
				if strings.Contains(want, "%s") {
					want = strings.Replace(want, "%s", pkg, 1)
					if dname == "arch" && missing == "python3" {
						want = "sudo pacman -S python"
					}
				}
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr lacks %q:\n%s", want, errOut)
				}
				if strings.Count(errOut, "install ")+strings.Count(errOut, "pacman -S") != 1 {
					t.Errorf("stderr should hold one install command:\n%s", errOut)
				}
			})
		}
	}
}

func TestPackagingS3_LinuxWarnsWhenCopilotIsASnapAndOnlyWarns(t *testing.T) {
	g := linuxTarget(t, theRelease(t))
	// readlink -f resolves macOS's /var symlink, so the root is resolved too.
	snapRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snapTool := filepath.Join(snapRoot, "bin", "snap")
	if err := os.MkdirAll(filepath.Dir(snapTool), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExec(t, snapTool, "#!/bin/sh\nexit 0\n")
	for _, c := range []struct {
		name  string
		snap  bool
		extra func(deps string) (pathDirs []string)
	}{
		{"a copilot that resolves into the snap root", true, func(deps string) []string {
			if err := os.Symlink(snapTool, filepath.Join(deps, "copilot")); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{"the real layout: under the root, linking outside it", true, func(string) []string {
			outside := filepath.Join(t.TempDir(), "snap")
			writeExec(t, outside, "#!/bin/sh\nexit 0\n")
			if err := os.Symlink(outside, filepath.Join(snapRoot, "bin", "copilot")); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(filepath.Join(snapRoot, "bin", "copilot")) })
			return []string{filepath.Join(snapRoot, "bin")}
		}},
		{"a plain copilot", false, func(deps string) []string {
			writeExec(t, filepath.Join(deps, "copilot"), "#!/bin/sh\nexit 0\n")
			return nil
		}},
		{"no copilot", false, func(string) []string { return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			deps := fakeDeps(t)
			dirs := c.extra(deps)
			prefix := filepath.Join(t.TempDir(), "prefix")
			r := installRun{home: t.TempDir(), prefix: prefix, tarball: copyTarget(t, g),
				path: asLinux(t, "x86_64", append([]string{deps, filepath.Join(prefix, "bin")}, dirs...)...), env: []string{"ADMIRAL_SNAP_ROOT=" + snapRoot}}
			_, errOut, code := r.run(t)
			if code != 0 {
				t.Fatalf("a snap copilot must warn, not fail: exit %d\n%s", code, errOut)
			}
			if got := strings.Contains(errOut, "copilot is installed as a snap"); got != c.snap {
				t.Errorf("snap warning shown = %v, want %v:\n%s", got, c.snap, errOut)
			}
			if c.snap && !strings.Contains(errOut, "npm install -g @github/copilot") {
				t.Errorf("the warning should name GitHub's install:\n%s", errOut)
			}
		})
	}
}

// bwrapBehavior is how a fake bwrap answers install.sh's three commands: the nested unshare, bwrap's own start and the label read.
type bwrapBehavior struct {
	nested, own, label string // each a shell snippet that prints and exits; "" means exit 0
}

// fakeBwrap is a bwrap that logs its arguments to $BWRAP_LOG and answers as b says; the nested command is the one that names --map-root-user.
func fakeBwrap(t *testing.T, b bwrapBehavior) string {
	t.Helper()
	or0 := func(s string) string {
		if s == "" {
			return "exit 0"
		}
		return s
	}
	body := "#!/bin/sh\necho \"$*\" >>\"$BWRAP_LOG\"\ncase \"$*\" in\n*--map-root-user*) " + or0(b.nested) + ";;\n*attr/current*) " + or0(b.label) + ";;\nesac\n" + or0(b.own) + "\n"
	dir := t.TempDir()
	writeExec(t, filepath.Join(dir, "bwrap"), body)
	writeExec(t, filepath.Join(dir, "unshare"), "#!/bin/sh\nexit 0\n")
	return dir
}

const (
	nestedDenied = "echo 'unshare: write failed /proc/self/uid_map: Operation not permitted' >&2; exit 1"
	unprivLabel  = "echo 'bwrap//&unpriv_bwrap (enforce)'; exit 0"
	plainLabel   = "echo 'bwrap (unconfined)'; exit 0"
	uidMapDenied = "echo 'bwrap: setting up uid map: Permission denied' >&2; exit 1"
	containerErr = "echo \"bwrap: Can't mount proc on /newroot/proc: Operation not permitted\" >&2; exit 1"
	timedOut     = "exit 124"
)

func TestPackagingS3_LinuxWarnsWhenAppArmorStopsClaudesSandboxAndOnlyWarns(t *testing.T) {
	g := linuxTarget(t, theRelease(t))
	nothingAppArmor := []string{"apparmor_parser", "/etc/apparmor.d/disable/", "sysctl", "systemctl reload apparmor", "fully capable user namespace"}
	for _, c := range []struct {
		name      string
		bwrap     bwrapBehavior
		noUnshare bool
		restrict  string // the kernel's switch: "" is a file that does not exist
		wants     []string
		notWants  []string
	}{
		{name: "children denied under unpriv_bwrap", bwrap: bwrapBehavior{nested: nestedDenied, label: unprivLabel},
			wants: []string{"bwrap-userns-restrict", "unpriv_bwrap", "sandbox-troubleshooting#add-an-apparmor-profile-for-bubblewrap",
				"apparmor_parser -R /etc/apparmor.d/bwrap-userns-restrict), then install", "sudo apparmor_parser -r /etc/apparmor.d/bwrap)", "any local program can then get a fully capable user namespace through bwrap"},
			notWants: []string{"sysctl", "uid map"}},
		{name: "children denied without the profile named", bwrap: bwrapBehavior{nested: nestedDenied, label: plainLabel},
			wants:    []string{"bubblewrap's children can't", `bwrap says "unshare: write failed /proc/self/uid_map: Operation not permitted"`, "sandbox-troubleshooting for what stops"},
			notWants: append([]string{"unpriv_bwrap", "bwrap-userns-restrict"}, nothingAppArmor...)},
		{name: "bwrap's own start fails on a uid map", bwrap: bwrapBehavior{nested: nestedDenied, own: uidMapDenied}, restrict: "0",
			wants: []string{"bubblewrap can't create a user namespace", `bwrap says "bwrap: setting up uid map: Permission denied"`, "sudo systemctl reload apparmor",
				"sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0", "sandbox-troubleshooting#apparmor-restriction-stops-bubblewrap"},
			notWants: []string{"unpriv_bwrap"}},
		{name: "bwrap's own start fails with the AppArmor switch on", bwrap: bwrapBehavior{nested: nestedDenied, own: containerErr}, restrict: "1",
			wants: []string{"bubblewrap can't create a user namespace", "sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0"}},
		{name: "bwrap's own start fails for an unrelated reason", bwrap: bwrapBehavior{nested: nestedDenied, own: containerErr}, restrict: "0",
			wants:    []string{"bubblewrap failed to start", `bwrap says "bwrap: Can't mount proc on /newroot/proc: Operation not permitted"`, "sandbox-troubleshooting for what stops"},
			notWants: append([]string{"unpriv_bwrap", "uid map"}, nothingAppArmor...)},
		{name: "the host allows the nested namespace", bwrap: bwrapBehavior{}},
		{name: "no unshare to run the check with", bwrap: bwrapBehavior{nested: nestedDenied, label: unprivLabel}, noUnshare: true},
		{name: "the nested step hangs", bwrap: bwrapBehavior{nested: timedOut, own: uidMapDenied}, restrict: "1"},
		{name: "bwrap's own start hangs", bwrap: bwrapBehavior{nested: nestedDenied, own: timedOut}, restrict: "1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			box := fakeBwrap(t, c.bwrap)
			if c.noUnshare {
				if err := os.Remove(filepath.Join(box, "unshare")); err != nil {
					t.Fatal(err)
				}
			}
			restrictFile := filepath.Join(t.TempDir(), "apparmor_restrict_unprivileged_userns")
			if c.restrict != "" {
				if err := os.WriteFile(restrictFile, []byte(c.restrict+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			log := filepath.Join(t.TempDir(), "bwrap.log")
			prefix := filepath.Join(t.TempDir(), "prefix")
			r := installRun{home: t.TempDir(), prefix: prefix, tarball: copyTarget(t, g),
				path: asLinux(t, "x86_64", box, fakeDeps(t), filepath.Join(prefix, "bin")),
				env:  []string{"BWRAP_LOG=" + log, "ADMIRAL_APPARMOR_RESTRICT_FILE=" + restrictFile}}
			_, errOut, code := r.run(t)
			if code != 0 {
				t.Fatalf("a sandbox that cannot start must warn, not fail: exit %d\n%s", code, errOut)
			}
			if got := strings.Contains(errOut, "Claude's sandbox can't start"); got != (c.wants != nil) {
				t.Errorf("sandbox warning shown = %v, want %v:\n%s", got, c.wants != nil, errOut)
			}
			for _, w := range c.wants {
				if !strings.Contains(errOut, w) {
					t.Errorf("the warning lacks %q:\n%s", w, errOut)
				}
			}
			for _, w := range c.notWants {
				if strings.Contains(errOut, w) {
					t.Errorf("the warning should not mention %q:\n%s", w, errOut)
				}
			}
			if logged, _ := os.ReadFile(log); len(logged) > 0 {
				for _, l := range strings.Split(strings.TrimSpace(string(logged)), "\n") {
					if !strings.Contains(l, "--die-with-parent") {
						t.Errorf("bwrap ran as %q, want --die-with-parent on every command", l)
					}
				}
			}
		})
	}
}

func TestPackagingS3_LinuxRefusesAnArchitectureItHasNoTarballFor(t *testing.T) {
	g := linuxTarget(t, theRelease(t))
	r := installRun{home: t.TempDir(), prefix: filepath.Join(t.TempDir(), "prefix"), tarball: copyTarget(t, g),
		path: asLinux(t, "riscv64", fakeDeps(t))}
	_, errOut, code := r.run(t)
	if code == 0 || !strings.Contains(errOut, "riscv64") {
		t.Errorf("exit %d, stderr %q, want a refusal naming riscv64", code, errOut)
	}
}

// releasesJSON is the shape of GitHub's releases list, newest first, with one
// asset URL per release.
func releasesJSON(t *testing.T, urls ...string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("[\n")
	for i, u := range urls {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(`  {"tag_name": "v` + strings.Repeat("9", len(urls)-i) + `.0.0", "assets": [
    {
      "name": "x",
      "browser_download_url": "` + u + `"
    }
  ]}`)
	}
	b.WriteString("\n]\n")
	p := filepath.Join(t.TempDir(), "releases.json")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return "ADMIRAL_RELEASES_URL=file://" + p
}

func TestPackagingS3_LinuxTakesTheNewestReleaseThatCarriesItsTarball(t *testing.T) {
	g := linuxTarget(t, theRelease(t))
	src := filepath.Dir(copyTarget(t, g))
	tarball := "file://" + filepath.Join(src, filepath.Base(g.tarball))
	prefix := filepath.Join(t.TempDir(), "prefix")
	r := installRun{home: t.TempDir(), prefix: prefix,
		path: asLinux(t, "x86_64", fakeDeps(t), filepath.Join(prefix, "bin")),
		env: []string{releasesJSON(t,
			"file:///nowhere/admiral-9.0.0-darwin-arm64.tar.gz", // the newest release has no Linux tarball
			tarball)}}
	out, errOut, code := r.run(t)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "admiral")); err != nil {
		t.Errorf("binary not installed from the older release: %v", err)
	}
}

func TestPackagingS3_LinuxSaysWhenNoReleaseCarriesItsTarball(t *testing.T) {
	r := installRun{home: t.TempDir(), prefix: filepath.Join(t.TempDir(), "prefix"),
		path: asLinux(t, "aarch64", fakeDeps(t)),
		env:  []string{releasesJSON(t, "file:///nowhere/admiral-9.0.0-darwin-arm64.tar.gz", "file:///nowhere/admiral-8.0.0-linux-amd64.tar.gz")}}
	_, errOut, code := r.run(t)
	if code == 0 || !strings.Contains(errOut, "linux-arm64") {
		t.Errorf("exit %d, stderr %q, want a failure naming linux-arm64", code, errOut)
	}
}
