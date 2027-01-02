//go:build packaging

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestPackagingS2_FormulaParsesAndDeclaresItsDependencies(t *testing.T) {
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ruby is not on PATH: CI's formula syntax check must run, not skip")
		}
		t.Skip("ruby is not on PATH: the formula syntax check was skipped, not passed")
	}
	path := filepath.Join(repoRoot, "packaging", "homebrew", "admiral.rb")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no formula: %v", err)
	}
	if out, err := exec.Command(ruby, "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("ruby -c: %v\n%s", err, out)
	}

	f := string(b)
	for _, want := range []string{
		`depends_on "tmux"`,
		`depends_on arch: :arm64`,
		`depends_on :macos`,
		`if OS.mac?`,
		`launchctl kickstart -k gui/`,
		`admiral service restart`,
		serviceLabel,
		`admiral setup`,
		`admiral service install`,
	} {
		if !strings.Contains(f, want) {
			t.Errorf("formula lacks %q", want)
		}
	}
	if !regexp.MustCompile(`(?s)test do.*admiral.*--version.*end`).MatchString(f) {
		t.Errorf("formula has no test block running admiral --version")
	}
	// Only Linux brings python3: on a Mac no plugin Admiral ships needs it.
	linux := regexp.MustCompile(`(?s)on_linux do.*?\n  end\n`).FindString(f)
	if !strings.Contains(linux, `depends_on "python@3"`) || strings.Contains(strings.Replace(f, linux, "", 1), "python") {
		t.Errorf("python@3 must be a Linux-only dependency")
	}
	mac := regexp.MustCompile(`(?s)on_macos do.*?\n  end\n`).FindString(f)
	for _, want := range []string{`depends_on arch: :arm64`, `depends_on :macos`, `darwin-arm64.tar.gz`} {
		if !strings.Contains(mac, want) {
			t.Errorf("the macOS block lacks %q", want)
		}
	}
	for _, want := range []string{`on_intel do`, `linux-amd64.tar.gz`, `on_arm do`, `linux-arm64.tar.gz`} {
		if !strings.Contains(linux, want) {
			t.Errorf("the Linux block lacks %q", want)
		}
	}
	if strings.Contains(linux, "macos") || strings.Contains(linux, "arch: :arm64") {
		t.Errorf("the Linux block still carries the macOS-only requirements")
	}
}

// render.sh writes one URL and checksum for each of the three tarballs.
func TestPackagingS2_RenderFillsInAllThreeTarballs(t *testing.T) {
	sums := []string{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
	out, errOut, code := run(t, runOpts{}, "sh", append([]string{filepath.Join(repoRoot, "packaging", "homebrew", "render.sh"), "1.2.3"}, sums...)...)
	if code != 0 {
		t.Fatalf("render.sh exit %d: %s", code, errOut)
	}
	for i, plat := range []string{"darwin-arm64", "linux-amd64", "linux-arm64"} {
		url := "releases/download/v1.2.3/admiral-1.2.3-" + plat + ".tar.gz"
		at := strings.Index(out, url)
		if at < 0 || !strings.Contains(out[at:], `sha256 "`+sums[i]+`"`) {
			t.Errorf("the formula lacks %s with its checksum:\n%s", url, out)
		}
	}
	if regexp.MustCompile(`VERSION|SHA256_`).MatchString(out) {
		t.Errorf("a placeholder is left in the formula:\n%s", out)
	}
	if _, _, code := run(t, runOpts{}, "sh", filepath.Join(repoRoot, "packaging", "homebrew", "render.sh"), "1.2.3", sums[0]); code == 0 {
		t.Error("render.sh accepted one checksum for three tarballs")
	}
}

// The release runs brew style and audit on the rendered formula, so a PR must too.
func TestPackagingS2_RenderedFormulaPassesBrewStyleAndAudit(t *testing.T) {
	t.Parallel()
	brew, err := exec.LookPath("brew")
	if err != nil {
		if testing.Short() || runtime.GOOS != "darwin" {
			t.Skip("brew is not on PATH; the macOS runner is where the formula style and audit check runs")
		}
		t.Fatal("brew is not on PATH: the formula style and audit check must run on macOS, not skip")
	}
	sums := []string{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
	out, errOut, code := run(t, runOpts{}, "sh", append([]string{filepath.Join(repoRoot, "packaging", "homebrew", "render.sh"), "1.2.3"}, sums...)...)
	if code != 0 {
		t.Fatalf("render.sh exit %d: %s", code, errOut)
	}
	const tap = "jbuffin/admiral-check"
	brewRun := func(args ...string) {
		t.Helper()
		if b, err := exec.Command(brew, args...).CombinedOutput(); err != nil {
			t.Fatalf("brew %s: %v\n%s", strings.Join(args, " "), err, b)
		}
	}
	// A leftover tap from a killed run would make tap-new fail.
	_ = exec.Command(brew, "untap", tap).Run()
	brewRun("tap-new", "--no-git", tap)
	t.Cleanup(func() { _ = exec.Command(brew, "untap", tap).Run() })
	repo, err := exec.Command(brew, "--repository").Output()
	if err != nil {
		t.Fatalf("brew --repository: %v", err)
	}
	formula := filepath.Join(strings.TrimSpace(string(repo)), "Library", "Taps", "jbuffin", "homebrew-admiral-check", "Formula", "admiral.rb")
	if err := os.WriteFile(formula, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	brewRun("style", tap+"/admiral")
	brewRun("trust", "--formula", tap+"/admiral")
	brewRun("audit", "--strict", tap+"/admiral")
}
