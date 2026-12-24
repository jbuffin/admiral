package allowrules

import "testing"

func TestWindowsACodexCommandWithACurlyQuoteIsRefused(t *testing.T) {
	for _, command := range []string{
		"echo 'a’; Remove-Item x; echo ‘b'",
		"echo 'a‛; Remove-Item x; echo ‚b'",
		"echo \"a”; Remove-Item x; echo “b\"",
		"echo \"a„; Remove-Item x; echo „b\"",
	} {
		refusedFor(t, codex("a", "1", command), "curly quote")
	}
	if got, _ := Candidates([]Prompt{codex("a", "1", "echo 'a b'")}, nil, home); len(got) != 1 {
		t.Errorf("a command with straight quotes gave candidates %v", got)
	}
}
