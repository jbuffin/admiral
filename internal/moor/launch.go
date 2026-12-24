package moor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
)

// Boat is one crew boat a ship has or had.
type Boat struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// LaunchRecord is a ship that has a tmux session or lost it, kept in $ADMIRAL_HOME/launched/<session>.json.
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
	MemberArgs   []string `json:"member_args,omitempty"`
	Drafting     bool     `json:"drafting"`
	Restricted   bool     `json:"restricted"`
	Event        bool     `json:"event"`
	Promoted     bool     `json:"promoted"`
	// OwnSession is set when the fleet's or the launch's extra args chose the harness conversation.
	OwnSession bool   `json:"own_session"`
	PromptKey  string `json:"prompt_key,omitempty"`
	// WakeText is what a person or AdmiralBot typed to the wake that launched the ship.
	WakeText string `json:"wake_text,omitempty"`
	// Layers is the pull request of each layer of a stack order.
	Layers    []string `json:"layers,omitempty"`
	LaunchPRs []string `json:"launch_prs,omitempty"`
	// By, PR, Stack and OnInstruction say what started the latest launch.
	By            string `json:"by,omitempty"`
	PR            string `json:"pr,omitempty"`
	Stack         bool   `json:"stack,omitempty"`
	OnInstruction bool   `json:"on_instruction,omitempty"`
	// Unknown names the fields a record made from a running session could not learn.
	Unknown []string  `json:"unknown,omitempty"`
	Ended   bool      `json:"ended"`
	LostAt  time.Time `json:"lost_at"`
	// Worktree says the session ran in a worktree of its own.
	Worktree bool `json:"worktree,omitempty"`
	// Resuming holds the loss a Resume is undoing until the harness writes its first sign.
	Resuming time.Time `json:"resuming"`
	// ResumeStopped says Admiral wrote the needs_you state of a Resume that gave no prompt, so it is not that sign.
	ResumeStopped bool `json:"resume_stopped,omitempty"`
	ResumeFailed  bool `json:"resume_failed,omitempty"`
	// FailedExit is how a Resume's harness exited when it ended before that sign.
	FailedExit *int `json:"failed_exit,omitempty"`
	// FailedSignal is what killed it, and then FailedExit is no exit code.
	FailedSignal string `json:"failed_signal,omitempty"`
	// FailedAt dates that failure's outcome, so a restart finds its line in the right month.
	FailedAt time.Time `json:"failed_at"`
	// FromEvent marks a ship an accepted event proposal started, which no other field says.
	FromEvent bool `json:"from_event,omitempty"`
	// Handed says a hand to Commodore launched this round, from the ref in LaunchText.
	Handed bool `json:"handed,omitempty"`
	// Wake is what a wake's prompt was made of, for sending it again.
	Wake *WakeLaunch `json:"wake,omitempty"`
}

// WakeLaunch is a wake's prompt less its context document, which is built again when it is sent again.
type WakeLaunch struct {
	Resume string `json:"resume,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// WithDoc says the document followed the prompt; with no Prompt, the ship was told to wait after it.
	WithDoc bool `json:"with_doc,omitempty"`
	// Stack is the stack an Answer all reviews run was started on.
	Stack string `json:"stack,omitempty"`
}

func launchDir(home string) string { return filepath.Join(home, "launched") }

// WriteLaunch replaces the ship's launch record.
func WriteLaunch(home string, r LaunchRecord) error { return writeJSON(launchDir(home), r.Session, r) }

// ListLaunches reads every launch record.
func ListLaunches(home string) ([]LaunchRecord, error) {
	return readAll(launchDir(home), func(r LaunchRecord) string { return r.Name })
}

// ReadLaunch reads the session's launch record; false when it has none.
func ReadLaunch(home, session string) (LaunchRecord, bool, error) {
	var r LaunchRecord
	if err := checkName(session); err != nil {
		return r, false, err
	}
	b, err := savefile.ReadFile(filepath.Join(launchDir(home), session+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return LaunchRecord{}, false, err
	}
	return r, true, nil
}

// RemoveLaunch removes the session's launch record; one already gone is no error.
func RemoveLaunch(home, session string) error {
	if err := checkName(session); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(launchDir(home), session+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
