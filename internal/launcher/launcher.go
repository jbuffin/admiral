// Package launcher starts a ship: it checks the order, builds the harness's command line and
// environment, and creates the tmux session with its @admiral-* options already set.
package launcher

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/standing"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/codexpane"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conpty"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/repofinder"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/skillindex"
)

// FleetLaunchQuery marks a launch a paired station relays in this station's own fleet, so an order it names is this station's.
const FleetLaunchQuery = "fleet_launch"

// MergeCheckedQuery marks a launch with auto_merge that a paired station relays after checking its engineer's merge token; the owner trusts it only with this mark, since an older station relays the field unchecked.
const MergeCheckedQuery = "merge_checked"

// SentOrder is an order as its station sends it to the station that runs it.
type SentOrder struct {
	Text  string `json:"text"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Repo  string `json:"repo"`
	View  string `json:"view"`
	// Layers is the pull request of each layer of a stack order, which only its own station can read.
	Layers []string `json:"layers,omitempty"`
}

// OrderAsk is a launch of one of this station's orders on another station.
type OrderAsk struct {
	Source, OrderID string
	Stack, Anyway   bool
	// Station is the station that will run the ship; StationName names it in a refusal.
	Station, StationName string
	// ByFleet is the fleet of the AdmiralBot asking, empty for the engineer; a refusal hides other fleets' ships from it.
	ByFleet string
}

// UncheckedURL is a link in a launch's text whose state could not be looked up.
type UncheckedURL struct {
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

// ChatShip is a ship started on another station, as the launching station's chat line shows it.
type ChatShip struct {
	Session, Name, Title, FirstLaunched string
	// Station is the paired station the ship runs on; empty when it is this one.
	Station string
}

// OrderClaim holds an order for a launch on another station; exactly one of the three outcomes is called.
type OrderClaim struct {
	// OrderID is the id the launch carries: a stack launch's is the stack's URL.
	OrderID string
	Order   SentOrder
	// Sent is that station starting the ship, Refused its error status, Unanswered no answer at all.
	Sent       func(session string)
	Refused    func()
	Unanswered func()
}

type Request struct {
	Fleet   string `json:"fleet"`
	Harness string `json:"harness"`
	Dir     string `json:"dir"`
	Clone   bool   `json:"clone"` // sent with no Dir: the server clones the order's repo and launches there
	// CloneRepo is the repo the form showed; a Clone launch whose derived repo differs is refused.
	CloneRepo string `json:"clone_repo"`
	Skill     Skill  `json:"skill"`
	Source    string `json:"source"`
	OrderID   string `json:"order_id"`
	Text      string `json:"text"`
	Note      string `json:"note"` // Just launch only: optional text sent before the order
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	// Crew names the members the launch pins; only a Commodore launch may carry any.
	Crew []string `json:"crew"`
	// Member launches the ship as this crew member; only a Just launch may carry one.
	Member string `json:"member"`
	// Title and URL are set by the server from the source's order, never by the client.
	Title string `json:"-"`
	URL   string `json:"-"`
	// Link is the link the titler picked from a ship's first prompt, carried into its later rounds. It claims nothing.
	Link string `json:"-"`
	// Issues is every issue of a slice launch; URL is the first. A client may name them, never the URL.
	Issues []string `json:"issues"`
	Panel  string   `json:"-"`
	// Order is the resolved order a paired station sends; nobody else's is read.
	Order *SentOrder `json:"order"`
	// OrderStation is the station holding the order's source, when that is not this one.
	OrderStation string `json:"-"`
	// LaunchingStation and LaunchingFleet name the paired station and its fleet that launched this ship across a fleet link; only a station caller's launch sets them.
	LaunchingStation string `json:"-"`
	LaunchingFleet   string `json:"-"`
	// SentByStation names the paired station whose request this launch is, across a link or into this station's own fleet.
	SentByStation string `json:"-"`
	// ChatMessage is the id of the chat message the launch answers; it keys the launch as chat:<id>.
	ChatMessage string `json:"chat_message"`
	// Anyway gives a chat launch a fresh key so the same message can launch twice; on the engineer's order or issue launch it also allows a second ship on one a ship holds.
	Anyway bool `json:"anyway"`
	// Stack launches on the GitHub stack OrderID's layer sits in, not on the layer.
	Stack bool `json:"stack"`
	// ChatKey is a woken ship's stored chat key, which a wake carries over as it is.
	ChatKey string `json:"-"`
	// PromptKey is the engineer chat turn a scout AdmiralBot launches answers; scouts of one turn report together.
	PromptKey string `json:"-"`
	// ByFleet is the fleet AdmiralBot launches for; empty for the engineer. It shapes a refusal's wording only.
	ByFleet string `json:"-"`
	// Autopilot runs the ship under the guard with ADMIRAL_LOW_STAKES=advisor, counted against the global cap.
	Autopilot bool `json:"autopilot"`
	// AutoMerge has Admiral merge the ship's pull request once GitHub allows it and no check is failing or running; only the merge token or AdmiralBot may set it.
	AutoMerge bool `json:"auto_merge"`
	// Scout is an autopilot ship that reads and reports back, changing nothing: its guard is in scout mode.
	Scout bool `json:"scout"`
	// Drafting makes this a drafting ship: With you, in its own worktree, and told where to write the campaign's ref.
	Drafting  bool     `json:"drafting"`
	ExtraArgs []string `json:"-"`
	// PRs are the pull requests a woken ship carries from its mooring; they are confirmed already.
	PRs []string `json:"-"`
	// Resources are held while the ship is underway or needs you; a hand launch holds none.
	Resources []string `json:"resources"`
	// Name and Session relaunch a moored ship under its own identity instead of a picked name; Round is
	// the feedback round it starts.
	Name    string `json:"-"`
	Session string `json:"-"`
	Round   int    `json:"-"`
	// ResumeConversation is the conversation id (Codex's thread id) the launch resumes in place of starting a new one.
	ResumeConversation string `json:"-"`
	// KeepShipFiles keeps what the ship of this name already wrote, for a relaunch of that same ship.
	KeepShipFiles bool `json:"-"`
	// MemberArgs are the model flags Member resolved to at first launch, which a Resume passes again.
	MemberArgs []string `json:"-"`
	// InWorktree says the session ran in a worktree, so a relaunch without it is refused.
	InWorktree bool
	// Prompt, when set, is the harness's prompt verbatim: a wake's resume text already carries its skill invocation.
	Prompt string `json:"-"`
	// Bare makes Prompt the harness's prompt even when empty, with no skill invocation: a wake with no resume text.
	Bare bool `json:"-"`
	// Context is a woken ship's context document: the launch writes it beside the report and names it in ADMIRAL_CONTEXT.
	Context string `json:"-"`
	// Before runs after the name is held, just before the session is made, with the validated checkout; its error refuses the launch.
	Before func(dir string) error `json:"-"`
	// Words is what a person or AdmiralBot typed to a wake, already built into Prompt.
	Words string `json:"-"`
	// By and PR say what started a round, for the `woken` event.
	By string `json:"-"`
	PR string `json:"-"`
	// RelaunchOf is when the lost ship this launch starts over was lost, zero for any other launch.
	RelaunchOf time.Time `json:"-"`
	// LostLine ends a relaunch's prompt, saying the earlier conversation is gone.
	LostLine string `json:"-"`
	// Handed marks a Hand to Commodore's launch, and Wake a wake's: what the launch record keeps of each.
	Handed bool             `json:"-"`
	Wake   *moor.WakeLaunch `json:"-"`
	// WokenVia stamps the `woken` event with the actor that woke the ship, apart from the ship's own via.
	WokenVia string `json:"-"`
	// BotSent is where AdmiralBot's words are in a wake's prompt, for the `woken` record.
	BotSent *conversation.Sent `json:"-"`
	// Via is "admiralbot" when AdmiralBot made the launch, and the ship carries it.
	Via string `json:"-"`
	// FirstLaunched is the ship's first launch stamp, carried through a wake or a hand; empty on a fresh launch.
	FirstLaunched string `json:"-"`
	// RoutineKey is routine:<id>: a routine's ship holds it, so a second launch of the routine is refused while the ship is listed.
	RoutineKey string `json:"-"`
	// CommitmentKey is commitment:<id>: a commitment's ship holds it, so a second launch of the commitment is refused while the ship is listed.
	CommitmentKey string `json:"-"`
	// QuietGate makes an autopilot launch check the guard and the advisor without posting an Inbox notice when it refuses.
	QuietGate bool `json:"-"`
	// Unattended marks a launch no one asked for in the moment (a routine run, a commitment, a feedback round); only the quota hold reads it.
	Unattended bool `json:"-"`
	// OnInstruction marks a launch AdmiralBot makes on the engineer's instruction in the chat; set only by the launch route from the caller's token, never from the body.
	OnInstruction bool `json:"-"`
	// Reason is the one line AdmiralBot gives for a chat launch, shown in the chat as the launch line.
	Reason string `json:"reason"`
	// TriggerID is the id of the trigger-log record the launch answers; the `launched` outcome points at it.
	TriggerID string `json:"-"`
	// WorkerLaunched marks a ship started by an outside event, which gets the fleet's Guidance in its prompt.
	WorkerLaunched bool `json:"-"`
	// FromEvent marks a ship whose launch record carries an outside event, an accepted proposal's included; only the scheduler sets it.
	FromEvent bool `json:"-"`
	// Restricted launches the ship on the restricted profile at this level; empty is a normal launch.
	Restricted standing.Restricted `json:"-"`
	// EventText is the raw event; an event ship reads it from a file, never from its prompt.
	EventText string `json:"-"`
	// Template is the routine's launch text, the start of an event ship's prompt.
	Template string `json:"-"`
	// EventURL is the PR or issue URL of the event that started the ship; only the scheduler sets it.
	EventURL string `json:"-"`
	// LaunchPRs are the PR URLs a sourceless launch's text names; only the ship service sets them.
	LaunchPRs []string `json:"-"`
	// StartFrom starts the ship from a restricted ship's work: its own clone, with Branch of Clone as the start.
	StartFrom *StartFrom `json:"-"`
}

// Resume reports the relaunch of a lost ship in the conversation it had.
func (r Request) Resume() bool { return r.KeepShipFiles && r.ResumeConversation != "" }

// Relaunch reports a lost ship started over under its own name, in a new conversation.
func (r Request) Relaunch() bool { return !r.RelaunchOf.IsZero() }

// KeepsOwnClaims reports a launch of a ship Admiral has had before, which its own holds and claims must not refuse.
func (r Request) KeepsOwnClaims() bool { return r.Round > 0 || r.Resume() || r.Relaunch() }

// KeepsRecordedOrder reports a launch that takes the order as the ship carried it and never reads its source again. A
// relaunch reads this station's own ordinary order again at round 0.
func (r Request) KeepsRecordedOrder() bool {
	return r.Round > 0 || r.Resume() || r.Relaunch() && (r.Source == "" || r.Stack || r.OrderStation != "")
}

// StartFrom names the restricted clone and the branch a promoted ship starts from. Tip is the commit the caller read
// (empty for an uncommitted diff); the launch fails when the work it reads again is not that.
type StartFrom struct{ Clone, Branch, Tip string }

// Automated reports a launch a routine, a commitment or an event asked for.
func (r Request) Automated() bool {
	return r.RoutineKey != "" || r.CommitmentKey != "" || r.EventURL != ""
}

// eventShip is a normal ship an outside event started, which works in its own clone with the event in a file.
func (r Request) eventShip() bool {
	return r.Restricted == "" && r.WorkerLaunched && (r.EventText != "" || r.Template != "")
}

// startedByEvent is every ship the server refuses a message from as an outside event's, so none is told how to send one.
func (r Request) startedByEvent() bool { return r.FromEvent || r.eventShip() }

// ChatOption is the chat:<fleet>:<id> key the ship stores, so a fleet's message ids never meet another's;
// an anyway launch stores none, so it never holds its message.
func (r Request) ChatOption() string {
	if r.ChatKey != "" {
		return r.ChatKey
	}
	if id := strings.TrimSpace(r.ChatMessage); id != "" && !r.Anyway {
		return "chat:" + r.Fleet + ":" + id
	}
	return ""
}

// Skill is the order's skill: Commodore, a named one, or none (Just launch).
type Skill struct {
	Kind string `json:"kind"` // "commodore", "skill" or "none"
	Name string `json:"name"`
}

// AutopilotCapText opens the 409 a launch gets when autopilot is at its cap.
const AutopilotCapText = "autopilot is at its cap"

type Error struct {
	Status int
	Msg    string
	// Wait is set on a refusal that a later try can clear, and holds what the engineer reads while the ship waits.
	Wait string
	// Cause says which refusal this is when a caller acts on the kind, not the text: one of the Cause constants.
	Cause string
	// HeldBy is the session of the ship holding what a CauseIssueHeld refusal names; empty when only a launch in flight holds it.
	HeldBy string
	// HeldStation and HeldStationID are the name and ID of the other station holding it; empty for this station's own claim.
	HeldStation, HeldStationID string
	// Fleet, Harness and Platform name the record a CauseRiskUnaccepted refusal asks the engineer to accept.
	Fleet, Harness, Platform string
}

// Body is the refusal's JSON body: the holder goes with a held issue, the record to accept with a risk refusal, and any other refusal is its error alone.
func (e *Error) Body() map[string]string {
	body := map[string]string{"error": e.Msg}
	var extra map[string]string
	switch e.Cause {
	case CauseIssueHeld:
		extra = map[string]string{"cause": e.Cause, "held_by": e.HeldBy, "held_station": e.HeldStation, "held_station_id": e.HeldStationID}
	case CauseRiskUnaccepted:
		extra = map[string]string{"cause": e.Cause, "fleet": e.Fleet, "harness": e.Harness, "platform": e.Platform}
	case CauseClosedURLs, CauseNoConversation, CauseHostOutdated:
		extra = map[string]string{"cause": e.Cause}
	default:
		return body
	}
	for k, v := range extra {
		if v != "" {
			body[k] = v
		}
	}
	return body
}

// Why a launch was refused, for a caller that handles each differently.
const (
	CauseCap       = "global_cap"
	CauseQuota     = "quota_hold"
	CauseResources = "resources"
	CauseHost      = "host_unknown"
	// CauseHostOutdated is a session host too old to use, which only restarting it clears.
	CauseHostOutdated = "host_outdated"
	CauseRoutineHeld  = "routine_busy"
	CauseIssueHeld    = "issue_held"
	// CauseAlreadyLaunched: the commitment, chat message or order already has a ship, so a held copy of it has nothing left to start.
	CauseAlreadyLaunched = "already_launched"
	// CauseRiskUnaccepted: nobody has accepted the harness's risks for the fleet on this station.
	CauseRiskUnaccepted = "risk_unaccepted"
	// CauseNoConversation refuses a resume whose conversation the harness no longer has.
	CauseNoConversation = "no_conversation"
	// CauseClosedURLs: the launch names a pull request or issue that is merged or closed.
	CauseClosedURLs = "closed_urls"
)

func (e *Error) Error() string { return e.Msg }

func refuse(status int, format string, a ...any) *Error {
	return &Error{Status: status, Msg: fmt.Sprintf(format, a...)}
}

type Launched struct {
	Session string
	Options map[string]string // without the @admiral- prefix
	// Socket and Conversation are where the session started and the conversation it opened or resumed, if known.
	Socket, Conversation string
	// Restricted, Event and Promoted say which profile the ship runs; OwnSession that its arguments chose the conversation.
	Restricted, Event, Promoted, OwnSession bool
	MemberArgs                              []string
}

// Fleets is what a launch needs from the session host over the Fleet servers.
type Fleets interface {
	EnsureFleet(ctx context.Context, fleet string) error
	// AwaitRead waits for the fleet's server, and only up to a bound for the others.
	AwaitRead(ctx context.Context, fleet string) error
	Snapshot() (sessions []sessionhost.Session, lost map[string]bool)
	// Unreadable is the sessions a server holds whose rows it could not read.
	Unreadable() []string
	// SyncSocket reads one server's view again.
	SyncSocket(ctx context.Context, socket string) error
}

var _ Fleets = sessionhost.SessionHost(nil)

type Launcher struct {
	Tmux string // the tmux binary
	// Pipe is true where ships run on a session host's pipe: there is no tmux, and Ops reaches them all.
	Pipe bool
	// Unavailable is why the session host cannot be readied; nil where it can.
	Unavailable error
	// LineLength measures a session host pane's command line; nil measures it as Windows composes it.
	LineLength func(argv []string) int
	Socket     string
	// Ops is the session host's calls. Crew windows need it; a start without one reaches the server it picked.
	Ops sessionhost.Ops
	// Sessions lists the host's ships, whose names count as taken beside tmux's own list.
	// Transitional: nil leaves only tmux's list, and goes once every caller sets it.
	Sessions func() ([]sessionhost.Session, error)
	Home     string // $ADMIRAL_HOME
	Port     string // the port Admiral listens on; the chat's ADMIRAL_PORT
	Build    string // this Admiral's version and commit, recorded on a chat session
	// BeforeChat runs just before the chat's session is created, when the launcher's
	// checks have passed: the chat service withdraws that fleet's old chat questions there.
	BeforeChat func(fleet string)
	Config     func() *config.Config
	// rollouts holds where each Codex thread's rollout was last found.
	rollouts sync.Map
	// A kept session's name is never picked, so a launch cannot clear its inbox.
	Kept func(session string) bool
	// A name another station's ship holds is never picked, so one list never shows two ships under it.
	Elsewhere func() map[string]bool
	// AutopilotGate decides whether a crew launch may carry autopilot mode. It lives
	// outside this package because the Inbox it writes to imports the launcher.
	AutopilotGate func(fleet config.Fleet, harness string) error
	// ScoutGate decides whether a crew launch from a scout may run on the boat's harness; nil refuses it.
	ScoutGate func(fleet config.Fleet, harness string) error
	// Warn gets what a launch as a crew member left out (a dropped model, ignored skills, a bad note file);
	// the server log when nil.
	Warn func(msg string)
	// Guidance is a fleet's Guidance text; a worker-launched ship's prompt carries it.
	Guidance func(fleet string) (string, error)
	// Checkouts makes a restricted ship's own checkout; nil refuses a restricted launch.
	Checkouts Checkouts
	// Worktrees makes the worktree a no-skill ship works in; nil runs it in the checkout.
	Worktrees Worktrees
	// Fleets starts a launch on its fleet's own tmux server; nil starts it on Socket.
	Fleets Fleets
	GOOS   string            // the host the sandbox placeholders are written for; empty is this host, and a test sets it
	isFile func(string) bool // whether the host has a file; nil asks the disk, and a test sets it

	// EnsureTimeout bounds the wait for that server; zero is ten seconds.
	EnsureTimeout time.Duration

	own launchState
	// shared is the state of the launcher this one was copied from by On; nil on an original.
	shared *launchState
}

// launchState is what a launcher and every copy On made of it share.
type launchState struct {
	mu sync.Mutex // one name pick at a time, so two launches don't pick one name
	// picked is the sessions of launches that the live names don't show yet.
	picked map[string]*nameHold
	crews  sync.Map // socket → *sync.Mutex
}

func (l *Launcher) state() *launchState {
	if l.shared != nil {
		return l.shared
	}
	return &l.own
}

// crewLock is one lock per server, so a hung server holds only its own crew windows.
func (l *Launcher) crewLock() *sync.Mutex {
	mu, _ := l.state().crews.LoadOrStore(l.Socket, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// Checkouts makes the checkout a restricted ship works in.
type Checkouts interface {
	// Make returns the path of a new checkout of dir for the session, on branch admiral/<session>.
	Make(home, session, dir string) (path string, err error)
}

// Checked is a request that passed CheckSpec: the checkout is cleaned and Commodore resolved.
type Checked struct {
	Req   Request
	Fleet config.Fleet
	Dock  config.Harness
	Skill string
	Opts  [][2]string
	// Exe is the dock's resolved executable.
	Exe string
	// Pins, MemberArgs and MemberPrompt are what a crew launch resolved; Warnings is what it left out.
	Pins         []pinnedFile
	MemberArgs   []string
	MemberPrompt *string
	Warnings     []string
}

// CheckSpec runs every refusal of Launch that needs no live capacity, so a launch recorded for later is judged by the same rules.
// A clone request has no checkout yet: the checks that read one are left to the launch after the clone.
func CheckSpec(cfg *config.Config, home string, req Request) (Checked, *Error) {
	return checkSpec(cfg, home, req, runtime.GOOS)
}

func checkSpec(cfg *config.Config, home string, req Request, goos string) (Checked, *Error) {
	fleet, ok := cfg.Fleet(req.Fleet)
	if !ok {
		return Checked{}, refuse(http.StatusNotFound, "fleet %q not found", req.Fleet)
	}
	dock, ok := fleet.Harness(req.Harness)
	if !ok {
		return Checked{}, refuse(http.StatusBadRequest, "fleet %s has no %s dock", fleet.Name, req.Harness)
	}
	if !fleet.CanLaunch() {
		return Checked{}, refuse(http.StatusBadRequest, "fleet %s has no search roots, so nothing can be launched from it", fleet.Name)
	}
	if err := refuseCopilotServer(goos, req.Harness, dock.Args, req.ExtraArgs); err != nil {
		return Checked{}, asError(err)
	}
	skill, err := skillName(req.Skill)
	if err != nil {
		return Checked{}, asError(err)
	}
	if req.Drafting {
		req.Autopilot = false
	}
	if req.Drafting && req.Skill.Kind != "skill" {
		return Checked{}, refuse(http.StatusBadRequest, "a drafting ship needs a skill to draft with")
	}
	if lerr := CheckMember(goos, req.Skill.Kind, req.Member); lerr != nil {
		return Checked{}, lerr
	}
	if lerr := CheckPins(goos, req.Skill.Kind, req.Crew); lerr != nil {
		return Checked{}, lerr
	}
	if _, merr := modelFlags(req.Harness, req.Model, req.Effort); merr != nil {
		return Checked{}, asError(merr)
	}
	if lerr := checkResume(req, dock); lerr != nil {
		return Checked{}, lerr
	}
	if req.dockLaunch() {
		req.Text, req.Note = strings.TrimSpace(req.Text), ""
	}
	// The options are tmux's record of the ship, read back over the control
	// connection one line each; a control character would break the framing.
	// The name and the time are ours.
	launched := time.Now().UTC().Format(time.RFC3339)
	firstLaunched := req.FirstLaunched
	if firstLaunched == "" {
		firstLaunched = launched
	}
	opts := [][2]string{{"name", ""}, {"fleet", fleet.Key}, {"fleet-name", fleet.Name}, {"fleet-color", fleet.Color},
		{"harness", req.Harness}, {"dir", req.Dir}, {"skill", skill}, {"source", req.Source},
		{"order", req.OrderID}, {"order_station", req.OrderStation}, {"launching-station", req.LaunchingStation}, {"launching-fleet", req.LaunchingFleet}, {"sent-by-station", req.SentByStation}, {"launched", launched}, {"first-launched", firstLaunched}, {"title", orderTitle(req)}, {"url", cmp.Or(req.URL, req.EventURL)}, {"link", req.Link}, {"titled", titledOption(req)}, {"issues", strings.Join(req.Issues, ",")}, {"panel", req.Panel}, {"resources", strings.Join(req.Resources, ",")}, {"prs", strings.Join(req.PRs, ",")}, {"launch-prs", strings.Join(req.LaunchPRs, ",")},
		{"model", req.Model}, {"skill-kind", req.Skill.Kind}, {"round", roundOption(req.Round)}, {"via", req.Via}, {"chat", req.ChatOption()}, {"routine", req.RoutineKey}, {"commitment", req.CommitmentKey}, {"scout", scoutOption(req.Scout)}, {sessionhost.OptAutopilot, scoutOption(req.Autopilot)}, {"drafting", scoutOption(req.Drafting)}, {"prompt-key", req.PromptKey}}
	for _, o := range opts {
		if hasControl(o[1]) {
			return Checked{}, refuse(http.StatusBadRequest, "%s contains a control character", o[0])
		}
	}
	for _, u := range req.Issues {
		if strings.Contains(u, ",") {
			return Checked{}, refuse(http.StatusBadRequest, "issues contains a comma")
		}
	}
	var pins []pinnedFile
	var memberArgs []string
	var memberPrompt *string
	var warnings []string
	if !(req.Clone && req.Dir == "") {
		st, serr := os.Stat(req.Dir)
		switch {
		case req.Dir == "" || serr != nil:
			return Checked{}, refuse(http.StatusBadRequest, "directory %s not found", req.Dir)
		case !st.IsDir():
			return Checked{}, refuse(http.StatusBadRequest, "%s is not a directory", req.Dir)
		}
		// The list is read again: a checkout can vanish, or be named in a request that never
		// came from the list.
		dir, listed := repofinder.Contains(repofinder.List(repofinder.FleetRoots(fleet.SearchRoots, fleet.CloneRoot)), req.Dir)
		if !listed {
			return Checked{}, refuse(http.StatusBadRequest, "directory %s is not a checkout or search root of fleet %s", req.Dir, fleet.Name)
		}
		req.Dir = dir
		if req.Drafting {
			resolved, lerr := checkDrafting(req, dock, skill)
			if lerr != nil {
				return Checked{}, lerr
			}
			skill = resolved
		}
		if req.Skill.Kind == "commodore" {
			name, ok := CommodoreInvocation(dock, req.Dir)
			if !ok {
				return Checked{}, refuse(http.StatusBadRequest, "Commodore not found for %s in fleet %s", req.Harness, fleet.Name)
			}
			skill = name
		}
		// A Resume keeps the run layer and model flags of its first launch, so a member gone since cannot stop it.
		if len(req.Crew) > 0 && !req.Resume() {
			abs, err := filepath.Abs(home)
			if err != nil {
				return Checked{}, refuse(http.StatusInternalServerError, "could not resolve %s: %v", home, err)
			}
			if pins, err = resolvePins(req, dock, abs, fleet.Key); err != nil {
				return Checked{}, asError(err)
			}
		}
		if req.Resume() {
			if !SetsModel(dock.Args) {
				memberArgs = req.MemberArgs
			}
		} else if req.Member != "" {
			got, lerr := resolveMember(home, memberAsk{Name: req.Member, Fleet: fleet, Explicit: req.Harness, Default: req.Harness,
				Dir: req.Dir, Prompt: promptFor(req.Harness, skill, req.Skill.Kind, req.Note, req.Text), Model: req.Model, Args: req.ExtraArgs, GOOS: goos})
			if lerr != nil {
				return Checked{}, lerr
			}
			memberArgs, memberPrompt, warnings = got.ModelArgs, &got.Prompt, got.Warnings
		}
	}
	// Outside the block above, so a clone launch is refused before anything is cloned.
	if commodore.Leads(req.Skill.Kind, skill, openingText(req, skill, memberPrompt)) {
		if reason := commodore.RefusalFor(dock, req.Dir); reason != "" {
			return Checked{}, refuse(http.StatusBadRequest, "%s", reason)
		}
	}
	// opts was built before the directory was cleaned and Commodore resolved.
	for i := range opts {
		switch opts[i][0] {
		case "dir":
			opts[i][1] = req.Dir
		case "skill":
			opts[i][1] = skill
		}
	}
	exe, found := dock.Resolve()
	if !found {
		return Checked{}, refuse(http.StatusBadRequest, "%s", dock.NotStarted(fmt.Sprintf("%s executable %s not found for fleet %s", req.Harness, dock.Executable, fleet.Name)))
	}
	if req.Harness == "codex" {
		if err := codexDockRefusal(fleet, dock); err != nil {
			return Checked{}, refuse(http.StatusBadRequest, "%v", err)
		}
		profile, _ := userProfile()
		if err := codexProfileRefusal(goos, profile, req.Dir, slices.Concat(dock.Args, memberArgs, req.ExtraArgs)); err != nil {
			return Checked{}, refuse(http.StatusBadRequest, "%v", err)
		}
	}
	if req.Restricted != "" {
		if lerr := checkRestricted(req, dock); lerr != nil {
			return Checked{}, lerr
		}
	}
	return Checked{Req: req, Fleet: fleet, Dock: dock, Skill: skill, Opts: opts, Exe: exe, Pins: pins, MemberArgs: memberArgs, MemberPrompt: memberPrompt, Warnings: warnings}, nil
}

var codexSocketPath = codexpane.SocketPath

// wrapCodex runs a Codex argv behind its own app-server, and gives the pane option that names the socket.
func (l *Launcher) wrapCodex(argv []string) ([]string, [2]string, error) {
	sock, err := codexSocketPath(os.Getuid())
	// With no socket the pane runs the plain TUI and says why.
	if err != nil && !errors.Is(err, codexpane.ErrNoLocalAppData) {
		return nil, [2]string{}, fmt.Errorf("could not name the Codex socket: %w", err)
	}
	wrapper := []string{AdmiralBinary(runtime.GOOS, l.Home), "codex-pane", "--socket", sock, "--"}
	return append(wrapper, argv...), [2]string{"codex-socket", sock}, nil
}

func codexDockRefusal(fleet config.Fleet, dock config.Harness) error {
	if bad, why := codexDockArgRefused(dock.Args); bad != "" {
		return fmt.Errorf("the codex dock of fleet %s has %q in its args, which Admiral refuses because %s", fleet.Name, bad, why)
	}
	return nil
}

func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return refuse(http.StatusBadRequest, "%v", err)
}

// CommodoreInvocation is the Commodore skill a launch of dock in dir would use, the check that refuses a Commodore launch.
func CommodoreInvocation(dock config.Harness, dir string) (string, bool) {
	name, ok := skillindex.FindCommodore(dock.Name, dock.Environ(), dir)
	return name, ok && skillindex.SafeInvocation(name)
}

// CheckGitBash refuses a Claude launch a Windows host has no shell for; a caller runs it before it makes or records anything.
func CheckGitBash(dock config.Harness, goos string, isFile func(string) bool) *Error {
	if _, err := dock.GitBash(goos, isFile); err != nil {
		return refuse(http.StatusBadRequest, "%v", err)
	}
	return nil
}

// Nothing is created when Launch refuses.
func (l *Launcher) Launch(req Request) (*Launched, error) {
	if !l.HasHost() {
		return nil, l.NoHost("ships cannot be launched")
	}
	if lerr := l.Outdated(context.Background()); lerr != nil {
		return nil, lerr
	}
	chk, lerr := checkSpec(l.Config(), l.Home, req, l.hostOS())
	if lerr != nil {
		return nil, lerr
	}
	req, fleet, dock, skill, opts := chk.Req, chk.Fleet, chk.Dock, chk.Skill, chk.Opts
	mflags, _ := modelFlags(req.Harness, req.Model, req.Effort)
	pins, memberArgs, memberPrompt, exe := chk.Pins, chk.MemberArgs, chk.MemberPrompt, chk.Exe
	if lerr := CheckGitBash(dock, l.hostOS(), l.isFile); lerr != nil {
		return nil, lerr
	}
	l.warn(chk.Warnings)
	argv := append([]string{exe}, dock.Args...)
	argv = append(argv, mflags...)
	// The member rule, not modelFlags' list, has judged a member's model.
	argv = append(argv, memberArgs...)
	argv = append(argv, req.ExtraArgs...)
	at := req
	if at.ResumeConversation != "" {
		at.Dir = l.runDir(req)
	}
	sessionFlags, paneOpts, lerr := anchorLaunch(at, dock, time.Now())
	if lerr != nil {
		return nil, lerr
	}
	conversation := ""
	if len(sessionFlags) > 1 {
		conversation = sessionFlags[1]
	}
	if req.Harness == "codex" && len(sessionFlags) > 0 {
		// "resume <id>" is a subcommand, so it goes ahead of every flag.
		argv = slices.Insert(argv, 1, sessionFlags[:2]...)
		sessionFlags = sessionFlags[2:]
	}
	argv = append(argv, sessionFlags...)
	if len(sessionFlags) > 0 && req.Harness == "copilot" {
		// Only a session Admiral named is observed, so the server rides with the session id.
		argv = append(argv, uiServerLaunchFlags(req, dock, exe, l.hostOS())...)
	}
	prompt := askedPrompt(req, skill, memberPrompt)
	if !req.Resume() {
		prompt = l.withGuidance(req, prompt)
		prompt = withScoutContract(req, prompt)
		prompt = withMessageLines(req, prompt)
	}
	if req.LostLine != "" && prompt != "" {
		prompt += "\n\n" + req.LostLine
	}
	localOnly := LocalOnly(req.Dir)
	if req.Drafting && localOnly {
		return nil, refuse(http.StatusBadRequest, "campaigns need a GitHub repo, and %s has no GitHub origin", req.Dir)
	}
	// The closing steps stay last, so a section for the worktree goes in before them.
	beforeSteps := prompt
	prompt = withClosingSteps(req, prompt, localOnly)
	flags, known := l.hookFlags(req.Harness)
	if !known {
		return nil, refuse(http.StatusBadRequest, "unknown harness %q", req.Harness)
	}
	restricted := req.Restricted != ""
	evented := req.eventShip()
	promoted := req.StartFrom != nil
	if !restricted {
		flags = l.ruledFlags(fleet, req.Harness, req.Dir)
	}
	if req.Harness == "codex" && !codexSets(argv, codexUpdateKey) {
		// The update prompt takes a ship's first Enter.
		flags = append(flags, "-c", codexUpdateKey+"=false")
	}
	if (restricted || evented || promoted) && l.Checkouts == nil {
		return nil, refuse(http.StatusServiceUnavailable, "event ships cannot be launched: no checkout maker is configured")
	}
	addPrompt := func(argv []string, prompt string) []string {
		if req.Harness == "copilot" {
			if prompt != "" {
				return append(argv, "--interactive="+prompt)
			}
			return argv
		}
		return appendPrompt(argv, prompt, req.dockLaunch())
	}
	// An event ship's checkout and prompt depend on its session, so they come after nameFor; so does a drafting ship's.
	// A ship's own prompt waits for its worktree, whose path the Other repositories section names.
	if !restricted && !evented {
		argv = append(argv, flags...)
	}
	if req.Harness == "codex" {
		wrapped, opt, err := l.wrapCodex(argv)
		if err != nil {
			return nil, refuse(http.StatusInternalServerError, "%v", err)
		}
		argv = wrapped
		paneOpts = append(paneOpts, opt)
	}
	env := l.shipEnv(dock)
	tooLong := func(argv []string) error {
		if l.Pipe {
			if n, over := l.pipeLine(argv); over {
				return refuse(http.StatusBadRequest, "the order is too long to launch: its command line is %d characters and Windows takes at most %d", n, conpty.MaxLine)
			}
			return nil
		}
		if n := sessionhost.CommandSize(argv); n > sessionhost.MaxMessage {
			return refuse(http.StatusBadRequest, "the order is too long to launch: its command line is %d bytes and tmux carries at most %d", n, sessionhost.MaxMessage)
		}
		return nil
	}
	// Windows takes far less than tmux, so there the order is counted before anything is made for it.
	first := argv
	if l.Pipe {
		first = addPrompt(slices.Clone(argv), prompt)
	}
	if err := tooLong(first); err != nil {
		return nil, err
	}

	// A scout runs in the checkout it was launched in so its guard fences that checkout.
	if lerr := l.worktreeThere(req); lerr != nil {
		return nil, lerr
	}
	worktree := wantsWorktree(req)
	tracking, err := l.fetchForWorktree(req, worktree)
	if err != nil {
		return nil, err
	}
	branchDir := ""
	if tracking != "" {
		branchDir = req.Dir
	}
	// The server comes up first, so a launch before the set runs says so rather than waiting on its first read.
	sock, serr := l.startOn(fleet.Key)
	if serr != nil {
		return nil, serr
	}
	if serr := l.viewReady(fleet.Key); serr != nil {
		return nil, serr
	}
	name, session, err := l.holdName(req, branchDir)
	if err != nil {
		return nil, err
	}
	launched := false
	// Deferred first, so it runs after what a failed launch removes.
	defer func() { l.releaseName(session, sock, launched) }()
	opts[0][1] = name
	if req.Drafting {
		home, err := filepath.Abs(l.Home)
		if err != nil {
			return nil, refuse(http.StatusInternalServerError, "could not resolve %s: %v", l.Home, err)
		}
		ref := filepath.Join(home, "ships", session, CampaignRefFile)
		if !req.KeepShipFiles && !req.Relaunch() {
			// A reused name must not inherit the ref of the ship that had it before.
			if err := os.Remove(ref); err != nil && !os.IsNotExist(err) {
				return nil, refuse(http.StatusInternalServerError, "could not clear %s: %v", ref, err)
			}
		}
		if !req.Resume() {
			prompt, beforeSteps = withCampaignRef(prompt, ref), withCampaignRef(beforeSteps, ref)
		}
		if restricted || evented {
			argv = addPrompt(argv, prompt)
			if err := tooLong(argv); err != nil {
				return nil, err
			}
		}
	}
	var tempLink string
	if restricted || evented || promoted {
		var made restrictedShip
		if restricted {
			argv, made, err = l.restrictedSetup(req, session, argv)
		} else if promoted {
			made, err = l.startFromSetup(req, session)
		} else {
			argv, made, err = l.eventSetup(req, session, skill, argv, flags, addPrompt)
		}
		if err != nil {
			return nil, err
		}
		defer func() {
			if !launched {
				made.remove(l.Home, session)
			}
		}()
		req.Dir, tempLink = made.checkout, made.tempLink
		for i := range opts {
			if opts[i][0] == "dir" {
				opts[i][1] = made.checkout
			}
		}
		if err := tooLong(argv); err != nil {
			return nil, err
		}
	}
	if worktree {
		wt, undo, err := l.shipWorktree(req, session, tracking)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !launched {
				undo()
			}
		}()
		if wt != "" {
			checkout := req.Dir
			req.Dir = wt
			if req.Harness == "codex" && !codexSets(argv, "projects") &&
				codexMayTrust(env, argv, checkout, wt, req.Session != "") {
				argv = append(argv, codexTrustFlags(wt)...)
			}
			if localOnly {
				opts = append(opts, [2]string{"branch", "admiral/" + session})
			}
		}
		if localOnly {
			opts = append(opts, [2]string{"local-only", "1"})
		}
		if wt != "" && (req.Session == "" || req.Relaunch() && !req.Handed) {
			prompt = withClosingSteps(req, withOtherRepositories(req, beforeSteps, wt, session, localOnly), localOnly)
		}
	}
	if !restricted && !evented {
		argv = addPrompt(argv, prompt)
		if err := tooLong(argv); err != nil {
			return nil, err
		}
	}
	if req.Before != nil {
		if err := req.Before(req.Dir); err != nil {
			return nil, err
		}
	}
	if err := l.shipContract(env, session, fleet.Key, req.KeepShipFiles); err != nil {
		return nil, err
	}
	if !restricted {
		roots, clone := fleetRepoRoots(fleet)
		env[SearchRootsEnv], env[CloneRootEnv] = roots, clone
	}
	if req.KeepShipFiles {
		l.keptContext(env, session)
	} else if req.Context != "" {
		if err := l.writeContext(env, session, req.Context); err != nil {
			return nil, err
		}
	}
	var runCrew string
	if req.KeepShipFiles {
		home, _ := filepath.Abs(l.Home)
		runCrew = keptRunCrew(home, session)
	} else if len(pins) > 0 {
		home, _ := filepath.Abs(l.Home)
		if runCrew, err = writeRunCrew(home, session, pins); err != nil {
			return nil, err
		}
	}

	// Admiral owns these names (ADMIRAL_PORT, ADMIRAL_CHAT_FLEET and ADMIRAL_CHAT_HARNESS are the chat's alone): a hand launch has none of them, an autopilot
	// launch has ADMIRAL_AUTOPILOT and ADMIRAL_LOW_STAKES=advisor, and a launch with pins has ADMIRAL_RUN_CREW, even if
	// the fleet's env or Admiral's own environment (which the tmux server
	// inherits) sets them.
	ours, err := ownedEnvFor(req, runCrew, env)
	if err != nil {
		return nil, err
	}
	unset := ownEnv(env, ours)
	if restricted {
		unset = append(unset, ScrubRestrictedEnv(env)...)
		SetRestrictedGitConfig(env, req.Dir)
		for k, v := range RestrictedTempEnv(tempLink) {
			childenv.Set(env, k, v)
		}
		if l.hostOS() == "linux" {
			dir, err := InstallGitGuard(l.Home)
			if err != nil {
				return nil, refuse(http.StatusInternalServerError, "could not install the git guard: %v", err)
			}
			env["PATH"] = dir + string(os.PathListSeparator) + env["PATH"]
		}
	}

	// Unset as well as left out: a running tmux server may hold them.
	for _, k := range sessionhost.ClaudeSessionVars {
		if !childenv.Has(env, k) {
			unset = append(unset, k)
		}
	}
	// A dock without it means Claude Code's own default, which a crew boat of any ship may need.
	if !childenv.Has(env, claudeFolderVar) {
		unset = append(unset, claudeFolderVar)
	}

	// A Commodore on Claude compacts at 200k tokens; only the fleet's own env
	// overrides that, not a value Admiral inherited.
	if req.Skill.Kind == "commodore" && req.Harness == "claude" {
		defaultCompactWindow(env, dock.Env)
	}

	// Before the session starts, so its first prompt already has the launch it belongs to.
	if home, err := filepath.Abs(l.Home); err == nil {
		if err := permlog.Launched(home, session, req.Harness, fleet.Key, req.Dir); err != nil {
			log.Printf("admiral: could not start the permission log of %s: %v", session, err)
		}
	}
	if err := l.createSession(sock, fleet.Key, session, req.Dir, opts, paneOpts, env, unset, argv, true); err != nil {
		if runCrew != "" && !req.KeepShipFiles {
			home, _ := filepath.Abs(l.Home)
			_ = removeRunCrew(home, session)
		}
		return nil, err
	}
	launched = true
	out := &Launched{Session: session, Options: map[string]string{}, Socket: sock, Conversation: conversation,
		Restricted: restricted, Event: evented, Promoted: promoted,
		OwnSession: choosesSession(req.Harness, dock.Args) || choosesSession(req.Harness, req.ExtraArgs),
		MemberArgs: memberArgs}
	for _, o := range opts {
		out.Options[o[0]] = o[1]
	}
	return out, nil
}

// A source's order is titled at launch, and a later round keeps its first round's title.
func titledOption(req Request) string {
	if req.Source != "" || req.KeepsRecordedOrder() {
		return "1"
	}
	return ""
}

func roundOption(round int) string {
	if round <= 0 {
		return ""
	}
	return strconv.Itoa(round)
}

func (l *Launcher) HasHost() bool { return l.Unavailable == nil && (l.Pipe || l.Tmux != "") }

// NoHost is the refusal where there is no host: cannot says what that stops.
func (l *Launcher) NoHost(cannot string) *Error {
	err := refuse(http.StatusServiceUnavailable, "tmux not found on PATH, so %s", cannot)
	if l.Unavailable != nil {
		err = refuse(http.StatusServiceUnavailable, "the session host cannot be readied, so %s: %s", cannot, l.Unavailable)
		err.Cause = CauseHost
	}
	return err
}

// OpsOn reaches the server on sock.
func (l *Launcher) OpsOn(sock string) sessionhost.Ops {
	if l.Pipe {
		return l.Ops
	}
	return sessionhost.OpsAt(l.Ops, l.Tmux, sock)
}

// startOn is the socket a launch into the fleet starts on, with that server up when it is the fleet's own.
func (l *Launcher) startOn(fleet string) (string, *Error) {
	sock, serr := l.FleetServer(fleet)
	if serr != nil || l.Fleets == nil {
		return sock, serr
	}
	// Before the bound, which counts from when an old host has been retired; the wait has a bound of its own.
	_ = sessionhost.AwaitRetired(context.Background(), l.Fleets)
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(l.EnsureTimeout, 10*time.Second))
	defer cancel()
	if err := l.Fleets.EnsureFleet(ctx, fleet); err != nil {
		if lerr := OutdatedRefusal(err); lerr != nil {
			return "", lerr
		}
		what := "the fleet's tmux server"
		if l.Pipe {
			what = "the session host"
		}
		return "", refuse(http.StatusServiceUnavailable, "%s cannot be started: %s", what, err)
	}
	return sock, nil
}

// FleetServer is the socket of the server a fleet's ships and chat start on.
func (l *Launcher) FleetServer(fleet string) (string, *Error) {
	// One session host holds every fleet.
	if l.Fleets == nil || l.Pipe {
		return l.Socket, nil
	}
	var keys []string
	for _, f := range l.Config().Fleets {
		keys = append(keys, f.Key)
	}
	sock, err := sessionhost.FleetSocket(l.Home, fleet, keys)
	if err != nil {
		return "", refuse(http.StatusInternalServerError, "%s", err)
	}
	return sock, nil
}

// viewReady waits until the station and the fleet's server have been read: before that, a live name there can be
// unlisted. Another fleet's server holds it only up to the view's bound.
func (l *Launcher) viewReady(fleet string) *Error {
	if l.Fleets == nil {
		return nil
	}
	_ = sessionhost.AwaitRetired(context.Background(), l.Fleets)
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(l.EnsureTimeout, 10*time.Second))
	defer cancel()
	if err := l.Fleets.AwaitRead(ctx, fleet); err != nil {
		if lerr := OutdatedRefusal(err); lerr != nil {
			return lerr
		}
		if !l.Pipe && errors.Is(err, sessionhost.ErrNoAnswer) {
			return refuse(http.StatusServiceUnavailable, "%s", err)
		}
		what := "its tmux servers"
		if l.Pipe {
			what = "the session host"
		}
		return refuse(http.StatusServiceUnavailable, "Admiral has not finished reading %s", what)
	}
	return nil
}

type nameHold struct {
	sock string // the server its session was made on, "" while the launch runs
}

// dropDead frees the held names whose session ended before any view listed it: session's, or every one when it is "".
// Each server is asked outside the lock.
func (l *Launcher) dropDead(session string) {
	st := l.state()
	st.mu.Lock()
	made := map[string]*nameHold{}
	for s, h := range st.picked {
		if h.sock != "" && (session == "" || s == session) {
			made[s] = h
		}
	}
	st.mu.Unlock()
	for s, h := range made {
		ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(l.EnsureTimeout, 10*time.Second))
		has, err := l.OpsOn(h.sock).HasSession(ctx, s)
		cancel()
		if has || err != nil { // no answer in time is not gone
			continue
		}
		st.mu.Lock()
		if st.picked[s] == h { // not a hold taken while the server was asked
			delete(st.picked, s)
		}
		st.mu.Unlock()
	}
}

// holdName picks the launch's name and holds it until releaseName, so the rest of the launch runs unlocked.
func (l *Launcher) holdName(req Request, branchDir string) (name, session string, err error) {
	l.dropDead(req.Session)
	st := l.state()
	st.mu.Lock()
	defer st.mu.Unlock()
	if name, session, err = l.nameFor(req, branchDir); err != nil {
		return "", "", err
	}
	if st.picked == nil {
		st.picked = map[string]*nameHold{}
	}
	st.picked[session] = &nameHold{}
	return name, session, nil
}

// socketsOf is the servers whose rows include the session, a lost one's held rows among them.
func (l *Launcher) socketsOf(session string) []string {
	var out []string
	rows, _ := l.Fleets.Snapshot()
	for _, r := range rows {
		if r.Name == session && !slices.Contains(out, r.Socket) {
			out = append(out, r.Socket)
		}
	}
	return out
}

// serversRunning is the sockets whose tmux has the session now: the view lags tmux and can cut a row, so each server
// that lists it, or could be the one with the unread row, is asked. No yes and a server unanswered is an error.
func (l *Launcher) serversRunning(session, own string) ([]string, error) {
	asked := l.socketsOf(session)
	if slices.Contains(l.Fleets.Unreadable(), session) {
		for _, sock := range []string{own, l.Socket} {
			if sock != "" && !slices.Contains(asked, sock) {
				asked = append(asked, sock)
			}
		}
	}
	var running []string
	var unanswered error
	for _, sock := range asked {
		ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(l.EnsureTimeout, 10*time.Second))
		has, err := l.OpsOn(sock).HasSession(ctx, session)
		cancel()
		switch {
		case err != nil:
			unanswered = err
		case has:
			running = append(running, sock)
		}
	}
	if len(running) > 0 {
		return running, nil
	}
	return nil, unanswered
}

// releaseName gives the name back once the live names show its session, or the launch made none. A view that does not
// show it yet keeps the name until a later pick sees it there, or finds the session ended on its server.
func (l *Launcher) releaseName(session, sock string, created bool) {
	unlisted := created && l.Fleets != nil && !l.listedOn(sock, session)
	st := l.state()
	st.mu.Lock()
	defer st.mu.Unlock()
	if unlisted {
		st.picked[session].sock = sock
		return
	}
	delete(st.picked, session)
}

// listedOn has the view read sock again, where it can, and says whether it then shows the session there.
func (l *Launcher) listedOn(sock, session string) bool {
	l.syncOn(sock)
	rows, _ := l.Fleets.Snapshot()
	return slices.ContainsFunc(rows, func(r sessionhost.Session) bool { return r.Name == session && r.Socket == sock })
}

// syncOn reads one server's view again, so what was just started there is listed; it never waits on another server.
func (l *Launcher) syncOn(sock string) {
	if l.Fleets == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(l.EnsureTimeout, 10*time.Second))
	defer cancel()
	_ = l.Fleets.SyncSocket(ctx, sock)
}

// liveNames is the live sessions and ship names: of every server when Fleets is set, a lost one's held rows
// included, else of Socket.
func (l *Launcher) liveNames() (sessions, shipNames map[string]bool, err error) {
	sessions, shipNames = map[string]bool{}, map[string]bool{}
	if l.Fleets == nil {
		rows, err := l.sessionRows()
		if err != nil {
			return nil, nil, refuse(http.StatusInternalServerError, "tmux could not list its sessions: %s", err)
		}
		for _, r := range rows {
			sessions[r[0]], shipNames[r[1]] = true, true
		}
		return sessions, shipNames, nil
	}
	rows, _ := l.Fleets.Snapshot()
	for _, r := range rows {
		sessions[r.Name], shipNames[r.Options["name"]] = true, true
	}
	for _, n := range l.Fleets.Unreadable() {
		sessions[n] = true
	}
	return sessions, shipNames, nil
}

// nameFor is the name a launch takes: a relaunch keeps its own and refuses while that session is live;
// the caller holds the state's lock, so no other launch takes the name in between.
func (l *Launcher) nameFor(req Request, branchDir string) (name, session string, err error) {
	if req.Session == "" {
		name, err = l.pickNameIn(branchDir)
		return name, Slug(name), err
	}
	if req.Round == 0 && crew.ReservedName(req.Session) {
		return "", "", refuse(http.StatusBadRequest, "%s is a name Windows reserves for a device; pick another", req.Session)
	}
	sessions, _, err := l.liveNames()
	if err != nil {
		return "", "", err
	}
	// A hold the view now shows is spent, and the view answers for it.
	if sessions[req.Session] || l.state().picked[req.Session] != nil {
		return "", "", refuse(http.StatusConflict, "ship %s is already live", req.Session)
	}
	return req.Name, req.Session, nil
}

func (l *Launcher) hookFlags(harness string) (flags []string, known bool) {
	switch harness {
	case "claude":
		return []string{"--settings", ClaudeSettingsPath(l.Home)}, true
	case "codex":
		return codexFlags(), true
	case "copilot":
		return []string{"--plugin-dir", copilotPluginDir(l.Home)}, true
	}
	return nil, false
}

// dockLaunch is a launch from a dock with no order: the text is the prompt.
func (r Request) dockLaunch() bool { return r.Source == "" && r.OrderID == "" }

// appendPrompt ends argv with the prompt after "--". A dock launch with no
// prompt starts the harness bare, with no "--" either.
func appendPrompt(argv []string, prompt string, dock bool) []string {
	if dock && prompt == "" {
		return argv
	}
	argv = append(argv, "--")
	if prompt != "" {
		argv = append(argv, prompt)
	}
	return argv
}

// The title never refuses a launch. A launch with an order id but no source has no title.
func orderTitle(req Request) string {
	if req.Source == "" && req.OrderID != "" {
		return ""
	}
	line := req.Text
	if req.Title != "" {
		line = req.Title
	}
	return CleanTitle(line)
}

// CleanTitle is what a title may carry into a tmux option or a log line.
func CleanTitle(s string) string {
	first, _, _ := strings.Cut(strings.TrimLeft(s, " \t\r\n"), "\n")
	first = strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, first)
	if r := []rune(first); len(r) > 200 {
		first = string(r[:200])
	}
	return strings.TrimSpace(first)
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
}

// isControl is a character a title must not carry: C0 and C1 controls, the bidi
// controls and the line and paragraph separators.
func isControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x2028 || r == 0x2029
}

// CheckSkill is the launch form's check of a skill: the error a launch would refuse it with.
func CheckSkill(s Skill) error {
	_, err := skillName(s)
	return err
}

// TrimSkillMark drops one leading / or $ from a typed skill name, not both.
func TrimSkillMark(name string) string {
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "$") {
		return name[1:]
	}
	return name
}

// skillName is the skill's name without its / or $ prefix; "" for Just launch
// and for Commodore, whose name Launch looks up in the skill index.
func skillName(s Skill) (string, error) {
	switch s.Kind {
	case "commodore", "none":
		return "", nil
	case "skill":
		name := TrimSkillMark(s.Name)
		if name == "" {
			return "", refuse(http.StatusBadRequest, "skill name is empty")
		}
		if strings.IndexFunc(name, unicode.IsSpace) >= 0 {
			return "", refuse(http.StatusBadRequest, "skill name %q contains whitespace", s.Name)
		}
		return name, nil
	}
	return "", refuse(http.StatusBadRequest, "skill kind %q is not commodore, skill or none", s.Kind)
}

// askedPrompt is the prompt the request asks for, before Launch adds Admiral's own sections.
func askedPrompt(req Request, skill string, memberPrompt *string) string {
	switch {
	case req.Prompt != "" || req.Bare:
		return req.Prompt
	case memberPrompt != nil:
		return *memberPrompt
	}
	return promptFor(req.Harness, skill, req.Skill.Kind, req.Note, req.Text)
}

// openingText is what the harness reads first: an event's ship gets the event's ask in place of the asked prompt.
func openingText(req Request, skill string, memberPrompt *string) string {
	switch {
	case req.Restricted != "":
		return EventAsk(req.EventURL, req.Template)
	case req.eventShip():
		return promptFor(req.Harness, skill, req.Skill.Kind, "", EventAsk(req.EventURL, req.Template))
	}
	return askedPrompt(req, skill, memberPrompt)
}

// promptFor builds the prompt argument: /skill text (Claude Code, Copilot) or
// $skill text (Codex), the text trimmed; Just launch sends the text as written,
// after the note and a blank line when there is one.
func promptFor(harness, skill, kind, note, text string) string {
	if kind == "none" {
		switch note = strings.TrimSpace(note); {
		case note == "":
			return text
		case text == "":
			return note
		}
		return note + "\n\n" + text
	}
	mark := skillindex.Mark(harness)
	text = strings.TrimSpace(text)
	if text == "" {
		return mark + skill
	}
	return mark + skill + " " + text
}

// defaultCompactWindow sets the Commodore's window unless the dock's own env has one.
func defaultCompactWindow(env, dock map[string]string) {
	if !childenv.Has(dock, "CLAUDE_CODE_AUTO_COMPACT_WINDOW") {
		childenv.Set(env, "CLAUDE_CODE_AUTO_COMPACT_WINDOW", "200000")
	}
}

// shipEnv is the fleet's environment over Admiral's, minus the tmux variables
// the pane gets from its own tmux and the Claude Code session variables the
// dock's env doesn't set, with $ADMIRAL_HOME/bin first on PATH (hooks run
// `admiral`) and the tmux directory last.
func (l *Launcher) shipEnv(dock config.Harness) map[string]string {
	env := map[string]string{}
	for _, kv := range dock.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !childenv.Has(dock.Env, k) && childenv.Listed(sessionhost.ClaudeSessionVars, k) {
			continue
		}
		if ok && !childenv.Listed([]string{"TMUX", "TMUX_PANE"}, k) {
			env[k] = v
		}
	}
	path := filepath.Join(l.Home, "bin")
	if p := env["PATH"]; p != "" {
		path += string(os.PathListSeparator) + p
	}
	// An empty entry would put the checkout on PATH.
	if l.Tmux != "" {
		path += string(os.PathListSeparator) + filepath.Dir(l.Tmux)
	}
	env["PATH"] = path
	// Every launch has refused a dock without one before it gets here.
	if bash, err := dock.GitBash(l.hostOS(), l.isFile); err == nil && bash != "" {
		env[config.GitBashEnv] = bash
	}
	return env
}

// ShipFiles are the report file and the inbox directory of a ship under the
// home, the paths ADMIRAL_REPORT and ADMIRAL_INBOX name. ok is false for a
// session name that would reach outside reports/ and inbox/.
func ShipFiles(home, session string) (report, inbox string, ok bool) {
	if session == "." || !filepath.IsLocal(session) || strings.ContainsRune(session, filepath.Separator) {
		return "", "", false
	}
	return filepath.Join(home, "reports", session+".json"), filepath.Join(home, "inbox", session), true
}

// FindingsFile is the path ADMIRAL_FINDINGS names, beside the report. ok is false for a session name
// that would reach outside reports/.
func FindingsFile(home, session string) (path string, ok bool) {
	report, _, ok := ShipFiles(home, session)
	if !ok {
		return "", false
	}
	return strings.TrimSuffix(report, ".json") + ".md", true
}

// RemoveShipFiles deletes a ship's report, findings, inbox and run layer. The deletes go through a
// root on home, so none leaves it, and each is skipped unless reports/ or
// inbox/ is a real directory and not a link.
func RemoveShipFiles(home, session string) {
	report, inbox, ok := ShipFiles(home, session)
	if !ok {
		return
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return
	}
	defer root.Close()
	if rel, err := filepath.Rel(home, report); err == nil && realDir(root, filepath.Dir(rel)) {
		_ = root.Remove(rel)
	}
	for _, f := range []func(string, string) (string, bool){FindingsFile, ContextFile} {
		if path, ok := f(home, session); ok {
			if rel, err := filepath.Rel(home, path); err == nil && realDir(root, filepath.Dir(rel)) {
				_ = root.Remove(rel)
			}
		}
	}
	if rel, err := filepath.Rel(home, inbox); err == nil && realDir(root, filepath.Dir(rel)) {
		_ = root.RemoveAll(rel)
	}
	_ = removeRunCrew(home, session)
	RemoveRestrictedFiles(home, session)
}

// A link would send a delete under it somewhere else.
func realDir(root *os.Root, name string) bool {
	fi, err := root.Lstat(name)
	return err == nil && fi.IsDir()
}

// A name can be reused, so any report or inbox left under it by a ship that never sailed
// off is removed.
func (l *Launcher) shipContract(env map[string]string, session, fleetKey string, keep ...bool) error {
	home, err := filepath.Abs(l.Home)
	if err != nil {
		return refuse(http.StatusInternalServerError, "could not resolve %s: %v", l.Home, err)
	}
	report, inbox, ok := ShipFiles(home, session)
	if !ok {
		return refuse(http.StatusInternalServerError, "%q is not a name a ship can have", session)
	}
	crewDir, err := fleetCrewDir(home, fleetKey)
	if err != nil {
		return err
	}
	missionsDir, err := fleetMissionsDir(home, fleetKey)
	if err != nil {
		return err
	}
	findings, _ := FindingsFile(home, session)
	contextFile, _ := ContextFile(home, session)
	if !slices.Contains(keep, true) {
		if err := removeRunCrew(home, session); err != nil {
			return refuse(http.StatusInternalServerError, "could not clear the run layer of %s: %v", session, err)
		}
		for _, p := range []string{report, findings, contextFile, inbox} {
			if err := os.RemoveAll(p); err != nil {
				return refuse(http.StatusInternalServerError, "could not clear %s: %v", p, err)
			}
		}
	}
	for _, d := range []string{filepath.Dir(report), inbox} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return refuse(http.StatusInternalServerError, "could not create %s: %v", d, err)
		}
	}
	for name, value := range map[string]string{"ADMIRAL_CREW_DIR": crewDir, "ADMIRAL_MISSIONS_DIR": missionsDir,
		"ADMIRAL_SHIP": session, "ADMIRAL_REPORT": report, "ADMIRAL_FINDINGS": findings,
		"ADMIRAL_INBOX": inbox + string(os.PathSeparator)} {
		childenv.Set(env, name, value)
	}
	return nil
}

// ownedEnv is every name a launch owns: it sets the ones it needs and unsets the rest.
var ownedEnv = []string{"ADMIRAL_AUTOPILOT", "ADMIRAL_LOW_STAKES", "ADMIRAL_AUTO_MERGE", "ADMIRAL_PORT", "ADMIRAL_CHAT_FLEET", "ADMIRAL_CHAT_HARNESS", "ADMIRAL_PROBE_NONCE", "ADMIRAL_PROBE_DIR", "ADMIRAL_RUN_CREW", "ADMIRAL_CONTEXT", ScoutEnv, EventShipEnv, SearchRootsEnv, CloneRootEnv}

// ownEnv sets the owned names a launch needs, drops every other spelling of all of them, and returns those to unset.
func ownEnv(env, ours map[string]string) (unset []string) {
	for _, k := range ownedEnv {
		childenv.Delete(env, k)
		if _, ok := ours[k]; !ok {
			unset = append(unset, k)
		}
	}
	for k, v := range ours {
		env[k] = v
	}
	return unset
}

// ownedEnvFor is the owned names this launch sets, with their values.
func ownedEnvFor(req Request, runCrew string, env map[string]string) (map[string]string, error) {
	ours := map[string]string{}
	if req.Autopilot {
		ours["ADMIRAL_AUTOPILOT"] = "1"
		ours["ADMIRAL_LOW_STAKES"] = "advisor"
	}
	if runCrew != "" {
		ours["ADMIRAL_RUN_CREW"] = runCrew
	}
	if req.Scout {
		// The guard reads the checkout from here, so it is the resolved path the ship really works in.
		resolved, err := resolveScoutDir(req.Dir)
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "a scout's directory cannot be resolved: %v", err)
		}
		ours[ScoutEnv] = resolved
	}
	if req.startedByEvent() {
		ours[EventShipEnv] = "1"
	}
	if env["ADMIRAL_CONTEXT"] != "" && (req.Context != "" || req.KeepShipFiles) {
		ours["ADMIRAL_CONTEXT"] = env["ADMIRAL_CONTEXT"]
	}
	for _, k := range []string{SearchRootsEnv, CloneRootEnv} {
		if req.Restricted == "" && env[k] != "" {
			ours[k] = env[k]
		}
	}
	return ours, nil
}

// keptContext names the context document a relaunched ship kept, when it has one.
func (l *Launcher) keptContext(env map[string]string, session string) {
	delete(env, "ADMIRAL_CONTEXT")
	home, err := filepath.Abs(l.Home)
	if err != nil {
		return
	}
	if path, ok := ContextFile(home, session); ok {
		if _, err := os.Lstat(path); err == nil {
			env["ADMIRAL_CONTEXT"] = path
		}
	}
}

// writeContext puts a woken ship's context document beside its report, after shipContract cleared the old one.
func (l *Launcher) writeContext(env map[string]string, session, text string) error {
	home, err := filepath.Abs(l.Home)
	if err != nil {
		return refuse(http.StatusInternalServerError, "could not resolve %s: %v", l.Home, err)
	}
	path, ok := ContextFile(home, session)
	if !ok {
		return refuse(http.StatusInternalServerError, "%q is not a name a ship can have", session)
	}
	// Fresh and no-follow: the ship can write in reports/ too.
	f, err := fsguard.OpenNoFollow(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return refuse(http.StatusInternalServerError, "could not write the ship's context %s: %v", path, err)
	}
	_, werr := f.WriteString(text)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return refuse(http.StatusInternalServerError, "could not write the ship's context %s: %v", path, werr)
	}
	env["ADMIRAL_CONTEXT"] = path
	return nil
}

// The fleet's crew directory outlives its ships.
func fleetCrewDir(home, fleetKey string) (string, error) {
	return fleetSubDir(home, fleetKey, "crew")
}

// The fleet's missions directory outlives its ships; Commodore owns the format of its files.
func fleetMissionsDir(home, fleetKey string) (string, error) {
	return fleetSubDir(home, fleetKey, "missions")
}

func fleetSubDir(home, fleetKey, leaf string) (string, error) {
	dir := home
	for _, part := range []string{"fleets", fleetKey, leaf} {
		dir = filepath.Join(dir, part)
		fi, err := os.Lstat(dir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err := os.Mkdir(dir, 0o700)
			if errors.Is(err, fs.ErrExist) {
				// Made by someone else since the Lstat; check what it is.
				fi, err = os.Lstat(dir)
				if err == nil && !fi.IsDir() {
					return "", crewDirNotDir(dir, fi)
				}
			}
			if err != nil {
				return "", refuse(http.StatusInternalServerError, "could not create %s: %v", dir, err)
			}
		case err != nil:
			return "", refuse(http.StatusInternalServerError, "could not inspect %s: %v", dir, err)
		case !fi.IsDir():
			return "", crewDirNotDir(dir, fi)
		}
	}
	return dir, nil
}

func crewDirNotDir(dir string, fi fs.FileInfo) error {
	if fi.Mode()&fs.ModeSymlink != 0 {
		return refuse(http.StatusInternalServerError, "%s is a link, not a directory", dir)
	}
	return refuse(http.StatusInternalServerError, "%s is not a directory", dir)
}

// No tmux server yet means nothing is in use; any other error stops the launch, since a
// name in use would end with a clash.
func (l *Launcher) pickName() (string, error) { return l.pickNameIn("") }

// pickNameIn also skips a name whose admiral/<session> branch survives in dir's repo, which a new worktree would collide
// with; dir is empty when the launch makes no worktree.
func (l *Launcher) pickNameIn(dir string) (string, error) {
	sessions, shipNames, err := l.liveNames()
	if err != nil {
		return "", err
	}
	picked := l.state().picked
	for session := range picked {
		if sessions[session] {
			delete(picked, session) // listed now, so the live names hold it
		}
		sessions[session] = true
	}
	moored, _ := moor.List(l.Home)
	for _, r := range moored {
		shipNames[r.Name], sessions[r.Session] = true, true
	}
	launches, _ := moor.ListLaunches(l.Home)
	for _, r := range launches {
		shipNames[r.Name], sessions[r.Session] = true, true
	}
	var branches map[string]bool
	if dir != "" {
		branches = map[string]bool{}
		out, _ := boundedGit(0, dir, "for-each-ref", "--format=%(refname)", "refs/heads/admiral/")
		for _, ref := range strings.Fields(out) {
			branches[strings.TrimPrefix(ref, "refs/heads/admiral/")] = true
		}
	}
	var elsewhere map[string]bool
	if l.Elsewhere != nil {
		elsewhere = l.Elsewhere()
	}
	// A restricted ship's clone outlives the ship, and Add refuses a path that exists.
	kept := func(session string) bool {
		if _, err := os.Lstat(filepath.Join(l.Home, "checkouts", session)); err == nil {
			return true
		}
		if HasWorktree(l.Home, session) {
			return true
		}
		if branches[session] {
			return true
		}
		if elsewhere[session] {
			return true
		}
		return l.Kept != nil && l.Kept(session)
	}
	return pickName(taken(shipNames, sessions, kept)), nil
}

// A kept inbox takes a name too, and so does a moored or launched ship's record.
func taken(shipNames, sessions map[string]bool, kept func(session string) bool) func(name string) bool {
	return func(n string) bool {
		return shipNames[n] || sessions[Slug(n)] || (kept != nil && kept(Slug(n)))
	}
}

func (l *Launcher) createSession(sock, fleet, session, dir string, opts, paneOpts [][2]string, env map[string]string, unset, argv []string, anchor bool) error {
	spec := sessionhost.SessionSpec{Name: session, Dir: dir, Options: opts, PaneOptions: paneOpts, Env: env, Unset: unset, Argv: argv, Anchor: anchor}
	// The host routes a start by its fleet; without one, as in the CLI, the server on sock is reached directly.
	ops := l.Ops
	if ops == nil {
		ops = l.OpsOn(sock)
	} else if l.Fleets != nil {
		spec.Fleet = fleet
	}
	// A server that never answers must not hold the launch.
	ctx, cancel := context.WithTimeout(context.Background(), cmp.Or(l.EnsureTimeout, 10*time.Second))
	defer cancel()
	_, err := ops.StartSession(ctx, spec)
	var limit *sessionhost.LimitError
	if errors.As(err, &limit) {
		return refuse(http.StatusBadRequest, "%s", limit.Msg)
	}
	if err != nil {
		return refuse(http.StatusInternalServerError, "%s", err)
	}
	return nil
}

// sessionRows are (session name, @admiral-name) pairs taken by live sessions: tmux's own list, since the snapshot leaves out a session with only crew panes, and the snapshot's names. A server that is not running has none.
func (l *Launcher) sessionRows() ([][2]string, error) {
	var sessions []sessionhost.Session
	if l.Sessions != nil {
		var err error
		// A host not connected yet has no snapshot, and tmux's list still counts.
		if sessions, err = l.Sessions(); err != nil && !errors.Is(err, sessionhost.ErrHostUnavailable) {
			return nil, err
		}
	}
	if err := sessionhost.StalledAt(l.Ops, l.Socket); err != nil {
		return nil, err
	}
	rows, err := sessionhost.SessionRowsAt(l.Tmux, l.Socket)
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		rows = append(rows, [2]string{s.Name, s.Options["name"]})
	}
	return rows, nil
}

// ContextFile is the path ADMIRAL_CONTEXT names, beside the report: the ship-context document of a woken ship.
// ok is false for a session name that would reach outside reports/.
func ContextFile(home, session string) (path string, ok bool) {
	report, _, ok := ShipFiles(home, session)
	if !ok {
		return "", false
	}
	return strings.TrimSuffix(report, ".json") + ".context.md", true
}

// WaitHostOutdated is what held work says it waits for. It names no version or count, so holding it again is no news.
const WaitHostOutdated = "Waiting for the session host to be restarted"

const hostOutdatedMsg = "the session host is from an older version of Admiral and cannot be used: restart the session host, which ends the ships running on it"

// WaitHostClosing is what held work says it waits for while a session host that was told to stop has not gone.
const WaitHostClosing = "Waiting for the session host to close"

const hostClosingMsg = "the session host is still closing: try again in a moment"

// OutdatedRefusal is the refusal for an err that found a session host too old to use or still closing, else nil.
func OutdatedRefusal(err error) *Error {
	if errors.Is(err, sessionhost.ErrHostClosing) && !errors.Is(err, sessionhost.ErrHostOutdated) {
		return &Error{Status: http.StatusServiceUnavailable, Msg: hostClosingMsg, Wait: WaitHostClosing, Cause: CauseHost}
	}
	var old *sessionhost.OutdatedError
	if !errors.As(err, &old) {
		return nil
	}
	return &Error{Status: http.StatusConflict, Msg: hostOutdatedMsg, Wait: WaitHostOutdated, Cause: CauseHostOutdated}
}

// Outdated refuses what needs a session host when the one there is too old to use. It asks the host if none is
// connected, so it holds before the first read.
func (l *Launcher) Outdated(ctx context.Context) *Error {
	if !l.Pipe {
		return nil
	}
	return OutdatedRefusal(sessionhost.Outdated(ctx, l.Fleets))
}
