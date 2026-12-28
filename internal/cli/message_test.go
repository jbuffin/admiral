// Tests for `admiral message admiralbot` against a fake Admiral.
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/home"
)

const shipMessagePath = "/api/chat/work/ship-messages"

type messageFake struct {
	mu    sync.Mutex
	posts []seen
}

// asMessagingShip is a ship of fleet "work" in pane %7, whose Admiral answers a message with status and body.
// ADMIRAL_PORT is set to the fake's, so no test reaches an Admiral on the default port.
func asMessagingShip(t *testing.T, status int, body string) (*campaignShip, *messageFake) {
	t.Helper()
	ship := asCampaignShip(t, "work")
	f := &messageFake{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path := strings.Replace(r.URL.Path, "/api/v1/", "/api/", 1)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && path == "/api/ships" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ships": []any{}, "home": home.ID(ship.home)})
			return
		}
		f.mu.Lock()
		f.posts = append(f.posts, seen{r.Method, path, r.Header.Get("Authorization"), string(b)})
		f.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_PORT", u.Port())
	t.Setenv("ADMIRAL_PANE", "%7")
	t.Setenv("TMUX_PANE", "")
	return ship, f
}

func (f *messageFake) sent() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.posts...)
}

// message is the body of the one message sent.
func (f *messageFake) message(t *testing.T) map[string]string {
	t.Helper()
	got := f.sent()
	if len(got) != 1 || got[0].Method != http.MethodPost || got[0].Path != shipMessagePath {
		t.Fatalf("requests = %+v, want one POST %s", got, shipMessagePath)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(got[0].Body), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", got[0].Body, err)
	}
	return body
}

func runMessage(stdin string, args ...string) (string, error) {
	var out, errb bytes.Buffer
	err := Message(args, IO{In: strings.NewReader(stdin), Out: &out, Err: &errb})
	return out.String(), err
}

func TestAShipSendsAdmiralBotItsMessageAndSaysWhereItWent(t *testing.T) {
	_, f := asMessagingShip(t, http.StatusOK, `{}`)
	out, err := runMessage("not read", "admiralbot", "the", "migration", "needs your call")
	if err != nil {
		t.Fatalf("message = %v", err)
	}
	body := f.message(t)
	want := map[string]string{"ship": "saltpaw-ii", "pane": "%7", "text": "the migration needs your call"}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("body[%q] = %q, want %q", k, body[k], v)
		}
	}
	if line, ok := strings.CutSuffix(out, "\n"); !ok || strings.Contains(line, "\n") || !strings.Contains(line, "AdmiralBot") {
		t.Errorf("printed %q, want one line naming AdmiralBot", out)
	}
}

func TestAShipMessageComesFromStdinWithoutTextArgsOrWithADash(t *testing.T) {
	for name, args := range map[string][]string{"no text args": {"admiralbot"}, "a lone dash": {"admiralbot", "-"}} {
		t.Run(name, func(t *testing.T) {
			_, f := asMessagingShip(t, http.StatusOK, `{}`)
			if _, err := runMessage("line one\nline two\n", args...); err != nil {
				t.Fatalf("message = %v", err)
			}
			if got := f.message(t)["text"]; strings.TrimSpace(got) != "line one\nline two" {
				t.Errorf("text = %q, want what stdin held", got)
			}
		})
	}
}

// refused fails unless the command failed with a one-line error naming want and sent nothing.
func refused(t *testing.T, f *messageFake, out string, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("it succeeded printing %q, want an error", out)
	}
	if msg := err.Error(); strings.Contains(msg, "\n") || !strings.Contains(msg, want) {
		t.Errorf("error = %q, want one line naming %q", msg, want)
	}
	if got := f.sent(); len(got) != 0 {
		t.Errorf("it sent %+v, want nothing", got)
	}
}

func TestAMessageToAnyoneButAdmiralBotIsRefusedNamingAdmiralBot(t *testing.T) {
	for name, args := range map[string][]string{"another ship": {"calm-otter", "hi"}, "the engineer": {"engineer", "hi"}, "no recipient": {}} {
		t.Run(name, func(t *testing.T) {
			_, f := asMessagingShip(t, http.StatusOK, `{}`)
			out, err := runMessage("", args...)
			// the usage line is a second line for no recipient, so only the name is checked there
			if len(args) == 0 {
				if err == nil || !strings.Contains(err.Error(), "admiralbot") || len(f.sent()) != 0 {
					t.Errorf("message with no recipient = %v, sent %d; want an error naming admiralbot", err, len(f.sent()))
				}
				return
			}
			refused(t, f, out, err, "admiralbot")
		})
	}
}

