// Package fakehost is a SessionHost held in memory, with no tmux and no process, for testing what sits above the seam.
package fakehost

import (
	"context"
	"fmt"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Host is one in-memory session host.
type Host struct{}

var _ sessionhost.SessionHost = (*Host)(nil)

// New gives a host that Run has not connected yet.
func New() *Host { return &Host{} }

func todo(what string) error { return fmt.Errorf("fakehost: %s not implemented", what) }

// Hook writes the pane's options, as a harness hook does from inside it.
func (h *Host) Hook(pane sessionhost.PaneID, opts ...sessionhost.Option) error { return todo("Hook") }

// Bell rings the pane's bell.
func (h *Host) Bell(pane sessionhost.PaneID) error { return todo("Bell") }

// Exit ends the pane's program with that status.
func (h *Host) Exit(pane sessionhost.PaneID, status int) error { return todo("Exit") }

// Signal ends the pane's program by the signal of that name, "kill" say.
func (h *Host) Signal(pane sessionhost.PaneID, signal string) error { return todo("Signal") }

// Lose drops the host with everything it ran, until Restore.
func (h *Host) Lose() {}

// Restore brings a lost host back, empty.
func (h *Host) Restore() {}

// MissingPane is a pane id that names no pane.
func (h *Host) MissingPane() sessionhost.PaneID { return "" }

// OwnWindowSize is the window-size set on the pane's window itself, "" for none.
func (h *Host) OwnWindowSize(pane sessionhost.PaneID) (string, error) {
	return "", todo("OwnWindowSize")
}

// SetOwnWindowSize sets it, "" for none.
func (h *Host) SetOwnWindowSize(pane sessionhost.PaneID, value string) error {
	return todo("SetOwnWindowSize")
}

func (h *Host) SetPaneBatches(ctx context.Context, batches []sessionhost.PaneBatch) error {
	return todo("SetPaneBatches")
}

func (h *Host) ReadOwnOption(ctx context.Context, pane sessionhost.PaneID, name string) (string, error) {
	return "", todo("ReadOwnOption")
}

func (h *Host) ReadOptions(ctx context.Context, target sessionhost.Target, names []string) (map[string]string, error) {
	return nil, todo("ReadOptions")
}

func (h *Host) ReadPaneSession(ctx context.Context, pane sessionhost.PaneID) (sessionhost.PaneSession, error) {
	return sessionhost.PaneSession{}, todo("ReadPaneSession")
}

func (h *Host) ReadLivePanes(ctx context.Context) ([]sessionhost.LivePane, error) {
	return nil, todo("ReadLivePanes")
}

func (h *Host) StartSession(ctx context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	return "", todo("StartSession")
}

func (h *Host) StartPane(ctx context.Context, session string, spec sessionhost.PaneSpec) (sessionhost.PaneID, error) {
	return "", todo("StartPane")
}

func (h *Host) KillSession(ctx context.Context, name string) error { return todo("KillSession") }

func (h *Host) KillTarget(ctx context.Context, target sessionhost.Target) error {
	return todo("KillTarget")
}

func (h *Host) KillPane(ctx context.Context, pane sessionhost.PaneID) error { return todo("KillPane") }

func (h *Host) HasSession(ctx context.Context, name string) (bool, error) {
	return false, todo("HasSession")
}

func (h *Host) SetOptions(ctx context.Context, target sessionhost.Target, opts []sessionhost.Option) error {
	return todo("SetOptions")
}

func (h *Host) ReadOption(ctx context.Context, target sessionhost.Target, name string) (string, error) {
	return "", todo("ReadOption")
}

func (h *Host) ReadSession(ctx context.Context, name string) (sessionhost.Session, error) {
	return sessionhost.Session{}, todo("ReadSession")
}

func (h *Host) ReadSessions(ctx context.Context) ([]sessionhost.Session, error) {
	return nil, todo("ReadSessions")
}

func (h *Host) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	return todo("EndHarness")
}

func (h *Host) EndHarnessOf(ctx context.Context, target sessionhost.Target, reason string, grace time.Duration) error {
	return todo("EndHarnessOf")
}

func (h *Host) Resize(ctx context.Context, pane sessionhost.PaneID, cols, rows int) (sessionhost.Size, error) {
	return sessionhost.Size{}, todo("Resize")
}

func (h *Host) ResetSize(ctx context.Context, pane sessionhost.PaneID) (sessionhost.Size, error) {
	return sessionhost.Size{}, todo("ResetSize")
}

func (h *Host) Grow(ctx context.Context, pane sessionhost.PaneID, cols, rows int) (sessionhost.Size, sessionhost.SizeMemo, error) {
	return sessionhost.Size{}, sessionhost.SizeMemo{}, todo("Grow")
}

func (h *Host) RestoreSize(ctx context.Context, pane sessionhost.PaneID, memo sessionhost.SizeMemo) (sessionhost.Size, error) {
	return sessionhost.Size{}, todo("RestoreSize")
}

func (h *Host) Paste(ctx context.Context, pane sessionhost.PaneID, text string, keepLF bool) error {
	return todo("Paste")
}

func (h *Host) ReadSessionOption(ctx context.Context, session, name string) (string, error) {
	return "", todo("ReadSessionOption")
}

func (h *Host) PasteMessage(ctx context.Context, pane sessionhost.PaneID, text string) error {
	return todo("PasteMessage")
}

func (h *Host) SendBytes(ctx context.Context, pane sessionhost.PaneID, raw []byte) error {
	return todo("SendBytes")
}

func (h *Host) SendText(ctx context.Context, pane sessionhost.PaneID, text string) error {
	return todo("SendText")
}

func (h *Host) SendKey(ctx context.Context, pane sessionhost.PaneID, key sessionhost.Key) error {
	return todo("SendKey")
}

func (h *Host) Capture(ctx context.Context, pane sessionhost.PaneID) (string, error) {
	return "", todo("Capture")
}

func (h *Host) ReadPaneStartCommand(ctx context.Context, pane sessionhost.PaneID) (string, error) {
	return "", todo("ReadPaneStartCommand")
}

func (h *Host) ReadPanePID(ctx context.Context, pane sessionhost.PaneID) (int, error) {
	return 0, todo("ReadPanePID")
}

func (h *Host) Join(ctx context.Context, pane sessionhost.PaneID) (sessionhost.View, error) {
	return nil, todo("Join")
}

func (h *Host) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, nil }

func (h *Host) Subscribe() (<-chan sessionhost.Event, func()) {
	return make(chan sessionhost.Event), func() {}
}

// Ready is closed from the start, so a caller of the stub gets as far as the first missing behavior.
func (h *Host) Ready() <-chan struct{} {
	ready := make(chan struct{})
	close(ready)
	return ready
}

func (h *Host) Known() bool { return false }

func (h *Host) StationKnown() bool { return false }

func (h *Host) EnsureFleet(ctx context.Context, fleet string) error { return todo("EnsureFleet") }

func (h *Host) AwaitRead(ctx context.Context, fleet string) error { return todo("AwaitRead") }

func (h *Host) ReadFor(fleet string) bool { return false }

func (h *Host) ReadAll() bool { return false }

func (h *Host) TakeLate(name string) bool { return false }

func (h *Host) Sync(ctx context.Context) error { return todo("Sync") }

func (h *Host) SyncSession(ctx context.Context, name string) error { return todo("SyncSession") }

func (h *Host) Unreadable() []string { return nil }

func (h *Host) Run(ctx context.Context) { <-ctx.Done() }
