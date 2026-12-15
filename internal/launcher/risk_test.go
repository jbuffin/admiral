package launcher_test

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestARiskRefusalsBodyNamesTheRecordToAccept(t *testing.T) {
	e := &launcher.Error{Status: http.StatusConflict, Msg: "Nobody has accepted Codex's risks on this Windows PC in this fleet",
		Cause: launcher.CauseRiskUnaccepted, Fleet: "work", Harness: "codex", Platform: "windows"}
	want := map[string]string{"error": e.Msg, "cause": "risk_unaccepted", "fleet": "work", "harness": "codex", "platform": "windows"}
	if got := e.Body(); !reflect.DeepEqual(got, want) {
		t.Errorf("Body() = %v, want %v", got, want)
	}
}

func TestOtherRefusalsBodiesAreUnchangedByTheRiskFields(t *testing.T) {
	e := &launcher.Error{Status: http.StatusConflict, Msg: "the fleet is at its cap", Cause: launcher.CauseCap}
	if got, want := e.Body(), map[string]string{"error": "the fleet is at its cap"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Body() = %v, want %v", got, want)
	}
}