func TestAMessageIsRefusedOutsideAShipAndInAScout(t *testing.T) {
	for name, c := range map[string]struct{ env, value, want string }{
		"outside a ship":             {"ADMIRAL_SHIP", "", "ship"},
		"in a scout":                 {"ADMIRAL_SCOUT", "/checkout", "scout"},
		"a ship that has no Admiral": {"ADMIRAL_REPORT", "", "ADMIRAL_REPORT"},
	} {
		t.Run(name, func(t *testing.T) {
			_, f := asMessagingShip(t, http.StatusOK, `{}`)
			t.Setenv(c.env, c.value)
			out, err := runMessage("", "admiralbot", "hi")
			refused(t, f, out, err, c.want)
		})
	}
}

func TestAShipMessageAdmiralRefusesSaysWhy(t *testing.T) {
	_, f := asMessagingShip(t, http.StatusTooManyRequests, `{"error":"too many messages; try again in 6m"}`)
	out, err := runMessage("", "admiralbot", "hi")
	if err == nil || !strings.Contains(err.Error(), "try again in 6m") || out != "" {
		t.Errorf("message = %v, printed %q; want the server's refusal and nothing printed", err, out)
	}
	if len(f.sent()) != 1 {
		t.Errorf("sent %d requests, want 1", len(f.sent()))
	}
}

// asCodexSandbox is Codex's sandbox account refused at dir, and records which folders were asked about.
func asCodexSandbox(t *testing.T) (refusal error, asked *[]string) {
	t.Helper()
	refusal, asked = errors.New("Codex is running this command as another Windows account"), new([]string)
	old := codexRefusal
	codexRefusal = func(dir string) error {
		*asked = append(*asked, dir)
		return refusal
	}
	t.Cleanup(func() { codexRefusal = old })
	return refusal, asked
}

func TestAShipInCodexsSandboxSaysSoAndSendsNothing(t *testing.T) {
	for name, run := range map[string]func() (string, error){
		"message": func() (string, error) { return runMessage("", "admiralbot", "hi") },
		"campaigns follow": func() (string, error) {
			err, out, _ := runCampaigns("follow", followedIssue)
			return out, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ship, f := asMessagingShip(t, http.StatusOK, `{}`)
			refusal, asked := asCodexSandbox(t)
			out, err := run()
			refused(t, f, out, err, refusal.Error())
			if len(*asked) != 1 || (*asked)[0] != ship.home {
				t.Errorf("asked about %v, want the ship's home %q", *asked, ship.home)
			}
		})
	}
}

// The ship's fleet is behind the pipe, which refuses Codex's account.
func TestCampaignsLinkInCodexsSandboxSaysSoWhenItCannotTellTheFleet(t *testing.T) {
	ship := asCampaignShip(t, "")
	refusal, asked := asCodexSandbox(t)
	err, out, _ := runCampaigns("link", followedIssue)
	if err == nil || err.Error() != refusal.Error() || out != "" {
		t.Errorf("link = %v, printed %q; want the Codex refusal and nothing printed", err, out)
	}
	if len(*asked) != 1 || (*asked)[0] != ship.home {
		t.Errorf("asked about %v, want the ship's home %q", *asked, ship.home)
	}
}

func TestCampaignsLinkInCodexsSandboxStillPrintsTheLinkForANamedFleet(t *testing.T) {
	asCampaignShip(t, "")
	asCodexSandbox(t)
	err, out, _ := runCampaigns("link", "--fleet", "work", followedIssue)
	if err != nil || !strings.HasPrefix(out, "/app/orders?fleet=work&") {
		t.Errorf("link --fleet = %v, printed %q; want the link", err, out)
	}
}

func TestTheMessageUsageSaysHowToSendTextThatHoldsHelpFlag(t *testing.T) {
	if u := Usage("message"); !strings.Contains(u, "--help") {
		t.Errorf("usage of message = %q, want it to say how to send text holding --help", u)
	}
}

func TestTheMessageCommandIsInTheHelp(t *testing.T) {
	if u := Usage("message"); !strings.Contains(u, "admiral message admiralbot") {
		t.Errorf("usage of message = %q", u)
	}
	if u := Usage(""); !strings.Contains(u, "| message |") {
		t.Errorf("the command list %q lacks message", u)
	}
	_, err := runMessage("", "--help")
	var help *HelpError
	if !errors.As(err, &help) || help.Command != "message" {
		t.Errorf("message --help = %v, want the help of message", err)
	}
}
