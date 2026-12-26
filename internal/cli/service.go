package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/tailscale"
	"github.com/jbuffin/admiral/internal/update"
)

const ServiceLabel = "dev.jasonbuffin.admiral"

func runtimeGOOS() string { return runtime.GOOS }

// serviceSleep spaces launchctl retries; tests replace it so none of them waits.
var serviceSleep = time.Sleep

// serviceEUID is who the service commands run as; tests replace it to stand in for sudo.
var serviceEUID = os.Geteuid

// rootLaunchctl is what root runs, never what the engineer's PATH names; tests replace it.
var rootLaunchctl = "/bin/launchctl"

// serviceHomeOf finds a user's home, which under `sudo -H` is not $HOME; tests replace it.
var serviceHomeOf = func(uid string) (string, error) {
	u, err := user.LookupId(uid)
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// fallbackPathFor is what ships inherit when the login shell's PATH can't be read;
// launchd's own is only /usr/bin:/bin:/usr/sbin:/sbin (ADR 0010).
func fallbackPathFor(goos string) string {
	prefix := "/opt/homebrew"
	if goos == "linux" {
		prefix = "/home/linuxbrew/.linuxbrew"
	}
	return prefix + "/bin:" + prefix + "/sbin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
}

// Service runs schtasks on Windows, systemctl --user on Linux and launchctl on a Mac, from PATH except as root there.
func Service(args []string, std IO) error {
	if len(args) != 1 {
		return usagef("%s", Usage("service"))
	}
	linux := serviceOS == "linux"
	if serviceOS == "windows" {
		switch args[0] {
		case "install", "uninstall", "status", "start", "stop", "restart":
			return windowsService(args[0], std)
		}
	}
	switch args[0] {
	case "install":
		if linux {
			return systemdInstall(std)
		}
		return serviceInstall(std)
	case "uninstall":
		if linux {
			return systemdUninstall(std)
		}
		return serviceUninstall(std)
	case "status":
		if linux {
			return systemdStatus(std)
		}
		return serviceStatus(std)
	case "start", "stop", "restart":
		switch serviceOS {
		case "linux":
			return systemdControl(args[0], std)
		case "darwin":
			return launchdControl(args[0], std)
		}
		return usagef("service %s is not available on this platform", args[0])
	}
	return usagef("%s", Usage("service"))
}

func servicePlistPath() (string, error) {
	user, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return plistIn(user), nil
}

func plistIn(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", ServiceLabel+".plist")
}

func serviceDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// Under sudo, start, stop and restart act on the engineer's agent, never root's.
func launchdAgent(verb string) (domain, plist string, err error) {
	if serviceEUID() != 0 {
		plist, err = servicePlistPath()
		return serviceDomain(), plist, err
	}
	asYourself := fmt.Errorf("can't tell whose service this is; run admiral service %s in a normal terminal, without sudo", verb)
	uid, err := strconv.ParseUint(os.Getenv("SUDO_UID"), 10, 32)
	if err != nil || uid == 0 {
		return "", "", asYourself
	}
	id := strconv.FormatUint(uid, 10)
	home, err := serviceHomeOf(id)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", asYourself, err)
	}
	return "gui/" + id, plistIn(home), nil
}

func launchctl(args ...string) (string, error) {
	var errb bytes.Buffer
	name := "launchctl"
	if serviceEUID() == 0 {
		name = rootLaunchctl
	}
	cmd := exec.Command(name, args...)
	cmd.Stderr = &errb
	err := cmd.Run()
	return strings.TrimSpace(errb.String()), err
}

func serviceInstall(std IO) error {
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return err
	}
	prog, err := stableProgramPath()
	if err != nil {
		return err
	}
	plist, err := servicePlistPath()
	if err != nil {
		return err
	}
	if err := writePlist(plist, plistSpec{
		Program: prog,
		Log:     filepath.Join(logDir, "admiral.log"),
		Path:    loginShellPath(),
		Home:    os.Getenv("ADMIRAL_HOME"),
	}); err != nil {
		return err
	}
	// A job that isn't loaded makes bootout fail; that's the normal first install.
	_, _ = launchctl("bootout", serviceDomain()+"/"+ServiceLabel)
	if err := bootstrapAgent(serviceDomain(), plist); err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Admiral will start at login and restart if it stops. Logs: %s\n", filepath.Join(logDir, "admiral.log"))
	return printURL(std)
}

