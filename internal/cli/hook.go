package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/brief"
	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/ledger"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// Hook never fails: a harness treats a hook's exit code and output as its own signal.
func Hook(args []string, std IO) error {
	if len(args) == 0 {
		return nil
	}
	// A missing tmux fails each call below by itself, and the permission log is kept without it.
	run := startPaneRun()
	defer run.end(std.Err)
	ops, id, err := sessionhost.OpenFromEnv(run.open)
	pane := string(id)
	if err != nil {
		warnLocator(std.Err, err)
		pane = sessionhost.CurrentPane()
	}
	// Codex's chat shares these event names but not Claude Code's context format.
	claudeChat := os.Getenv("ADMIRAL_CHAT_HARNESS") == "claude"
	if claudeChat {
		if context := chatContext(args[0], os.Getenv("ADMIRAL_HOME"), os.Getenv("ADMIRAL_CHAT_FLEET")); context != "" {
			_, _ = io.WriteString(std.Out, context)
		}
	}
	writeShipNote(args[0], std.Out)
	if pane == "" {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(std.In, 1<<20))
	var p hookPayload
	valid := json.Unmarshal(raw, &p) == nil
	now := time.Now().UTC()
	own := sessionhost.ActivityOptions(now)
	var later []sessionhost.PaneBatch
	// Only Copilot names this event and sets the variable; a risk acceptance records the version.
	if v := riskaccept.Semver(os.Getenv("COPILOT_CLI_BINARY_VERSION")); v != "" && args[0] == "sessionStart" {
		own = append(own, set(sessionhost.CopilotVersionOption, v)...)
	}
	if valid {
		w := hookDecision(args[0], p)
		mon, held := monitorCall(pane, args[0], p)
		if w == stopWrite && held {
			w = hookWrite{}
		}
		if w.unlessAsking {
			w = keepsQuestion(w, paneReason(pane))
		}
		if w == stopWrite {
			w = leadDecision(args[0], p, readCrewFacts(pane, now))
		}
		if w.state != "" {
			own = append(own, sessionhost.StateOptions(w.reason, w.ifUnset, w.state)...)
			own = append(own, unset(crewHeldOption)...)
			own = append(own, unset(sessionhost.CrewDoneOption)...)
		}
		own = append(own, raisedStamp(args[0], p, w, now)...)
		if w.crewHeld {
			own = append(own, set(crewHeldOption, "1")...)
		}
		if w.flagLead != "" {
			later = append(later, sessionhost.PaneBatch{Pane: sessionhost.PaneID(w.flagLead),
				Options: slices.Concat(sessionhost.StateOptions(stopWrite.reason, stopWrite.ifUnset, stopWrite.state), unset(crewHeldOption), set(sessionhost.CrewDoneOption, "1"))})
		}
		later = append(later, sessionhost.PaneBatch{Pane: id, Options: slices.Concat(mon,
			subagentCall(pane, args[0], p, now),
			transcriptCall(pane, args[0], p, now),
			chatPromptCall(pane, args[0], os.Getenv("ADMIRAL_CHAT_FLEET"), now),
			conversationCall(pane, args[0], os.Getenv("ADMIRAL_CHAT_FLEET"), p, now),
			rolloutsCall(pane, args[0], p))},
			// Last, so a failure here can't undo the writes before it.
			sessionhost.PaneBatch{Pane: id, CrewOnly: true, Options: crewTranscriptCall(pane, args[0], p)})
		recordPermission(pane, args[0], p)
	}
	if ops != nil {
		// No deadline on a tmux: the harness bounds its own hook.
		ctx, cancel := run.bound(0)
		defer cancel()
		run.note(ops.SetPaneBatches(ctx, append([]sessionhost.PaneBatch{{Pane: id, Options: own}}, later...)))
	}
	return nil
}

// warnLocator says why a pane's command runs no tmux. It goes to stderr, with no exit status: stdout is the harness's.
func warnLocator(w io.Writer, err error) {
	if errors.Is(err, sessionhost.ErrLocator) {
		_, _ = fmt.Fprintln(w, "admiral:", err)
	}
}

