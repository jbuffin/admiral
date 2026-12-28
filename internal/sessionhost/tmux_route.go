package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// errEncodedPaneID is a Server's refusal of a PaneID: "%N@<socket>" names a pane to the host, not to one tmux server.
var errEncodedPaneID = errors.New("sessionhost: an encoded pane id is not a tmux target")

var encodedPaneID = regexp.MustCompile(`^%[0-9]+@`)

func refuseEncoded(pane string) error {
	if encodedPaneID.MatchString(pane) {
		return fmt.Errorf("%w: %q", errEncodedPaneID, pane)
	}
	return nil
}

func encodePane(pane, socket string) PaneID {
	if pane == "" {
		return ""
	}
	return PaneID(pane + "@" + socket)
}

// encodeRows spells the rows' pane ids as PaneIDs, on copies: the rows a Host holds keep tmux's own.
func encodeRows(rows []Session) []Session {
	out := slices.Clone(rows)
	for i := range out {
		out[i].PaneID = string(encodePane(out[i].PaneID, out[i].Socket))
		out[i].Crew = slices.Clone(out[i].Crew)
		for j := range out[i].Crew {
			out[i].Crew[j].PaneID = string(encodePane(out[i].Crew[j].PaneID, out[i].Socket))
		}
	}
	return out
}

// tmuxOps is Ops over every tmux server of a home: it finds the server a name or a pane id means and runs serverOps there.
type tmuxOps struct {
	tmux    string
	missing bool   // no tmux binary
	home    string // "" for a hook
	only    string // the one server a hook's Ops knows
	fleets  func() []string
	// listed, lost and stationLost are a watching host's: the servers its view says hold a name, and whether a server cannot be read now.
	listed      func(name string) []string
	lost        func(socket string) bool
	stationLost func() bool
	// readPanes stands in for one server's pane read in a test; nil in use.
	readPanes func(context.Context, serverOps) ([]LivePane, error)
	// stalls is a watching host's: the servers no call is made to.
	stalls *stalls
}

func newTmuxOps(home string, fleets func() []string) tmuxOps {
	tmux, err := FindTmux()
	return tmuxOps{tmux: tmux, missing: err != nil, home: home, fleets: fleets}
}

func (o tmuxOps) ready(ctx context.Context) error {
	if o.missing {
		return ErrHostUnavailable
	}
	return ctx.Err()
}

func (o tmuxOps) server(socket string) serverOps {
	srv := NewServer(o.tmux, socket)
	srv.refuse = o.stalls.err(socket)
	return serverOps{srv: srv, missing: o.missing}
}

