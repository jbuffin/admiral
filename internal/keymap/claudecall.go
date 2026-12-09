package keymap

import (
	"regexp"
	"strconv"
	"strings"
)

// Step is keys for the menu and what the pane must show once it has taken them.
type Step struct {
	Keys string
	Done func(screen string) bool
	Want string
}

// Plan answers a call one step at a time: Fresh says the menu is untouched, each step's Done says the pane followed, and
// Review says the review screen holds exactly the intended answers before Submit is sent. Without Review the last step submits.
type Plan struct {
	Fresh  func(screen string) bool
	Steps  []Step
	Review func(screen string) bool
	Submit Step
}

const down = "\x1b[B"

// claudePlan steps through Claude's question tabs, each step waiting for the pane because keys sent faster than a tab redraws are lost.
// A multi-select moves with arrows (digits toggle but never move the cursor); a call that is not one single-choice question ends on a review screen.
func claudePlan(qs []CallQuestion) (Plan, bool) {
	if len(qs) < 1 || len(qs) > 4 {
		return Plan{}, false
	}
	review := len(qs) > 1 || qs[0].Multi
	var p Plan
	p.Fresh = fresh(qs)
	for i, q := range qs {
		n := len(q.Labels)
		if n < 1 || n > 8 || strings.TrimSpace(q.Text) == "" {
			return Plan{}, false
		}
		// What the pane shows after this question is answered: a lone single-choice question has no next screen, so its menu closes.
		after := closed(q)
		if i < len(qs)-1 {
			after = onQuestion(qs[i+1], i+1)
		} else if review {
			after = onReview
		}
		if !q.Multi {
			switch {
			case len(q.Choose) == 1 && q.Other == "" && q.Choose[0] >= 1 && q.Choose[0] <= n:
				p.Steps = append(p.Steps, Step{Keys: strconv.Itoa(q.Choose[0]), Done: after, Want: "the next screen"})
			case len(q.Choose) == 0 && q.Other != "":
				p.Steps = append(p.Steps,
					Step{Keys: strconv.Itoa(n + 1), Done: cursorOn(n + 1), Want: "the cursor on the Other row"},
					Step{Keys: q.Other, Done: shows(q.Other), Want: "the Other text"},
					Step{Keys: "\r", Done: after, Want: "the next screen"})
			default:
				return Plan{}, false
			}
			continue
		}
		if len(q.Choose) == 0 && q.Other == "" {
			return Plan{}, false
		}
		row, prev := 1, 0
		for _, c := range q.Choose {
			if c <= prev || c > n {
				return Plan{}, false
			}
			prev = c
			if c > row {
				p.Steps = append(p.Steps, Step{Keys: strings.Repeat(down, c-row), Done: cursorOn(c), Want: "the cursor on option " + strconv.Itoa(c)})
			}
			p.Steps = append(p.Steps, Step{Keys: "\r", Done: ticked(c), Want: "option " + strconv.Itoa(c) + " ticked"})
			row = c
		}
		if q.Other != "" {
			p.Steps = append(p.Steps,
				Step{Keys: strings.Repeat(down, n+1-row), Done: cursorOn(n + 1), Want: "the cursor on the Other row"},
				Step{Keys: q.Other, Done: shows(q.Other), Want: "the Other text"})
			row = n + 1
		}
		p.Steps = append(p.Steps,
			Step{Keys: strings.Repeat(down, n+2-row), Done: onSubmitRow, Want: "the cursor on the row that moves on"},
			Step{Keys: "\r", Done: after, Want: "the next screen"})
	}
	if review {
		p.Review = reviewShows(qs)
		p.Submit = Step{Keys: "1", Done: func(s string) bool { return !onReview(s) }, Want: "the answers submitted"}
	}
	return p, true
}

// closed is true once the pane no longer draws q's menu: its text over a numbered Other row.
func closed(q CallQuestion) func(string) bool {
	other := cursorOrNot(len(q.Labels) + 1)
	return func(screen string) bool {
		_, rest, ok := menu(screen)
		return !ok || !strings.Contains(compact(rest), compact(q.Text)) || !other.MatchString(rest)
	}
}

var (
	// Rows are indented two spaces from 2.1.340 on and flush left before.
	cursorRow   = func(n int) *regexp.Regexp { return regexp.MustCompile(`(?m)^ *❯ +` + strconv.Itoa(n) + `\. `) }
	cursorOrNot = func(n int) *regexp.Regexp { return regexp.MustCompile(`(?m)^[❯ ]+` + strconv.Itoa(n) + `\. `) }
	// Claude labels the row under a multi-select Next on every tab but the last, where it said Submit before 2.1.340.
	submitRow = regexp.MustCompile(`(?m)^ *❯ +(Next|Submit)\s*$`)
	// Claude 2.1.340 draws the tab bar as "Ask  Colour ✔  Toppings  Submit", or "Ask · Size" for a lone question.
	newTabs = regexp.MustCompile(`^ {2}Ask(  | · )\S`)
	// The 2.1.340 review has no heading: its menu is Submit answers over Cancel.
	submitAnswersRow = regexp.MustCompile(`(?m)^ *(❯ +)?1\. Submit answers\s*$`)
)

// compact drops spacing and the │ gutter Claude draws down a question that wraps, so text matches however the pane wrapped it.
func compact(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "│", " ")), "")
}

// tabInfo is what the tab line says: the drawing, how many tabs are answered and, on 2.1.340, each question's header.
type tabInfo struct {
	old      bool
	answered int
	asked    int // 2.1.322 only: the unanswered tabs
	headers  []string
}

var spaces2 = regexp.MustCompile(`\s{2,}`)

