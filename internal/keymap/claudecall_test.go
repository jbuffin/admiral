package keymap_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/keymap"
)

// menuModel is Claude's AskUserQuestion menu as the recordings show it: a tab per question, option rows, an Other row
// that takes typed text (and, on a multi-select, ticks), a Submit row under a multi-select, and a review screen.
type menuModel struct {
	t         *testing.T
	qs        []keymap.CallQuestion
	tab       int
	cur       []int
	ticked    [][]bool
	other     []string
	answered  []bool
	review    bool
	submitted bool
}

func newMenu(t *testing.T, qs []keymap.CallQuestion) *menuModel {
	m := &menuModel{t: t, qs: qs, cur: make([]int, len(qs)), ticked: make([][]bool, len(qs)), other: make([]string, len(qs)), answered: make([]bool, len(qs))}
	for i, q := range qs {
		m.ticked[i] = make([]bool, len(q.Labels))
	}
	return m
}

func (m *menuModel) rows(i int) int {
	if m.qs[i].Multi {
		return len(m.qs[i].Labels) + 2
	}
	return len(m.qs[i].Labels) + 1
}

func (m *menuModel) answer(i int) string {
	var parts []string
	for j, on := range m.ticked[i] {
		if on {
			parts = append(parts, m.qs[i].Labels[j])
		}
	}
	if m.other[i] != "" {
		parts = append(parts, m.other[i])
	}
	return strings.Join(parts, ", ")
}

func (m *menuModel) next() {
	m.answered[m.tab] = true
	if m.tab < len(m.qs)-1 {
		m.tab++
	} else if len(m.qs) > 1 || m.qs[0].Multi {
		m.review = true
	} else {
		m.submitted = true
	}
}

func (m *menuModel) press(keys string) {
	for rest := keys; rest != ""; {
		if m.review {
			if rest[0] == '1' {
				m.submitted, m.review = true, false
			}
			rest = rest[1:]
			continue
		}
		i := m.tab
		n := len(m.qs[i].Labels)
		onOther := m.cur[i] == n
		switch {
		case strings.HasPrefix(rest, "\x1b[B"):
			m.cur[i] = (m.cur[i] + 1) % m.rows(i)
			rest = rest[3:]
			continue
		case rest[0] == '\r':
			switch {
			case m.qs[i].Multi && m.cur[i] == n+1:
				m.next()
			case m.qs[i].Multi && m.cur[i] < n:
				m.ticked[i][m.cur[i]] = !m.ticked[i][m.cur[i]]
			case !m.qs[i].Multi && onOther && m.other[i] != "":
				m.next()
			case !m.qs[i].Multi && !onOther:
				m.ticked[i][m.cur[i]] = true
				m.next()
			}
		case onOther:
			m.other[i] += rest[:1]
		case !m.qs[i].Multi && rest[0] >= '1' && int(rest[0]-'0') <= n+1:
			d := int(rest[0] - '0')
			if d == n+1 {
				m.cur[i] = n
			} else {
				m.ticked[i][d-1] = true
				m.next()
			}
		}
		rest = rest[1:]
	}
}