func sameFile(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

// own gives the host's spelling of socket, and false for a socket that is not one of its servers'.
func (o tmuxOps) own(socket string) (string, bool) {
	if o.only != "" {
		return o.only, sameFile(socket, o.only)
	}
	base := filepath.Base(socket)
	station := socketIn(o.home)
	if base == filepath.Base(station) && sameFile(filepath.Dir(socket), o.home) {
		return station, true
	}
	dir, present, err := checkTmuxDirOnly(o.home)
	if err != nil || !strings.HasSuffix(base, ".sock") {
		return "", false
	}
	// A directory not made yet holds no server, so only its exact spelling can name one that is gone.
	if present && !sameFile(filepath.Dir(socket), dir) || !present && filepath.Dir(socket) != dir {
		return "", false
	}
	socket = filepath.Join(dir, base)
	// tmux would follow a link to whatever server it names.
	if _, err := os.Lstat(socket); !errors.Is(err, fs.ErrNotExist) && !ownSocket(socket) {
		return "", false
	}
	return socket, true
}

// at gives the server a pane id names and the pane's id there.
func (o tmuxOps) at(ctx context.Context, id PaneID) (server serverOps, socket string, pane PaneID, err error) {
	if err := o.ready(ctx); err != nil {
		return serverOps{}, "", "", err
	}
	if err := needPane(id); err != nil {
		return serverOps{}, "", "", err
	}
	raw, named, _ := strings.Cut(string(id), "@")
	socket, ok := o.own(named)
	if !ValidPaneID(raw) || named == "" || !ok {
		return serverOps{}, "", "", fmt.Errorf("sessionhost: %q is not a pane id of this host", id)
	}
	return o.server(socket), socket, PaneID(raw), nil
}

// whileLost says what a failure means for the server it came from. One that cannot be read may still hold what it did not find.
// A fleet server nothing listens on took its panes with it; the station and a hook's one server cannot say that.
func (o tmuxOps) whileLost(socket string, err error) error {
	lost := o.lost != nil && o.lost(socket)
	if !lost && o.only == "" && socket != socketIn(o.home) && errors.Is(err, ErrHostUnavailable) && deadServer(err.Error()) {
		said := err
		if s := (saidError{}); errors.As(err, &s) {
			said = s.said
		}
		return saidError{kind: ErrPaneGone, said: said}
	}
	if lost && (errors.Is(err, ErrPaneGone) || errors.Is(err, ErrNoSession)) {
		return fmt.Errorf("%w: %v", ErrHostUnavailable, err)
	}
	return err
}

// sockets is the station and every fleet server socket of the home.
func (o tmuxOps) sockets() []string {
	if o.only != "" {
		return []string{o.only}
	}
	out := []string{socketIn(o.home)}
	dir, present, err := checkTmuxDirOnly(o.home)
	if err != nil || !present {
		return out
	}
	listed, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
	for _, socket := range listed {
		if ownSocket(socket) {
			out = append(out, socket)
		}
	}
	return out
}

// ask has every server at once whether it holds the session; silent is those that did not answer within DefaultReadBound.
func (o tmuxOps) ask(ctx context.Context, sockets []string, name string) (yes, silent []string) {
	errs := make([]error, len(sockets))
	var wg sync.WaitGroup
	for i, socket := range sockets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, DefaultReadBound)
			defer cancel()
			_, errs[i] = o.server(socket).srv.run(call{ctx: ctx, args: []string{"has-session", "-t", "=" + name}})
		}()
	}
	wg.Wait()
	for i, socket := range sockets {
		switch {
		case errs[i] == nil:
			yes = append(yes, socket)
		case !errors.Is(classify(errs[i], false), ErrNoSession):
			silent = append(silent, socket)
		}
	}
	return yes, silent
}

