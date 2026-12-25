// The session host locator a pane carries, and how an in-pane command finds its server from the pane's environment.
package sessionhost

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestLocatorNamesTheBinaryAndTheSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no tmux, so no locator names one")
	}
	for name, tc := range map[string]struct{ tmux, socket, locator string }{
		"plain paths":           {"/opt/homebrew/bin/tmux", "/Users/a b/.admiral/tmux.sock", "tmux:/opt/homebrew/bin/tmux:/Users/a b/.admiral/tmux.sock"},
		"colons in both":        {"/a:b/tmux", "/s/x:y.sock", "tmux:/a%3Ab/tmux:/s/x%3Ay.sock"},
		"percents in both":      {"/a%b/tmux", "/s/100%.sock", "tmux:/a%25b/tmux:/s/100%25.sock"},
		"text like an escape":   {"/a%3A/tmux", "/s/%25.sock", "tmux:/a%253A/tmux:/s/%2525.sock"},
		"a socket holding a :/": {"/bin/tmux", "/s:/t.sock", "tmux:/bin/tmux:/s%3A/t.sock"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := locatorFor(tc.tmux, tc.socket); got != tc.locator {
				t.Errorf("locatorFor(%q, %q) = %q, want %q", tc.tmux, tc.socket, got, tc.locator)
			}
			tmux, socket, err := parseLocator(tc.locator)
			if err != nil || tmux != tc.tmux || socket != tc.socket {
				t.Errorf("parseLocator(%q) = %q, %q, %v; want %q, %q", tc.locator, tmux, socket, err, tc.tmux, tc.socket)
			}
		})
	}
}

func TestParseLocatorRefusesWhatItCannotRead(t *testing.T) {
	for name, locator := range map[string]string{
		"an unknown scheme":    "screen:/bin/screen:/s.sock",
		"no scheme":            "/bin/tmux:/s.sock",
		"an empty body":        "tmux:",
		"one field":            "tmux:/bin/tmux",
		"an empty binary":      "tmux::/s.sock",
		"an empty socket":      "tmux:/bin/tmux:",
		"a third field":        "tmux:/bin/tmux:/s.sock:/t.sock",
		"a broken escape":      "tmux:/bin/tmux%zz:/s.sock",
		"a relative binary":    "tmux:tmux:/s.sock",
		"a relative socket":    "tmux:/bin/tmux:s.sock",
		"a cut off escape":     "tmux:/bin/tmux:/s.sock%",
		"the bare scheme name": "tmux",
	} {
		t.Run(name, func(t *testing.T) {
			if tmux, socket, err := parseLocator(locator); err == nil {
				t.Errorf("parseLocator(%q) = %q, %q and no error", locator, tmux, socket)
			}
		})
	}
}

