package allowrules

// A Copilot write prompt is judged by what Copilot asked the engineer, as its own log records it.

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

// loggedCopilotWrite is the prompt Admiral reads back from its log after a person allowed a write to file.
// promptKind is Copilot's promptRequest.kind, and empty leaves the request out, as older log lines do.
func loggedCopilotWrite(t *testing.T, adm, file, promptKind string) Prompt {
	t.Helper()
	asked := map[string]any{"requestId": "r1", "permissionRequest": map[string]any{"kind": "write", "fileName": file}}
	if promptKind != "" {
		asked["promptRequest"] = map[string]any{"kind": promptKind, "accessKind": "write", "paths": []string{file}}
	}
	data, err := json.Marshal(asked)
	if err != nil {
		t.Fatal(err)
	}
	answered := json.RawMessage(`{"requestId":"r1","result":{"kind":"approved"},"decisionSource":"human_response"}`)
	for _, e := range []struct {
		typ string
		raw json.RawMessage
	}{{"permission.requested", data}, {"permission.completed", answered}} {
		ev, ok := permlog.CopilotEvent(e.typ, "2026-11-18T10:00:00Z", e.raw)
		if !ok {
			t.Fatalf("Copilot's %s was not read", e.typ)
		}
		if err := permlog.Append(adm, "alpha", ev); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := permlog.Read(adm, "alpha")
	if err != nil || len(recs) != 1 {
		t.Fatalf("records %+v, %v, want one", recs, err)
	}
	recs[0].Fleet, recs[0].Repo = "work", "acme/widgets"
	return Prompt{Record: recs[0]}
}

func TestACopilotPathPromptIsRefusedAsAWriteRule(t *testing.T) {
	ownReport := func(adm string) string { return filepath.Join(adm, "reports", "alpha.json") }

	// The same file is proposed when Copilot asked about the write, and when the line doesn't say.
	for _, kind := range []string{"write", ""} {
		adm := t.TempDir()
		got, refused := Candidates([]Prompt{loggedCopilotWrite(t, adm, ownReport(adm), kind)}, nil, adm)
		if len(got) != 1 || got[0].Rule.Rule != "write("+ownReport(adm)+")" {
			t.Errorf("prompt kind %q: candidates %v, refusals %+v, want the write proposed", kind, got, refused)
		}
	}

	adm := t.TempDir()
	got, refused := Candidates([]Prompt{loggedCopilotWrite(t, adm, ownReport(adm), "path")}, nil, adm)
	const want = "Copilot asks for the folder first, and no write rule answers that"
	if len(got) != 0 || len(refused) != 1 || refused[0].Reason != want {
		t.Errorf("candidates %v, refusals %+v, want one refusal saying %q", got, refused, want)
	}
}
