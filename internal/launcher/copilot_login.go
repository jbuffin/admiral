package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// CopilotTokenEnv is the variable Copilot reads a token from before any stored login.
const CopilotTokenEnv = "COPILOT_GITHUB_TOKEN"

// CopilotTokenNames are the variables Copilot reads a token from, ahead of any stored login.
var CopilotTokenNames = []string{CopilotTokenEnv, "GH_TOKEN", "GITHUB_TOKEN"}

// CopilotRunToken is the token a Copilot run in a home of its own gets in its process environment, or "": the engineer's
// from config.json, unless the fleet's env (kv, as KEY=value) already sets one of Copilot's token variables.
func CopilotRunToken(engineerHome string, kv []string) string {
	for _, e := range kv {
		k, v, _ := strings.Cut(e, "=")
		if v != "" && slices.Contains(CopilotTokenNames, k) {
			return ""
		}
	}
	return CopilotLoginToken(engineerHome)
}

// CopilotLoginHint is the clause to add to a Copilot run that failed in a home of its own, or "". On Linux with no
// Secret Service keyring Copilot keeps the login in the engineer's config.json, and Admiral hands a run its token
// from there; the hint is for a run that still found no login.
func CopilotLoginHint(goos, engineerHome, failure string) string {
	low := strings.ToLower(failure)
	if goos != "linux" || engineerHome == "" || !(strings.Contains(low, "log in") || strings.Contains(low, "login") || strings.Contains(low, "logged in")) {
		return ""
	}
	cfg, ok := readCopilotConfig(filepath.Join(engineerHome, "config.json"))
	if !ok || len(cfg.Users) == 0 {
		return ""
	}
	return "config.json names a login Copilot did not accept from there: run `copilot login` again"
}

// CopilotLoginToken is the token for the user Copilot last logged in as, from the plaintext login Copilot keeps in
// engineerHome/config.json when no keyring answers, or "". With no last user it takes the only logged-in one.
func CopilotLoginToken(engineerHome string) string {
	if engineerHome == "" {
		return ""
	}
	cfg, ok := readCopilotConfig(filepath.Join(engineerHome, "config.json"))
	if !ok {
		return ""
	}
	user := cfg.Last
	if user.Login == "" {
		if len(cfg.Users) != 1 {
			return ""
		}
		user = cfg.Users[0]
	}
	raw := cfg.Tokens[user.Host+":"+user.Login]
	var entry struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &entry) == nil {
		return entry.Token
	}
	var bare string
	if json.Unmarshal(raw, &bare) == nil {
		return bare
	}
	return ""
}

type copilotConfig struct {
	Last   copilotUser                `json:"lastLoggedInUser"`
	Users  []copilotUser              `json:"loggedInUsers"`
	Tokens map[string]json.RawMessage `json:"authTokens"`
}

type copilotUser struct {
	Host  string `json:"host"`
	Login string `json:"login"`
}

// readCopilotConfig reads config.json, which Copilot starts with comment lines.
func readCopilotConfig(file string) (copilotConfig, bool) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return copilotConfig{}, false
	}
	var body []string
	for _, l := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			body = append(body, l)
		}
	}
	var cfg copilotConfig
	if json.Unmarshal([]byte(strings.Join(body, "\n")), &cfg) != nil {
		return copilotConfig{}, false
	}
	return cfg, true
}
