package sessionhost

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// fakeTmux answers the Host's control connection, one scripted list-panes reply per read.
type fakeTmux struct {
	h        *Host
	names    []string
	panes    []func(row paneRow) []string // the last one repeats
	reads    int
	signaled []int // the pids the Host's reap was given
	sent     []string
}

// paneRow renders a ship's row as tmux would for the format the Host asked for.
type paneRow func(name, title string) string

func (f *fakeTmux) Write(p []byte) (int, error) {
	line := strings.TrimSuffix(string(p), "\n")
	f.sent = append(f.sent, line)
	if strings.HasPrefix(line, "list-sessions") {
		f.h.rep <- reply{lines: f.names}
		return len(p), nil
	}
	_, asked, _ := strings.Cut(line, "-F '")
	asked = strings.TrimSuffix(asked, "'")
	nonce, _, _ := strings.Cut(asked, sep)
	end := ""
	if _, marker, ok := strings.Cut(asked[strings.LastIndex(asked, sep)+1:], "#{l:"); ok {
		end = sep + strings.TrimSuffix(marker, "}")
	}
	row := func(name, title string) string {
		fields := make([]string, fixedFields+len(optionNames)+tailFields)
		fields[0] = name
		fields[fixedFields+slices.Index(optionNames, "name")] = name
		fields[fixedFields+slices.Index(optionNames, "title")] = title
		return nonce + sep + strings.Join(fields, sep) + end
	}
	f.h.rep <- reply{lines: f.panes[min(f.reads, len(f.panes)-1)](row)}
	f.reads++
	return len(p), nil
}

// cut is a row tmux stopped after n fields; the literal separator before the next one stays.
func cut(row string, n int) string {
	return strings.Join(strings.Split(row, sep)[:n+1], sep) + sep // +1 for the nonce
}

func whole(title string) func(paneRow) []string {
	return func(row paneRow) []string { return []string{row("ship", title)} }
}

func cutAfter(fields int) func(paneRow) []string {
	return func(row paneRow) []string { return []string{cut(row("ship", "new"), fields)} }
}

// knownShip is a Host that has read one ship titled "old", with the script for what comes next.
func knownShip(t *testing.T, panes ...func(paneRow) []string) (*Host, *fakeTmux, <-chan Event) {
	t.Helper()
	h := New("tmux", "unused")
	f := &fakeTmux{h: h, names: []string{"ship"}, panes: []func(paneRow) []string{whole("old")}}
	h.stdin, h.rep = f, make(chan reply, 1)
	h.reap = func(pid int) error {
		f.signaled = append(f.signaled, pid)
		return nil
	}
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.panes, f.reads = panes, 0
	events, cancel := h.Subscribe()
	t.Cleanup(cancel)
	return h, f, events
}

func titles(h *Host) map[string]string {
	got := map[string]string{}
	for _, s := range h.Sessions() {
		got[s.Name] = s.Options["title"]
	}
	return got
}

func removed(events <-chan Event) (names []string) {
	for {
		select {
		case e := <-events:
			if e.Kind == SessionRemoved {
				names = append(names, e.Session)
			}
		default:
			return names
		}
	}
}

func TestSyncPublishesTheNewOptionsAfterOneCutRead(t *testing.T) {
	t.Parallel()
	fields := fixedFields + len(optionNames) + tailFields
	for what, n := range map[string]int{"mid row": 20, "in the last field, every separator written": fields} {
		h, f, _ := knownShip(t, cutAfter(n), whole("new"))
		if err := h.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := titles(h)["ship"]; got != "new" || len(h.Unreadable()) != 0 || f.reads != 2 {
			t.Errorf("%s: title %q unreadable %v after %d reads, want new, none, 2", what, got, h.Unreadable(), f.reads)
		}
	}
}

func TestACutRowThatNamesNoKnownSessionRemovesNothing(t *testing.T) {
	t.Parallel()
	for what, row := range map[string]func(paneRow) []string{
		"no name":      cutAfter(0),
		"half a name":  func(row paneRow) []string { return []string{strings.TrimSuffix(cut(row("sh", ""), 1), sep)} },
		"unknown name": func(row paneRow) []string { return []string{cut(row("other", ""), 3)} },
	} {
		h, _, events := knownShip(t, row)
		if err := h.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got, gone := titles(h)["ship"], removed(events); got != "old" || len(gone) != 0 {
			t.Errorf("%s: title %q, removed %v; want old kept and nothing removed", what, got, gone)
		}
	}
}

func TestABrokenWholeRowIsUnreadableAndNotReadAgain(t *testing.T) {
	t.Parallel()
	h, f, _ := knownShip(t, func(row paneRow) []string { return []string{row("ship", "new"), row("ship", "pane's own")} })
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := titles(h)["ship"]; got != "old" || !slices.Equal(h.Unreadable(), []string{"ship"}) || f.reads != 1 {
		t.Errorf("title %q unreadable %v after %d reads, want old, [ship], 1", got, h.Unreadable(), f.reads)
	}
}

func TestEveryReadCutGivesUpAndKeepsWhatItKnew(t *testing.T) {
	t.Parallel()
	h, f, events := knownShip(t, cutAfter(20))
	if err := h.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := titles(h)["ship"]; got != "old" || !slices.Equal(h.Unreadable(), []string{"ship"}) || len(removed(events)) != 0 || f.reads != 3 {
		t.Errorf("title %q unreadable %v after %d reads, want old, [ship], 3 and no removal", got, h.Unreadable(), f.reads)
	}
}