func (m *menuModel) screen() string {
	var b strings.Builder
	b.WriteString("❯ earlier prompt\n────────\n")
	if m.submitted {
		b.WriteString("⏺ User answered Claude's questions:\n")
		return b.String()
	}
	if m.review {
		var tabs []string
		for range m.qs {
			tabs = append(tabs, "☒ Q")
		}
		b.WriteString("←  " + strings.Join(tabs, "  ") + "  ✔ Submit  →\n\nReview your answers\n\n")
		for i, q := range m.qs {
			fmt.Fprintf(&b, " ● %s\n   → %s\n", q.Text, m.answer(i))
		}
		b.WriteString("\nReady to submit your answers?\n\n❯ 1. Submit answers\n  2. Cancel\n")
		return b.String()
	}
	if len(m.qs) == 1 && !m.qs[0].Multi {
		b.WriteString(" ☐ Q\n\n")
	} else {
		var tabs []string
		for i := range m.qs {
			mark := "☐"
			if m.answered[i] {
				mark = "☒"
			}
			tabs = append(tabs, mark+" Q")
		}
		b.WriteString("←  " + strings.Join(tabs, "  ") + "  ✔ Submit  →\n\n")
	}
	i := m.tab
	q := m.qs[i]
	b.WriteString(q.Text + "\n\n")
	cursor := func(row int) string {
		if m.cur[i] == row {
			return "❯"
		}
		return " "
	}
	for j, l := range q.Labels {
		switch {
		case q.Multi && m.ticked[i][j]:
			fmt.Fprintf(&b, "%s %d. [✔] %s\n         a description\n", cursor(j), j+1, l)
		case q.Multi:
			fmt.Fprintf(&b, "%s %d. [ ] %s\n         a description\n", cursor(j), j+1, l)
		case m.ticked[i][j]:
			fmt.Fprintf(&b, "%s %d. %s ✔\n     a description\n", cursor(j), j+1, l)
		default:
			fmt.Fprintf(&b, "%s %d. %s\n     a description\n", cursor(j), j+1, l)
		}
	}
	n := len(q.Labels)
	switch {
	case q.Multi && m.other[i] != "":
		fmt.Fprintf(&b, "%s %d. [✔] %s\n", cursor(n), n+1, m.other[i])
	case q.Multi:
		fmt.Fprintf(&b, "%s %d. [ ] Type something\n", cursor(n), n+1)
	case m.other[i] != "":
		fmt.Fprintf(&b, "%s %d. %s\n", cursor(n), n+1, m.other[i])
	default:
		fmt.Fprintf(&b, "%s %d. Type something.\n", cursor(n), n+1)
	}
	if q.Multi {
		row := "Next"
		if i == len(m.qs)-1 {
			row = "Submit"
		}
		fmt.Fprintf(&b, "%s    %s\n", cursor(n+1), row)
	}
	b.WriteString("────────\n  Chat about this\n\nEnter to select\n")
	return b.String()
}

func claudeMap(t *testing.T) keymap.Map {
	m, ok := keymap.For("claude")
	if !ok {
		t.Fatal("no key map for claude")
	}
	return m
}

// play drives a plan against the model the way the server does: every step must show its result before the next is sent.
func play(t *testing.T, qs []keymap.CallQuestion) *menuModel {
	t.Helper()
	plan, ok := claudeMap(t).Plan(qs)
	if !ok {
		t.Fatal("the key map has no plan for this call")
	}
	m := newMenu(t, qs)
	if !plan.Fresh(m.screen()) {
		t.Fatalf("a fresh menu is not seen as fresh:\n%s", m.screen())
	}
	for _, st := range plan.Steps {
		m.press(st.Keys)
		if !st.Done(m.screen()) {
			t.Fatalf("after %q the pane does not show %s:\n%s", st.Keys, st.Want, m.screen())
		}
	}
	if plan.Review != nil {
		if !plan.Review(m.screen()) {
			t.Fatalf("the review screen is not the intended answers:\n%s", m.screen())
		}
		m.press(plan.Submit.Keys)
		if !plan.Submit.Done(m.screen()) {
			t.Fatalf("the menu is still on review after Submit:\n%s", m.screen())
		}
	}
	return m
}

func labels(ls ...string) []string { return ls }

