// Package conversation is Admiral's model of a ship's conversation and the
// adapters that fill it from a harness's own record, which they only read.
package conversation

import (
	"encoding/json"
	"errors"
	"time"
)

// ErrUnreadable means a file has content and none of it parses; a file with only
// metadata lines is an empty conversation, not this.
var ErrUnreadable = errors.New("conversation: nothing in the file can be read")

// ErrUnknownID means Page was asked for items before an id it does not hold.
var ErrUnknownID = errors.New("conversation: no such item id")

// Kind is what an item is.
type Kind string

const (
	KindUser       Kind = "user"
	KindAssistant  Kind = "assistant"
	KindToolCall   Kind = "tool_call" // with its output folded in; a subagent run is one
	KindQuestion   Kind = "question"
	KindTurnEnd    Kind = "turn_end"
	KindCompaction Kind = "compaction"
	KindNotice     Kind = "notice" // a line the harness wrote in the user's turn, not the engineer
	KindRound      Kind = "round"  // the divider that opens a feedback round of a moored ship
	// KindInterrupted marks where the engineer pressed Escape on a turn; it ends the turn like a user message does.
	KindInterrupted Kind = "interrupted"
)

// Item is one thing in a conversation. ID is stable across reads and is the paging
// cursor; a tool call or question keeps its ID when its result arrives.
type Item struct {
	ID       string        `json:"id"`
	Kind     Kind          `json:"kind"`
	At       string        `json:"at,omitempty"`
	Text     string        `json:"text,omitempty"`
	From     string        `json:"from,omitempty"`  // "admiralbot" on a user item AdmiralBot is recorded to have sent
	Parts    []Part        `json:"parts,omitempty"` // of a wake's first prompt that holds AdmiralBot's words
	Meta     bool          `json:"meta,omitempty"`  // a notice the chat's text view does not show
	Tool     *ToolCall     `json:"tool,omitempty"`
	Question *Question     `json:"question,omitempty"`
	Round    int           `json:"round,omitempty"` // of a round divider
	State    string        `json:"state,omitempty"` // of a round divider whose round cannot be shown: none, gone or unreadable
	Whole    bool          `json:"-"`               // of a round divider: its round was read from the start
	Duration time.Duration `json:"-"`               // of a turn end; served as durationMs
}

// Part is a stretch of a user item's text; From is as Item.From.
type Part struct {
	Text string `json:"text"`
	From string `json:"from,omitempty"`
}

func (it Item) MarshalJSON() ([]byte, error) {
	type plain Item
	return json.Marshal(struct {
		plain
		DurationMs int64 `json:"durationMs,omitempty"`
	}{plain(it), it.Duration.Milliseconds()})
}

type ToolCall struct {
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	// Input is what allowing the call approves: a Bash command in full, or a file's path. Never the model's own description of it.
	Input  string `json:"input,omitempty"`
	Output string `json:"output,omitempty"`
	Error  bool   `json:"error,omitempty"`
	Done   bool   `json:"done"`
	// Live is set on a call the app-server told of; only those carry Approving.
	Live bool `json:"live,omitempty"`
	// Approving marks the one call an approval the server is waiting on names, so a card shows what allowing approves.
	Approving bool `json:"approving,omitempty"`
	// Answerable is set while the ship's ui-server holds an open permission handle for the call.
	Answerable bool `json:"answerable,omitempty"`
	// CallID is the harness's id for the call, which a prompt's handle names; it is not served.
	CallID string `json:"-"`
}

type Question struct {
	// Header is the short chip the harness puts over the question, where it records one.
	Header  string   `json:"header,omitempty"`
	Text    string   `json:"text"`
	Options []Option `json:"options,omitempty"`
	// MultiSelect questions take several answers.
	MultiSelect bool   `json:"multiSelect,omitempty"`
	Answer      string `json:"answer,omitempty"`
	Pending     bool   `json:"pending"`
	// Fields are a Copilot form's fields in schema order; a question of Options alone has none.
	Fields []Field `json:"fields,omitempty"`
	// Unanswerable is one line saying why only the terminal can answer this question; empty when the card can.
	Unanswerable string `json:"unanswerable,omitempty"`
	// ToolCallID is the Copilot call that asked, for finding its answer handle.
	ToolCallID string `json:"-"`
}

// FieldKind is how a form field is filled in.
type FieldKind string

const (
	FieldChoice  FieldKind = "choice"  // one of Choices
	FieldChoices FieldKind = "choices" // several of Choices
	FieldBoolean FieldKind = "boolean"
	FieldText    FieldKind = "text"
	FieldNumber  FieldKind = "number" // Integer when only whole numbers fit
	FieldUnknown FieldKind = "unknown"
)

// Field is one property of a Copilot form's requestedSchema.
type Field struct {
	Name     string    `json:"name"`
	Title    string    `json:"title,omitempty"`
	Kind     FieldKind `json:"kind"`
	Required bool      `json:"required"`
	Integer  bool      `json:"integer,omitempty"`
	Choices  []Choice  `json:"choices,omitempty"`
}

// Choice is one value a choice field takes: Value is what the answer sends, Label what the card shows.
type Choice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// TextOnly is the chat's view: user and assistant text and the notices it shows.
func TextOnly(it Item) bool {
	return it.Kind == KindUser || it.Kind == KindAssistant || it.Kind == KindInterrupted || (it.Kind == KindNotice && !it.Meta)
}
