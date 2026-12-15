// admiral risks prints what each fleet's Codex and Copilot have had accepted.
package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/home"
)

const risksBody = `{"platform":"darwin","entries":[
{"fleet":"work","harness":"codex","platform":"darwin","risks":[{"id":"role-is-label","title":"t","wording":"w"}],
 "record":{"ids":["role-is-label"],"version":"0.175.0","date":"2026-12-01T09:30:00Z"},"counts":true,"new":[]},
{"fleet":"work","harness":"copilot","platform":"darwin","risks":[{"id":"writer-no-sandbox","title":"t","wording":"w"}],
 "record":null,"counts":false,"new":["writer-no-sandbox"]},
{"fleet":"home","harness":"codex","platform":"darwin","risks":[{"id":"guard-unchecked","title":"t","wording":"w"}],
 "record":{"ids":["role-is-label"],"version":"0.170.0","date":"2026-11-02T09:30:00Z"},"counts":false,"new":["guard-unchecked"]}]}`

// fakeRisks answers like a running Admiral of this home and returns its port and the queries it was asked.
func fakeRisks(t *testing.T) (string, *[]string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.Replace(r.URL.Path, "/api/v1/", "/api/", 1) {
		case "/api/ships":
			_ = json.NewEncoder(w).Encode(map[string]any{"ships": []any{}, "home": home.ID(dir)})
		case "/api/risk-acceptance":
			asked = append(asked, r.Method+" "+r.URL.RawQuery)
			_, _ = w.Write([]byte(risksBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port(), &asked
}

// line is the one output line naming the fleet and harness.
func line(t *testing.T, out, fleet, harness string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, fleet) && strings.Contains(l, harness) {
			return l
		}
	}
	t.Fatalf("no line for %s %s in:\n%s", fleet, harness, out)
	return ""
}

func TestRisksPrintsWhatIsAcceptedAndWhatStillAsks(t *testing.T) {
	port, asked := fakeRisks(t)
	out, err := run(Risks, "--port", port)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		fleet, harness string
		has, lacks     []string
	}{
		{"work", "codex", []string{"darwin", "accepted", "2026-12-01", "0.175.0"}, []string{"not accepted"}},
		{"work", "copilot", []string{"darwin", "not accepted", "writer-no-sandbox"}, nil},
		{"home", "codex", []string{"darwin", "accepted 2026-11-02, version 0.170.0", "does not count", "new: guard-unchecked"}, []string{"not accepted", "role-is-label"}},
	} {
		l := line(t, out, c.fleet, c.harness)
		for _, s := range c.has {
			if !strings.Contains(l, s) {
				t.Errorf("line %q lacks %q", l, s)
			}
		}
		for _, s := range c.lacks {
			if strings.Contains(l, s) {
				t.Errorf("line %q should not say %q", l, s)
			}
		}
	}
	if !reflect.DeepEqual(*asked, []string{"GET "}) {
		t.Errorf("asked %q, want one unfiltered GET", *asked)
	}
}

func TestRisksJSONPrintsTheApiShapeAndFleetNarrowsTheQuestion(t *testing.T) {
	port, asked := fakeRisks(t)
	out, err := run(Risks, "--port", port, "--fleet", "work", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("--json printed %q: %v", out, err)
	}
	if err := json.Unmarshal([]byte(risksBody), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("--json = %s", out)
	}
	if !reflect.DeepEqual(*asked, []string{"GET fleet=work"}) {
		t.Errorf("asked %q, want GET fleet=work", *asked)
	}
}

func TestRisksRefusesArgumentsItDoesNotTake(t *testing.T) {
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	for _, args := range [][]string{{"accept"}, {"--nope"}} {
		if _, err := run(Risks, args...); !isUsage(err) {
			t.Errorf("Risks(%v) = %v, want a usage error", args, err)
		}
	}
	if u := Usage("risks"); !strings.HasPrefix(u, "usage: admiral risks") {
		t.Errorf("Usage(risks) = %q", u)
	}
}