// raisedStamp records when a Copilot prompt was raised, unconditionally, so an earlier prompt's end never reads as this one's.
func raisedStamp(event string, p hookPayload, w hookWrite, now time.Time) []sessionhost.Option {
	switch {
	case event == "userPromptSubmitted" && w.state == "working":
		return []sessionhost.Option{{Name: sessionhost.OptRaised, Unset: true}}
	// An answered question may not be in the transcript yet, where it would read as one a hook hid.
	case event == "postToolUse" && p.ToolNameCopilot == "ask_user":
		return []sessionhost.Option{{Name: sessionhost.OptRaised, Unset: true}, {Name: sessionhost.OptAnswered, Value: strconv.FormatInt(now.UnixMilli(), 10)}}
	case (event == "notification" || event == "preToolUse") && w.state == "needs_you":
		at := now.UnixMilli()
		var written int64
		if json.Unmarshal(p.Timestamp, &written) == nil && written > 0 {
			at = written
		}
		return []sessionhost.Option{{Name: sessionhost.OptRaised, Value: strconv.FormatInt(at, 10)}}
	}
	return nil
}

// keepsQuestion drops a subagent's working write while the pane's reason says the lead asks its own question.
func keepsQuestion(w hookWrite, reason string) hookWrite {
	if reason == "question" || reason == "permission:AskUserQuestion" {
		return hookWrite{}
	}
	w.unlessAsking = false
	return w
}

// paneReason is the pane's recorded reason; an unreadable pane reads as asking, so a failed read never undoes a question.
func paneReason(pane string) string {
	out, err := ownOption(pane, sessionhost.ReasonOption)
	if err != nil {
		return "question"
	}
	return strings.TrimSpace(out)
}

// paneRead runs one call on the pane's host: on a tmux each within a deadline of its own.
func paneRead[T any](read func(context.Context, sessionhost.Ops) (T, error)) (T, error) {
	ops, _, err := sessionhost.OpenFromEnv(running.open)
	if err != nil {
		var none T
		return none, err
	}
	ctx, cancel := running.bound(sessionhost.CurrentDeadline)
	defer cancel()
	v, err := read(ctx, ops)
	running.note(err)
	return v, err
}

// ownOption does not fall back to the window's and the session's option.
func ownOption(pane, option string) (string, error) {
	return paneRead(func(ctx context.Context, ops sessionhost.Ops) (string, error) {
		return ops.ReadOwnOption(ctx, sessionhost.PaneID(pane), bare(option))
	})
}

// paneHarness is inherited: a crew boat's harness is set on its window.
func paneHarness(pane string) (string, error) {
	return paneRead(func(ctx context.Context, ops sessionhost.Ops) (string, error) {
		return ops.ReadOption(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), bare(sessionhost.HarnessOption))
	})
}

func paneSession(pane string) (sessionhost.PaneSession, error) {
	return paneRead(func(ctx context.Context, ops sessionhost.Ops) (sessionhost.PaneSession, error) {
		return ops.ReadPaneSession(ctx, sessionhost.PaneID(pane))
	})
}

// bare is an option's name as Ops takes it, without the prefix it adds itself.
func bare(option string) string { return strings.TrimPrefix(option, sessionhost.Prefix) }

func set(option, value string) []sessionhost.Option {
	return []sessionhost.Option{{Name: bare(option), Value: value}}
}

func unset(option string) []sessionhost.Option { return sessionhost.UnsetOptions(bare(option)) }

