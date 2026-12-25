package packaging_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	version = "9.8.7"
	holdEnv = "ADMIRAL_TEST_HOLD"
	// serviceEnv names the file a stand-in admiral.exe records its service command in.
	serviceEnv     = "ADMIRAL_TEST_SERVICE"
	serviceExitEnv = "ADMIRAL_TEST_SERVICE_EXIT"
	standInError   = "Error: the stand-in could not restart"
	newAdmiralw    = "the new admiralw"
	oldAdmiralw    = "the old admiralw"
)

// standIn records the command line, the program it ran as and the admiralw.exe beside it.
func standIn(record string) int {
	exe, err := os.Executable()
	if err != nil {
		return 70
	}
	beside, _ := os.ReadFile(filepath.Join(filepath.Dir(exe), "admiralw.exe"))
	f, err := os.OpenFile(record, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 70
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(serviceCall{os.Args[1:], exe, string(beside)}); err != nil {
		return 70
	}
	code, _ := strconv.Atoi(os.Getenv(serviceExitEnv))
	if code != 0 {
		fmt.Fprintln(os.Stderr, standInError)
	}
	return code
}

type serviceCall struct {
	Args     []string
	Exe      string
	Admiralw string
}

// TestMain lets a copy of the test binary stand in for a running admiral.exe, or one told to restart.
func TestMain(m *testing.M) {
	if os.Getenv(holdEnv) != "" {
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	if record := os.Getenv(serviceEnv); record != "" && len(os.Args) > 1 && os.Args[1] == "service" {
		os.Exit(standIn(record))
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

// needInstall skips under -short: these tests run real PowerShell installs, which CI runs in a step of their own.
func needInstall(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("runs real PowerShell installs; CI runs them in a step of their own")
	}
}

// admiralExe builds the binary the zips carry, once.
func admiralExe(t *testing.T) []byte {
	t.Helper()
	needInstall(t)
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
	return zipOf(t, map[string][]byte{"admiral.exe": admiralExe(t), "admiralw.exe": []byte(newAdmiralw)})
}

// zipOf is releaseZip with these programs.
func zipOf(t *testing.T, programs map[string][]byte) (zipped []byte, sum string) {
	t.Helper()
	files := map[string][]byte{"LICENSE": []byte("license\n"), "THIRD_PARTY_NOTICES": []byte("notices\n")}
	maps.Copy(files, programs)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	top := strings.TrimSuffix(zipName(), ".zip") + "/"
	for name, body := range files {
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
	// shell runs the script: Windows PowerShell unless a test picks PowerShell 7.
	shell string
	// overrides are lines a test adds after dot-sourcing, to replace what the script calls.
	overrides string
	// restarts lets the script run the installed admiral.exe; only service sets it, with a stand-in.
	restarts bool
	// userEnv is a throwaway registry key that stands in for HKCU\Environment.
	userEnvPath string
	userEnv     registry.Key
}

func newInstaller(t *testing.T) *installer {
	t.Helper()
	needInstall(t)
	script, err := filepath.Abs("install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("no installer: %v", err)
	}
	dir := t.TempDir()
	i := &installer{t: t, script: script, dir: dir, prefix: filepath.Join(dir, "prefix")}
	i.shell = filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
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
	i.useZip(releaseZip(i.t))
}

func (i *installer) useZip(zipped []byte, sum string) {
	i.env["ADMIRAL_ZIP"] = i.write(zipName(), string(zipped))
	i.write(zipName()+".sha256", sum)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// eachShell runs test under Windows PowerShell, the one every Windows 11 has, and PowerShell 7.
func eachShell(t *testing.T, test func(t *testing.T, i *installer)) {
	t.Run("powershell", func(t *testing.T) { test(t, newInstaller(t)) })
	t.Run("pwsh", func(t *testing.T) {
		i := newInstaller(t)
		pwsh, err := exec.LookPath("pwsh")
		if err != nil {
			if os.Getenv("CI") != "" {
				t.Fatal("CI's Windows runner has pwsh, and this test needs it")
			}
			t.Skip("needs PowerShell 7")
		}
		i.shell = pwsh
		test(t, i)
	})
}

// powershell runs body in the installer's shell.
func (i *installer) powershell(body string) (string, error) {
	i.t.Helper()
	driver := i.write("driver.ps1", "$ErrorActionPreference = 'Stop'\r\n"+body+"\r\n")
	return i.run("-File", driver)
}

// run starts the shell with args in the installer's environment.
func (i *installer) run(args ...string) (string, error) {
	i.t.Helper()
	cmd := exec.CommandContext(context.Background(), i.shell,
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
	// Never the machine's own service: a developer's PC has a real one.
	safe := noTask
	if !i.restarts {
		safe += "function Invoke-Restart { throw 'a test reached the restart' }\r\n"
	}
	return i.powershell(". " + quote(i.script) + "\r\n" + safe +
		"function Test-Elevated { " + answer + " }\r\n" +
		"function Open-UserEnvironment { [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey(" + quote(i.userEnvPath) + ") }\r\n" +
		i.overrides +
		"try { Install-Admiral } catch { Write-Output $_.ToString(); exit 1 }")
}

// noTask is a Task Scheduler with no task of Admiral's, and whatever $global:tasks a test adds.
const noTask = `$global:tasks = @{}
function Connect-Scheduler {
    $scheduler = New-Object psobject
    $scheduler | Add-Member ScriptMethod GetFolder {
        param($path)
        $folder = New-Object psobject -Property @{ Path = $path }
        $folder | Add-Member ScriptMethod GetTask {
            param($name)
            $task = $global:tasks[$this.Path.TrimEnd('\') + '\' + $name]
            if ($global:denied) { throw [Runtime.InteropServices.Marshal]::GetExceptionForHR(-2147024891) }
            if (-not $task) { throw [Runtime.InteropServices.Marshal]::GetExceptionForHR(-2147024894) }
            $task
        }
        $folder
    }
    $scheduler
}
`

const (
	taskReady   = 3
	taskRunning = 4
)

// service zips a stand-in admiral.exe and registers a task named name, a PowerShell expression, that runs program.
func (i *installer) service(name string, state int, program string, restartExit int) {
	i.t.Helper()
	self, err := os.Executable()
	if err != nil {
		i.t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		i.t.Fatal(err)
	}
	i.useZip(zipOf(i.t, map[string][]byte{"admiral.exe": body, "admiralw.exe": []byte(newAdmiralw)}))
	i.restarts = true
	i.env[serviceEnv] = filepath.Join(i.dir, "service.log")
	i.env[serviceExitEnv] = strconv.Itoa(restartExit)
	i.overrides += "$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value\r\n" +
		"$actions = New-Object psobject | Add-Member ScriptMethod Item { param($n) New-Object psobject -Property @{ Path = " + quote(program) + " } } -PassThru\r\n" +
		"$global:tasks[" + name + "] = New-Object psobject -Property @{ State = " + strconv.Itoa(state) +
		"; Definition = (New-Object psobject -Property @{ Actions = $actions }) }\r\n"
}

const (
	ownTask  = `"\Admiral\$sid"`
	rootTask = `"\Admiral-$sid"`
)

func (i *installer) serviceCalls() []serviceCall {
	i.t.Helper()
	b, err := os.ReadFile(filepath.Join(i.dir, "service.log"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		i.t.Fatal(err)
	}
	var calls []serviceCall
	for d := json.NewDecoder(bytes.NewReader(b)); d.More(); {
		var c serviceCall
		if err := d.Decode(&c); err != nil {
			i.t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}

func (i *installer) admiralw() string { return filepath.Join(i.prefix, "bin", "admiralw.exe") }

func (i *installer) holds(path, want string) {
	i.t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		i.t.Errorf("%s holds %d bytes %.40q (%v), want %q", filepath.Base(path), len(got), got, err, want)
	}
}

// binHolds fails the test unless bin holds exactly these files.
func (i *installer) binHolds(names ...string) {
	i.t.Helper()
	ents, err := os.ReadDir(filepath.Join(i.prefix, "bin"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		i.t.Fatal(err)
	}
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, names) {
		i.t.Errorf("bin holds %v, want %v", got, names)
	}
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
	i.holds(i.admiralw(), newAdmiralw)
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
	i := newInstaller(t)
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("CI's Windows runner is elevated, and this test needs it")
		}
		t.Skip("needs an elevated shell")
	}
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
	// A release the script must pass over, though it has a zip to offer: there is no such download.
	decoy := func(tag, flag string) map[string]any {
		r := map[string]any{"tag_name": tag, "assets": []any{asset("admiral-" + tag[1:] + "-windows-" + runtime.GOARCH + ".zip")}}
		if flag != "" {
			r[flag] = true
		}
		return r
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/" + zipName():
			http.Redirect(w, r, "/moved", http.StatusFound)
		case "/moved":
			_, _ = w.Write(zipped)
		case "/download/" + zipName() + ".sha256":
			_, _ = io.WriteString(w, sum)
		case "/releases":
			w.Header().Set("Content-Type", "application/json")
			otherZip := "admiral-9.8.8-windows-" + other + ".zip"
			_ = json.NewEncoder(w).Encode([]map[string]any{
				decoy("v9.9.9", "draft"),
				decoy("v9.9.8", "prerelease"),
				decoy("v9.9.7-rc1", ""),
				{"tag_name": "v9.8.8", "body": strings.Repeat("notes ", 1<<19), "assets": []any{asset("admiral-9.8.8-darwin-arm64.tar.gz"), asset(otherZip), asset(otherZip + ".sha256")}},
				{"tag_name": "v" + version, "assets": []any{asset(zipName()), asset(zipName() + ".sha256")}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	eachShell(t, func(t *testing.T, i *installer) {
		i.env["ADMIRAL_RELEASES_URL"] = srv.URL + "/releases"
		out, err := i.install(false)
		i.installed(out, err)
	})
}

func TestInstallRefusesAPlainHTTPURL(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		out, err := i.powershell(". " + quote(i.script) + "\r\ntry { Resolve-Url 'http://127.0.0.1:1/x' } catch { Write-Output $_.ToString() }")
		if err != nil || !strings.Contains(out, "refusing to download") {
			t.Fatalf("Resolve-Url over http: %v, want a refusal\n%s", err, out)
		}
	})
}

// everyoneModifies gives sid an inheritable right to change dir.
func everyoneModifies(t *testing.T, dir, sid, inherit string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(context.Background(), "icacls", dir, "/grant", "*"+sid+":"+inherit+"M").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v\n%s", err, out)
	}
}

func TestInstallMakesANewPrefixClosedToOtherUsers(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		i.localZip()
		parent := filepath.Join(i.dir, "shared")
		everyoneModifies(t, parent, "S-1-5-11", "(OI)(CI)")
		i.prefix = filepath.Join(parent, "a", "Admiral")
		i.env["PREFIX"] = i.prefix
		out, err := i.install(false)
		i.installed(out, err)

		for _, dir := range []string{filepath.Dir(i.prefix), i.prefix, filepath.Join(i.prefix, "bin"), i.exe()} {
			out, err = i.powershell("$acl = Get-Acl -LiteralPath " + quote(dir) + "\r\n" +
				"$acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier]) | ForEach-Object { $_.IdentityReference.Value }\r\n" +
				"Write-Output \"me $([Security.Principal.WindowsIdentity]::GetCurrent().User.Value)\"")
			if err != nil {
				t.Fatalf("Get-Acl %s: %v\n%s", dir, err, out)
			}
			fields := strings.Fields(out)
			me := fields[len(fields)-1]
			for _, sid := range fields[:len(fields)-2] {
				if sid != me && sid != "S-1-5-18" && sid != "S-1-5-32-544" {
					t.Errorf("%s gives %s access", dir, sid)
				}
			}
		}
	})
}

func TestInstallRefusesAFolderOthersCanChange(t *testing.T) {
	for name, c := range map[string]struct{ sub, sid, inherit string }{
		"users":                               {"", "S-1-5-32-545", "(OI)(CI)"},
		"authenticated users":                 {"", "S-1-5-11", "(OI)(CI)"},
		"authenticated users, new files only": {"", "S-1-5-11", "(OI)(CI)(IO)"},
		"users, bin only":                     {"bin", "S-1-5-32-545", "(OI)(CI)"},
	} {
		t.Run(name, func(t *testing.T) {
			eachShell(t, func(t *testing.T, i *installer) {
				i.localZip()
				open := filepath.Join(i.prefix, c.sub)
				everyoneModifies(t, open, c.sid, c.inherit)
				out, err := i.install(false)
				if err == nil || !strings.Contains(out, "profile") || !strings.Contains(out, filepath.Base(open)) {
					t.Fatalf("install: %v, want a refusal naming %s\n%s", err, open, out)
				}
				if _, err := os.Stat(i.exe()); err == nil {
					t.Error("admiral.exe was installed")
				}
				if got, _, err := i.userEnv.GetStringValue("Path"); err == nil {
					t.Errorf("the refused install set PATH to %q", got)
				}
			})
		})
	}
}

// oldAdmiral installs a binary that runs and is not the zip's own file.
func (i *installer) oldAdmiral() os.FileInfo {
	i.t.Helper()
	i.write(filepath.Join("prefix", "bin", "admiral.exe"), string(admiralExe(i.t))+"old")
	info, err := os.Stat(i.exe())
	if err != nil {
		i.t.Fatal(err)
	}
	return info
}

// oldPair is oldAdmiral with its admiralw.exe.
func (i *installer) oldPair() os.FileInfo {
	i.t.Helper()
	i.write(filepath.Join("prefix", "bin", "admiralw.exe"), oldAdmiralw)
	return i.oldAdmiral()
}

// stillOld fails the test unless the run failed and left before in place and running.
func (i *installer) stillOld(before os.FileInfo, out string, err error) {
	i.t.Helper()
	if err == nil {
		i.t.Fatalf("install.ps1 succeeded\n%s", out)
	}
	after, statErr := os.Stat(i.exe())
	if statErr != nil || !os.SameFile(before, after) {
		i.t.Fatalf("admiral.exe is not the old one (%v)\n%s", statErr, out)
	}
	if got, err := exec.CommandContext(context.Background(), i.exe(), "--version").CombinedOutput(); err != nil {
		i.t.Fatalf("the old admiral no longer runs: %v\n%s", err, got)
	}
}

func TestInstallPutsTheOldExeBackWhenTheNewOneCannotMoveIn(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	before := i.oldAdmiral()
	i.overrides = "function Move-Item($LiteralPath, $Destination) { if ($LiteralPath -like '*\\.unpack-*') { throw 'the disk said no' }; " +
		"Microsoft.PowerShell.Management\\Move-Item -LiteralPath $LiteralPath -Destination $Destination }\r\n"
	out, err := i.install(false)
	i.stillOld(before, out, err)
	if !strings.Contains(out, "the disk said no") {
		t.Errorf("the failure is not the second move's:\n%s", out)
	}
}

// failMoves makes Move-Item fail for a source path like any of the patterns.
func failMoves(patterns ...string) string {
	cond := make([]string, len(patterns))
	for n, p := range patterns {
		cond[n] = "$LiteralPath -like " + quote(p)
	}
	return "function Move-Item($LiteralPath, $Destination) { if (" + strings.Join(cond, " -or ") + ") { throw 'the disk said no' }; " +
		"Microsoft.PowerShell.Management\\Move-Item -LiteralPath $LiteralPath -Destination $Destination }\r\n"
}

func TestInstallPutsBothOldProgramsBackWhenTheSecondCannotBeReplaced(t *testing.T) {
	for name, pattern := range map[string]string{
		"the new one cannot move in":    `*\.unpack-*\admiralw.exe`,
		"the old one cannot move aside": `*\bin\admiralw.exe`,
		"the old admiral cannot either": `*\bin\admiral.exe`,
	} {
		t.Run(name, func(t *testing.T) {
			eachShell(t, func(t *testing.T, i *installer) {
				i.localZip()
				before := i.oldPair()
				i.overrides = failMoves(pattern)
				out, err := i.install(false)
				i.stillOld(before, out, err)
				i.holds(i.admiralw(), oldAdmiralw)
				i.binHolds("admiral.exe", "admiralw.exe")
				if !strings.Contains(out, "the disk said no") {
					t.Errorf("the failure is not the move's:\n%s", out)
				}
			})
		})
	}
}

func TestInstallPutsAdmiralBackWhenAdmiralwCannotBePutBack(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	before := i.oldPair()
	i.overrides = failMoves(`*\.unpack-*\admiralw.exe`, `*\bin\admiralw.exe.old-*`)
	out, err := i.install(false)
	i.stillOld(before, out, err)
	left, _ := filepath.Glob(i.admiralw() + ".old-*")
	if len(left) != 1 || !strings.Contains(out, filepath.Base(left[0])) {
		t.Errorf("aside files %v, want the old admiralw named to the person\n%s", left, out)
	}
}

// A move to another drive is a copy and a delete, and the delete can fail without failing the move.
func TestInstallPutsAdmiralBackWhenItsMoveLeftTheSourceBehind(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	before := i.oldPair()
	i.overrides = "function Move-Item($LiteralPath, $Destination) { " +
		"if ($LiteralPath -like '*\\.unpack-*\\admiralw.exe') { throw 'the disk said no' }; " +
		"if ($LiteralPath -like '*\\.unpack-*\\admiral.exe') { Copy-Item -LiteralPath $LiteralPath -Destination $Destination; return }; " +
		"Microsoft.PowerShell.Management\\Move-Item -LiteralPath $LiteralPath -Destination $Destination }\r\n"
	out, err := i.install(false)
	i.stillOld(before, out, err)
	i.holds(i.admiralw(), oldAdmiralw)
}

func TestAFirstInstallThatFailsLeavesNeitherProgram(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		i.localZip()
		i.overrides = failMoves(`*\.unpack-*\admiralw.exe`)
		out, err := i.install(false)
		if err == nil {
			t.Fatalf("install.ps1 succeeded\n%s", out)
		}
		i.binHolds()
	})
}

func TestInstallMovesNothingWhenTheZipLacksAProgram(t *testing.T) {
	for _, missing := range []string{"admiral.exe", "admiralw.exe"} {
		t.Run(missing, func(t *testing.T) {
			i := newInstaller(t)
			programs := map[string][]byte{"admiral.exe": admiralExe(t), "admiralw.exe": []byte(newAdmiralw)}
			delete(programs, missing)
			i.useZip(zipOf(t, programs))
			before := i.oldPair()
			// Any move at all would be of a program.
			i.overrides = failMoves(`*`)
			out, err := i.install(false)
			i.stillOld(before, out, err)
			i.holds(i.admiralw(), oldAdmiralw)
			if !strings.Contains(out, "the zip has no "+missing) {
				t.Errorf("the refusal doesn't name %s:\n%s", missing, out)
			}
		})
	}
}

// sayTerminal fails the test unless the script says a server started by hand is left to the person.
func sayTerminal(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "started in a terminal") {
		t.Errorf("no word on an Admiral started in a terminal:\n%s", out)
	}
}

func TestInstallRestartsARunningServiceOnceWithTheNewPrograms(t *testing.T) {
	for name, c := range map[string]struct {
		task    string
		program func(string) string
	}{
		"its own folder":            {ownTask, func(p string) string { return p }},
		"the root, in another case": {rootTask, strings.ToUpper},
	} {
		t.Run(name, func(t *testing.T) {
			eachShell(t, func(t *testing.T, i *installer) {
				i.service(c.task, taskRunning, c.program(i.admiralw()), 0)
				i.oldPair()
				out, err := i.install(false)
				if err != nil {
					t.Fatalf("install.ps1: %v\n%s", err, out)
				}
				calls := i.serviceCalls()
				if len(calls) != 1 || !slices.Equal(calls[0].Args, []string{"service", "restart"}) {
					t.Fatalf("admiral.exe was run as %+v, want service restart once\n%s", calls, out)
				}
				want, errWant := os.Stat(i.exe())
				ran, errRan := os.Stat(calls[0].Exe)
				if errWant != nil || errRan != nil || !os.SameFile(want, ran) || calls[0].Admiralw != newAdmiralw {
					t.Errorf("restart ran %s beside admiralw %q, want the new pair in bin", calls[0].Exe, calls[0].Admiralw)
				}
				if !strings.Contains(out, "Restarted Admiral's service") {
					t.Errorf("no word of the restart:\n%s", out)
				}
				sayTerminal(t, out)
			})
		})
	}
}

func TestInstallLeavesAStoppedServiceStopped(t *testing.T) {
	i := newInstaller(t)
	i.service(ownTask, taskReady, i.admiralw(), 0)
	out, err := i.install(false)
	if err != nil {
		t.Fatalf("install.ps1: %v\n%s", err, out)
	}
	if calls := i.serviceCalls(); calls != nil {
		t.Errorf("a stopped service got %+v", calls)
	}
	if !strings.Contains(out, "admiral service start") {
		t.Errorf("no word on how to start it:\n%s", out)
	}
	sayTerminal(t, out)
}

func TestInstallWithNoServiceSaysTheFirstSteps(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		i.localZip()
		out, err := i.install(false)
		i.installed(out, err)
		setup, service := strings.Index(out, "admiral setup"), strings.Index(out, "admiral service install")
		if setup < 0 || service < setup {
			t.Errorf("want admiral setup, then admiral service install:\n%s", out)
		}
		sayTerminal(t, out)
	})
}

