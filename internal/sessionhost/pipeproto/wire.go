package pipeproto

// The operations a request names.
const (
	OpSubscribe = "subscribe"
	OpSync      = "sync"
	// OpCancel names an earlier request the client has given up on; it has no id and no reply.
	OpCancel               = "cancel"
	OpSetOptions           = "set_options"
	OpSetPaneBatches       = "set_pane_batches"
	OpSetOptionsIf         = "set_options_if"
	OpReadOption           = "read_option"
	OpReadOptions          = "read_options"
	OpReadOwnOption        = "read_own_option"
	OpReadSessionOption    = "read_session_option"
	OpReadSessionEnv       = "read_session_env"
	OpReadPaneSession      = "read_pane_session"
	OpReadLivePanes        = "read_live_panes"
	OpReadPaneStartCommand = "read_pane_start_command"
	OpReadPanePID          = "read_pane_pid"
	OpReadPaneStarted      = "read_pane_started"
	OpReadSession          = "read_session"
	OpReadSessions         = "read_sessions"
	OpStartSession         = "start_session"
	OpStartPane            = "start_pane"
	OpKillSession          = "kill_session"
	OpKillPane             = "kill_pane"
	OpHasSession           = "has_session"
	OpEndHarness           = "end_harness"
	OpResize               = "resize"
	OpResetSize            = "reset_size"
	OpGrow                 = "grow"
	OpRestoreSize          = "restore_size"
	OpPaste                = "paste"
	OpPasteMessage         = "paste_message"
	OpSendBytes            = "send_bytes"
	OpSendText             = "send_text"
	OpSendKey              = "send_key"
	OpCapture              = "capture"
	// OpShutdown ends the host and every program in it.
	OpShutdown = "shutdown"
)

// The messages a host pushes carry one of these in their event field.
const (
	EventSnapshot = "snapshot"
	EventChange   = "change"
	EventReady    = "ready"
	EventLagged   = "lagged"
	EventSynced   = "synced"
	EventPart     = "part"
)

// Socket is the Session.Socket of every row and the server part of every pane id: a host is one server.
const Socket = "host"

// Request is every field a request can carry beside id and op; an operation reads only its own.
type Request struct {
	Session  string            `json:"session,omitempty"`
	Pane     string            `json:"pane,omitempty"`
	Name     string            `json:"name,omitempty"`
	Names    []string          `json:"names,omitempty"`
	Options  []Option          `json:"options,omitempty"`
	Batches  []Batch           `json:"batches,omitempty"`
	Held     map[string]string `json:"held,omitempty"`
	Spec     *SessionSpec      `json:"spec,omitempty"`
	PaneSpec *PaneSpec         `json:"pane_spec,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	GraceMS  int64             `json:"grace_ms,omitempty"`
	Cols     int               `json:"cols,omitempty"`
	Rows     int               `json:"rows,omitempty"`
	Memo     *SizeMemo         `json:"memo,omitempty"`
	Text     string            `json:"text,omitempty"`
	KeepLF   bool              `json:"keep_lf,omitempty"`
	Bytes    []byte            `json:"bytes,omitempty"`
	Key      string            `json:"key,omitempty"`
	// OnlyIfEmpty keeps a host that holds a session or is at work on one.
	OnlyIfEmpty bool `json:"only_if_empty,omitempty"`
}

// Reply is every field a successful reply can carry beside id.
type Reply struct {
	Value       string            `json:"value,omitempty"`
	Values      map[string]string `json:"values,omitempty"`
	Pane        string            `json:"pane,omitempty"`
	PaneSession *PaneSession      `json:"pane_session,omitempty"`
	LivePanes   []LivePane        `json:"live_panes,omitempty"`
	Sessions    []Session         `json:"sessions,omitempty"`
	PID         int               `json:"pid,omitempty"`
	Found       bool              `json:"found,omitempty"`
	Wrote       bool              `json:"wrote,omitempty"`
	// Started is a process's creation time in Unix nanoseconds.
	Started int64     `json:"started,omitempty"`
	Cols    int       `json:"cols,omitempty"`
	Rows    int       `json:"rows,omitempty"`
	Memo    *SizeMemo `json:"memo,omitempty"`
}

type Option struct {
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	IfUnset bool   `json:"if_unset,omitempty"`
	Unset   bool   `json:"unset,omitempty"`
}

type Batch struct {
	Pane     string   `json:"pane"`
	Options  []Option `json:"options,omitempty"`
	CrewOnly bool     `json:"crew_only,omitempty"`
}

type SessionSpec struct {
	Name        string            `json:"name"`
	Dir         string            `json:"dir,omitempty"`
	Options     [][2]string       `json:"options,omitempty"`
	PaneOptions [][2]string       `json:"pane_options,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Unset       []string          `json:"unset,omitempty"`
	Argv        []string          `json:"argv"`
	Anchor      bool              `json:"anchor,omitempty"`
	Fleet       string            `json:"fleet,omitempty"`
}

