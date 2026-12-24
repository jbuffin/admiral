package cli

import "testing"

func TestAnArgumentForGitBashEscapesEveryBackslashAndQuote(t *testing.T) {
	for arg, want := range map[string]string{
		`printf '%s' 'a\\b'`: `"printf '%s' 'a\\\\b'"`,
		`C:\dir\`:            `"C:\\dir\\"`,
		`say "hi"`:           `"say \"hi\""`,
		`ls*`:                `"ls*"`,
		``:                   `""`,
	} {
		if got := msysArg(arg); got != want {
			t.Errorf("msysArg(%q) = %s, want %s", arg, got, want)
		}
	}
}