func TestClaudeCallPlanReplaysOnTheMenuModelAndEndsOnTheIntendedReview(t *testing.T) {
	colour := keymap.CallQuestion{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: []int{3}}
	toppings := keymap.CallQuestion{Text: "Which toppings?", Labels: labels("Cheese", "Ham", "Olives"), Multi: true, Choose: []int{1, 3}, Other: "Pine 2"}
	size := keymap.CallQuestion{Text: "What size?", Labels: labels("Small", "Large"), Other: "2 big slices, thanks"}
	how := keymap.CallQuestion{Text: "Pickup or courier?", Labels: labels("Pickup", "Courier"), Choose: []int{2}}
	m := play(t, []keymap.CallQuestion{colour, toppings, size, how})
	for i, want := range []string{"Blue", "Cheese, Olives, Pine 2", "2 big slices, thanks", "Courier"} {
		if got := m.answer(i); got != want {
			t.Errorf("answer %d = %q, want %q", i+1, got, want)
		}
	}
	if !m.submitted {
		t.Error("the call was not submitted")
	}
	if m := play(t, []keymap.CallQuestion{{Text: "Which toppings?", Labels: labels("Cheese", "Ham", "Olives"), Multi: true, Choose: []int{1, 3}}}); m.answer(0) != "Cheese, Olives" || !m.submitted {
		t.Errorf("a single multi-select ended on %q, submitted %v", m.answer(0), m.submitted)
	}
	if m := play(t, []keymap.CallQuestion{{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Other: "Purple"}}); m.answer(0) != "Purple" || !m.submitted {
		t.Errorf("a single Other ended on %q, submitted %v", m.answer(0), m.submitted)
	}
	if m := play(t, []keymap.CallQuestion{{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: []int{2}}}); m.answer(0) != "Green" || !m.submitted {
		t.Errorf("a single digit ended on %q, submitted %v", m.answer(0), m.submitted)
	}
}

func TestClaudeCallPlanRefusesWhatTheMenuHasNoKeysFor(t *testing.T) {
	q := func(mod func(*keymap.CallQuestion)) []keymap.CallQuestion {
		c := keymap.CallQuestion{Text: "Which?", Labels: labels("A", "B", "C")}
		mod(&c)
		return []keymap.CallQuestion{c}
	}
	for name, qs := range map[string][]keymap.CallQuestion{
		"no answer":              q(func(c *keymap.CallQuestion) { c.Multi = true }),
		"two for a single":       q(func(c *keymap.CallQuestion) { c.Choose = []int{1, 2} }),
		"options out of order":   q(func(c *keymap.CallQuestion) { c.Multi, c.Choose = true, []int{2, 1} }),
		"an option past the end": q(func(c *keymap.CallQuestion) { c.Multi, c.Choose = true, []int{4} }),
		"no question text":       q(func(c *keymap.CallQuestion) { c.Text, c.Choose = "", []int{1} }),
		"five questions":         make([]keymap.CallQuestion, 5),
	} {
		if _, ok := claudeMap(t).Plan(qs); ok {
			t.Errorf("%s gave a plan, want none", name)
		}
	}
	for _, h := range []string{"copilot", "codex"} {
		other, _ := keymap.For(h)
		if _, ok := other.Plan(q(func(c *keymap.CallQuestion) { c.Choose = []int{1} })); ok {
			t.Errorf("%s has a plan for a call, which no recording backs", h)
		}
	}
}

func TestClaudeCallPlanStopsWhenTheMenuIsNotFreshOrDoesNotFollow(t *testing.T) {
	qs := []keymap.CallQuestion{
		{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: []int{3}},
		{Text: "Which toppings?", Labels: labels("Cheese", "Ham", "Olives"), Multi: true, Choose: []int{1}},
	}
	plan, _ := claudeMap(t).Plan(qs)
	touched := newMenu(t, qs)
	touched.press("2")
	if plan.Fresh(touched.screen()) {
		t.Error("a menu already on its second question counts as fresh")
	}
	moved := newMenu(t, qs)
	moved.cur[0] = 1
	if plan.Fresh(moved.screen()) {
		t.Error("a menu with its cursor on row 2 counts as fresh")
	}
	lone := []keymap.CallQuestion{{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: []int{2}}}
	lonePlan, _ := claudeMap(t).Plan(lone)
	if last := lonePlan.Steps[len(lonePlan.Steps)-1]; last.Done(newMenu(t, lone).screen()) {
		t.Error("a lone single-choice menu still asking counts as answered: a lost key would report success")
	}
	wrong := newMenu(t, []keymap.CallQuestion{{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: []int{2}}, qs[1]})
	wrong.press("2\r")
	wrong.press("1")
	if plan.Review == nil || plan.Review(wrong.screen()) {
		t.Error("a review that lists other answers is accepted")
	}
}

