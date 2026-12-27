package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/config"
)

type plan struct {
	before, after []byte
	fleets        *config.Object
	remote        *config.Remote // nil leaves the remote section out of the write
	defaultFleet  *string        // nil leaves default_fleet as stored
	cfg           *config.Config
}

// newPlan leaves fleets not in touched as they are, even when they share an
// identity directory.
func newPlan(dir string, fleets *config.Object, touched []string, ask *remoteAsk, defaultFleet *string) (*plan, error) {
	var remote *config.Remote
	if ask != nil {
		cur, err := currentRemote(dir)
		if err != nil {
			return nil, err
		}
		m := ask.merged(cur)
		remote = &m
	}
	p := &plan{fleets: fleets, remote: remote, defaultFleet: defaultFleet}
	before, after, err := p.preview(dir)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Parse(after)
	if err != nil {
		return nil, err
	}
	if err := refuseShared(cfg, touched); err != nil {
		return nil, err
	}
	p.before, p.after, p.cfg = before, after, cfg
	return p, nil
}

func (p *plan) keys() config.SetupKeys {
	return config.SetupKeys{Fleets: p.fleets.JSON(), Remote: p.remote, DefaultFleet: p.defaultFleet}
}

func (p *plan) preview(dir string) (before, after []byte, err error) {
	return config.PreviewSetup(dir, p.keys())
}

var errChanged = errors.New("config.json changed since the change was planned; run it again")

func (p *plan) write(dir string) error {
	before, _, err := p.preview(dir)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, p.before) {
		return errChanged
	}
	return config.SetSetup(dir, p.keys())
}

// Fleets that leave the variable unset run on the inherited folder or the harness default, so
// config.IdentityDirs counts both and two that could meet on one are refused.
func refuseShared(cfg *config.Config, touched []string) error {
	isTouched := map[string]bool{}
	for _, k := range touched {
		isTouched[k] = true
	}
	for _, a := range cfg.Fleets {
		if !isTouched[a.Key] {
			continue
		}
		for _, ha := range a.Harnesses {
			dirsA := config.IdentityDirs(ha.Name, ha.Env)
			for _, b := range cfg.Fleets {
				hb, ok := b.Harness(ha.Name)
				if b.Key == a.Key || !ok {
					continue
				}
				for _, dirB := range config.IdentityDirs(ha.Name, hb.Env) {
					same := func(dirA string) bool { return config.SameIdentityDir(dirB, dirA) }
					if i := slices.IndexFunc(dirsA, same); i >= 0 {
						return fmt.Errorf("fleets %s and %s would both run %s with the identity directory %s; give each fleet its own",
							a.Key, b.Key, ha.Name, dirsA[i])
					}
				}
			}
		}
	}
	return nil
}

func dockOf(fleet *config.Object, harness string) (*config.Object, error) {
	raw, ok := fleet.Get(harness)
	if !ok {
		return config.NewObject(), nil
	}
	o, err := config.ParseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", harness, err)
	}
	return o, nil
}

func envOf(dock *config.Object) (*config.Object, error) {
	raw, ok := dock.Get("env")
	if !ok {
		return config.NewObject(), nil
	}
	return config.ParseObject(raw)
}

func stringsOf(raw json.RawMessage, ok bool) []string {
	var out []string
	if ok {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func isHarness(name string) bool {
	for _, h := range config.Harnesses() {
		if h == name {
			return true
		}
	}
	return false
}

func splitPair(flagName, s string) (harness, rest string, err error) {
	harness, rest, ok := strings.Cut(s, "=")
	if !ok || !isHarness(harness) {
		return "", "", usagef("--%s %q: want <claude|codex|copilot>=...", flagName, s)
	}
	return harness, rest, nil
}

// withIdentity puts the identity variable first in the dock's env unless it has one.
func withIdentity(dock *config.Object, harness, dir string) error {
	env, err := envOf(dock)
	if err != nil {
		return err
	}
	v, _, _ := config.IdentityVar(harness)
	if _, ok := env.Get(v); ok {
		return nil
	}
	fresh := config.NewObject()
	fresh.SetValue(v, dir)
	for _, k := range env.Keys() {
		raw, _ := env.Get(k)
		fresh.Set(k, raw)
	}
	dock.Set("env", fresh.JSON())
	return nil
}
