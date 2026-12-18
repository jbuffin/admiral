package ships

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// exitedPane ends the harness with the given exit code and returns the dead pane's session.
func (r *draftRig) exitedPane(t *testing.T, code string) sessionhost.Session {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	var dead sessionhost.Session
	waitUntil(t, "the pane to die", func() bool {
		_ = r.s.Host.Sync(context.Background())
		for _, sess := range r.s.sessions() {
			if sess.Name == "saltpaw" && sess.PaneDead {
				dead = sess
				return true
			}
		}
		return false
	})
	return dead
}

func TestDismissingAnAnchoredDraftingShipThatFiledNothingPostsTheItem(t *testing.T) {
	t.Parallel()
	r := newDraftRig(t)
	if sess := r.exitedPane(t, "1"); status(sess, time.Now()) != StatusAnchored {
		t.Fatalf("status = %s, want anchored", status(sess, time.Now()))
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/saltpaw/dismiss", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s", rec.Code, rec.Body)
	}
	if item := r.waitEndedItem(t); !strings.Contains(item, "Saltpaw") {
		t.Errorf("item %s does not name the ship", item)
	}
}

func TestAShipThatSailsOffAfterAValidLateRefFollowsItAndPostsNoItem(t *testing.T) {
	t.Parallel()
	r := newDraftRig(t)
	dead := r.exitedPane(t, "0")
	writeRef(t, r.refOf("saltpaw"), campaignIssue+"\n")
	r.s.settle(context.Background(), dead)
	r.s.settleWG.Wait()
	if got := r.followed(); len(got) != 1 || got[0][1] != campaignIssue {
		t.Errorf("follow calls = %v, want one for %s", got, campaignIssue)
	}
	if items := r.endedItems(t); len(items) != 0 {
		t.Errorf("items = %v, want none for a ship that followed its campaign", items)
	}
}

func TestAShipThatSailsOffWithNoRefPostsTheItem(t *testing.T) {
	t.Parallel()
	r := newDraftRig(t)
	r.s.settle(context.Background(), r.exitedPane(t, "0"))
	if item := r.waitEndedItem(t); !strings.Contains(item, "Saltpaw") {
		t.Errorf("item %s does not name the ship", item)
	}
}

func TestACodexShipsEndedDraftingItemRecordsOnlyItsOwnThread(t *testing.T) {
	t.Parallel()
	const mine, other = "01a1cc45-4c41-7913-b762-947f749d8821", "01a1cc45-4c41-7913-b762-947f749d8822"
	for name, hooked := range map[string]string{"the ship's thread": mine, "another thread": other} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDraftRig(t)
			codexHome := t.TempDir()
			cfg := r.s.Launcher.Config()
			cfg.Fleets[0].Harnesses = append(cfg.Fleets[0].Harnesses, config.Harness{Name: "codex", Env: map[string]string{"CODEX_HOME": codexHome}})
			o := r.options(t, "saltpaw")
			dir, err := filepath.EvalSymlinks(o["dir"])
			if err != nil {
				t.Fatal(err)
			}
			r.s.markDrafting("saltpaw", firstLaunched(o), "work", "codex", false)
			if err := r.s.State.SetCodexThread("saltpaw", o["launched"], mine); err != nil {
				t.Fatal(err)
			}
			path := writeTranscript(t, filepath.Join(codexHome, "sessions", "2026", "11", "11", "rollout-2026-11-11T15-22-11-"+hooked+".jsonl"),
				fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"timestamp":"2026-11-11T20:20:56.023Z"}}`, hooked, dir))
			set := []string{"-S", r.s.Launcher.Socket, "set-option", "-p", "-t", "saltpaw", "@admiral-transcript", "1 startup " + path}
			if out, err := exec.Command(r.s.Launcher.Tmux, set...).CombinedOutput(); err != nil {
				t.Fatalf("set-option: %v: %s", err, out)
			}
			dead := r.exitedPane(t, "0")
			r.s.settle(context.Background(), dead)

			var posted struct {
				Item inbox.DraftingEnded `json:"drafting_ended"`
			}
			if err := json.Unmarshal([]byte(r.waitEndedItem(t)), &posted); err != nil {
				t.Fatal(err)
			}
			item := posted.Item
			if item.Ship != "saltpaw" {
				t.Fatalf("item = %+v, want the drafting object of saltpaw", item)
			}
			if hooked != mine {
				if item.Transcript != "" || item.Thread != "" {
					t.Errorf("transcript = %q, thread = %q, want neither: the hook named another thread", item.Transcript, item.Thread)
				}
				return
			}
			got, _ := filepath.EvalSymlinks(item.Dir)
			if item.Thread != mine || got != dir || !strings.HasSuffix(item.Transcript, path) {
				t.Errorf("thread = %q, dir = %q, transcript = %q, want %s in %s", item.Thread, item.Dir, item.Transcript, mine, dir)
			}
		})
	}
}