// The plan's checks read the screens Claude Code drew in the recordings, not only the model's.
func TestClaudeCallPlanChecksReadTheRecordedScreens(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	colour := keymap.CallQuestion{Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: []int{3}}
	toppings := keymap.CallQuestion{Text: "Which toppings?", Labels: labels("Cheese", "Ham", "Olives"), Multi: true, Choose: []int{1, 3}, Other: "Pine"}
	plan, _ := claudeMap(t).Plan([]keymap.CallQuestion{colour, toppings})
	if !plan.Fresh(read("batch-q1-menu.txt")) {
		t.Error("the recorded fresh first menu is not seen as fresh")
	}
	if plan.Fresh(read("batch-q2-multi-menu.txt")) {
		t.Error("the recorded second tab is seen as fresh")
	}
	steps := plan.Steps
	if !steps[0].Done(read("batch-q2-multi-menu.txt")) {
		t.Error("the recorded second tab does not satisfy the step after answering the first")
	}
	if !steps[len(steps)-1].Done(read("batch-review-arrows.txt")) {
		t.Error("the recorded review screen does not satisfy the last step")
	}
	if !plan.Review(read("batch-review-arrows.txt")) {
		t.Error("the recorded review of Blue and Cheese, Olives, Pine is not accepted")
	}
	if plan.Review(read("batch-review.txt")) {
		t.Error("the recorded review of Green and Cheese is accepted for Blue and Cheese, Olives, Pine")
	}
	if !plan.Submit.Done(read("after-batch-submit.txt")) {
		t.Error("the pane after Submit still reads as the review screen")
	}
}

// Recorded on Claude Code 2.1.323 in a 72-column pane: a question that wraps, and its line on the review, carry a │ gutter.
func TestClaudeCallPlanReadsQuestionsThatWrap(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	plan, ok := claudeMap(t).Plan([]keymap.CallQuestion{
		{Text: "The issue lists four candidate approaches for rendering harness notices in the ship chat; which one should the first slice of this work take on before the others?", Labels: labels("Server-side parse", "Client-side parse", "Both"), Choose: []int{3}},
		{Text: "Where should the test for this behaviour live, given the layer table in the testing guide?", Labels: labels("Go unit", "Playwright"), Choose: []int{1}},
		{Text: "Which docs need an update alongside the change?", Labels: labels("codebase.md", "api.md", "README"), Multi: true, Choose: []int{1, 3}},
	})
	if !ok {
		t.Fatal("no plan")
	}
	if !plan.Fresh(read("wrapped-gutter-q1.txt")) {
		t.Error("the recorded first menu, its question wrapped, is not seen as fresh")
	}
	if !plan.Steps[0].Done(read("wrapped-gutter-q2.txt")) {
		t.Error("the recorded second tab, its question wrapped, does not satisfy the step after answering the first")
	}
	if !plan.Review(read("wrapped-gutter-review.txt")) {
		t.Error("the recorded review of wrapped questions is not accepted")
	}
}

// Two runs recorded on Claude Code 2.1.322, answered by the server's plan: a lone single-choice question answered with Other
// ends with no review screen, and Other text that starts with a digit and holds a space reaches Claude whole on both kinds.
func TestClaudeCallPlanOnRecordedOtherAnswersWithADigitAndASpace(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	single, _ := claudeMap(t).Plan([]keymap.CallQuestion{{Text: "Which size would you like?", Labels: labels("Small", "Large"), Other: "2 big slices"}})
	if !single.Fresh(read("rec-single-other-menu.txt")) || single.Review != nil {
		t.Error("the recorded lone single-choice menu is not fresh, or the plan expects a review screen it does not get")
	}
	if !strings.Contains(read("rec-single-other-after.txt"), "→ 2 big slices") {
		t.Error("the recorded run does not show Claude receiving the whole Other text")
	}
	multi, _ := claudeMap(t).Plan([]keymap.CallQuestion{{Text: "Which extras would you like?", Labels: labels("Cheese", "Olives"), Multi: true, Choose: []int{1}, Other: "2 big slices"}})
	if !multi.Fresh(read("rec-multi-other-menu.txt")) || multi.Review == nil {
		t.Error("the recorded lone multi-select menu is not fresh, or the plan expects no review screen, which a multi-select shows")
	}
	if !strings.Contains(read("rec-multi-other-after.txt"), "→ Cheese, 2 big slices") {
		t.Error("the recorded run does not show Claude receiving Cheese and the whole Other text")
	}
}

