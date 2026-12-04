package cli

import (
	"bytes"
	"strings"
	"testing"
)

// chatRestart runs `admiral chat restart` as the engineer, against the stand-in only.
func chatRestart(t *testing.T, a *admiralStandIn) (string, error) {
	t.Helper()
	a.env(t, "")
	t.Setenv("ADMIRAL_SHIP", "")
	t.Setenv("ADMIRAL_REPORT", "")
	var out, errOut bytes.Buffer
	err := Chat([]string{"restart", "--fleet", "work", "--port", a.port}, IO{In: strings.NewReader(""), Out: &out, Err: &errOut})
	return out.String(), err
}

func TestChatRestartPostsToTheFleetsRouteAndPrintsOneLine(t *testing.T) {
	said := map[string]string{}
	for name, reply := range map[string]string{"at once": `{"running":true}`, "deferred": `{"running":true,"deferred":true}`} {
		a := newStandIn(t, func(mcpReq) (int, string) { return 200, reply })
		out, err := chatRestart(t, a)
		if err != nil {
			t.Fatalf("%s: chat restart: %v", name, err)
		}
		reqs := a.requests()
		if len(reqs) != 1 || reqs[0].Method != "POST" || reqs[0].Path != "/api/chat/work/restart" || reqs[0].Actor != "" {
			t.Errorf("%s: requests = %+v, want one POST /api/chat/work/restart as the engineer", name, reqs)
		}
		if strings.TrimSpace(out) == "" || strings.Count(out, "\n") != 1 {
			t.Errorf("%s: printed %q, want one line", name, out)
		}
		said[name] = out
	}
	if said["at once"] == said["deferred"] {
		t.Errorf("a deferred restart printed the same line as a done one: %q", said["deferred"])
	}
}

func TestChatRestartReportsTheServersRefusal(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 409, `{"error":"the chat is not running"}` })
	out, err := chatRestart(t, a)
	if err == nil || !strings.Contains(err.Error(), "the chat is not running") {
		t.Errorf("error = %v, want the server's message", err)
	}
	if out != "" {
		t.Errorf("printed %q on a refusal, want nothing", out)
	}
}
