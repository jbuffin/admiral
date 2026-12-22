package packaging_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// install.ps1 under test must run nothing when dot-sourced, take its elevated
// answer from Test-Elevated, open the user's environment with Open-UserEnvironment
// and do its work in Install-Admiral. It reads PREFIX,
// ADMIRAL_ZIP (with .sha256 next to it) and ADMIRAL_RELEASES_URL.

const (
	version = "9.8.7-test"
	holdEnv = "ADMIRAL_TEST_HOLD"
)

// TestMain lets a copy of the test binary stand in for a running admiral.exe.
func TestMain(m *testing.M) {
	if os.Getenv(holdEnv) != "" {
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	code := m.Run()
	if buildDir != "" {
		_ = os.RemoveAll(buildDir)
	}
	os.Exit(code)
}

var (
	buildOnce sync.Once
	buildDir  string
	built     []byte
	buildErr  error
)

// admiralExe builds the binary the zips carry, once.
func admiralExe(t *testing.T) []byte {
	t.Helper()
	buildOnce.Do(func() {
		if buildDir, buildErr = os.MkdirTemp("", "admiral-install-"); buildErr != nil {
			return
		}
		out := filepath.Join(buildDir, "admiral.exe")
		cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+version+" -X main.commit=abc1234", "-o", out, "./cmd/admiral")
		cmd.Dir = ".."
		if o, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, o)
			return
		}
		built, buildErr = os.ReadFile(out)
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return built
}

func zipName() string { return "admiral-" + version + "-windows-" + runtime.GOARCH + ".zip" }

// releaseZip is a zip laid out as make release writes it, and its checksum line.
func releaseZip(t *testing.T) (zipped []byte, sum string) {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	top := strings.TrimSuffix(zipName(), ".zip") + "/"
	for name, body := range map[string][]byte{"admiral.exe": admiralExe(t), "LICENSE": []byte("license\n"), "THIRD_PARTY_NOTICES": []byte("notices\n")} {
		w, err := z.Create(top + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), fmt.Sprintf("%x  %s\n", sha256.Sum256(buf.Bytes()), zipName())
}

// installer runs install.ps1 with a profile and a prefix of its own.
type installer struct {
	t      *testing.T
	script string
	dir    string
	prefix string
	env    map[string]string
	// userEnv is a throwaway registry key that stands in for HKCU\Environment.
	userEnvPath string
	userEnv     registry.Key
}

func newInstaller(t *testing.T) *installer {
	t.Helper()
	script, err := filepath.Abs("install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("no installer: %v", err)
	}
	dir := t.TempDir()
	i := &installer{t: t, script: script, dir: dir, prefix: filepath.Join(dir, "prefix")}
	i.env = map[string]string{
		"PREFIX": i.prefix, "LOCALAPPDATA": filepath.Join(dir, "local"), "USERPROFILE": dir,
		"ADMIRAL_ZIP": "", "ADMIRAL_VERSION": "", "ADMIRAL_RELEASES_URL": "",
	}
	i.write("fakes/git.cmd", "@exit /b 0\r\n")
	i.write("fakes/winget.cmd", "@echo %* >> \""+filepath.Join(dir, "winget.log")+"\"\r\n")
	i.path(filepath.Join(dir, "fakes"))
	i.userEnvPath = `Software\AdmiralInstallTest-` + filepath.Base(filepath.Dir(dir)) + "-" + filepath.Base(dir)
	i.userEnv, _, err = registry.CreateKey(registry.CURRENT_USER, i.userEnvPath, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = i.userEnv.Close()
		_ = registry.DeleteKey(registry.CURRENT_USER, i.userEnvPath)
	})
	return i
}

// path sets PATH to dirs and Windows' own, so no Git from the machine is on it.
func (i *installer) path(dirs ...string) {
	sys := filepath.Join(os.Getenv("SystemRoot"), "System32")
	i.env["PATH"] = strings.Join(append(dirs, sys, filepath.Join(sys, "WindowsPowerShell", "v1.0")), ";")
}

func (i *installer) write(rel, body string) string {
	i.t.Helper()
	p := filepath.Join(i.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		i.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		i.t.Fatal(err)
	}
	return p
}

