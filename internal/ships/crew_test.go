package ships

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// The page follows a boat only once its list says there is a conversation, so that alone must send the list again.
func TestABoatsTranscriptBeingRecordedChangesTheShipsSignature(t *testing.T) {
	t.Parallel()
	signature := func(transcript string) string {
		boats := crewBoats([]sessionhost.Crew{{Name: "rev", Harness: "claude", Transcript: transcript}}, time.Time{})
		return crewSignature(Ship{Crew: boats})
	}
	if without, with := signature(""), signature("/x/projects/p/s.jsonl"); without == with {
		t.Errorf("signature = %q with and without a transcript, want the ships list sent again", with)
	}
}

func TestCrewBoatsCarryRoleAndConversationFlagButNotThePath(t *testing.T) {
	t.Parallel()
	boats := crewBoats([]sessionhost.Crew{
		{Name: "a", Harness: "claude", Role: "reviewer", Transcript: "/x/projects/p/s.jsonl"},
		{Name: "b", Harness: "claude"},
		{Name: "c", Harness: "codex", Transcript: "/x/sessions/2026/11/11/rollout.jsonl"},
		{Name: "d", Harness: "codex"},
		{Name: "e", Harness: "copilot", Transcript: "/x/session-state/s/events.jsonl"},
		{Name: "f", Harness: "copilot"},
	}, time.Now())
	want := []struct {
		role string
		conv bool
	}{{"reviewer", true}, {"", false}, {"", true}, {"", false}, {"", true}, {"", false}}
	for i, w := range want {
		if boats[i].Role != w.role || boats[i].Conversation != w.conv {
			t.Errorf("boat %s = role %q conversation %v, want %q %v", boats[i].Name, boats[i].Role, boats[i].Conversation, w.role, w.conv)
		}
	}
	b, _ := json.Marshal(boats)
	if strings.Contains(string(b), "jsonl") || strings.Contains(string(b), `"role":""`) {
		t.Errorf("wire = %s, want no transcript path and no empty role", b)
	}
}