type PaneSpec struct {
	Name        string            `json:"name"`
	Harness     string            `json:"harness,omitempty"`
	Dir         string            `json:"dir,omitempty"`
	Role        string            `json:"role,omitempty"`
	Access      string            `json:"access,omitempty"`
	LaunchArgs  []string          `json:"launch_args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Unset       []string          `json:"unset,omitempty"`
	Command     []string          `json:"command"`
	PaneOptions [][2]string       `json:"pane_options,omitempty"`
}

type SizeMemo struct {
	BeforeCols int    `json:"before_cols"`
	BeforeRows int    `json:"before_rows"`
	Own        string `json:"own,omitempty"`
	Grown      bool   `json:"grown,omitempty"`
}

type PaneSession struct {
	Session string        `json:"session"`
	Harness string        `json:"harness,omitempty"`
	Panes   []SessionPane `json:"panes,omitempty"`
}

type SessionPane struct {
	ID       string `json:"id"`
	Dead     bool   `json:"dead,omitempty"`
	CrewName string `json:"crew_name,omitempty"`
	Launched string `json:"launched,omitempty"`
	Activity string `json:"activity,omitempty"`
	CrewHeld string `json:"crew_held,omitempty"`
}

type LivePane struct {
	Session    string `json:"session"`
	Harness    string `json:"harness,omitempty"`
	Transcript string `json:"transcript,omitempty"`
	StartCmd   string `json:"start_cmd,omitempty"`
	Statusline string `json:"statusline,omitempty"`
}

// Session is a session as the host holds it: the client derives rows from it, so a host older than the client still serves them.
type Session struct {
	Name    string            `json:"name"`
	Options map[string]string `json:"options,omitempty"`
	// Panes are the ship's first, then each crew boat's.
	Panes []Pane `json:"panes,omitempty"`
}

// Pane is one pane and the window that holds it alone.
type Pane struct {
	ID      string            `json:"id"`
	Num     int               `json:"num"`
	Dir     string            `json:"dir,omitempty"`
	Options map[string]string `json:"options,omitempty"`
	// Window is set on a crew boat's window only.
	Window map[string]string `json:"window,omitempty"`
	Dead   bool              `json:"dead,omitempty"`
	Status int               `json:"status,omitempty"`
	Signal string            `json:"signal,omitempty"`
	// DeadAt is Unix seconds, 0 while the program runs.
	DeadAt int64 `json:"dead_at,omitempty"`
}

// Value is the option as the pane sees it: its own, else its window's, else its session's.
func (s Session) Value(p Pane, name string) string {
	for _, scope := range []map[string]string{p.Options, p.Window} {
		if v, set := scope[name]; set {
			return v
		}
	}
	return s.Options[name]
}

// Change is what one write did: the sessions it left as they now are, and those it ended.
type Change struct {
	Event    string    `json:"event"`
	Sessions []Session `json:"sessions,omitempty"`
	Removed  []string  `json:"removed,omitempty"`
}

// Part is a slice of one pushed message too big for a frame.
type Part struct {
	// ID marks the parts of a reply, which belong to one request.
	ID    *uint64 `json:"id,omitempty"`
	Event string  `json:"event"`
	Data  []byte  `json:"data"`
	Last  bool    `json:"last,omitempty"`
}

// OpJoin turns a fresh connection into one pane's stream.
const OpJoin = "join"

// The events of a join's stream, after which output frames carry JoinStream.
const (
	EventScreen        = "screen"
	EventSize          = "size"
	EventGone          = "gone"
	JoinStream  uint32 = 1
)

// Screen is a pane as it stands where its join's output starts. Screen and Scrollback are styled rows joined by "\n".
type Screen struct {
	Event      string      `json:"event"`
	Screen     string      `json:"screen"`
	Scrollback string      `json:"scrollback,omitempty"`
	Cursor     Cursor      `json:"cursor"`
	Cols       int         `json:"cols"`
	Rows       int         `json:"rows"`
	Modes      ScreenModes `json:"modes"`
}

// Cursor is where the next character goes; X is Cols when a wrap is pending.
type Cursor struct {
	X       int  `json:"x"`
	Y       int  `json:"y"`
	Visible bool `json:"visible,omitempty"`
}

// ScreenModes are the terminal modes a viewer has to start in.
type ScreenModes struct {
	Alternate         bool `json:"alternate,omitempty"`
	ApplicationCursor bool `json:"application_cursor,omitempty"`
	BracketedPaste    bool `json:"bracketed_paste,omitempty"`
	Mouse             bool `json:"mouse,omitempty"`
	Focus             bool `json:"focus,omitempty"`
}

// SizeChange is a joined pane's new size.
type SizeChange struct {
	Event string `json:"event"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}
