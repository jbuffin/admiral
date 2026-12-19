package sessionhost

import "testing"

// tmuxWord reads a word the way every tmux does for the escapes quoteArg relies on: inside double
// quotes only \\ and \" are escapes, so a \$ is not one on tmux 3.4, which keeps the backslash; a
// single-quoted piece is literal.
func tmuxWord(t *testing.T, w string) string {
	t.Helper()
	var out []byte
	for i := 0; i < len(w); i++ {
		switch w[i] {
		case '"':
			for i++; w[i] != '"'; i++ {
				if w[i] == '\\' && (w[i+1] == '\\' || w[i+1] == '"') {
					i++
				}
				if w[i] == '$' {
					t.Fatalf("%q has a bare $ inside double quotes, which tmux expands", w)
				}
				out = append(out, w[i])
			}
		case '\'':
			for i++; w[i] != '\''; i++ {
				out = append(out, w[i])
			}
		default:
			t.Fatalf("%q has an unquoted byte %q", w, w[i])
		}
	}
	return string(out)
}

func TestQuoteArgSurvivesATmuxThatKeepsTheBackslashBeforeADollar(t *testing.T) {
	for _, s := range []string{"$review it", "a$b", "$$", `\$x`, `say "hi" $HOME`, "plain"} {
		if got := tmuxWord(t, quoteArg(s)); got != s {
			t.Errorf("quoteArg(%q) = %q reads back as %q", s, quoteArg(s), got)
		}
	}
}
