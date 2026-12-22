package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
)

const remoteFleets = `"version":1,"fleets":{"w":{"name":"W","claude":{}}}`

func TestParseRemote(t *testing.T) {
	cfg, err := Parse([]byte(`{` + remoteFleets + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Remote.Tailscale || len(cfg.Remote.AllowedLogins) != 0 {
		t.Errorf("a config with no remote section: %+v, want the mode off and no logins", cfg.Remote)
	}

	cfg, err = Parse([]byte(`{` + remoteFleets + `,"remote":{"tailscale":true,"allowedLogins":["alice@example.com","bob@example.com"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Remote.Tailscale || !slices.Equal(cfg.Remote.AllowedLogins, []string{"alice@example.com", "bob@example.com"}) {
		t.Errorf("remote = %+v", cfg.Remote)
	}
}

func TestParseRemoteTrimsLogins(t *testing.T) {
	cfg, err := Parse([]byte(`{` + remoteFleets + `,"remote":{"allowedLogins":["  alice@example.com "]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Remote.AllowedLogins, []string{"alice@example.com"}) {
		t.Errorf("logins = %q, want the entry trimmed", cfg.Remote.AllowedLogins)
	}
}

func TestSetRemoteWritesTheSectionAndLeavesTheRest(t *testing.T) {
	const orig = `{` + remoteFleets + `,"max_ships":7}`
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	want := Remote{Tailscale: true, AllowedLogins: []string{"alice@example.com"}}
	if err := m.SetRemote(want); err != nil {
		t.Fatal(err)
	}
	cur := m.Current()
	if !cur.Remote.Tailscale || !slices.Equal(cur.Remote.AllowedLogins, want.AllowedLogins) {
		t.Errorf("Current after SetRemote = %+v, want %+v", cur.Remote, want)
	}
	if cur.MaxShips != 7 || len(cur.Fleets) != 1 {
		t.Errorf("SetRemote changed other settings: max_ships %d, %d fleets", cur.MaxShips, len(cur.Fleets))
	}

	var onDisk struct {
		Remote map[string]json.RawMessage `json:"remote"`
	}
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	var logins []string
	_ = json.Unmarshal(onDisk.Remote["allowedLogins"], &logins)
	if string(onDisk.Remote["tailscale"]) != "true" || !slices.Equal(logins, []string{"alice@example.com"}) {
		t.Errorf("remote in config.json = %s, want tailscale and camelCase allowedLogins", b)
	}
}

func TestCurrentDoesNotShareTheLoginList(t *testing.T) {
	dir := t.TempDir()
	const body = `{` + remoteFleets + `,"remote":{"tailscale":true,"allowedLogins":["alice@example.com"]}}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	m.Current().Remote.AllowedLogins[0] = "mallory@example.com"
	if got := m.Current().Remote.AllowedLogins; !slices.Equal(got, []string{"alice@example.com"}) {
		t.Errorf("a caller's edit of its copy reached the manager: %v", got)
	}
}

// The watcher's reload of an earlier write must not land after SetRemote's own, or the next edit builds on stale logins.
func TestEditsBuiltOnCurrentKeepEveryLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("saving over a file a reader has open fails on Windows")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{`+remoteFleets+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 { // stand in for the watcher, whose reload can start before a write and store after it
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					m.Reload()
				}
			}
		})
	}
	defer func() { close(stop); wg.Wait() }()

	var want []string
	for i := range 100 {
		login := fmt.Sprintf("user%d@example.com", i)
		want = append(want, login)
		cur := m.Current().Remote
		if err := m.SetRemote(Remote{AllowedLogins: append(cur.AllowedLogins, login)}); err != nil {
			t.Fatal(err)
		}
		if got := m.Current().Remote.AllowedLogins; !slices.Equal(got, want) {
			t.Fatalf("after adding %s Current holds %d logins, want %d: a stale reload replaced the write", login, len(got), len(want))
		}
	}
}