// holder is the one server that has the session. A watching host asks the servers its view lists first,
// so a hung server holds only its own sessions.
func (o tmuxOps) holder(ctx context.Context, name string) (string, error) {
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	var yes, quiet, silent []string // quiet are listed holders that did not answer, silent any other
	if o.listed != nil {
		if listed := o.listed(name); len(listed) > 0 {
			yes, quiet = o.ask(ctx, listed, name)
		}
	}
	if len(yes)+len(quiet) == 0 {
		yes, silent = o.ask(ctx, o.sockets(), name)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A lone hit is no answer beside a quiet listed server, or beside a lost or unread station, which may hold any name.
	if station := socketIn(o.home); len(yes) == 1 && (len(quiet) > 0 ||
		yes[0] != station && (slices.Contains(silent, station) || o.stationLost != nil && o.stationLost())) {
		if err := o.stalls.err(station); err != nil && yes[0] != station {
			return "", err
		}
		return "", fmt.Errorf("%w: %s is on %s, and a server that may hold it too has not answered", ErrHostUnavailable, name, yes[0])
	}
	hits := append(yes, quiet...) // a quiet listed server alone: the view says it is there, and nothing says it is not
	switch {
	case len(hits) == 1:
		return hits[0], nil
	case len(hits) > 1:
		slices.Sort(hits)
		return "", fmt.Errorf("%w: %s is on %s", ErrAmbiguousSession, name, strings.Join(hits, ", "))
	case len(silent) > 0:
		for _, s := range silent {
			if err := o.stalls.err(s); err != nil {
				return "", err
			}
		}
		return "", fmt.Errorf("%w: no server that answered has %s, and %s did not answer", ErrHostUnavailable, name, strings.Join(silent, ", "))
	}
	return "", fmt.Errorf("%w: %s", ErrNoSession, name)
}

// fleetSocket is where spec.Fleet's sessions run; "" is the station.
func (o tmuxOps) fleetSocket(fleet string) (string, error) {
	switch {
	case o.only != "":
		return "", errors.New("sessionhost: a hook's Ops starts no session")
	case fleet == "":
		return socketIn(o.home), nil
	case o.fleets == nil:
		return "", fmt.Errorf("sessionhost: opened without fleets, so no session starts on fleet %q", fleet)
	}
	return FleetSocket(o.home, fleet, o.fleets())
}

// mayLaunch is both launch paths' name check; a silent server holds no launch unless it is the station, the target or listed.
func (o tmuxOps) mayLaunch(name, target string, yes, silent, listed []string) error {
	if len(yes) > 0 {
		return fmt.Errorf("%w: %s", ErrSessionExists, name)
	}
	for _, s := range silent {
		if sameFile(s, socketIn(o.home)) || sameFile(s, target) {
			if err := o.stalls.err(s); err != nil {
				return err
			}
			return fmt.Errorf("%w: %s did not answer", ErrHostUnavailable, s)
		}
	}
	if slices.ContainsFunc(silent, func(s string) bool { return slices.Contains(listed, s) }) {
		return fmt.Errorf("%w: %s", ErrSessionExists, name)
	}
	return nil
}

// startOn starts the session on the server at socket. A fleet server is never started here (tmux -N):
// it must have its bell hook and options before its first session, which only the Set gives it (ADR 0070).
func (o tmuxOps) startOn(ctx context.Context, socket string, spec SessionSpec) (PaneID, error) {
	server := o.server(socket)
	server.srv.noStart = spec.Fleet != ""
	pane, err := server.StartSession(ctx, spec)
	if err != nil {
		text := err.Error()
		switch {
		case strings.Contains(text, "duplicate session"):
			return "", fmt.Errorf("%w: %s", ErrSessionExists, spec.Name)
		case server.srv.noStart && (strings.Contains(text, "no server running") || strings.Contains(text, "error connecting")):
			return "", fmt.Errorf("%w: %v", ErrHostUnavailable, err)
		}
		return "", err
	}
	return encodePane(string(pane), socket), nil
}

func (o tmuxOps) StartSession(ctx context.Context, spec SessionSpec) (PaneID, error) {
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	socket, err := o.fleetSocket(spec.Fleet)
	if err != nil {
		return "", err
	}
	yes, silent := o.ask(ctx, o.sockets(), spec.Name)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := o.mayLaunch(spec.Name, socket, yes, silent, nil); err != nil {
		return "", err
	}
	if spec.Fleet != "" {
		probe, cancel := context.WithTimeout(ctx, DefaultReadBound)
		defer cancel()
		server := o.server(socket).srv
		server.noStart = true
		if _, ok := o.own(socket); !ok {
			return "", fmt.Errorf("%w: %s is not a socket of yours", ErrHostUnavailable, socket)
		}
		if _, err := server.run(call{ctx: probe, args: []string{"list-sessions"}}); err != nil {
			return "", fmt.Errorf("%w: fleet %s has no tmux server running: %v", ErrHostUnavailable, spec.Fleet, err)
		}
	}
	return o.startOn(ctx, socket, spec)
}

func (o tmuxOps) StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error) {
	socket, err := o.holder(ctx, session)
	if err != nil {
		return "", err
	}
	pane, err := o.server(socket).StartPane(ctx, session, spec)
	if err != nil {
		return "", o.whileLost(socket, err)
	}
	return encodePane(string(pane), socket), nil
}

func (o tmuxOps) KillSession(ctx context.Context, name string) error {
	return o.KillTarget(ctx, SessionTarget(name))
}

func (o tmuxOps) KillTarget(ctx context.Context, t Target) error {
	server, socket, target, err := o.where(ctx, t)
	if err != nil {
		return err
	}
	if target.Pane != "" {
		return o.whileLost(socket, server.KillPane(ctx, target.Pane))
	}
	return o.failed(socket, t, server.KillSession(ctx, target.Session))
}

