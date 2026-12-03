package moor

// Conflicts is the merge problems of those prs that have a conflict, in the order of prs.
func Conflicts(prs []string, answers map[string]Status) []PRProblems { return nil }

// ResolvePrompt is the text typed into a live ship; it holds no text from GitHub but PR URLs and a base branch name.
func ResolvePrompt(prs []string, conflicts []PRProblems) string { return "" }

// ResolveFirst reports whether a ship already prompted this many times is prompted again instead of moored.
func ResolveFirst(prompted int, conflicts []PRProblems) bool { return false }
