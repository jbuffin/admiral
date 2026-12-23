package shipconv

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

// threadRollout is the rollout of thread id, in the folder of the day the fixture's ships launched.
func (f *fixture) threadRollout(id string) string {
	return filepath.Join(f.codex, "sessions", "2026", "11", "11", "rollout-2026-11-11T15-22-11-"+id+".jsonl")
}

func (f *fixture) wantOnly(ship, text string) {
	f.t.Helper()
	code, p, body := f.get(ship, "")
	if code != 200 || p.State != "ok" || len(p.Items) != 1 || p.Items[0].Text != text {
		f.t.Errorf("GET %s = %d %s, want ok with only %q", ship, code, body, text)
	}
}

func TestCodexShipShowsNoRolloutOfAThreadOtherThanItsOwn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine, other := f.threadRollout(liveThread), f.threadRollout(otherThread)
	f.writeRollout(mine, codexLine(1, "mine"))
	f.writeRollout(other, codexLine(1, "another ship's"))
	if err := f.threads.SetCodexThread("s", codexLaunched, liveThread); err != nil {
		t.Fatal(err)
	}

	f.codexShip("s", "startup", other)
	f.lists["s"] = ""
	f.wantState("s", "none")

	f.setOption("s", "resume", mine)
	f.wantOnly("s", "mine")
}

func TestCodexShipWithNoRecordedThreadBindsFromItsRolloutsList(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine := f.threadRollout(liveThread)
	f.writeRollout(mine, codexLine(1, "mine"))
	elsewhere := f.threadRollout(otherThread)
	appendTo(t, elsewhere, codexMeta(elsewhere, "/work/elsewhere")+codexLine(1, "another directory's"))

	f.codexShip("s", "startup", mine)
	f.setOption("s", "SessionStart", elsewhere) // newest in the list, and the hook's last word
	f.wantOnly("s", "mine")
}

func TestCodexShipWithNothingRecordedBindsTheOneRolloutOfItsLaunch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.codexShip("s", "startup", "")
	f.options["s"] = ""
	f.writeRollout(f.threadRollout(liveThread), codexLine(1, "mine"))

	f.wantOnly("s", "mine")
	if got, ok := f.threads.CodexThread("s", codexLaunched); ok {
		t.Errorf("recorded thread = %q: a match by search must not be written back", got)
	}

	f.writeRollout(f.threadRollout(otherThread), codexLine(1, "a second"))
	f.wantState("s", "none")
}

func TestAResumedCodexShipShowsTheThreadItsStartCommandResumedBeforeAnyHook(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine, other := f.threadRollout(liveThread), f.threadRollout(otherThread)
	f.writeRollout(mine, codexLine(1, "mine"))
	f.writeRollout(other, codexLine(1, "another ship's")) // two in the directory, so a search names neither
	resumed := "'/bin/admiral' 'codex-pane' '--socket' '/tmp/a.sock' '--' '/bin/codex' 'resume' '" + liveThread + "' '--' 'go'"

	f.codexShip("s", "launch", mine)
	f.starts["s"], f.lists["s"] = resumed, ""
	f.wantOnly("s", "mine")

	f.setOption("s", "resume", other)
	f.lists["s"] = ""
	f.wantState("s", "none")
}

func TestARecordedThreadWinsOverTheOneTheStartCommandResumed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	recorded, resumed := f.threadRollout(liveThread), f.threadRollout(otherThread)
	f.writeRollout(recorded, codexLine(1, "recorded"))
	f.writeRollout(resumed, codexLine(1, "resumed"))
	if err := f.threads.SetCodexThread("s", codexLaunched, liveThread); err != nil {
		t.Fatal(err)
	}

	f.codexShip("s", "resume", recorded)
	f.starts["s"], f.lists["s"] = "'/bin/admiral' 'codex-pane' '--socket' '/tmp/a.sock' '--' '/bin/codex' 'resume' '"+otherThread+"'", ""
	f.wantOnly("s", "recorded")
}

// A drafting item posted before threads were recorded holds only the hook's option.
func TestAnEarlierDraftingItemsCodexRolloutShowsOnlyWhenItsFirstLineAgrees(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	read := func(path string) (int, string) {
		code, body := f.svc.RecordedConversation("s", "codex", "work", "1700000000000000000 startup "+path, "'/bin/codex' '--' 'go'", "", "", "")
		return code, string(body)
	}
	mine := f.threadRollout(liveThread)
	f.writeRollout(mine, codexLine(1, "mine"))
	if code, body := read(mine); code != http.StatusOK || !containsAll(body, `"state":"ok"`, `"text":"mine"`) {
		t.Errorf("a good rollout = %d %s, want ok with its message", code, body)
	}

	wrong := f.threadRollout(otherThread)
	appendTo(t, wrong, codexMeta(mine, f.dir)+codexLine(1, "not this thread"))
	if code, body := read(wrong); code != http.StatusOK || !containsAll(body, `"state":"none"`) {
		t.Errorf("a rollout whose first line names another thread = %d %s, want none", code, body)
	}
}

func TestADraftingItemsCodexConversationIsItsRecordedThreadsAfterTheShipIsGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine, other := f.threadRollout(liveThread), f.threadRollout(otherThread)
	f.writeRollout(mine, codexLine(1, "mine"))
	f.writeRollout(other, codexLine(1, "another ship's"))
	read := func(path, dir string) string {
		_, body := f.svc.RecordedConversation("s", "codex", "work", "1700000000000000000 startup "+path, "'/bin/codex' '--' 'go'", liveThread, dir, "")
		return string(body)
	}

	if body := read(mine, f.dir); !containsAll(body, `"state":"ok"`, `"text":"mine"`) {
		t.Errorf("the recorded thread's rollout = %s, want ok with its message", body)
	}
	if body := read(other, f.dir); !containsAll(body, `"state":"none"`) {
		t.Errorf("another thread's rollout in the same directory = %s, want none", body)
	}
	if body := read(mine, "/work/elsewhere"); !containsAll(body, `"state":"none"`) {
		t.Errorf("a rollout outside the item's directory = %s, want none", body)
	}
}

func TestACodexShipWithNoDirectoryBindsNoRollout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	elsewhere := f.threadRollout(otherThread)
	appendTo(t, elsewhere, codexMeta(elsewhere, "/work/elsewhere")+codexLine(1, "another directory's"))
	f.codexShip("s", "startup", elsewhere)
	f.dir = ""

	f.wantState("s", "none")
}

func TestACodexShipSharingItsCheckoutIsNotGivenARolloutBySearch(t *testing.T) {
	t.Parallel()
	for name, share := range map[string]func(f *fixture){
		"with another ship": func(f *fixture) { f.codexShip("b", "startup", f.threadRollout(liveThread)) },
		"with a crew boat":  func(f *fixture) { f.boats["s"] = []string{"mate"} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.codexShip("s", "startup", "")
			f.options["s"] = ""
			share(f)
			f.writeRollout(f.threadRollout(liveThread), codexLine(1, "the other's"))

			f.wantState("s", "none")
		})
	}
}