// shimTmux writes a tmux into dir that records each call and succeeds, and gives its path and the record's reader.
func shimTmux(t *testing.T, dir string) (string, func() string) {
	t.Helper()
	testexe.NeedPOSIXShell(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin, log := filepath.Join(dir, "tmux"), filepath.Join(dir, "calls")
	testexe.Write(t, bin, "#!/bin/sh\necho \"$*\" >> '"+log+"'\n")
	return bin, func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}

// paneVars sets every variable an in-pane command finds its server by, so none comes from the ship running the tests.
func paneVars(t *testing.T, env map[string]string) {
	t.Helper()
	for _, k := range []string{"ADMIRAL_SESSION_HOST", "ADMIRAL_TMUX_SOCKET", "ADMIRAL_PANE", "TMUX", "TMUX_PANE"} {
		t.Setenv(k, env[k])
	}
}

// spelled is a locator for paths the test made, escaped as TestLocatorNamesTheBinaryAndTheSocket spells it.
func spelled(tmux, socket string) string {
	escape := strings.NewReplacer("%", "%25", ":", "%3A")
	return "tmux:" + escape.Replace(tmux) + ":" + escape.Replace(socket)
}

func TestOpenFromEnvRunsTheTmuxAndSocketTheLocatorNames(t *testing.T) {
	for name, tc := range map[string]struct {
		binDir, socket, socketVar string
		onPath                    bool
	}{
		"another tmux is first on PATH":            {"host", "/loc/tmux.sock", "/loc/tmux.sock", true},
		"ADMIRAL_TMUX_SOCKET names another server": {"host", "/loc/tmux.sock", "/other/tmux.sock", true},
		"PATH has no tmux":                         {"host", "/loc/tmux.sock", "/loc/tmux.sock", false},
		"a colon and a percent in the paths":       {"a:b%c", "/loc/x:%.sock", "/other/tmux.sock", true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			named, namedCalls := shimTmux(t, filepath.Join(root, tc.binDir))
			pathDir := filepath.Join(root, "path")
			pathCalls := func() string { return "" }
			if tc.onPath {
				_, pathCalls = shimTmux(t, pathDir)
			}
			t.Setenv("PATH", pathDir)
			paneVars(t, map[string]string{"ADMIRAL_SESSION_HOST": spelled(named, tc.socket), "ADMIRAL_TMUX_SOCKET": tc.socketVar, "ADMIRAL_PANE": "%3"})

			ops, pane, err := OpenFromEnv(nil)

			if want := PaneID("%3@" + tc.socket); err != nil || pane != want {
				t.Fatalf("OpenFromEnv = pane %q, %v; want %q", pane, err, want)
			}
			if err := writeState(ops, pane); err != nil {
				t.Fatalf("SetPaneBatches: %v", err)
			}
			if got := namedCalls(); !strings.Contains(got, " -S "+tc.socket+" ") {
				t.Errorf("the locator's tmux was called with %q, want a call on %s", got, tc.socket)
			}
			if got := pathCalls(); got != "" {
				t.Errorf("the tmux on PATH ran: %q", got)
			}
		})
	}
}

// A package upgrade can remove the binary a long-lived pane was started with.
func TestOpenFromEnvUsesThePathTmuxOnTheLocatorsSocketWhenItsBinaryIsGone(t *testing.T) {
	root := t.TempDir()
	_, pathCalls := shimTmux(t, filepath.Join(root, "path"))
	t.Setenv("PATH", filepath.Join(root, "path"))
	paneVars(t, map[string]string{
		"ADMIRAL_SESSION_HOST": spelled(filepath.Join(root, "gone", "tmux"), "/loc/tmux.sock"),
		"ADMIRAL_TMUX_SOCKET":  "/other/tmux.sock",
		"ADMIRAL_PANE":         "%3",
	})

	ops, pane, err := OpenFromEnv(nil)

	if err != nil || pane != "%3@/loc/tmux.sock" {
		t.Fatalf("OpenFromEnv = pane %q, %v; want %%3@/loc/tmux.sock", pane, err)
	}
	if err := writeState(ops, pane); err != nil {
		t.Fatalf("SetPaneBatches: %v", err)
	}
	if got := pathCalls(); !strings.Contains(got, " -S /loc/tmux.sock ") || strings.Contains(got, "/other/") {
		t.Errorf("tmux calls = %q, want them on /loc/tmux.sock only", got)
	}
}

func TestOpenFromEnvRefusesALocatorItCannotReadAndRunsNoTmux(t *testing.T) {
	for name, locator := range map[string]string{
		"an unknown scheme": "screen:/bin/screen:/s.sock",
		"a malformed body":  "tmux:/bin/tmux",
		"relative paths":    "tmux:tmux:s.sock",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, calls := shimTmux(t, dir)
			t.Setenv("PATH", dir)
			// Both older sources are good, so only the refusal keeps tmux from running.
			paneVars(t, map[string]string{"ADMIRAL_SESSION_HOST": locator, "ADMIRAL_TMUX_SOCKET": "/a/sock", "ADMIRAL_PANE": "%3", "TMUX": "/t/sock,1,0"})

			ops, pane, err := OpenFromEnv(nil)

			if err == nil || ops != nil || pane != "" {
				t.Fatalf("OpenFromEnv = ops %v, pane %q, %v; want neither and an error", ops, pane, err)
			}
			if got := calls(); got != "" {
				t.Errorf("tmux ran: %q", got)
			}
		})
	}
}