func TestInstallDoesNotRestartAnotherInstallsService(t *testing.T) {
	i := newInstaller(t)
	other := `C:\Other\bin\admiralw.exe`
	i.service(ownTask, taskRunning, other, 0)
	out, err := i.install(false)
	if err != nil {
		t.Fatalf("install.ps1: %v\n%s", err, out)
	}
	if calls := i.serviceCalls(); calls != nil {
		t.Errorf("another install's service got %+v", calls)
	}
	if !strings.Contains(out, other) || !strings.Contains(out, i.exe()+"' service install") {
		t.Errorf("want the program the service runs, and how to switch it:\n%s", out)
	}
}

func TestInstallSaysItCannotReadTheServiceAndGuessesNothing(t *testing.T) {
	// Access denied, which says nothing about whether a task is there.
	for name, denied := range map[string]string{
		"no connection": "function Connect-Scheduler { throw [Runtime.InteropServices.Marshal]::GetExceptionForHR(-2147024891) }\r\n",
		"the lookup":    "$global:denied = $true\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			eachShell(t, func(t *testing.T, i *installer) {
				i.service(ownTask, taskRunning, i.admiralw(), 0)
				i.overrides = denied
				out, err := i.install(false)
				if err != nil {
					t.Fatalf("install.ps1: %v\n%s", err, out)
				}
				if calls := i.serviceCalls(); calls != nil {
					t.Errorf("admiral.exe was run as %+v", calls)
				}
				if !strings.Contains(out, "could not read") || !strings.Contains(out, "service restart") || strings.Contains(out, "admiral setup") {
					t.Errorf("want the failed read and how to restart, not a new install's steps:\n%s", out)
				}
			})
		})
	}
}

