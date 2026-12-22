package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
	"github.com/jbuffin/admiral/internal/update"
)

// linuxService runs the service commands as a Linux machine: a temp HOME, a fake
// systemctl, launchctl and loginctl on PATH that log their calls, and no real network.
type linuxService struct {
	t    *testing.T
	home string
	bin  string
	log  string
}

func newLinuxService(t *testing.T) *linuxService {
	t.Helper()
	s := &linuxService{t: t, home: t.TempDir(), bin: t.TempDir()}
	s.log = filepath.Join(s.bin, "calls.log")
	for _, name := range []string{"systemctl", "launchctl", "loginctl"} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> " + s.log + "\n"
		if name == "systemctl" {
			script += "[ \"$FAKE_ACTIVE\" = no ] && [ \"$2\" = is-active ] && exit 3\n"
			script += "[ \"$FAKE_RELOAD\" = fail ] && [ \"$2\" = daemon-reload ] && exit 1\n"
		}
		testexe.Write(t, filepath.Join(s.bin, name), script+"exit 0\n")
	}
	prev := serviceOS
	serviceOS = "linux"
	t.Cleanup(func() { serviceOS = prev })
	testexe.SetHome(t, s.home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("ADMIRAL_HOME", filepath.Join(t.TempDir(), "admiral-home"))
	t.Setenv("PATH", s.bin+":/usr/bin:/bin")
	t.Setenv("SHELL", "")
	return s
}

func (s *linuxService) run(args ...string) (string, error) {
	s.t.Helper()
	var out bytes.Buffer
	err := Service(args, IO{Out: &out, Err: &out})
	return out.String(), err
}