// A command that runs tmux itself (crew) makes the choice OpenFromEnv makes.
func TestOpenHomeFromEnvChoosesTheTmuxAsOpenFromEnvDoes(t *testing.T) {
	root := t.TempDir()
	named, _ := shimTmux(t, filepath.Join(root, "host"))
	onPath, _ := shimTmux(t, filepath.Join(root, "path"))
	gone := spelled(filepath.Join(root, "gone", "tmux"), "/s")
	withTmux, empty := filepath.Join(root, "path"), t.TempDir()
	for name, tc := range map[string]struct{ locator, path, want, err string }{
		"the locator's":                          {spelled(named, "/s"), withTmux, named, ""},
		"PATH's when it is gone":                 {gone, withTmux, onPath, ""},
		"PATH's without a locator":               {"", withTmux, onPath, ""},
		"none when it can't be read":             {"screen:/bin/screen:/s", withTmux, "", "ADMIRAL_SESSION_HOST refused: not a tmux locator"},
		"none when it is gone and PATH has none": {gone, empty, "", "tmux not found on PATH"},
	} {
		t.Run(name, func(t *testing.T) {
			paneVars(t, map[string]string{"ADMIRAL_SESSION_HOST": tc.locator})
			t.Setenv("PATH", tc.path)

			ops, tmux, err := OpenHomeFromEnv(root)

			said := ""
			if err != nil {
				said = err.Error()
			}
			if tmux != tc.want || said != tc.err || (ops == nil) != (tc.want == "") {
				t.Errorf("OpenHomeFromEnv = ops %v, tmux %q, %q; want tmux %q, error %q", ops, tmux, said, tc.want, tc.err)
			}
		})
	}
}

// A ship launched by an older Admiral has only tmux's own two variables.
func TestOpenFromEnvWithoutALocatorUsesThePathTmuxOnTheServerInTMUX(t *testing.T) {
	dir := t.TempDir()
	_, calls := shimTmux(t, dir)
	t.Setenv("PATH", dir)
	paneVars(t, map[string]string{"TMUX": "/t/sock,4242,0", "TMUX_PANE": "%9"})

	ops, pane, err := OpenFromEnv(nil)

	if err != nil || pane != "%9@/t/sock" {
		t.Fatalf("OpenFromEnv = pane %q, %v; want %%9@/t/sock", pane, err)
	}
	if err := writeState(ops, pane); err != nil {
		t.Fatalf("SetPaneBatches: %v", err)
	}
	if got := calls(); !strings.Contains(got, " -S /t/sock ") {
		t.Errorf("tmux calls = %q, want them on /t/sock", got)
	}
}

// dumpThenSignal is a pane program that writes its environment to a file and says so on the "dumped" channel.
func dumpThenSignal(tmux, sock, out string) []string {
	return []string{"/bin/sh", "-c", `env > "$0"; "$1" -S "$2" wait-for -S dumped; exec sleep 60`, out, tmux, sock}
}

// dumped blocks until the pane has written its environment, then reads it.
func dumped(t *testing.T, tmux, sock, out string) map[string]string {
	t.Helper()
	if o, err := exec.Command(tmux, "-S", sock, "wait-for", "dumped").CombinedOutput(); err != nil {
		t.Fatalf("tmux wait-for dumped: %v\n%s", err, o)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if m := envLine.FindStringSubmatch(line); m != nil {
			env[m[1]] = m[2]
		}
	}
	return env
}

