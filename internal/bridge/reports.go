package bridge

import "regexp"

// reportsOnly matches input made of nothing but what a terminal sends by itself or for a pointer:
// the shapes xterm.js emits. Anything else, a report cut short included, is a key.
var reportsOnly = regexp.MustCompile(`^(?:` +
	// SGR mouse, in cells or pixels.
	`\x1b\[<\d+;\d+;\d+[Mm]|` +
	// The older mouse form: three characters, not bytes, since input arrives as JSON text.
	`\x1b\[M[\x20-\x{ff}]{3}|` +
	// Focus.
	`\x1b\[[IO]|` +
	// Cursor position. Row 1 with column 2 to 16 is F3 with a modifier, so it is a key.
	`\x1b\[\?\d+;\d+R|` +
	`\x1b\[(?:(?:1\d+|[2-9]\d*);\d+|1;(?:1|1[7-9]|[2-9]\d|\d{3,}))R|` +
	// Device attributes, device status, mode and window reports.
	`\x1b\[[?>][\d;]*c|` +
	`\x1b\[0n|` +
	`\x1b\[\??\d+;\d+\$y|` +
	`\x1b\[[468];\d+;\d+t|` +
	// Color and status string replies.
	`\x1b\](?:1[012]|4;\d+);rgb:[0-9a-f]+/[0-9a-f]+/[0-9a-f]+\x1b\\|` +
	`\x1bP(?:0\$r|1\$r(?:0m|[01]"q|61;1"p|\d+;\d+r|[1-6] q))\x1b\\` +
	`)+$`).MatchString
