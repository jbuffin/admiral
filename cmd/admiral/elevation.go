package main

import (
	"strings"

	"github.com/jbuffin/admiral/internal/elevation"
)

// isElevated is replaced only by the gate's tests; nothing a user can set turns the check off.
var isElevated = elevation.Current

// refusalCode is 2 for a hook that runs before a tool, which blocks the call. Any other hook
// gets 1: exit 2 from Stop would keep Claude Code going, and from PreCompact block compaction.
func refusalCode(args []string) int {
	if len(args) > 0 && args[0] == "guard" || len(args) > 1 && args[0] == "hook" && strings.EqualFold(args[1], "PreToolUse") {
		return 2
	}
	return 1
}
