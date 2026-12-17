// Each crew boat's access and launch flags are on the ships wire.
package ships

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestTheShipsWireCarriesEachCrewBoatsAccessAndLaunchArgs(t *testing.T) {
	t.Parallel()
	args := []string{"--disallowedTools", "Edit"}
	b, err := json.Marshal(crewBoats([]sessionhost.Crew{
		{Name: "a", Harness: "claude", Access: "readonly-tools", LaunchArgs: args},
		{Name: "b", Harness: "codex", Access: "unknown"},
	}, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Access     string   `json:"access"`
		LaunchArgs []string `json:"launch_args"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("wire = %s: %v", b, err)
	}
	if len(got) != 2 || got[0].Access != "readonly-tools" || !slices.Equal(got[0].LaunchArgs, args) ||
		got[1].Access != "unknown" || len(got[1].LaunchArgs) != 0 {
		t.Errorf("wire = %s, want readonly-tools with %q, then unknown with none", b, args)
	}
}
