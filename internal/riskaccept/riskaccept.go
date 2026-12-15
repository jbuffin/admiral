// Package riskaccept holds the engineer's risk acceptances (ADR 0074): the lists, the record and its API.
package riskaccept

import (
	"errors"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// ErrIDs refuses an accept that names an unknown id or leaves out a current one.
var ErrIDs = errors.New("riskaccept: those are not the risks to accept")

var errNotBuilt = errors.New("riskaccept: not built")

type Risk struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Wording string `json:"wording"`
}

// Risks is the full list for a harness on a platform; none for a harness or platform that has no list.
func Risks(harness, platform string) []Risk { return nil }

type Record struct {
	IDs     []string  `json:"ids"`
	Version string    `json:"version"`
	Date    time.Time `json:"date"`
}

// State is where one fleet, harness and platform stand. Risks is the current list.
type State struct {
	Risks  []Risk   `json:"risks"`
	Record *Record  `json:"record"`
	Counts bool     `json:"counts"`
	New    []string `json:"new"`
}

// Store is the record under Home, read fresh on every call. A nil Now is time.Now; a nil Proven is autopilotgate.Proven.
type Store struct {
	Home   string
	Now    func() time.Time
	Proven func(fleet, harness string) bool
}

func (s *Store) State(fleet, harness, platform string) (State, error) { return State{}, errNotBuilt }

func (s *Store) Accept(fleet, harness, platform string, ids []string, version string) (State, error) {
	return State{}, errNotBuilt
}

func (s *Store) Withdraw(fleet, harness, platform string) error { return errNotBuilt }

// SeeShips keeps the Copilot version each fleet's Copilot ships were last seen running.
func (s *Store) SeeShips(ships []sessionhost.Session) error { return errNotBuilt }