func (o tmuxOps) KillPane(ctx context.Context, id PaneID) error {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return err
	}
	return o.whileLost(socket, server.KillPane(ctx, pane))
}

// HasSession is true for a name on two servers: it is there, though nothing is done by it.
func (o tmuxOps) HasSession(ctx context.Context, name string) (bool, error) {
	_, err := o.holder(ctx, name)
	switch {
	case err == nil || errors.Is(err, ErrAmbiguousSession):
		return true, nil
	case errors.Is(err, ErrNoSession):
		return false, nil
	}
	return false, err
}

// where gives the server of t and t as that server takes it. A named socket is not searched for, only checked.
func (o tmuxOps) where(ctx context.Context, t Target) (serverOps, string, Target, error) {
	if t.Socket != "" {
		if t.Pane != "" {
			return serverOps{}, "", t, fmt.Errorf("sessionhost: pane %q names its own server, so its Target takes no Socket", t.Pane)
		}
		if err := o.ready(ctx); err != nil {
			return serverOps{}, "", t, err
		}
		socket, ok := o.own(t.Socket)
		if !ok {
			return serverOps{}, "", t, fmt.Errorf("%w: %s is not a socket of yours", ErrHostUnavailable, t.Socket)
		}
		return o.server(socket), socket, SessionTarget(t.Session), nil
	}
	if t.Pane != "" {
		server, socket, pane, err := o.at(ctx, t.Pane)
		return server, socket, PaneTarget(pane), err
	}
	socket, err := o.holder(ctx, t.Session)
	if err != nil {
		return serverOps{}, "", t, err
	}
	return o.server(socket), socket, t, nil
}

// failed is whileLost for a Target. A named server that is gone holds no session, which is what a search for the name would say.
func (o tmuxOps) failed(socket string, t Target, err error) error {
	err = o.whileLost(socket, err)
	if said := (saidError{}); t.Socket != "" && errors.Is(err, ErrPaneGone) && errors.As(err, &said) {
		return saidError{kind: ErrNoSession, said: said.said}
	}
	return err
}

func (o tmuxOps) SetOptions(ctx context.Context, t Target, opts []Option) error {
	if len(opts) == 0 {
		return o.ready(ctx)
	}
	server, socket, target, err := o.where(ctx, t)
	if err != nil {
		return err
	}
	return o.failed(socket, t, server.SetOptions(ctx, target, opts))
}

func (o tmuxOps) SetPaneOptionsIf(ctx context.Context, pane PaneID, held map[string]string, opts []Option) (bool, error) {
	server, socket, target, err := o.where(ctx, PaneTarget(pane))
	if err != nil {
		return false, err
	}
	wrote, err := server.SetPaneOptionsIf(ctx, target.Pane, held, opts)
	return wrote, o.failed(socket, PaneTarget(pane), err)
}

func (o tmuxOps) ReadOption(ctx context.Context, t Target, name string) (string, error) {
	server, socket, target, err := o.where(ctx, t)
	if err != nil {
		return "", err
	}
	value, err := server.ReadOption(ctx, target, name)
	return value, o.failed(socket, t, err)
}

func (o tmuxOps) ReadSession(ctx context.Context, name string) (Session, error) {
	socket, err := o.holder(ctx, name)
	if err != nil {
		return Session{}, err
	}
	s, err := o.server(socket).ReadSession(ctx, name)
	if err != nil {
		return Session{}, o.whileLost(socket, err)
	}
	s.Socket = socket
	return encodeRows([]Session{s})[0], nil
}

func (o tmuxOps) ReadSessions(ctx context.Context) ([]Session, error) {
	if err := o.ready(ctx); err != nil {
		return nil, err
	}
	read := func(deadline context.Context, tmux, socket string) ([]Session, error) {
		if err := o.stalls.err(socket); err != nil {
			return nil, err
		}
		both, cancel := context.WithCancel(deadline)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		return readOnce(both, tmux, socket)
	}
	if o.only != "" {
		deadline, cancel := context.WithTimeout(ctx, DefaultReadBound)
		defer cancel()
		rows, err := read(deadline, o.tmux, o.only)
		for i := range rows {
			rows[i].Socket = o.only
		}
		return encodeRows(rows), err
	}
	rows, err := readHome(o.tmux, o.home, DefaultReadBound, read)
	return encodeRows(rows), err
}