func TestPanesAdmiralStartsNameTheirSessionHost(t *testing.T) {
	tmux := needTmux(t)
	cases := []struct {
		name  string
		start func(s Server, dir string, argv []string) error
		under string // a directory of the socket's, for a path that needs escaping
	}{
		{"StartSession", func(s Server, dir string, argv []string) error {
			return s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: argv, Anchor: true})
		}, ""},
		{"StartCrew", func(s Server, dir string, argv []string) error {
			if err := s.StartSession(SessionSpec{Name: "ship", Dir: dir, Argv: []string{"sleep", "60"}, Anchor: true}); err != nil {
				return err
			}
			return s.StartCrew(CrewSpec{Session: "ship", Name: "scout", Harness: "claude", Dir: dir, Command: argv})
		}, ""},
		{"StartDetached", func(s Server, dir string, argv []string) error {
			return s.StartDetached("setup", 80, 24, nil, argv)
		}, ""},
		{"a colon and a percent in the socket path", func(s Server, dir string, argv []string) error {
			return s.StartDetached("setup", 80, 24, nil, argv)
		}, "a:b%c"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			paneVars(t, nil)
			dir, sock := tmuxRig(t, tmux)
			// A link to tmux, as a package manager installs it: the locator keeps the path the host holds.
			link := filepath.Join(t.TempDir(), "tmux")
			if err := os.Symlink(tmux, link); err != nil {
				t.Fatal(err)
			}
			if c.under != "" {
				sock = filepath.Join(dir, c.under, "s")
				if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(dir, "env.out")
			if err := c.start(NewServer(link, sock), dir, dumpThenSignal(tmux, sock, out)); err != nil {
				t.Fatal(err)
			}
			env := dumped(t, tmux, sock, out)
			got := env["ADMIRAL_SESSION_HOST"]
			if want := spelled(link, sock); got != want {
				t.Errorf("ADMIRAL_SESSION_HOST = %q, want %q", got, want)
			}
			if binary, socket, err := parseLocator(got); err != nil || binary != link || socket != sock {
				t.Errorf("parseLocator(%q) = %q, %q, %v; want %q, %q", got, binary, socket, err, link, sock)
			}
			if env["ADMIRAL_PANE"] == "" {
				t.Error("the pane's process has no ADMIRAL_PANE")
			}
		})
	}

	t.Run("a binary named without its path hides the locator the server inherited", func(t *testing.T) {
		paneVars(t, map[string]string{"ADMIRAL_SESSION_HOST": "tmux:/stale/tmux:/stale/s"})
		dir, sock := tmuxRig(t, tmux)
		out := filepath.Join(dir, "env.out")
		if err := NewServer("tmux", sock).StartDetached("setup", 80, 24, nil, dumpThenSignal(tmux, sock, out)); err != nil {
			t.Fatal(err)
		}
		// OpenFromEnv reads an empty value as none: paneVars sets it so in TestOpenFromEnvWithoutALocator*.
		if got, ok := dumped(t, tmux, sock, out)["ADMIRAL_SESSION_HOST"]; !ok || got != "" {
			t.Errorf("ADMIRAL_SESSION_HOST = %q (set %v), want it set and empty", got, ok)
		}
	})
}

func TestAPaneWithOnlyTMUXStillGetsItsStatusWritten(t *testing.T) {
	tmux := needTmux(t)
	paneVars(t, nil)
	dir, sock := tmuxRig(t, tmux)
	out := filepath.Join(dir, "env.out")
	// Started by tmux itself, so the pane has what a ship launched by an older Admiral has.
	args := append([]string{"-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", "old"}, dumpThenSignal(tmux, sock, out)...)
	if o, err := exec.Command(tmux, args...).CombinedOutput(); err != nil {
		t.Fatalf("new-session: %v\n%s", err, o)
	}
	env := dumped(t, tmux, sock, out)
	paneVars(t, map[string]string{"TMUX": env["TMUX"], "TMUX_PANE": env["TMUX_PANE"]})

	ops, pane, err := OpenFromEnv(nil)
	if err != nil {
		t.Fatalf("OpenFromEnv: %v", err)
	}
	if err := ops.SetOptions(context.Background(), PaneTarget(pane), []Option{{Name: "state", Value: "working"}}); err != nil {
		t.Fatalf("SetOptions: %v", err)
	}

	got, err := exec.Command(tmux, "-S", sock, "show-options", "-pqv", "-t", env["TMUX_PANE"], Prefix+"state").Output()
	if err != nil || strings.TrimSpace(string(got)) != "working" {
		t.Errorf("the pane's state = %q, %v; want working", got, err)
	}
}