// bootstrapAgent loads the LaunchAgent, which starts it.
func bootstrapAgent(domain, plist string) error {
	// A job that was running may still be shutting down (Admiral drains for
	// up to 2 s), and bootstrap fails until it is gone.
	var msg string
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			serviceSleep(time.Second)
		}
		if msg, err = launchctl("bootstrap", domain, plist); err == nil {
			return nil
		}
	}
	return fmt.Errorf("launchctl bootstrap: %v: %s", err, msg)
}

func launchdControl(verb string, std IO) error {
	domain, plist, err := launchdAgent(verb)
	if err != nil {
		return err
	}
	if verb == "stop" {
		err = stopAgent(domain)
	} else {
		err = startAgent(domain, plist, verb == "restart")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Admiral: %s done.\n", verb)
	return nil
}

// stopAgent unloads the job, since KeepAlive would bring back one that is only killed.
func stopAgent(domain string) error {
	target := domain + "/" + ServiceLabel
	msg, err := launchctl("bootout", target)
	return awaitUnload(target, msg, err)
}

// awaitUnload takes what bootout said and returns once the job is gone.
func awaitUnload(target, msg string, err error) error {
	// bootout can return, or fail, while the job is still draining; a start then would act on a job about to vanish.
	for try := 0; try < 5; try++ {
		if try > 0 {
			serviceSleep(time.Second)
		}
		out, look := launchctl("print", target)
		// A login domain that doesn't exist can hold no job.
		if jobNotFound(look) || exitedWith(look, 112) {
			return nil
		}
		if look != nil {
			// Any other failure says nothing about the job, so report why it couldn't be stopped.
			if err == nil {
				return fmt.Errorf("launchctl print: %v: %s", look, out)
			}
			return fmt.Errorf("launchctl bootout: %v: %s", err, msg)
		}
	}
	if err != nil {
		return fmt.Errorf("launchctl bootout: %v: %s", err, msg)
	}
	return fmt.Errorf("launchctl bootout: %s is still loaded", target)
}

// jobNotFound reports launchctl's exit 113, "Could not find specified service".
func jobNotFound(err error) bool { return exitedWith(err, 113) }

func exitedWith(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func startAgent(domain, plist string, restart bool) error {
	if _, err := os.Stat(plist); errors.Is(err, os.ErrNotExist) {
		return errors.New("the service is not installed; run: admiral service install")
	} else if err != nil {
		return err
	}
	target := domain + "/" + ServiceLabel
	if _, err := launchctl("print", target); err != nil {
		return bootstrapAgent(domain, plist)
	}
	// A loaded job may have exited cleanly, which KeepAlive leaves stopped.
	args := []string{"kickstart", target}
	if restart {
		args = []string{"kickstart", "-k", target}
	}
	msg, err := launchctl(args...)
	if jobNotFound(err) {
		// It was still draining when we looked, and is gone now.
		return bootstrapAgent(domain, plist)
	}
	if err != nil {
		return fmt.Errorf("launchctl kickstart: %v: %s", err, msg)
	}
	// kickstart also succeeds on a job that is still draining, which then vanishes within the 2 s Admiral drains for.
	for try := 0; try < 3; try++ {
		serviceSleep(time.Second)
		if _, err := launchctl("print", target); jobNotFound(err) {
			return bootstrapAgent(domain, plist)
		}
	}
	return nil
}

func serviceUninstall(std IO) error {
	plist, err := servicePlistPath()
	if err != nil {
		return err
	}
	target := serviceDomain() + "/" + ServiceLabel
	// bootout also fails with nothing loaded, so it's an error unless print confirms that.
	if msg, err := launchctl("bootout", target); err != nil {
		if err := awaitUnload(target, msg, err); err != nil {
			return err
		}
	}
	if err := os.Remove(plist); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintln(std.Out, "Admiral will no longer start at login.")
	return nil
}

// serviceStatus reads launchctl print's exit code only: its output isn't API.
func serviceStatus(std IO) error {
	plist, err := servicePlistPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(plist); err != nil {
		fmt.Fprintln(std.Out, "Service: not installed")
		return nil
	}
	if _, err := launchctl("print", serviceDomain()+"/"+ServiceLabel); err != nil {
		fmt.Fprintln(std.Out, "Service: installed, not loaded")
	} else {
		fmt.Fprintln(std.Out, "Service: installed, loaded")
	}
	return printURL(std)
}

func printURL(std IO) error {
	if home, err := admiralHome(); err == nil {
		if data, err := config.ReadConfig(home); err == nil {
			if cfg, err := config.Parse(data); err == nil && cfg.Remote.Tailscale {
				return printTailnetURL(std)
			}
		}
	}
	// Windows listens on loopback by default, and a running service's --listen can't be read from here.
	if serviceOS == "windows" {
		return nil
	}
	if ip, ok := server.LANIPv4(); ok {
		fmt.Fprintf(std.Out, "On other devices: http://%s/\n", net.JoinHostPort(ip, DefaultPort))
		fmt.Fprintln(std.Out, "To pair a device, run: admiral pair")
	} else {
		fmt.Fprintln(std.Out, NoNetworkAddressLine(DefaultPort))
	}
	return nil
}

// A Homebrew Cellar path is deleted by brew cleanup, so a Homebrew install gets
// the prefix's bin/admiral.
func stableProgramPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil || !strings.Contains(resolved, "/Cellar/") {
		return exe, nil
	}
	brew := func(args ...string) (string, error) {
		out, err := exec.Command("brew", args...).Output()
		return string(out), err
	}
	// When no brew on PATH names a link to this install, StablePath takes the usual prefix if that does.
	if cand, ok := update.StablePath(resolved, brew, update.UsualStablePath(serviceOS)); ok {
		return cand, nil
	}
	return exe, nil
}

// Ships inherit the login shell's PATH; launchd's own finds almost nothing.
func loginShellPath() string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		return fallbackPathFor(serviceOS)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, shell, "-lc", `printf %s "$PATH"`).Output()
	if p := strings.TrimSpace(string(out)); err == nil && p != "" {
		return p
	}
	return fallbackPathFor(serviceOS)
}