// Recorded on Claude Code 2.1.322: the menu draws question and label Markdown as typed, wraps a long Other text rather than
// cutting it, and keeps every tab's box on a 20-column pane, so the plan's checks hold on all three.
func TestClaudeCallPlanOnRecordedMarkdownLongOtherAndNarrowMenus(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	other := "-1 is fine,"
	for i := 1; i < 60; i++ {
		other += fmt.Sprintf(" word%d", i)
	}
	other += " end"
	size := keymap.CallQuestion{Text: "Which **size** fits `main.go`?", Labels: labels("**Small**", "Large [docs](https://example.com)"), Other: other}
	extras := keymap.CallQuestion{Text: "Pick _extras_ please", Labels: labels("Cheese", "`Ham`"), Multi: true, Choose: []int{2}}
	plan, _ := claudeMap(t).Plan([]keymap.CallQuestion{size, extras})
	if !plan.Fresh(read("rec-md-menu.txt")) {
		t.Error("the recorded menu with Markdown in its question and labels is not seen as fresh")
	}
	if typed := plan.Steps[1]; !typed.Done(read("rec-md-long-other-typed.txt")) {
		t.Errorf("the recorded long Other text does not satisfy the step that types it (%s)", typed.Want)
	}
	if !plan.Review(read("rec-md-review.txt")) {
		t.Error("the recorded review of the Markdown call with a long Other text is not accepted")
	}
	four := make([]keymap.CallQuestion, 4)
	for i, q := range []string{"Q one?", "Q two?", "Q three?", "Q four?"} {
		four[i] = keymap.CallQuestion{Text: q, Labels: labels("Alpha", "Beta"), Choose: []int{1}}
	}
	if plan, _ := claudeMap(t).Plan(four); !plan.Fresh(read("rec-four-tabs-20-cols.txt")) {
		t.Error("the recorded four-question menu on a 20-column pane is not seen as fresh")
	}
}