type hookPayload struct {
	ToolName              string          `json:"tool_name"`         // Claude Code
	ToolNameCopilot       string          `json:"toolName"`          // Copilot
	NotificationType      string          `json:"notification_type"` // Claude Code, Copilot
	AgentID               string          `json:"agentId"`           // Copilot: set inside a subagent
	AgentTypeCopilot      string          `json:"agentType"`         // Copilot
	SubagentID            string          `json:"agent_id"`          // Claude Code, Codex: SubagentStart and SubagentStop
	SubagentType          string          `json:"agent_type"`        // Claude Code, Codex
	TranscriptPath        string          `json:"transcript_path"`   // Claude Code, Codex: any event (null reads "")
	TranscriptCopilot     string          `json:"transcriptPath"`    // Copilot: a lead agentStop's, for a crew boat
	Source                string          `json:"source"`            // SessionStart (Claude Code: startup, resume, clear, compact; Copilot: new, resume)
	SessionIDCopilot      string          `json:"sessionId"`         // Copilot: any event
	ToolResponse          json.RawMessage `json:"tool_response"`
	ToolInput             json.RawMessage `json:"tool_input"`             // Claude Code, Codex
	PermissionSuggestions json.RawMessage `json:"permission_suggestions"` // Claude Code: PermissionRequest
	Cwd                   string          `json:"cwd"`
	Timestamp             json.RawMessage `json:"timestamp"` // Copilot: Unix milliseconds
	// A nil slice is "absent" and an empty one is `[]`: Codex's Stop sends none,
	// which tells it from Claude's.
	BackgroundTasks []backgroundTask `json:"background_tasks"`
}

// A Monitor is type "shell", like a background Bash: only its id tells them apart.
type backgroundTask struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	AgentType string `json:"agent_type"`
}

// ifUnset keeps a reason already set: a notification is Claude's second word on
// a prompt that PermissionRequest named.
type hookWrite struct {
	state, reason string
	ifUnset       bool
	crewHeld      bool
	flagLead      string
	// unlessAsking drops the write while the pane waits on the lead's own question (see keepsQuestion).
	unlessAsking bool
}

// hookDecision keeps only a tool name or notification type in a reason, and only
// as a safe token: nothing else of the payload is stored.
func hookDecision(event string, p hookPayload) hookWrite {
	switch event {
	case "PermissionRequest":
		return hookWrite{state: "needs_you", reason: withToken("permission", p.ToolName)}
	case "PreToolUse", "PostToolUse", "PostToolUseFailure":
		// A background subagent keeps running tools while the lead waits on a question; its hooks must not undo that.
		// They do clear a prompt of the subagent's own that the engineer answered in the terminal.
		if p.SubagentID != "" {
			return hookWrite{state: "working", unlessAsking: true}
		}
		if event != "PreToolUse" {
			return hookWrite{state: "working"}
		}
		if p.ToolName == "AskUserQuestion" {
			return hookWrite{state: "needs_you", reason: "question"}
		}
		return hookWrite{state: "working"}
	case "UserPromptSubmit", "postToolUse":
		return hookWrite{state: "working"}
	case "Interrupt":
		// Codex runs this hook as it aborts the turn, so it is idle at its prompt: the same as a Stop, and it covers an Esc typed in the terminal.
		return stopWrite
	case "Notification", "notification":
		if p.NotificationType == "permission_prompt" || p.NotificationType == "elicitation_dialog" {
			return hookWrite{state: "needs_you", reason: withToken("notification", p.NotificationType), ifUnset: true}
		}
	case "Stop":
		// Only a subagent or an agent-team teammate holds the turn open; a
		// background shell doesn't. A running Monitor holds it too, but only
		// its recorded id tells it from a shell (monitorCall).
		for _, t := range p.BackgroundTasks {
			if t.Status == "running" && (t.Type == "subagent" || t.Type == "teammate") {
				return hookWrite{}
			}
		}
		return stopWrite
	case "preToolUse":
		if p.ToolNameCopilot == "ask_user" {
			return hookWrite{state: "needs_you", reason: "question"}
		}
	case "agentStop":
		if p.lead() {
			return stopWrite
		}
	case "userPromptSubmitted":
		if p.lead() {
			return hookWrite{state: "working"}
		}
	}
	return hookWrite{}
}

func withToken(prefix, token string) string {
	if sessionhost.SafeToken.MatchString(token) {
		return prefix + ":" + token
	}
	return prefix
}

var stopWrite = hookWrite{state: "needs_you", reason: "stop"}