type plistSpec struct {
	Program string
	Log     string
	Path    string
	Home    string // ADMIRAL_HOME as set at install; empty when unset
}

// writePlist writes the LaunchAgent. Every path is absolute: launchd expands
// neither ~ nor variables.
func writePlist(path string, s plistSpec) error {
	x := html.EscapeString
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + ServiceLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + x(s.Program) + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
		<key>Crashed</key>
		<true/>
	</dict>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>` + x(s.Log) + `</string>
	<key>StandardErrorPath</key>
	<string>` + x(s.Log) + `</string>
	<key>EnvironmentVariables</key>
	<dict>
`)
	if s.Home != "" {
		abs, err := filepath.Abs(s.Home)
		if err != nil {
			return err
		}
		b.WriteString("\t\t<key>ADMIRAL_HOME</key>\n\t\t<string>" + x(abs) + "</string>\n")
	}
	b.WriteString("\t\t<key>PATH</key>\n\t\t<string>" + x(s.Path) + "</string>\n\t</dict>\n</dict>\n</plist>\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// printTailnetURL is printURL in Tailscale mode: the ts.net URL, or the first failed check.
func printTailnetURL(std IO) error {
	rep := tailscale.Inspect(context.Background(), DefaultPort)
	if rep.URL != "" {
		fmt.Fprintf(std.Out, "On other devices: %s\n", rep.URL)
		fmt.Fprintln(std.Out, "To pair a device, run: admiral pair")
		return nil
	}
	c, _ := rep.Failed()
	fmt.Fprintf(std.Out, "On other devices: Tailscale mode is on, but %s\n", c.Detail)
	return nil
}

// NoNetworkAddressLine is what the URL summary prints when the computer has no address but loopback.
func NoNetworkAddressLine(port string) string {
	return fmt.Sprintf("On other devices: no network address found; %s is reachable only at http://127.0.0.1:%s/", computer.Here(), port)
}