// Recorded on Claude Code 2.1.340 (VERSION-2.1.340): the tab bar has no ← or ☐, Other is "Type something else", and the review lists "Question:  answer" under no heading.
func TestClaudeCallPlanChecksReadTheRecordedScreensOf2_1_340(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", "v2.1.340-"+name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	colour := keymap.CallQuestion{Header: "Colour", Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Other: "purple please"}
	toppings := keymap.CallQuestion{Header: "Toppings", Text: "Which toppings?", Labels: labels("Cheese", "Ham", "Olives"), Multi: true, Choose: []int{1}, Other: "extra jalapenos"}
	plan, ok := claudeMap(t).Plan([]keymap.CallQuestion{colour, toppings})
	if !ok {
		t.Fatal("no plan")
	}
	// Steps: 0-2 answer Colour with Other, 3 ticks Cheese, 4-5 reach and type Other, 6 moves to Next, 7 leaves the tab.
	if len(plan.Steps) != 8 {
		t.Fatalf("the plan has %d steps, want 8", len(plan.Steps))
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"the first menu is fresh", plan.Fresh(read("batch-q1-menu"))},
		{"the cursor reaches the Other row", plan.Steps[0].Done(read("batch-q1-other-entry"))},
		{"the Other text shows", plan.Steps[1].Done(read("batch-q1-other-typed"))},
		{"Enter on Other moves to the second tab", plan.Steps[2].Done(read("batch-q2-multi-menu"))},
		{"Enter ticks Cheese", plan.Steps[3].Done(read("batch-q2-after-toggle"))},
		{"the cursor reaches the multi-select's Other row", plan.Steps[4].Done(read("batch-q2-other-typed"))},
		{"the multi-select's Other text shows", plan.Steps[5].Done(read("batch-q2-other-typed"))},
		{"the cursor reaches Next", plan.Steps[6].Done(read("batch-q2-cursor-on-next"))},
		{"Next moves to the review", plan.Steps[7].Done(read("batch-review"))},
		{"the review holds the intended answers", plan.Review(read("batch-review"))},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("recorded 2.1.340 screen: %s: check fails", c.name)
		}
	}
	for _, name := range []string{"batch-q2-multi-menu", "batch-q1-other-entry", "batch-q2-after-toggle"} {
		if plan.Fresh(read(name)) {
			t.Errorf("the recorded %s screen is seen as a fresh first menu", name)
		}
	}
	review := func(qs ...keymap.CallQuestion) bool {
		p, ok := claudeMap(t).Plan(qs)
		if !ok {
			t.Fatal("no plan")
		}
		return p.Review(read("batch-review"))
	}
	colourWith := func(c keymap.CallQuestion) keymap.CallQuestion {
		c.Header, c.Text, c.Labels = "Colour", "Which colour?", labels("Red", "Green", "Blue")
		return c
	}
	toppingsWith := toppings
	for name, qs := range map[string][]keymap.CallQuestion{
		"purple please for green":      {colourWith(keymap.CallQuestion{Other: "green"}), toppings},
		"purple please for purple":     {colourWith(keymap.CallQuestion{Other: "purple"}), toppings},
		"Cheese, jalapenos for Cheese": {colour, func() keymap.CallQuestion { t := toppingsWith; t.Other = ""; return t }()},
		"an option for the Other":      {colourWith(keymap.CallQuestion{Choose: []int{1}}), toppings},
		"a question missing":           {toppings},
		"another header":               {func() keymap.CallQuestion { c := colour; c.Header = "Shade"; return c }(), toppings},
		"no header to check":           {func() keymap.CallQuestion { c := colour; c.Header = ""; return c }(), toppings},
	} {
		if review(qs...) {
			t.Errorf("the recorded review of purple please and Cheese, extra jalapenos is accepted for %s", name)
		}
	}
	listed := func(extra string) string {
		return strings.Replace(read("batch-review"), "  Toppings:  Cheese, extra jalapenos", "  Toppings:  Cheese, extra jalapenos"+extra, 1)
	}
	if !plan.Review(listed("")) {
		t.Error("the review is not accepted for the intended answers")
	}
	if plan.Review(listed(", Ham")) {
		t.Error("a review that lists a stray tick after the answers is accepted")
	}
	if plan.Review(strings.Replace(read("batch-review"), "  Colour:", "  Extra:     something\n  Colour:", 1)) {
		t.Error("a review that lists an extra line is accepted")
	}
	if plan.Submit.Done(read("batch-review")) {
		t.Error("the review screen satisfies Submit before it was sent")
	}
	three, _ := claudeMap(t).Plan([]keymap.CallQuestion{colour, toppings, {Header: "Size", Text: "Which size?", Labels: labels("Small", "Large"), Other: "medium"}})
	if three.Fresh(read("batch-q1-menu")) {
		t.Error("a three-question plan is fresh on the two-question menu")
	}
	lone, _ := claudeMap(t).Plan([]keymap.CallQuestion{{Header: "Size", Text: "Which colour?", Labels: labels("Red"), Other: "x"}, toppings})
	if lone.Fresh(read("batch-q1-menu")) {
		t.Error("a plan whose headers are not on the tab line is fresh")
	}
	if !plan.Submit.Done(read("after-batch-submit")) {
		t.Error("the pane after Submit does not satisfy Submit")
	}
}

