package cli

import "os"

// No console is detected here, so nothing prompts.
func isTerminal(*os.File) bool { return false }
