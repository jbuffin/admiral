package conversation

import (
	"regexp"
	"slices"
)

// The PR URL's owner and repository exclude the characters that wrap a URL in prose or a log.
var prURLInText = regexp.MustCompile(`https://[^/\s"'<>()\[\]\\]+/[^/\s"'<>()\[\]\\]+/[^/\s"'<>()\[\]\\]+/pull/[0-9]+`)

// PRURLsInText returns the pull request URLs in text, in order of first appearance.
func PRURLsInText(text string) []string {
	var out []string
	for _, u := range prURLInText.FindAllString(text, -1) {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

var itemURLInText = regexp.MustCompile(`https://[^/\s"'<>()\[\]\\]+/[^/\s"'<>()\[\]\\]+/[^/\s"'<>()\[\]\\]+/(?:pull|issues)/[0-9]+`)

// ItemURLsInText returns the pull request and issue URLs in text, in order of first appearance.
func ItemURLsInText(text string) []string {
	var out []string
	for _, u := range itemURLInText.FindAllString(text, -1) {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// FirstPRURL is the first pull request URL in text, or "". It stops at the first match, so a long text costs one scan.
func FirstPRURL(text string) string { return prURLInText.FindString(text) }

// PRCandidates returns the pull request URLs printed in the tool results of items, in order of first appearance.
func PRCandidates(items []Item) []string {
	var out []string
	seen := map[string]bool{}
	for _, it := range items {
		if it.Tool == nil {
			continue
		}
		for _, u := range prURLInText.FindAllString(it.Tool.Output, -1) {
			if !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}
	return out
}
