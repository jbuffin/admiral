// How an in-pane command of a session host finds it, and what it refuses to dial.
package sessionhost

import (
	"errors"
	"strings"
	"testing"
)

const ourPipe = `\\.\pipe\admiral-0123456789abcdef`

func TestOpenFromEnvOpensTheHostThePipeLocatorNames(t *testing.T) {
	paneVars(t, map[string]string{"ADMIRAL_SESSION_HOST": PipeLocator(ourPipe), "ADMIRAL_PANE": "%3",
		"ADMIRAL_TMUX_SOCKET": "/admiral/tmux.sock", "TMUX": "/other/sock,1,0"})
	host := &tmuxOps{}
	var asked []string

	ops, pane, err := OpenFromEnv(func(pipe string) (Ops, error) {
		asked = append(asked, pipe)
		return host, nil
	})

	if err != nil || pane != "%3@host" || ops != host {
		t.Fatalf("OpenFromEnv = ops %v, pane %q, %v; want the host's ops and pane %%3@host", ops, pane, err)
	}
	if len(asked) != 1 || asked[0] != ourPipe {
		t.Errorf("opened %q, want %q once", asked, ourPipe)
	}
}

// A remote pipe would send the user's credentials to the server it names.
func TestOpenFromEnvRefusesAPipeNameThatIsNotAHomesOwnBeforeOpening(t *testing.T) {
	for name, pipe := range map[string]string{
		"on another computer":            `\\evil\pipe\admiral-0123456789abcdef`,
		"on another computer by address": `\\192.0.2.1\pipe\admiral-0123456789abcdef`,
		"the other local prefix":         `\\?\pipe\admiral-0123456789abcdef`,
		"forward slashes":                `//./pipe/admiral-0123456789abcdef`,
		"another program's pipe":         `\\.\pipe\openssh-ssh-agent`,
		"a path under the id":            `\\.\pipe\admiral-0123456789abcdef\x`,
		"a longer id":                    `\\.\pipe\admiral-0123456789abcdef0`,
		"a shorter id":                   `\\.\pipe\admiral-0123456789abcde`,
		"an id in capitals":              `\\.\pipe\admiral-0123456789ABCDEF`,
		"a newline after the id":         "\\\\.\\pipe\\admiral-0123456789abcdef\n",
		"no name":                        "",
		"a broken escape":                `\\.\pipe\admiral-0123456789abcdef%zz`,
	} {
		t.Run(name, func(t *testing.T) {
			paneVars(t, map[string]string{"ADMIRAL_SESSION_HOST": "pipe:" + pipe, "ADMIRAL_PANE": "%3", "ADMIRAL_TMUX_SOCKET": "/admiral/tmux.sock"})

			ops, pane, err := OpenFromEnv(func(got string) (Ops, error) {
				t.Errorf("opened %q", got)
				return tmuxOps{}, nil
			})

			if !errors.Is(err, ErrLocator) || ops != nil || pane != "" {
				t.Fatalf("OpenFromEnv = ops %v, pane %q, %v; want neither and ErrLocator", ops, pane, err)
			}
			if strings.Contains(err.Error(), "admiral-0123456789abcde") {
				t.Errorf("the refusal %q repeats the value", err)
			}
		})
	}
}