// Recorded on Claude Code 2.1.340: a multi-select Other holding a double quote is drawn quote-wrapped with backslash and quote escaped; one with only a backslash, and a single-choice Other, are drawn raw.
func TestClaudeCallPlanReadsHowClaude2_1_340DrawsAnOtherAnswerOnTheReview(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", "v2.1.340-batch-review-"+name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	colour := func(other string) keymap.CallQuestion {
		return keymap.CallQuestion{Header: "Colour", Text: "Which colour?", Labels: labels("Red", "Green", "Blue"), Choose: nil, Other: other}
	}
	toppings := func(other string) keymap.CallQuestion {
		return keymap.CallQuestion{Header: "Toppings", Text: "Which toppings?", Labels: labels("Cheese", "Ham", "Olives"), Multi: true, Other: other}
	}
	red := func() keymap.CallQuestion { c := colour(""); c.Choose = []int{1}; return c }()
	accepts := func(screen string, qs ...keymap.CallQuestion) bool {
		p, ok := claudeMap(t).Plan(qs)
		if !ok {
			t.Fatal("no plan")
		}
		return p.Review(screen)
	}
	const quoted = `Honestly, "all of the above" - truly`
	const both = `back\slash and "quoted" text`
	for name, c := range map[string]struct {
		screen string
		qs     []keymap.CallQuestion
	}{
		"a multi-select Other with quotes":              {"multi-quote", []keymap.CallQuestion{red, toppings(quoted)}},
		"a multi-select Other with a quote and a slash": {"multi-quote-backslash", []keymap.CallQuestion{red, toppings(both)}},
		"a multi-select Other with a comma":             {"multi-comma", []keymap.CallQuestion{red, toppings("onions, peppers")}},
		"a raw backslash and a single-choice quote":     {"multi-backslash-single-quote", []keymap.CallQuestion{colour(`say "hi" now`), toppings(`back\slash here`)}},
	} {
		if !accepts(read(c.screen), c.qs...) {
			t.Errorf("the review of %s is not accepted for the intended answers", name)
		}
	}
	rawScreen := strings.Replace(read("multi-quote"), `"Honestly, \"all of the above\" - truly"`, quoted, 1)
	for name, c := range map[string]struct {
		screen string
		qs     []keymap.CallQuestion
	}{
		"the raw text where Claude drew the escaped form": {rawScreen, []keymap.CallQuestion{red, toppings(quoted)}},
		"the raw comma text where Claude drew it wrapped": {strings.Replace(read("multi-comma"), `"onions, peppers"`, "onions, peppers", 1), []keymap.CallQuestion{red, toppings("onions, peppers")}},
		"a near-miss answer":                              {read("multi-quote"), []keymap.CallQuestion{red, toppings(`Honestly, "all of the above" - truly!`)}},
		"a doubled backslash that Claude drew once":       {read("multi-quote-backslash"), []keymap.CallQuestion{red, toppings(`back\\slash and "quoted" text`)}},
		"an escaped single-choice Other":                  {read("multi-backslash-single-quote"), []keymap.CallQuestion{colour(`say \"hi\" now`), toppings(`back\slash here`)}},
		"an escaped backslash-only Other":                 {read("multi-backslash-single-quote"), []keymap.CallQuestion{colour(`say "hi" now`), toppings(`back\\slash here`)}},
	} {
		if accepts(c.screen, c.qs...) {
			t.Errorf("the review is accepted for %s", name)
		}
	}
}

// Recorded on Claude Code 2.1.340: a lone single-choice question answered with Other has no review and the menu closes.
func TestClaudeCallPlanChecksReadTheRecordedLoneQuestionOf2_1_340(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "claude", "v2.1.340-"+name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	plan, ok := claudeMap(t).Plan([]keymap.CallQuestion{{Header: "Size", Text: "Which size?", Labels: labels("Small", "Large"), Other: "medium"}})
	if !ok {
		t.Fatal("no plan")
	}
	if !plan.Fresh(read("single-menu")) {
		t.Error("the recorded lone menu is not seen as fresh")
	}
	two, _ := claudeMap(t).Plan([]keymap.CallQuestion{{Header: "Size", Text: "Which size?", Labels: labels("Small", "Large"), Other: "medium"}, {Header: "Colour", Text: "Which colour?", Labels: labels("Red"), Other: "x"}})
	if two.Fresh(read("single-menu")) {
		t.Error("a two-question plan is fresh on the recorded lone menu")
	}
	if !plan.Steps[len(plan.Steps)-1].Done(read("single-after-submit")) {
		t.Error("the pane after the answer does not satisfy the last step")
	}
	if plan.Steps[len(plan.Steps)-1].Done(read("single-other-typed")) {
		t.Error("the menu still open with the text typed satisfies the last step")
	}
}