func parseTabs(line string) tabInfo {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "Ask") {
		return tabInfo{old: true, answered: strings.Count(t, "☒"), asked: strings.Count(t, "☐")}
	}
	// "Ask · Size" is a lone single-choice question; otherwise the headers sit between Ask and the Submit tab, a ✔ after each answered one.
	rest := strings.TrimPrefix(t, "Ask")
	var parts []string
	if strings.HasPrefix(rest, " · ") {
		parts = []string{strings.TrimPrefix(rest, " · ")}
	} else {
		parts = spaces2.Split(strings.TrimSpace(rest), -1)
		if n := len(parts); n > 0 && parts[n-1] == "Submit" {
			parts = parts[:n-1]
		}
	}
	info := tabInfo{}
	for _, h := range parts {
		if strings.HasSuffix(h, "✔") {
			info.answered++
			h = strings.TrimSpace(strings.TrimSuffix(h, "✔"))
		}
		info.headers = append(info.headers, h)
	}
	return info
}

// menu is the part of the screen from the tab line down, which is where Claude draws the question; ok is false when no menu is shown.
func menu(screen string) (tabs tabInfo, rest string, ok bool) {
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "←") || strings.HasPrefix(t, "☐") || strings.HasPrefix(t, "☒") || newTabs.MatchString(lines[i]) {
			return parseTabs(lines[i]), strings.Join(lines[i+1:], "\n"), true
		}
	}
	return tabInfo{}, "", false
}

// tabsMatch is true when the tab line is for these questions: 2.1.322 counts them, 2.1.340 lists their headers. An empty header can't be checked, so it never matches.
func tabsMatch(t tabInfo, qs []CallQuestion) bool {
	if t.old {
		return t.asked == len(qs)
	}
	if len(t.headers) != len(qs) {
		return false
	}
	for i, q := range qs {
		if q.Header == "" || compact(t.headers[i]) != compact(q.Header) {
			return false
		}
	}
	return true
}

func fresh(qs []CallQuestion) func(string) bool {
	return func(screen string) bool {
		tabs, rest, ok := menu(screen)
		return ok && tabs.answered == 0 && tabsMatch(tabs, qs) &&
			strings.Contains(compact(rest), compact(qs[0].Text)) && cursorRow(1).MatchString(rest) && !strings.Contains(rest, "✔")
	}
}

// onQuestion is the menu of question i with the questions before it answered and its own cursor on row 1.
func onQuestion(q CallQuestion, i int) func(string) bool {
	return func(screen string) bool {
		tabs, rest, ok := menu(screen)
		return ok && tabs.answered == i && strings.Contains(compact(rest), compact(q.Text)) && cursorRow(1).MatchString(rest)
	}
}

func cursorOn(n int) func(string) bool {
	return func(screen string) bool { _, rest, ok := menu(screen); return ok && cursorRow(n).MatchString(rest) }
}

func ticked(n int) func(string) bool {
	re := regexp.MustCompile(`(?m)^[❯ ]+` + strconv.Itoa(n) + `\. \[✔\]`)
	return func(screen string) bool { _, rest, ok := menu(screen); return ok && re.MatchString(rest) }
}

func shows(text string) func(string) bool {
	return func(screen string) bool {
		_, rest, ok := menu(screen)
		return ok && strings.Contains(compact(rest), compact(text))
	}
}

func onSubmitRow(screen string) bool {
	_, rest, ok := menu(screen)
	return ok && submitRow.MatchString(rest)
}

func onReview(screen string) bool {
	if strings.Contains(compact(screen), "Reviewyouranswers") {
		return true
	}
	_, rest, ok := menu(screen)
	return ok && submitAnswersRow.MatchString(rest)
}

// reviewBlock is what 2.1.340 lists on its review: one "Header:  answer" line per question, down to the Submit answers row.
func reviewBlock(screen string) (string, bool) {
	tabs, rest, ok := menu(screen)
	if !ok || tabs.old {
		return "", false
	}
	loc := submitAnswersRow.FindStringIndex(rest)
	if loc == nil {
		return "", false
	}
	return compact(rest[:loc[0]]), true
}

// reviewShows is true when the review screen lists every question with exactly the intended answer, in order.
func reviewShows(qs []CallQuestion) func(string) bool {
	var want strings.Builder
	var re strings.Builder
	re.WriteString("^")
	for _, q := range qs {
		var parts, drawn []string
		for _, c := range q.Choose {
			parts = append(parts, q.Labels[c-1])
			drawn = append(drawn, q.Labels[c-1])
		}
		if q.Other != "" {
			parts = append(parts, q.Other)
			drawn = append(drawn, drawnOther(q))
		}
		want.WriteString("●" + compact(q.Text) + "→" + compact(strings.Join(parts, ", ")))
		re.WriteString(regexp.QuoteMeta(compact(q.Header) + ":" + compact(strings.Join(drawn, ", "))))
	}
	re.WriteString("$")
	// 2.1.340 lists "Header:  answer" per question: the block must be exactly those, in order. An empty header can't be checked, so it never matches.
	listed := regexp.MustCompile(re.String())
	return func(screen string) bool {
		if block, ok := reviewBlock(screen); ok {
			return noEmptyHeader(qs) && listed.MatchString(block)
		}
		return onReview(screen) && strings.Contains(compact(screen), want.String())
	}
}

// drawnOther is the Other text as 2.1.340's review draws it: a multi-select answer holding a double quote or a comma is quote-wrapped with backslash and quote escaped, anything else is raw.
func drawnOther(q CallQuestion) string {
	if !q.Multi || !strings.ContainsAny(q.Other, `",`) {
		return q.Other
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(q.Other) + `"`
}

func noEmptyHeader(qs []CallQuestion) bool {
	for _, q := range qs {
		if q.Header == "" {
			return false
		}
	}
	return true
}
