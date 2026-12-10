package crew

import "strings"

// NoteFact is the text after a note line's "(<run>): ".
func NoteFact(line string) string {
	_, fact, _ := strings.Cut(line, "): ")
	return fact
}

// NormalizeFact is fact without the differences in case, spacing and trailing punctuation, so that two wordings of one note compare equal.
func NormalizeFact(fact string) string {
	return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(fact), " ")), " .!?…,;:")
}
