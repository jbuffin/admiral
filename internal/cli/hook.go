package cli

import (
	"encoding/json"
	"errors"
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
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Hook never fails: a harness treats a hook's exit code and output as its own signal.
func Hook(args []string, std IO) error {
	if len(args) == 0 {
		return nil
	}
	pane := sessionhost.CurrentPane()
	// Codex's chat shares these event names but not Claude Code's context format.
	claudeChat := os.Getenv("ADMIRAL_CHAT_HARNESS") == "claude"
	if claudeChat {
		if context := chatContext(args[0], os.Getenv("ADMIRAL_HOME"), os.Getenv("ADMIRAL_CHAT_FLEET")); context != "" {
			_, _ = io.WriteString(std.Out, context)
		}
	}
	if pane == "" {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(std.In, 1<<20))
	var p hookPayload
	valid := json.Unmarshal(raw, &p) == nil
	now := time.Now().UTC()
	call := sessionhost.SetPaneCall(pane, sessionhost.ActivityOption, now.Format(time.RFC3339))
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
			call = sessionhost.Join(call,
				sessionhost.StateCall(pane, w.reason, w.ifUnset, w.state),
				sessionhost.UnsetPaneCall(pane, crewHeldOption))
		}
		if w.crewHeld {
			call = sessionhost.Join(call, sessionhost.SetPaneCall(pane, crewHeldOption, "1"))
		}
		if w.flagLead != "" {
			call = sessionhost.Join(call,
				sessionhost.StateCall(w.flagLead, stopWrite.reason, stopWrite.ifUnset, stopWrite.state),
				sessionhost.UnsetPaneCall(w.flagLead, crewHeldOption))
		}
		call = sessionhost.Join(call, mon,
			subagentCall(pane, args[0], p, now),
			transcriptCall(pane, args[0], p, now),
			chatPromptCall(pane, args[0], os.Getenv("ADMIRAL_CHAT_FLEET"), now),
			rolloutsCall(pane, args[0], p),
			// Last, so a failure here can't undo the writes before it.
			crewTranscriptCall(pane, args[0], p))
		recordPermission(pane, args[0], p)
	}
	_ = sessionhost.WriteCurrent(call)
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
	out, err := tmuxOut(sessionhost.PaneOptionCall(pane, sessionhost.ReasonOption)...)
	if err != nil {
		return "question"
	}
	return strings.TrimSpace(out)
}

func tmuxOut(args ...string) (string, error) { return sessionhost.ReadCurrent(args...) }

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
func subagentCall(pane, event string, p hookPayload, now time.Time) []string {
	var cur []sessionhost.Subagent
	harness := ""
	switch event {
	case "sessionStart", "ShipSessionStart":
		if !newLeadSession(event, p) {
			return nil
		}
		return sessionhost.UnsetPaneCall(pane, sessionhost.SubagentsOption)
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
			harness, _ = tmuxOut(sessionhost.CurrentHarnessCall(pane)...)
			if harness == "codex" {
				return nil
			}
		}
		raw, err := tmuxOut(sessionhost.PaneOptionCall(pane, sessionhost.SubagentsOption)...)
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
		return sessionhost.UnsetPaneCall(pane, sessionhost.SubagentsOption)
	}
	return sessionhost.SetPaneCall(pane, sessionhost.SubagentsOption, next)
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
func monitorCall(pane, event string, p hookPayload) (call []string, held bool) {
	switch {
	case monitorID(event, p) != "":
	case event == "Stop" && slices.ContainsFunc(p.BackgroundTasks, func(t backgroundTask) bool { return t.Status == "running" }):
	case event == "Stop" && p.BackgroundTasks != nil:
		return sessionhost.UnsetPaneCall(pane, monitorsOption), false
	default:
		return nil, false
	}
	raw, err := tmuxOut(sessionhost.PaneOptionCall(pane, monitorsOption)...)
	if err != nil {
		return nil, false
	}
	cur := strings.Fields(raw)
	next, held := monitorList(event, p, cur)
	switch {
	case slices.Equal(next, cur):
		return nil, held
	case len(next) == 0:
		return sessionhost.UnsetPaneCall(pane, monitorsOption), held
	}
	return sessionhost.SetPaneCall(pane, monitorsOption, strings.Join(next, " ")), held
}

