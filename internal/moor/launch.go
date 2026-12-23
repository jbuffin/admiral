package moor

import "time"

// Boat is one crew boat a ship has or had.
type Boat struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// LaunchRecord is a ship that has a tmux session or lost it, kept in $ADMIRAL_HOME/launched/<name>.json.
type LaunchRecord struct {
	Record
	Dir          string   `json:"dir"`
	Socket       string   `json:"socket"`
	Conversation string   `json:"conversation"`
	Effort       string   `json:"effort"`
	ExtraArgs    []string `json:"extra_args,omitempty"`
	LaunchText   string   `json:"launch_text"`
	Note         string   `json:"note"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason"`
	CrewBoats    []Boat   `json:"crew_boats,omitempty"`
	Autopilot    bool     `json:"autopilot"`
	Scout        bool     `json:"scout"`
	Context      string   `json:"context,omitempty"`
	Crew         []string `json:"crew,omitempty"`
	Member       string   `json:"member,omitempty"`
	Drafting     bool     `json:"drafting"`
	Restricted   bool     `json:"restricted"`
	Event        bool     `json:"event"`
	Promoted     bool     `json:"promoted"`
	// OwnSession is set when the launch chose its own session name.
	OwnSession bool     `json:"own_session"`
	PromptKey  string   `json:"prompt_key,omitempty"`
	LaunchPRs  []string `json:"launch_prs,omitempty"`
	// Unknown names the fields a record made from a running session could not learn.
	Unknown []string  `json:"unknown,omitempty"`
	Ended   bool      `json:"ended"`
	LostAt  time.Time `json:"lost_at"`
}

// WriteLaunch replaces the ship's launch record.
func WriteLaunch(home string, r LaunchRecord) error { return nil }

// ListLaunches reads every launch record.
func ListLaunches(home string) ([]LaunchRecord, error) { return nil, nil }