// launchWindow counts a crew pane with no hook yet as working, since `crew
// launch` writes no state (ADR 0007).
const launchWindow = 10 * time.Second

func safeID(s string) string {
	if sessionhost.SafeToken.MatchString(s) {
		return s
	}
	return ""
}

// Ids and types come from the payload, so an id that is not a safe token is
// dropped and a type that is not one is stored as "". A stop finishes an entry
// instead of removing it; nothing from a payload but id, type, kind and times is kept.
func subagentList(event string, p hookPayload, harness string, cur []sessionhost.Subagent, now time.Time) []sessionhost.Subagent {
	stamp := now.Format(time.RFC3339)
	listed := func(id string) int {
		for i, a := range cur {
			if a.ID == id {
				return i
			}
		}
		return -1
	}
	add := func(l []sessionhost.Subagent, e sessionhost.Subagent) []sessionhost.Subagent {
		if e.ID == "" || slices.ContainsFunc(l, func(a sessionhost.Subagent) bool { return a.ID == e.ID }) {
			return l
		}
		return sessionhost.AddSubagent(l, e)
	}
	finish := func(l []sessionhost.Subagent, i int) []sessionhost.Subagent {
		if l[i].End != "" {
			return l
		}
		out := append([]sessionhost.Subagent(nil), l...)
		out[i].End = stamp
		return out
	}
	finishAll := func() []sessionhost.Subagent {
		out := cur
		for i := range out {
			out = finish(out, i)
		}
		return out
	}
	switch event {
	case "SubagentStart":
		return add(cur, sessionhost.Subagent{ID: safeID(p.SubagentID), Type: safeID(p.SubagentType), Start: stamp, Kind: sessionhost.KindSubagent})
	case "subagentStart":
		return add(cur, sessionhost.Subagent{ID: safeID(p.AgentID), Type: safeID(p.AgentTypeCopilot), Start: stamp, Kind: sessionhost.KindSubagent})
	case "SubagentStop", "subagentStop":
		id := p.SubagentID
		if event == "subagentStop" {
			id = p.AgentID
		}
		if id = safeID(id); id != "" {
			if i := listed(id); i >= 0 {
				return finish(cur, i)
			}
		}
	case "agentStop", "userPromptSubmitted":
		if p.lead() {
			return finishAll()
		}
	case "sessionStart", "ShipSessionStart":
		if newLeadSession(event, p) {
			return nil
		}
	case "PostToolUse":
		if id := monitorTaskID(event, p); id != "" {
			return add(cur, sessionhost.Subagent{ID: id, Start: stamp, Kind: sessionhost.KindMonitor})
		}
	case "Stop":
		// Codex's Stop has no background_tasks and must not touch the list.
		// Without a harness, a present background_tasks (even []) is Claude's.
		if harness != "claude" && (harness != "" || p.BackgroundTasks == nil) {
			return cur
		}
		out := cur
		byID := map[string]backgroundTask{}
		for _, t := range p.BackgroundTasks {
			byID[safeID(t.ID)] = t
		}
		for i, a := range out {
			if t, ok := byID[a.ID]; !ok || t.Status != "running" {
				out = finish(out, i)
			}
		}
		for _, t := range p.BackgroundTasks {
			id := safeID(t.ID)
			running := t.Status == "running"
			switch t.Type {
			case "subagent", "teammate":
				if running {
					out = add(out, sessionhost.Subagent{ID: id, Type: safeID(t.AgentType), Start: stamp, Kind: t.Type})
				}
			case "shell":
				e := sessionhost.Subagent{ID: id, Start: stamp, Kind: sessionhost.KindShell}
				if !running {
					e.End = stamp
				}
				out = add(out, e)
			}
		}
		return out
	}
	return cur
}

// newLeadSession is a start whose list is a past session's; resume and compact keep it.
func newLeadSession(event string, p hookPayload) bool {
	if event == "sessionStart" {
		return p.Source == "new"
	}
	return event == "ShipSessionStart" && (p.Source == "startup" || p.Source == "clear")
}

func (p hookPayload) lead() bool { return p.AgentID == "" }