// transcriptCall writes time, source and path in one option so a reader never sees
// a torn pair; the .jsonl ending keeps it from ending in tmux's ";" separator.
func transcriptCall(pane, event string, p hookPayload, now time.Time) []string {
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
	return sessionhost.SetPaneCall(pane, sessionhost.TranscriptOption, stamp+" "+source+" "+path)
}

var copilotSessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// copilotChatTranscript is a Copilot chat session's events file, "" for anything but a chat with a home of its own.
func copilotChatTranscript(chatFleet, copilotHome, id string) string {
	if chatFleet == "" || !filepath.IsAbs(copilotHome) || !copilotSessionID.MatchString(id) {
		return ""
	}
	return filepath.Join(copilotHome, "session-state", id, "events.jsonl")
}

// chatPromptCall stamps each prompt of a fleet's chat; a freeform launch's idempotency key is built from the stamp.
func chatPromptCall(pane, event, chatFleet string, now time.Time) []string {
	if event != "UserPromptSubmit" && event != "userPromptSubmitted" || chatFleet == "" {
		return nil
	}
	return sessionhost.SetPaneCall(pane, sessionhost.Prefix+sessionhost.ChatPromptOpt, strconv.FormatInt(now.UnixNano(), 10))
}

// rolloutsCall keeps every rollout a Codex pane starts, since /new and a resume each begin one whose
// tokens the next does not hold. It reads nothing for other events, paths and harnesses.
func rolloutsCall(pane, event string, p hookPayload) []string {
	path := p.TranscriptPath
	if event != "SessionStart" || !sessionhost.RolloutPathOK(path) {
		return nil
	}
	if h, err := tmuxOut(sessionhost.CurrentHarnessCall(pane)...); err != nil || strings.TrimSpace(h) != "codex" {
		return nil
	}
	cur, err := tmuxOut(sessionhost.PaneOptionCall(pane, sessionhost.RolloutsOption)...)
	if err != nil {
		return nil
	}
	cur = strings.TrimSpace(cur)
	next := sessionhost.AppendRollout(cur, path)
	if next == cur {
		return nil
	}
	return sessionhost.SetPaneCall(pane, sessionhost.RolloutsOption, next)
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
	const sep = sessionhost.RowSeparator
	out, err := tmuxOut(sessionhost.SessionPanesCall(pane)...)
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
	for _, line := range strings.Split(out, "\n") {
		c := strings.Split(line, sep)
		if len(c) != 6 {
			continue
		}
		if c[2] == "" && c[5] != "" {
			lead = c[0]
		}
		if c[0] == pane {
			own = true
			f.ThisIsCrew = c[2] != ""
		} else if c[2] != "" {
			crew = append(crew, row{c[0], crewPaneFact{Dead: c[1] == "1", HasActivity: c[4] != "", Launched: c[3]}})
		}
	}
	if !own {
		return crewFacts{CrewReadFailed: true}
	}
	if f.ThisIsCrew {
		if lead == "" {
			return f
		}
		_, _ = tmuxOut(sessionhost.SetPaneCall(pane, sessionhost.StateOption, sessionhost.CrewIdle)...)
	}
	for _, r := range crew {
		if !r.fact.Dead {
			r.fact.State, _ = tmuxOut(sessionhost.PaneOptionCall(r.id, sessionhost.StateOption)...)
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
func crewTranscriptCall(pane, event string, p hookPayload) []string {
	path := p.TranscriptPath
	if event == "agentStop" && p.lead() && p.TranscriptCopilot != "" {
		path = p.TranscriptCopilot
	}
	if !paneID.MatchString(pane) || !sessionhost.ValidCrewTranscriptPath(path) {
		return nil
	}
	return sessionhost.CrewTranscriptCall(pane, path)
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
