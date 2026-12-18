package sessionhost

import (
	"regexp"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	ChatModelOpt  = "chat-model"
	ChatEffortOpt = "chat-effort"
	ChatFleetOpt  = "chat-fleet"
	// ChatHarnessOpt is the harness the session was launched under: its pane is what a reset or flush would be typed into.
	ChatHarnessOpt = "chat-harness"
	// ChatBuildOpt is the Admiral build that started the session, whose binary its MCP server still runs.
	ChatBuildOpt = "chat-build"
	// ChatNonceOpt is minted when a chat session starts and ends with it; it is not a secret, it only
	// makes the session's actor token differ from every earlier session's.
	ChatNonceOpt = "chat-nonce"
	// ChatPromptOpt is a pane option the chat's UserPromptSubmit hook sets to the unix nanoseconds of each
	// prompt, so a message typed in the terminal moves it too.
	ChatPromptOpt = "chat-prompt"
)

// The host's shared format doesn't carry these: the chat service reads them from tmux itself.
const (
	// TranscriptOption is "<unix nanoseconds> <source> <transcript path>".
	TranscriptOption = Prefix + "transcript"
	// Set at start so a restarted Admiral can tell whether New chat can clear the
	// session or must restart it.
	ChatModelOption   = Prefix + ChatModelOpt
	ChatEffortOption  = Prefix + ChatEffortOpt
	ChatFleetOption   = Prefix + ChatFleetOpt
	ChatHarnessOption = Prefix + ChatHarnessOpt
	ChatBuildOption   = Prefix + ChatBuildOpt
)

// The reader checks again what the hook checked, since anything in the session can write the option.
func ValidTranscriptPath(p string) bool { return validTranscriptPath(p, hostWindows) }

// ValidCrewTranscriptPath refuses quote and shell characters so `admiral hook` can quote the path
// inside a nested tmux command, and bidi or separator characters that would hide what it says.
func ValidCrewTranscriptPath(p string) bool { return validCrewTranscriptPath(p, hostWindows) }

const hostWindows = runtime.GOOS == "windows"

// A drive letter only: reading a UNC path a pane wrote would sign in to whatever host it names.
var windowsDrive = regexp.MustCompile(`^[A-Za-z]:\\`)

// validTranscriptPath is ValidTranscriptPath under one path flavor.
func validTranscriptPath(p string, windows bool) bool {
	abs := strings.HasPrefix(p, "/")
	if windows {
		abs = windowsDrive.MatchString(p)
	}
	return abs && strings.HasSuffix(p, ".jsonl") && len(p) <= 4096 &&
		strings.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

// validCrewTranscriptPath is ValidCrewTranscriptPath under one path flavor.
func validCrewTranscriptPath(p string, windows bool) bool {
	refused := "'\"`$#;{}"
	if !windows {
		refused += `\`
	}
	return validTranscriptPath(p, windows) && utf8.ValidString(p) && !strings.ContainsAny(p, refused) &&
		strings.IndexFunc(p, func(r rune) bool {
			return unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x2028 || r == 0x2029
		}) < 0
}