// subagentCall writes nothing when a tmux read fails.
func subagentCall(pane, event string, p hookPayload, now time.Time) []sessionhost.Option {
	var cur []sessionhost.Subagent
	harness := ""
	switch event {
	case "sessionStart", "ShipSessionStart":
		if !newLeadSession(event, p) {
			return nil
		}
		return unset(sessionhost.SubagentsOption)
	case "agentStop", "userPromptSubmitted":
		if !p.lead() {
			return nil
		}
		fallthrough
	case "SubagentStart", "SubagentStop", "subagentStart", "subagentStop", "Stop", "PostToolUse":
		if event == "PostToolUse" && monitorTaskID(event, p) == "" {
			return nil
		}
		if event == "Stop" {
			harness, _ = paneHarness(pane)
			if harness == "codex" {
				return nil
			}
		}
		raw, err := ownOption(pane, sessionhost.SubagentsOption)
		if err != nil {
			return nil
		}
		cur = sessionhost.DecodeSubagents(raw)
	default:
		return nil
	}
	next := sessionhost.EncodeSubagents(subagentList(event, p, harness, cur, now))
	switch {
	case next == sessionhost.EncodeSubagents(cur):
		return nil
	case next == "":
		return unset(sessionhost.SubagentsOption)
	}
	return set(sessionhost.SubagentsOption, next)
}

const monitorsOption = sessionhost.MonitorsOption

const maxMonitors = 64

// monitorID skips a persistent Monitor: only one with a timeout is sure to wake
// the session again.
func monitorID(event string, p hookPayload) string {
	id, persistent := monitorResponse(event, p)
	if persistent {
		return ""
	}
	return id
}

// monitorTaskID is a Monitor's id, persistent or not.
func monitorTaskID(event string, p hookPayload) string {
	id, _ := monitorResponse(event, p)
	return id
}

func monitorResponse(event string, p hookPayload) (id string, persistent bool) {
	if event != "PostToolUse" || p.ToolName != "Monitor" {
		return "", false
	}
	var r struct {
		TaskID     string `json:"taskId"`
		Persistent bool   `json:"persistent"`
	}
	if json.Unmarshal(p.ToolResponse, &r) != nil {
		return "", false
	}
	return safeID(r.TaskID), r.Persistent
}

// A Stop held by a running Monitor waits for the Monitor's event, which wakes the
// session, not for the engineer.
func monitorList(event string, p hookPayload, cur []string) (next []string, held bool) {
	if id := monitorID(event, p); id != "" {
		if slices.Contains(cur, id) {
			return cur, false
		}
		// A full list drops its oldest id, so a new Monitor is always kept.
		if len(cur) >= maxMonitors {
			cur = cur[len(cur)-maxMonitors+1:]
		}
		return append(append([]string(nil), cur...), id), false
	}
	if event != "Stop" || p.BackgroundTasks == nil {
		return cur, false
	}
	for _, id := range cur {
		if slices.ContainsFunc(p.BackgroundTasks, func(t backgroundTask) bool { return t.ID == id && t.Status == "running" }) {
			next = append(next, id)
		}
	}
	return next, len(next) > 0
}

// monitorCall writes nothing and holds nothing when the tmux read fails.
func monitorCall(pane, event string, p hookPayload) (writes []sessionhost.Option, held bool) {
	switch {
	case monitorID(event, p) != "":
	case event == "Stop" && slices.ContainsFunc(p.BackgroundTasks, func(t backgroundTask) bool { return t.Status == "running" }):
	case event == "Stop" && p.BackgroundTasks != nil:
		return unset(monitorsOption), false
	default:
		return nil, false
	}
	raw, err := ownOption(pane, monitorsOption)
	if err != nil {
		return nil, false
	}
	cur := strings.Fields(raw)
	next, held := monitorList(event, p, cur)
	switch {
	case slices.Equal(next, cur):
		return nil, held
	case len(next) == 0:
		return unset(monitorsOption), held
	}
	return set(monitorsOption, strings.Join(next, " ")), held
}

