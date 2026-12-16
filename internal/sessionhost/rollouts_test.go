package sessionhost

import (
	"slices"
	"strconv"
	"testing"
)

func TestAppendRolloutKeepsTheNewestAndSkipsRepeatsAndBadPaths(t *testing.T) {
	got := AppendRollout("", "/h/a.jsonl")
	got = AppendRollout(got, "/h/b.jsonl")
	if again := AppendRollout(got, "/h/a.jsonl"); again != got {
		t.Errorf("a repeat gave %q, want the list as it was", again)
	}
	for _, bad := range []string{"rel.jsonl", "/h/q'.jsonl", "/h/x.txt"} {
		if AppendRollout(got, bad) != got {
			t.Errorf("%q was added", bad)
		}
	}
	list := ""
	for i := 0; i < MaxRollouts+5; i++ {
		list = AppendRollout(list, "/h/r"+strconv.Itoa(i)+".jsonl")
	}
	paths := ParseRollouts(list)
	if len(paths) != MaxRollouts || paths[0] != "/h/r5.jsonl" || paths[MaxRollouts-1] != "/h/r"+strconv.Itoa(MaxRollouts+4)+".jsonl" {
		t.Errorf("list = %q, want the newest %d, the oldest dropped", paths, MaxRollouts)
	}
}

func TestRolloutPathsWithSpacesRoundTrip(t *testing.T) {
	// The second holds what would read as two paths if the list were split on spaces.
	want := []string{"/h/First Last/a.jsonl", "/h/b.jsonl /h/c.jsonl"}
	list := ""
	for _, p := range []string{want[0], want[1], want[0]} {
		list = AppendRollout(list, p)
	}
	if got := ParseRollouts(list); !slices.Equal(got, want) {
		t.Errorf("parsed %q from %q, want %q", got, list, want)
	}
}

// A ship running across an upgrade holds a list in the space-separated form.
func TestASpaceSeparatedRolloutListStillParses(t *testing.T) {
	const old = "/h/a.jsonl /h/b.jsonl"
	if got := ParseRollouts(old); !slices.Equal(got, []string{"/h/a.jsonl", "/h/b.jsonl"}) {
		t.Errorf("parsed %q, want the two paths", got)
	}
	want := []string{"/h/a.jsonl", "/h/b.jsonl", "/h/First Last/c.jsonl"}
	if got := ParseRollouts(AppendRollout(old, want[2])); !slices.Equal(got, want) {
		t.Errorf("after an append parsed %q, want %q", got, want)
	}
}

func TestClosedBoatsRoundTripAndRefuseBadOnes(t *testing.T) {
	want := []ClosedBoat{{"scout", "claude", "/h/First Last/a:b.jsonl"}, {"codey", "codex", "/h/c.jsonl"}}
	list := AppendClosed("", []ClosedBoat{want[0], {"x y", "claude", "/h/c.jsonl"}, {"ok", "co:dex", "/h/c.jsonl"}})
	list = AppendClosed(list, []ClosedBoat{want[1], want[0]})
	if got := ParseClosed(list); !slices.Equal(got, want) {
		t.Errorf("parsed %+v from %q, want %+v", got, list, want)
	}
}

func TestASpaceSeparatedClosedListStillParsesAndRefusesForgedTokens(t *testing.T) {
	got := ParseClosed("scout:claude:/h/a:b.jsonl nope ../x:claude:/h/d.jsonl codey:codex:/h/c.jsonl scout:claude:/h/a:b.jsonl")
	want := []ClosedBoat{{"scout", "claude", "/h/a:b.jsonl"}, {"codey", "codex", "/h/c.jsonl"}}
	if !slices.Equal(got, want) {
		t.Errorf("parsed %+v, want %+v", got, want)
	}
}

func TestClosedBoatsKeepOnlyTheNewest(t *testing.T) {
	var list string
	for i := 0; i < MaxClosedCrew+3; i++ {
		list = AppendClosed(list, []ClosedBoat{{"b" + strconv.Itoa(i), "codex", "/h/r.jsonl"}})
	}
	got := ParseClosed(list)
	if len(got) != MaxClosedCrew || got[0].Name != "b3" {
		t.Errorf("parsed %d boats from %+v, want the newest %d", len(got), got, MaxClosedCrew)
	}
}