// service install records the resolved path, which a linked PREFIX is not.
func TestInstallRestartsItsServiceThroughALinkedPrefix(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		target := filepath.Join(i.dir, "resolved")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, i.prefix); errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
			t.Skip("needs the right to create a symbolic link")
		} else if err != nil {
			t.Fatal(err)
		}
		i.service(ownTask, taskRunning, filepath.Join(target, "bin", "admiralw.exe"), 0)
		out, err := i.install(false)
		if err != nil {
			t.Fatalf("install.ps1: %v\n%s", err, out)
		}
		if calls := i.serviceCalls(); len(calls) != 1 {
			t.Fatalf("admiral.exe was run as %+v, want service restart once\n%s", calls, out)
		}
		i.binHolds("admiral.exe", "admiralw.exe")
	})
}

// PowerShell ends a single-quoted string at a curly quote too.
func TestInstallQuotesAPrefixWithCurlyQuotesInItsCommands(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		i.prefix = filepath.Join(i.dir, "O\u2018Neil\u2019s\u201a\u201b")
		i.env["PREFIX"] = i.prefix
		i.localZip()
		i.overrides = "[Console]::OutputEncoding = [Text.Encoding]::UTF8\r\n" +
			"function Connect-Scheduler { throw 'no scheduler' }\r\n"
		out, err := i.install(false)
		if err != nil {
			t.Fatalf("install.ps1: %v\n%s", err, out)
		}
		doubled := strings.NewReplacer("\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b")
		if want := "& '" + doubled.Replace(i.exe()) + "' service restart"; !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	})
}