// transcriptCall writes time, source and path in one option so a reader never sees
// a torn pair; the .jsonl ending keeps it from ending in tmux's ";" separator.
func transcriptCall(pane, event string, p hookPayload, now time.Time) []sessionhost.Option {
	path := p.TranscriptPath
	switch event {
	case "SessionStart":
	case "sessionStart":
		// Copilot's sessionStart names no transcript: the chat's home holds one directory per session id.
		path = copilotChatTranscript(os.Getenv("ADMIRAL_CHAT_FLEET"), os.Getenv("COPILOT_HOME"), p.SessionIDCopilot)
	default:
		return nil
	}
	if !sessionhost.ValidTranscriptPath(path) {
		return nil
	}
	source := safeID(p.Source)
	if source == "" {
		source = "unknown"
	}
	stamp := strconv.FormatInt(now.UnixNano(), 10)
	if source == "clear" {
		// The size now is where the clear falls: by Admiral's next read the next message may be in the file.
		if info, err := os.Stat(path); err == nil {
			stamp += "," + strconv.FormatInt(info.Size(), 10)
		} else if errors.Is(err, fs.ErrNotExist) {
			stamp += ",0"
		}
	}
	return set(sessionhost.TranscriptOption, stamp+" "+source+" "+path)
}

var copilotSessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// conversationCall notes the conversation a ship's lead harness is in, apart from the transcript option, which stays on
// the launch's own id. A chat and a crew boat have no launch record to follow it.
func conversationCall(pane, event, chatFleet string, p hookPayload, now time.Time) []sessionhost.Option {
	source, id := safeID(p.Source), ""
	switch event {
	case "ShipSessionStart":
		id, _ = transcriptfs.SessionIDFor("claude", p.TranscriptPath)
	case "sessionStart":
		id = p.SessionIDCopilot
	case "userPromptSubmitted":
		source, id = "prompt", p.SessionIDCopilot
	}
	if chatFleet != "" || !p.lead() || !transcriptfs.IsSessionID(id) {
		return nil
	}
	cur, err := paneRead(func(ctx context.Context, ops sessionhost.Ops) (map[string]string, error) {
		return ops.ReadOptions(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), []string{"crew-name", sessionhost.OptConversation})
	})
	if err != nil || cur["crew-name"] != "" {
		return nil
	}
	if f := strings.Fields(cur[sessionhost.OptConversation]); len(f) == 3 && f[2] == id {
		return nil
	}
	if source == "" {
		source = "unknown"
	}
	return set(sessionhost.ConversationOption, strconv.FormatInt(now.UnixNano(), 10)+" "+source+" "+id)
}

// copilotChatTranscript is a Copilot chat session's events file, "" for anything but a chat with a home of its own.
func copilotChatTranscript(chatFleet, copilotHome, id string) string {
	if chatFleet == "" || !filepath.IsAbs(copilotHome) || !copilotSessionID.MatchString(id) {
		return ""
	}
	return filepath.Join(copilotHome, "session-state", id, "events.jsonl")
}

// chatPromptCall stamps each prompt of a fleet's chat; a freeform launch's idempotency key is built from the stamp.
func chatPromptCall(pane, event, chatFleet string, now time.Time) []sessionhost.Option {
	if event != "UserPromptSubmit" && event != "userPromptSubmitted" || chatFleet == "" {
		return nil
	}
	return set(sessionhost.Prefix+sessionhost.ChatPromptOpt, strconv.FormatInt(now.UnixNano(), 10))
}

// rolloutsCall keeps every rollout a Codex pane starts, since /new and a resume each begin one whose
// tokens the next does not hold. It reads nothing for other events, paths and harnesses.
func rolloutsCall(pane, event string, p hookPayload) []sessionhost.Option {
	path := p.TranscriptPath
	if event != "SessionStart" || !sessionhost.RolloutPathOK(path) {
		return nil
	}
	if h, err := paneHarness(pane); err != nil || strings.TrimSpace(h) != "codex" {
		return nil
	}
	cur, err := ownOption(pane, sessionhost.RolloutsOption)
	if err != nil {
		return nil
	}
	cur = strings.TrimSpace(cur)
	next := sessionhost.AppendRollout(cur, path)
	if next == cur {
		return nil
	}
	return set(sessionhost.RolloutsOption, next)
}

