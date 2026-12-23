package launcher

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestCopilotSandboxArgumentIsRefusedWithItsReason(t *testing.T) {
	t.Parallel()
	const reason = "Copilot's sandbox stops Admiral's hooks from reporting the ship"
	routine := func(args []string) error {
		return RoutineArgs(t.TempDir(), nil, config.Fleet{Name: "work"}, config.Harness{Name: "copilot"}, args)
	}
	crew := func(args []string) error { return RefuseHookArgs("copilot", args) }
	for name, refuse := range map[string]func([]string) error{"crew boat": crew, "routine": routine} {
		for _, arg := range []string{"--sandbox", "--sandbox=true"} {
			err := refuse([]string{arg})
			if err == nil || !strings.Contains(err.Error(), arg) || !strings.Contains(err.Error(), reason) {
				t.Errorf("a %s with %s = %v, want it refused naming the argument and %q", name, arg, err, reason)
			}
		}
	}
}