// localZip points the script at a release zip on disk.
func (i *installer) localZip() {
	zipped, sum := releaseZip(i.t)
	i.env["ADMIRAL_ZIP"] = i.write(zipName(), string(zipped))
	i.write(zipName()+".sha256", sum)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// powershell runs body in Windows PowerShell, the one every Windows 11 has.
func (i *installer) powershell(body string) (string, error) {
	i.t.Helper()
	driver := i.write("driver.ps1", "$ErrorActionPreference = 'Stop'\r\n"+body+"\r\n")
	return i.run("-File", driver)
}

// run starts Windows PowerShell with args in the installer's environment.
func (i *installer) run(args ...string) (string, error) {
	i.t.Helper()
	cmd := exec.CommandContext(context.Background(), filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
		append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass"}, args...)...)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		// pwsh 7's module path, inherited from a CI step, breaks Windows PowerShell's own modules.
		kept := !strings.EqualFold(key, "PSModulePath")
		for k := range i.env {
			kept = kept && !strings.EqualFold(k, key)
		}
		if kept {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for k, v := range i.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// install runs the installer with Test-Elevated answering elevated.
func (i *installer) install(elevated bool) (string, error) {
	i.t.Helper()
	answer := "$false"
	if elevated {
		answer = "$true"
	}
	return i.powershell(". " + quote(i.script) + "\r\n" +
		"function Test-Elevated { " + answer + " }\r\n" +
		"function Open-UserEnvironment { [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey(" + quote(i.userEnvPath) + ") }\r\n" +
		"try { Install-Admiral } catch { Write-Output $_.ToString(); exit 1 }")
}

func (i *installer) exe() string { return filepath.Join(i.prefix, "bin", "admiral.exe") }

// installed fails the test unless the run succeeded and left the release's binary.
func (i *installer) installed(out string, err error) {
	i.t.Helper()
	if err != nil {
		i.t.Fatalf("install.ps1: %v\n%s", err, out)
	}
	got, err := exec.Command(i.exe(), "--version").CombinedOutput()
	if want := "admiral " + version + " (abc1234)"; err != nil || strings.TrimSpace(string(got)) != want {
		i.t.Fatalf("admiral --version printed %q (%v), want %q\n%s", got, err, want, out)
	}
}

func (i *installer) wroteNothing() {
	i.t.Helper()
	if ents, _ := os.ReadDir(i.prefix); len(ents) != 0 {
		i.t.Errorf("the refused install left %v in the prefix", ents)
	}
}

func TestInstallRefusesAnElevatedShellBeforeUnpacking(t *testing.T) {
	i := newInstaller(t)
	// There is no zip to read: a script that looks for it first fails for that instead.
	i.env["ADMIRAL_ZIP"] = filepath.Join(i.dir, "missing.zip")
	out, err := i.install(true)
	if err == nil || !strings.Contains(strings.ToLower(out), "administrator") {
		t.Fatalf("elevated install: %v, want a refusal naming administrator\n%s", err, out)
	}
	i.wroteNothing()
}

func TestInstallPipedToIexRefusesAnElevatedShellAndLeavesItOpen(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("CI's Windows runner is elevated, and this test needs it")
		}
		t.Skip("needs an elevated shell")
	}
	i := newInstaller(t)
	i.localZip()
	out, err := i.powershell("try { Get-Content -Raw " + quote(i.script) + " | Invoke-Expression } catch { Write-Output \"refused: $_\" }\r\nWrite-Output 'still open'")
	if err != nil || !strings.Contains(out, "refused: ") || !strings.Contains(strings.ToLower(out), "administrator") || !strings.Contains(out, "still open") {
		t.Fatalf("irm | iex elevated: %v, want a thrown refusal and a shell still open\n%s", err, out)
	}
	// Run as a file it installs too, so it refuses there as well.
	out, err = i.powershell("try { & " + quote(i.script) + " } catch { Write-Output \"refused: $_\" }")
	if err != nil || !strings.Contains(out, "refused: ") {
		t.Fatalf("& install.ps1 elevated: %v, want a thrown refusal\n%s", err, out)
	}
	// -File is the other way to run it, and must not pass for dot-sourcing.
	out, err = i.run("-File", i.script)
	if err == nil || !strings.Contains(strings.ToLower(out), "administrator") {
		t.Fatalf("powershell -File install.ps1 elevated: %v, want a refusal\n%s", err, out)
	}
	i.wroteNothing()
}

func TestInstallUnpacksTheZip(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	out, err := i.install(false)
	i.installed(out, err)
	if strings.Contains(out, "Git.Git") {
		t.Errorf("Git is on PATH, yet the script asks for it:\n%s", out)
	}
}

func TestInstallWithoutGitWarnsAndInstallsNoPackage(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	if err := os.Remove(filepath.Join(i.dir, "fakes", "git.cmd")); err != nil {
		t.Fatal(err)
	}
	out, err := i.install(false)
	i.installed(out, err)
	if !strings.Contains(out, "winget install Git.Git") {
		t.Errorf("no advice to install Git:\n%s", out)
	}
	if b, err := os.ReadFile(filepath.Join(i.dir, "winget.log")); err == nil {
		t.Errorf("the script ran winget %s", b)
	}
}

func TestInstallAddsItsBinToTheUserPathOnceAndKeepsTheRest(t *testing.T) {
	for name, kind := range map[string]uint32{"expandable": registry.EXPAND_SZ, "plain": registry.SZ} {
		t.Run(name, func(t *testing.T) {
			i := newInstaller(t)
			i.localZip()
			const before = `%USERPROFILE%\tools;C:\kept`
			set := i.userEnv.SetStringValue
			if kind == registry.EXPAND_SZ {
				set = i.userEnv.SetExpandStringValue
			}
			if err := set("Path", before); err != nil {
				t.Fatal(err)
			}
			out, err := i.install(false)
			i.installed(out, err)
			if !strings.Contains(out, "new terminal") {
				t.Errorf("no word to open a new terminal:\n%s", out)
			}
			out, err = i.install(false)
			i.installed(out, err)

			got, gotKind, err := i.userEnv.GetStringValue("Path")
			if err != nil || gotKind != kind {
				t.Fatalf("Path kind %d (%v), want %d", gotKind, err, kind)
			}
			added, ok := strings.CutPrefix(got, before+";")
			if !ok || strings.Contains(added, ";") {
				t.Fatalf("Path %q, want %q and one more entry", got, before)
			}
			want, errWant := os.Stat(filepath.Join(i.prefix, "bin"))
			have, errHave := os.Stat(added)
			if errWant != nil || errHave != nil || !os.SameFile(want, have) {
				t.Errorf("added %q, want %s\\bin", added, i.prefix)
			}
		})
	}
}

func TestInstallRefusesAZipWithNoChecksum(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	if err := os.Remove(i.env["ADMIRAL_ZIP"] + ".sha256"); err != nil {
		t.Fatal(err)
	}
	out, err := i.install(false)
	if err == nil || !strings.Contains(strings.ToLower(out), "checksum") {
		t.Fatalf("install: %v, want a checksum refusal\n%s", err, out)
	}
	i.wroteNothing()
}

func TestInstallRefusesAZipThatFailsItsChecksum(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	i.write(zipName()+".sha256", strings.Repeat("0", 64)+"  "+zipName()+"\n")
	out, err := i.install(false)
	if err == nil || !strings.Contains(strings.ToLower(out), "checksum") {
		t.Fatalf("install: %v, want a checksum refusal\n%s", err, out)
	}
	if _, err := os.Stat(i.exe()); err == nil {
		t.Error("admiral.exe was installed from a zip that failed its checksum")
	}
}

func TestInstallTakesTheNewestReleaseWithThisArchitecturesZip(t *testing.T) {
	zipped, sum := releaseZip(t)
	other := map[string]string{"amd64": "arm64", "arm64": "amd64"}[runtime.GOARCH]
	var srv *httptest.Server
	asset := func(name string) map[string]any {
		return map[string]any{"name": name, "browser_download_url": srv.URL + "/download/" + name}
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/" + zipName():
			_, _ = w.Write(zipped)
		case "/download/" + zipName() + ".sha256":
			_, _ = io.WriteString(w, sum)
		case "/releases":
			w.Header().Set("Content-Type", "application/json")
			otherZip := "admiral-9.8.8-windows-" + other + ".zip"
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "v9.8.8", "body": strings.Repeat("notes ", 1<<19), "assets": []any{asset("admiral-9.8.8-darwin-arm64.tar.gz"), asset(otherZip), asset(otherZip + ".sha256")}},
				{"tag_name": "v" + version, "assets": []any{asset(zipName()), asset(zipName() + ".sha256")}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	i := newInstaller(t)
	i.env["ADMIRAL_RELEASES_URL"] = srv.URL + "/releases"
	out, err := i.install(false)
	i.installed(out, err)
}

func TestInstallMovesARunningExeAsideAndCleansItOnTheNextRun(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	i.write(filepath.Join("prefix", "bin", "admiral.exe"), string(body))

	running := exec.Command(i.exe())
	running.Env = append(os.Environ(), holdEnv+"=1")
	stdin, err := running.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := running.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceValue(func() error { _ = stdin.Close(); return running.Wait() })
	t.Cleanup(func() { _ = stop() })
	if _, err := io.ReadFull(stdout, make([]byte, len("ready"))); err != nil {
		t.Fatal(err)
	}

	out, err := i.install(false)
	i.installed(out, err)
	old := filepath.Join(i.prefix, "bin", "*.old*")
	if m, _ := filepath.Glob(old); len(m) != 1 {
		t.Fatalf("aside files %v, want the running exe as one .old file\n%s", m, out)
	}
	if err := stop(); err != nil {
		t.Fatalf("the running admiral did not survive the upgrade: %v", err)
	}
	out, err = i.install(false)
	i.installed(out, err)
	left, _ := filepath.Glob(old)
	for _, f := range left {
		if b, err := os.ReadFile(f); err == nil && bytes.Equal(b, body) {
			t.Errorf("the next run left the first run's %s\n%s", f, out)
		}
	}
}