func TestInstallStillRestartsTheServiceWhenPathCannotBeSet(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		i.service(ownTask, taskRunning, i.admiralw(), 0)
		i.overrides += "function Open-UserEnvironment { throw 'the registry said no' }\r\n"
		out, err := i.install(false)
		if err == nil {
			t.Fatalf("install.ps1 succeeded though PATH was not set\n%s", out)
		}
		if calls := i.serviceCalls(); len(calls) != 1 {
			t.Errorf("admiral.exe was run as %+v, want service restart once\n%s", calls, out)
		}
		for _, want := range []string{"PATH was not set", "the registry said no"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
		i.holds(i.admiralw(), newAdmiralw)
	})
}

func TestInstallKeepsTheNewProgramsAndFailsWhenTheRestartFails(t *testing.T) {
	eachShell(t, func(t *testing.T, i *installer) {
		i.service(ownTask, taskRunning, i.admiralw(), 1)
		i.oldPair()
		out, err := i.install(false)
		if err == nil {
			t.Fatalf("install.ps1 succeeded though the restart failed\n%s", out)
		}
		for _, want := range []string{standInError, "did not restart", i.exe() + "' service restart"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
		sayTerminal(t, out)
		i.holds(i.admiralw(), newAdmiralw)
		if got, _, err := i.userEnv.GetStringValue("Path"); err != nil || got == "" {
			t.Errorf("PATH %q (%v): a failed restart must not leave it unset", got, err)
		}
	})
}

func TestInstallLeavesTheOldExeWhenTheZipIsCorrupt(t *testing.T) {
	i := newInstaller(t)
	i.env["ADMIRAL_ZIP"] = i.write(zipName(), "not a zip")
	i.write(zipName()+".sha256", fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte("not a zip")), zipName()))
	before := i.oldAdmiral()
	out, err := i.install(false)
	i.stillOld(before, out, err)
}

func TestInstallDeletesOnlyItsOwnRenamedExes(t *testing.T) {
	i := newInstaller(t)
	i.localZip()
	bin := filepath.Join("prefix", "bin")
	ours := i.write(filepath.Join(bin, "admiral.exe.old-0123456789abcdef0123456789abcdef"), "old")
	oursToo := i.write(filepath.Join(bin, "admiralw.exe.old-0123456789abcdef0123456789abcdef"), "old")
	keep := []string{
		i.write(filepath.Join(bin, "admiralw.exe.old-mine"), "theirs"),
		i.write(filepath.Join(bin, "other.exe.old-1"), "theirs"),
		i.write(filepath.Join(bin, "admiral.exe.old-mine"), "theirs"),
		i.write(filepath.Join(bin, "foo.old-2025", "file"), "theirs"),
	}
	out, err := i.install(false)
	i.installed(out, err)
	for _, f := range []string{ours, oursToo} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s is still there", f)
		}
	}
	for _, f := range keep {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("the install deleted %s\n%s", f, out)
		}
	}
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