// A lead held by a Monitor isn't marked crew-held: the Monitor wakes it.
const crewHeldOption = sessionhost.CrewHeldOption

type crewFacts struct {
	ThisIsCrew     bool   // $TMUX_PANE is in a crew window
	CrewWorking    bool   // some live crew pane of the session, other than this one, is working
	CrewReadFailed bool   // the list-panes read of the crew errored
	RestingLead    string // for a crew pane: the lead whose Stop waited on the crew, once none works
}

// leadDecision: the last crew boat to go idle flags its lead, which nothing else
// would wake. A failed crew read keeps the plain rule: a missed chime is worse.
func leadDecision(event string, p hookPayload, f crewFacts) hookWrite {
	w := hookDecision(event, p)
	if w != stopWrite || f.CrewReadFailed {
		return w
	}
	switch {
	case f.ThisIsCrew:
		return hookWrite{state: sessionhost.CrewIdle, flagLead: f.RestingLead}
	case f.CrewWorking:
		return hookWrite{crewHeld: true}
	}
	return w
}

type crewPaneFact struct {
	Dead        bool
	State       string // the pane's own @admiral-state
	HasActivity bool   // @admiral-activity is set
	Launched    string // the window's @admiral-launched, RFC 3339
}

// A dead pane keeps its state, so it must never count as working.
func crewPaneWorking(f crewPaneFact, now time.Time) bool {
	switch {
	case f.Dead:
		return false
	case f.State == "working":
		return true
	case f.HasActivity || f.State != "":
		return false
	}
	t, err := time.Parse(time.RFC3339, f.Launched)
	return err == nil && now.Sub(t) < launchWindow
}

// readCrewFacts has a crew pane write its own idle before reading the others: of
// two boats that stop together, the later read sees both idle.
func readCrewFacts(pane string, now time.Time) crewFacts {
	found, err := paneSession(pane)
	if err != nil {
		return crewFacts{CrewReadFailed: true}
	}
	var f crewFacts
	own, lead := false, ""
	type row struct {
		id   string
		fact crewPaneFact
	}
	var crew []row
	for _, r := range found.Panes {
		id := string(r.ID)
		if r.CrewName == "" && r.CrewHeld != "" {
			lead = id
		}
		if id == pane {
			own = true
			f.ThisIsCrew = r.CrewName != ""
		} else if r.CrewName != "" {
			crew = append(crew, row{id, crewPaneFact{Dead: r.Dead, HasActivity: r.Activity != "", Launched: r.Launched}})
		}
	}
	if !own {
		return crewFacts{CrewReadFailed: true}
	}
	if f.ThisIsCrew {
		if lead == "" {
			return f
		}
		_, _ = paneRead(func(ctx context.Context, ops sessionhost.Ops) (struct{}, error) {
			return struct{}{}, ops.SetPaneBatches(ctx, []sessionhost.PaneBatch{{Pane: sessionhost.PaneID(pane), Options: set(sessionhost.StateOption, sessionhost.CrewIdle)}})
		})
	}
	for _, r := range crew {
		if !r.fact.Dead {
			r.fact.State, _ = ownOption(r.id, sessionhost.StateOption)
		}
		if crewPaneWorking(r.fact, now) {
			f.CrewWorking = true
			break
		}
	}
	if f.ThisIsCrew && !f.CrewWorking {
		f.RestingLead = lead
	}
	return f
}

// paneID is the only $TMUX_PANE form the nested command takes.
var paneID = regexp.MustCompile(`^%[0-9]+$`)