func (o tmuxOps) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	return o.EndHarnessOf(ctx, SessionTarget(session), reason, grace)
}

func (o tmuxOps) EndHarnessOf(ctx context.Context, t Target, reason string, grace time.Duration) error {
	if t.Pane != "" {
		return fmt.Errorf("sessionhost: a harness is ended by its session, not by pane %q", t.Pane)
	}
	server, socket, target, err := o.where(ctx, t)
	if err != nil {
		return err
	}
	return o.failed(socket, t, server.EndHarness(ctx, target.Session, reason, grace))
}

func (o tmuxOps) Resize(ctx context.Context, id PaneID, cols, rows int) (Size, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return Size{}, err
	}
	size, err := server.Resize(ctx, pane, cols, rows)
	return size, o.whileLost(socket, err)
}

func (o tmuxOps) ResetSize(ctx context.Context, id PaneID) (Size, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return Size{}, err
	}
	size, err := server.ResetSize(ctx, pane)
	return size, o.whileLost(socket, err)
}

func (o tmuxOps) Grow(ctx context.Context, id PaneID, cols, rows int) (Size, SizeMemo, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return Size{}, SizeMemo{}, err
	}
	// The memo is passed on with an error too: it says whether the window was grown.
	size, memo, err := server.Grow(ctx, pane, cols, rows)
	return size, memo, o.whileLost(socket, err)
}

func (o tmuxOps) RestoreSize(ctx context.Context, id PaneID, memo SizeMemo) (Size, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return Size{}, err
	}
	size, err := server.RestoreSize(ctx, pane, memo)
	return size, o.whileLost(socket, err)
}

func (o tmuxOps) Paste(ctx context.Context, id PaneID, text string, keepLF bool) error {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return err
	}
	return o.whileLost(socket, server.Paste(ctx, pane, text, keepLF))
}

func (o tmuxOps) SendBytes(ctx context.Context, id PaneID, raw []byte) error {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return err
	}
	return o.whileLost(socket, server.SendBytes(ctx, pane, raw))
}

func (o tmuxOps) ReadSessionOption(ctx context.Context, session, name string) (string, error) {
	socket, err := o.holder(ctx, session)
	if err != nil {
		return "", err
	}
	value, err := o.server(socket).ReadSessionOption(ctx, session, name)
	return value, o.whileLost(socket, err)
}

func (o tmuxOps) ReadSessionEnv(ctx context.Context, session, name string) (string, error) {
	socket, err := o.holder(ctx, session)
	if err != nil {
		return "", err
	}
	value, err := o.server(socket).ReadSessionEnv(ctx, session, name)
	return value, o.whileLost(socket, err)
}

func (o tmuxOps) PasteMessage(ctx context.Context, id PaneID, text string) error {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return err
	}
	return o.whileLost(socket, server.PasteMessage(ctx, pane, text))
}

func (o tmuxOps) SendText(ctx context.Context, id PaneID, text string) error {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return err
	}
	return o.whileLost(socket, server.SendText(ctx, pane, text))
}

func (o tmuxOps) SendKey(ctx context.Context, id PaneID, key Key) error {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return err
	}
	return o.whileLost(socket, server.SendKey(ctx, pane, key))
}

func (o tmuxOps) Capture(ctx context.Context, id PaneID) (string, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return "", err
	}
	out, err := server.Capture(ctx, pane)
	return out, o.whileLost(socket, err)
}

func (o tmuxOps) ReadPaneStartCommand(ctx context.Context, id PaneID) (string, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return "", err
	}
	out, err := server.ReadPaneStartCommand(ctx, pane)
	return out, o.whileLost(socket, err)
}

func (o tmuxOps) ReadPanePID(ctx context.Context, id PaneID) (int, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return 0, err
	}
	pid, err := server.ReadPanePID(ctx, pane)
	return pid, o.whileLost(socket, err)
}