func (s *linuxService) calls() []string {
	b, _ := os.ReadFile(s.log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (s *linuxService) unitPath() string {
	return filepath.Join(s.home, ".config", "systemd", "user", "admiral.service")
}

func TestServiceOnLinuxInstallWritesASystemdUserUnitAndStartsIt(t *testing.T) {
	s := newLinuxService(t)
	out, err := s.run("install")
	if err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(s.unitPath())
	if err != nil {
		t.Fatalf("no unit at the XDG config path: %v", err)
	}
	for _, want := range []string{"[Service]", "Restart=on-failure", "KillMode=process", "ExecStart=", "WantedBy=default.target", `Environment="PATH=`, `Environment="ADMIRAL_HOME=`, "append:"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	want := []string{
		"systemctl --user daemon-reload",
		"systemctl --user enable admiral.service",
		"systemctl --user restart admiral.service",
	}
	if got := s.calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q, want %q", got, want)
	}
	if !strings.Contains(out, "loginctl enable-linger") {
		t.Errorf("install output lacks the enable-linger note:\n%s", out)
	}
}

func TestServiceOnLinuxNeverRunsLoginctlOrLaunchctl(t *testing.T) {
	s := newLinuxService(t)
	for _, cmd := range []string{"install", "status", "start", "stop", "restart", "uninstall"} {
		if _, err := s.run(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	for _, c := range s.calls() {
		if !strings.HasPrefix(c, "systemctl --user ") {
			t.Errorf("a Linux service command ran %q, want systemctl --user alone", c)
		}
	}
}

func TestServiceOnLinuxUnitFollowsXDGConfigHome(t *testing.T) {
	s := newLinuxService(t)
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if _, err := s.run("install"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(xdg, "systemd", "user", "admiral.service")); err != nil {
		t.Errorf("unit not under XDG_CONFIG_HOME: %v", err)
	}
}

func TestServiceOnLinuxMapsTheCommandsToSystemctl(t *testing.T) {
	s := newLinuxService(t)
	for cmd, want := range map[string]string{
		"start":   "systemctl --user start admiral.service",
		"stop":    "systemctl --user stop admiral.service",
		"restart": "systemctl --user restart admiral.service",
	} {
		_ = os.Remove(s.log)
		if _, err := s.run(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		if got := s.calls(); len(got) != 1 || got[0] != want {
			t.Errorf("service %s ran %q, want %q", cmd, got, want)
		}
	}
}

func TestServiceOnLinuxUninstallDisablesAndRemovesTheUnit(t *testing.T) {
	s := newLinuxService(t)
	if _, err := s.run("install"); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(s.log)
	if _, err := s.run("uninstall"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.unitPath()); err == nil {
		t.Error("the unit is still there")
	}
	want := []string{"systemctl --user disable --now admiral.service", "systemctl --user daemon-reload"}
	if got := s.calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestServiceOnLinuxStatusSaysWhereTheServiceStands(t *testing.T) {
	s := newLinuxService(t)
	out, _ := s.run("status")
	if !strings.Contains(out, "Service: not installed") {
		t.Errorf("status before install = %q", out)
	}
	if _, err := s.run("install"); err != nil {
		t.Fatal(err)
	}
	out, _ = s.run("status")
	if !strings.Contains(out, "Service: installed, running") {
		t.Errorf("status of an active unit = %q", out)
	}
	t.Setenv("FAKE_ACTIVE", "no")
	out, _ = s.run("status")
	if !strings.Contains(out, "Service: installed, not running") {
		t.Errorf("status of an inactive unit = %q", out)
	}
}

func TestSystemdUnitQuotesWhatSystemdWouldExpand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admiral.service")
	err := writeUnit(path, unitSpec{Program: "/opt/my tools/50%/admiral", Log: "/var/log/a b.log", Path: `/a:/b"c`, Home: ""})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{`ExecStart="/opt/my tools/50%%/admiral"`, `Environment="PATH=/a:/b\"c"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("unit lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "ADMIRAL_HOME") {
		t.Errorf("an unset ADMIRAL_HOME was written:\n%s", b)
	}
}

func TestServiceOnAMacRefusesTheLinuxOnlyCommands(t *testing.T) {
	prev := serviceOS
	serviceOS = "darwin"
	t.Cleanup(func() { serviceOS = prev })
	for _, cmd := range []string{"start", "stop", "restart"} {
		if err := Service([]string{cmd}, IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}); err == nil {
			t.Errorf("service %s on a Mac succeeded", cmd)
		}
	}
}

func TestTheFallbackPathAndStablePathKnowLinuxbrew(t *testing.T) {
	if p := fallbackPathFor("linux"); !strings.Contains(p, "/home/linuxbrew/.linuxbrew/bin") || strings.Contains(p, "/opt/homebrew") {
		t.Errorf("Linux fallback PATH = %q", p)
	}
	if p := fallbackPathFor("darwin"); !strings.HasPrefix(p, "/opt/homebrew/bin") {
		t.Errorf("Mac fallback PATH = %q", p)
	}
	if got := update.UsualStablePath("linux"); got != "/home/linuxbrew/.linuxbrew/opt/admiral/bin/admiral" {
		t.Errorf("Linux stable path = %q", got)
	}
	if got := update.UsualStablePath("darwin"); got != "/opt/homebrew/opt/admiral/bin/admiral" {
		t.Errorf("Mac stable path = %q", got)
	}
}

const oldUnit = "[Unit]\nDescription=mine\n\n[Service]\nExecStart=\"/opt/admiral\"\nEnvironment=\"ADMIRAL_HOME=/srv/custom\"\n# my own note\n#KillMode=mixed\n\n[Install]\nWantedBy=default.target\n"

const repairedUnit = "[Unit]\nDescription=mine\n\n[Service]\n# Admiral's tmux servers, and the ships in them, must outlive the service.\nKillMode=process\nExecStart=\"/opt/admiral\"\nEnvironment=\"ADMIRAL_HOME=/srv/custom\"\n# my own note\n#KillMode=mixed\n\n[Install]\nWantedBy=default.target\n"

func (s *linuxService) writeUnitFile(body string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.unitPath()), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.unitPath(), []byte(body), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *linuxService) unit() string {
	s.t.Helper()
	b, err := os.ReadFile(s.unitPath())
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func TestServiceOnLinuxStopAndRestartRepairAUnitWithoutKillMode(t *testing.T) {
	for _, verb := range []string{"stop", "restart"} {
		t.Run(verb, func(t *testing.T) {
			s := newLinuxService(t)
			s.writeUnitFile(oldUnit)
			if _, err := s.run(verb); err != nil {
				t.Fatal(err)
			}
			if got := s.unit(); got != repairedUnit {
				t.Errorf("unit =\n%s\nwant\n%s", got, repairedUnit)
			}
			want := "systemctl --user daemon-reload|systemctl --user " + verb + " admiral.service"
			if got := strings.Join(s.calls(), "|"); got != want {
				t.Errorf("calls = %q, want %q", got, want)
			}
		})
	}
}

func TestServiceOnLinuxLeavesAUnitThatSetsKillModeAlone(t *testing.T) {
	s := newLinuxService(t)
	body := "[Service]\nKillMode = mixed\nExecStart=/opt/admiral\n"
	s.writeUnitFile(body)
	if _, err := s.run("restart"); err != nil {
		t.Fatal(err)
	}
	if got := s.unit(); got != body {
		t.Errorf("unit changed:\n%s", got)
	}
	if got := strings.Join(s.calls(), "|"); got != "systemctl --user restart admiral.service" {
		t.Errorf("calls = %q, want the restart alone", got)
	}
}

func TestServiceOnLinuxDoesNotStopWhenTheRepairFails(t *testing.T) {
	s := newLinuxService(t)
	s.writeUnitFile(oldUnit)
	t.Setenv("FAKE_RELOAD", "fail")
	if _, err := s.run("stop"); err == nil {
		t.Fatal("stop succeeded though daemon-reload failed")
	}
	if got := s.unit(); got != oldUnit {
		t.Errorf("unit left changed, so the next stop would skip the reload:\n%s", got)
	}
	if got := strings.Join(s.calls(), "|"); got != "systemctl --user daemon-reload" {
		t.Errorf("calls = %q, want the failed reload alone", got)
	}
}