// crewTranscriptCall's path needs no escaping: ValidCrewTranscriptPath refused
// every character that would need it.
func crewTranscriptCall(pane, event string, p hookPayload) []sessionhost.Option {
	path := p.TranscriptPath
	if event == "agentStop" && p.lead() && p.TranscriptCopilot != "" {
		path = p.TranscriptCopilot
	}
	if !paneID.MatchString(sessionhost.TmuxPane(pane)) || !sessionhost.ValidCrewTranscriptPath(path) {
		return nil
	}
	return set(sessionhost.CrewTranscriptOption, path)
}

// chatContext is the stdout a fleet's chat hook prints for event, in the form Claude Code adds to context; "" when
// there is nothing to say. It only reads files.
func chatContext(event, home, fleet string) string {
	if home == "" || !chatlog.Valid(fleet) {
		return ""
	}
	var text string
	switch event {
	case "PreCompact":
		// Plain stdout on exit 0 is appended to the compaction's instructions; Claude Code has no JSON form for it.
		return preCompactText(home, fleet)
	case "SessionStart":
		text = readBrief(home, fleet)
	}
	if text == "" {
		return ""
	}
	raw, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": text}})
	if err != nil {
		return ""
	}
	return string(raw) + "\n"
}

// writeShipNote gives a Codex or Copilot ship its ship note at its existing SessionStart command, so Codex's hook trust holds.
func writeShipNote(event string, w io.Writer) {
	// Both chat variables, since a chat that inherits a ship's ADMIRAL_SHIP is still a chat.
	if os.Getenv("ADMIRAL_CHAT_HARNESS") != "" || os.Getenv("ADMIRAL_CHAT_FLEET") != "" ||
		(event != "sessionStart" && event != "SessionStart") {
		return
	}
	note := shipNoteText()
	switch {
	case note == "":
	case event == "SessionStart":
		writeSessionStartContext(w, note)
	default:
		// Only Copilot spells the event this way, and it reads a top-level key.
		if raw, err := json.Marshal(map[string]string{"additionalContext": note}); err == nil {
			_, _ = fmt.Fprintln(w, string(raw))
		}
	}
}

// preCompactText asks a compaction to keep the instructions, open commitments and open notes; "" when the files are missing or unreadable.
func preCompactText(home, fleet string) string {
	if memoryTooBig(home, fleet) {
		return ""
	}
	l := ledger.New(home, time.Now)
	instr, err := l.Instructions(fleet)
	if err != nil {
		return ""
	}
	entries, err := l.Notes(fleet)
	if err != nil {
		return ""
	}
	cs, err := l.Commitments(fleet)
	if err != nil {
		return ""
	}
	commitments := make([]brief.Commitment, 0, len(cs))
	for _, c := range cs {
		commitments = append(commitments, brief.Commitment{ID: c.ID, Text: c.Text, Trigger: c.Trigger.Kind, Subject: c.Trigger.Subject, Action: c.Action, TS: c.TS, Waiting: c.Waiting})
	}
	notes := make([]brief.Note, 0, len(entries))
	for _, e := range entries {
		notes = append(notes, brief.Note{ID: e.ID, Text: e.Text, Via: e.Via, TS: e.TS})
	}
	text := brief.PreCompact(instr, notes, commitments)
	if text == "" {
		return ""
	}
	return text + "\n"
}

// maxMemoryFile bounds what the PreCompact hook reads: the files are capped by the server, so one over it is damage,
// and a Go out-of-memory exit is status 2, which blocks the compaction.
const maxMemoryFile = 4 << 20

func memoryTooBig(home, fleet string) bool {
	dir, err := chatlog.OpenFleetDir(home, fleet, false)
	if err != nil {
		return false
	}
	defer dir.Close()
	for _, name := range []string{"ledger.jsonl", "instructions.md"} {
		if fi, err := dir.Lstat(name); err == nil && fi.Size() > maxMemoryFile {
			return true
		}
	}
	return false
}

// readBrief is the fleet's brief.md; "" when it is missing, not a plain file or unreadable.
func readBrief(home, fleet string) string {
	dir, err := chatlog.OpenFleetDir(home, fleet, false)
	if err != nil {
		return ""
	}
	defer dir.Close()
	f, err := dir.Open("brief.md")
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1<<16))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
