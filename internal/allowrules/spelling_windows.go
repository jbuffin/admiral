package allowrules

import (
	"regexp"
	"slices"
	"strings"
)

var (
	shortName = regexp.MustCompile(`~[0-9]`)
	// A short name, perhaps after an option or a revision, as in --file=GIT~1.
	shortSegment = regexp.MustCompile(`^(.*[=:])?([^=:~.]{1,6})~[0-9]+(\.[^=:.]{0,3})?$`)
	indexStream  = regexp.MustCompile(`(?i):(\$I30)?:\$INDEX_ALLOCATION$`)
)

// respelled is whether a file rule's path has a part Windows opens under another name, which no mark would match:
// a short name, a stream, or a trailing dot or space.
func respelled(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		// ".", ".." and Go's "..." hide no name.
		if strings.Trim(seg, ".") == "" {
			continue
		}
		if strings.Contains(seg, ":") || shortName.MatchString(seg) || strings.TrimRight(seg, ". ") != seg {
			return true
		}
	}
	return false
}

// otherSpellings is a command word as Windows may open it, for the marks to judge. It is narrower than respelled,
// because a ":" or a "~1" is ordinary in a command: only a short name that could be a marked one is spelled out.
func otherSpellings(w string) []string {
	segs := strings.Split(strings.ReplaceAll(w, `\`, "/"), "/")
	for i, seg := range segs {
		segs[i] = openedName(seg)
	}
	out := []string{strings.Join(segs, "/")}
	for _, mark := range slices.Concat(secretMarks, wiringMarks) {
		long, changed := slices.Clone(segs), false
		for i, seg := range segs {
			m := shortSegment.FindStringSubmatch(seg)
			if m == nil {
				continue
			}
			for _, part := range strings.Split(mark, "/") {
				if strings.EqualFold(m[2], shortStem(part)) {
					long[i], changed = m[1]+part, true
				}
			}
		}
		if changed {
			out = append(out, strings.Join(long, "/"))
		}
	}
	return out
}

// openedName drops what Windows ignores at the end of a name: dots, spaces and a folder's stream suffix.
func openedName(seg string) string {
	for {
		s := indexStream.ReplaceAllString(seg, "")
		if strings.Trim(s, ". ") != "" {
			s = strings.TrimRight(s, ". ")
		}
		if s == seg {
			return s
		}
		seg = s
	}
}

// shortStem is what a short name keeps of a name: up to six characters, with no spaces or leading dot.
func shortStem(name string) string {
	stem, _, _ := strings.Cut(strings.TrimLeft(strings.ReplaceAll(name, " ", ""), "."), ".")
	return stem[:min(len(stem), 6)]
}
