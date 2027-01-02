// Package ships keeps no ship table: every ship is read from tmux's session
// options each time, plus the position stored in state.json.
package ships

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/findings"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/standing"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/usage"
)

// Sandbox is the warning a ship carries while its harness's command sandbox is on.
type Sandbox struct {
	Platform string `json:"platform"`        // the GOOS of the station that runs the ship
	Cause    string `json:"cause,omitempty"` // "saved" for the engineer's own setting, "policy" for an organization's, "" when unknown
}

// Ship's ExitCode and ExitSignal are set only on an anchored ship.
type Ship struct {
	Sandbox    *Sandbox `json:"sandbox,omitempty"`
	Session    string   `json:"session"`
	Name       string   `json:"name"`
	Fleet      string   `json:"fleet"`
	FleetName  string   `json:"fleet_name"`
	FleetColor string   `json:"fleet_color"`
	Harness    string   `json:"harness"`
	Dir        string   `json:"dir"`
	// Worktree is where the ship works when it has a worktree of its own; omitted when it works in Dir.
	Worktree string `json:"worktree,omitempty"`
	// OpenDir is the folder "Open in VS Code" opens.
	OpenDir string `json:"open_dir,omitempty"`
	Repo    string `json:"repo"`
	// OriginRepo is the owner/repo of the origin remote of the ship's checkout; omitted without a github.com origin.
	OriginRepo string  `json:"origin_repo,omitempty"`
	Skill      *string `json:"skill"`
	Source     string  `json:"source"`
	Panel      string  `json:"panel"`
	// A ship holds its Resources while it is underway or needs you.
	Resources []string `json:"-"`
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	// Link is the main link of the ship's first prompt; unlike URL it claims no issue.
	Link string `json:"link,omitempty"`
	// Titled is set once the ship's title and link are settled; Titling while the titler works them out.
	Titled   bool     `json:"-"`
	Titling  bool     `json:"titling,omitempty"`
	Issues   []string `json:"issues,omitempty"`
	OrderID  string   `json:"order_id"`
	Launched string   `json:"launched"`
	// FirstLaunched is the first launch's stamp: a wake or a hand relaunch resets `launched` but not this.
	FirstLaunched string `json:"first_launched,omitempty"`
	// Via is "admiralbot" for a ship AdmiralBot launched; absent for the engineer's.
	Via  string `json:"via,omitempty"`
	Chat string `json:"-"`
	// PromptKey is the engineer chat turn a scout was launched in; scouts of one turn report together.
	PromptKey string `json:"-"`
	// Routine is the routine:<id> key a routine's ship holds.
	Routine string `json:"-"`
	// Commitment is the commitment:<id> key a commitment's ship holds.
	Commitment string `json:"-"`
	Status     string `json:"status"`
	// Recover is what a lost ship offers: resume, fresh, or nothing but Dismiss.
	Recover string `json:"recover,omitempty"`
	// Resuming is set from a Resume until the harness starts its conversation.
	Resuming bool   `json:"-"`
	LostAt   string `json:"lost_at,omitempty"`
	// ResumeFailed and FailedExit say a lost ship was brought back and its harness exited before the conversation started.
	ResumeFailed bool    `json:"resume_failed,omitempty"`
	FailedExit   *int    `json:"failed_exit,omitempty"`
	ExitCode     *int    `json:"exit_code"`
	ExitSignal   *string `json:"exit_signal"`
	// StoppedBy is why Admiral ended the harness: wall_clock:<minutes>.
	StoppedBy string          `json:"stopped_by,omitempty"`
	Position  *state.Position `json:"position"`
	// PRs are a moored ship's, or the ones a running ship carries; MooredAt is set only on a moored ship.
	PRs      []moor.PR `json:"prs,omitempty"`
	MooredAt string    `json:"moored_at,omitempty"`
	// Fix is the Fix PR / Fix stack a moored ship is offered while a merge problem stands on a PR it authored.
	Fix *FixOffer `json:"fix,omitempty"`
	// PolledAt is the last poll that answered; Stale says the latest one failed.
	PolledAt string `json:"polled_at,omitempty"`
	Stale    bool   `json:"stale,omitempty"`
	// StackReady, ReadyUpTo and the merge method fields are set on a moored ship: whether every PR is ready to merge, the
	// URL of the highest layer up to which every layer is, the method a merge uses, the methods the repository allows and its GitHub default.
	StackReady bool `json:"stack_ready,omitempty"`
	// ReadySeen: this mooring's Ready to merge entry was looked at, so it is out of the Inbox and the count.
	ReadySeen          bool     `json:"ready_seen,omitempty"`
	ReadyUpTo          string   `json:"ready_up_to,omitempty"`
	MergeMethod        string   `json:"merge_method,omitempty"`
	MergeMethods       []string `json:"merge_methods,omitempty"`
	MergeMethodDefault string   `json:"merge_method_default,omitempty"`
	// NoResume is true on a moored ship whose record has no valid resume text: a hand wake starts it bare, and only a conflict gets it a feedback round.
	NoResume bool `json:"no_resume,omitempty"`
	// Waiting is why a moored ship's feedback round has not started, while one is due.
	Waiting string `json:"waiting,omitempty"`
	// Reason and StopSince are set only while the ship needs you; Reason is `idle`
	// for a ship no hook has spoken for.
	Reason    string `json:"reason,omitempty"`
	StopSince string `json:"stop_since,omitempty"`
	// StopUnknown says StopSince is only a stand-in until the next pass reads the stop's own time.
	StopUnknown bool `json:"-"`
	// StopID names the one prompt the ship waits on; every needs-you write mints a new one, so two identical prompts differ. Empty while it is not known.
	StopID string `json:"stop_id,omitempty"`
	// Terminal is set while the ship needs you for a prompt only its terminal can answer.
	Terminal *TerminalWait `json:"terminal,omitempty"`
	// StopAnswered says which route answered the last stop answered, by that stop's id, set until the ship's next prompt.
	StopAnswered *StopAnswered `json:"stop_answered,omitempty"`
	// Seen is set while the ship needs you for a stop the engineer has looked at but not answered.
	Seen bool `json:"seen,omitempty"`
	// Returning is set from Return to port until the ship is stopped.
	Returning bool `json:"returning,omitempty"`
	// Handing is set from Hand to Commodore until the ship is relaunched or the hand fails.
	Handing bool `json:"handing,omitempty"`
	// HandRefusal is why the ship cannot be handed, when its own options say so.
	HandRefusal string `json:"hand_refusal,omitempty"`
	// CommodoreReason is why this computer can't run the Commodore the ship leads or would resume.
	CommodoreReason string `json:"commodore_reason,omitempty"`
	// Round is the voyage's round: 0 for the first launch, above 0 for a feedback round, a wake or a hand relaunch.
	Round int `json:"-"`
	// Scout is set on a scout: an autopilot ship that changes nothing and ends by itself.
	Scout bool `json:"scout,omitempty"`
	// AutoMerge says Admiral merges the ship's pull request once GitHub allows it and no check is failing or running.
	AutoMerge bool `json:"auto_merge"`
	// SkillKind is `commodore` on a Commodore ship, `skill` on one running a named skill and `none` on one with no skill; a moored ship carries its record's. It is omitted when the ship has none.
	SkillKind string `json:"skill_kind,omitempty"`
	// HandFailed is why the last hand failed on a ship that stayed live, until the next hand starts.
	HandFailed string `json:"hand_failed,omitempty"`
	// Unsent is why a prompt Admiral typed by itself may not have arrived, until the ship's next turn.
	Unsent string `json:"unsent,omitempty"`
	// Drafting is set on a drafting ship that has filed no campaign the fleet follows yet.
	Drafting bool `json:"drafting,omitempty"`
	// LocalOnly is set on a ship launched from a checkout with no GitHub origin; Branch is the branch its worktree holds.
	LocalOnly bool   `json:"local_only,omitempty"`
	Branch    string `json:"branch,omitempty"`
	// DraftingNotice is the line about the last campaign a drafting ship named that was refused or ignored.
	DraftingNotice string `json:"drafting_notice,omitempty"`
	// CarriesPRs is set on a live ship that carries a PR still open, which returns to port only once its PRs are merged.
	CarriesPRs bool `json:"carries_prs,omitempty"`
	// OpenPRs is the PRs a live ship carries that are open, then its report's that GitHub confirms open, each once.
	OpenPRs []string `json:"open_prs,omitempty"`
	// Crew, Subagents and Agents are always present, empty lists as []. Subagents is the running
	// subagents and teammates the classic view lists; Agents is every stored entry, running or finished.
	Crew      []CrewBoat             `json:"crew"`
	Subagents []sessionhost.Subagent `json:"subagents"`
	Agents    []sessionhost.Subagent `json:"agents"`
	CrewLive  int                    `json:"crew_live"`
	Tail      string                 `json:"tail"`
	Station   string                 `json:"station,omitempty"`
	// OrderStation is the station holding the order's source, when that is not the ship's own.
	OrderStation string `json:"order_station,omitempty"`
	// LaunchingStation and LaunchingFleet are the paired station and its fleet that launched this ship across a fleet link; empty for any other ship.
	LaunchingStation string `json:"launching_station,omitempty"`
	LaunchingFleet   string `json:"launching_fleet,omitempty"`
	// SentByStation is the paired station whose request launched this ship, whichever fleet owns it; kept off the wire.
	SentByStation string `json:"-"`
}

type Orders interface {
	Order(source, id string) (text, title, repo, url, panel string, err *launcher.Error)
	// Stack is the GitHub stack the order sits in; ok is false when it sits in none.
	Stack(source, id string) (number int, url string, ok bool)
	// StackPRs is the pull request of each layer of the stack the order sits in; none when it sits in none.
	StackPRs(source, id string) []string
	Launched(source, id string)
}

// LaunchLine is what a chat launch tells the chat: the ship, what kind it is, why AdmiralBot launched it and the launch text as written.
type LaunchLine struct {
	Ship, Name, Title, FirstLaunched, Kind, Reason, Text string
	// Station is the paired station the ship runs on; empty when it is this one.
	Station string
}

// FollowingCard is the campaign a chat-launched drafting ship's ref was followed to.
type FollowingCard struct {
	Ship, First, CampaignID, Title string
}

type Service struct {
	// StationID is this Admiral's station ID; empty when it has no station identity.
	StationID string
	// StationName is this station's own name, read per call; nil when it has none.
	StationName func() string
	// IsPaired says whether a station is still paired; nil takes over no ship.
	IsPaired func(station string) bool
	// SeeShips, when set, gets this station's sessions on each observe pass.
	SeeShips func([]sessionhost.Session)
	// RiskAccepted says whether this station's acceptance counts for the fleet's harness, and on which platform; nil refuses Codex and Copilot.
	RiskAccepted func(fleet, harness string) (platform string, counts bool, err error)
	// HeldWanted says a held launch's campaign child or commitment is still open; nil means every one is.
	HeldWanted func(req launcher.Request) bool
	// riskNow is the clock a held launch is stamped by; nil is time.Now.
	riskNow func() time.Time
	// promptNow is the clock a gone Copilot prompt is aged by; nil is time.Now.
	promptNow func() time.Time
	// launchNow is the clock a ship's first launch is stamped by; nil is time.Now.
	launchNow func() time.Time
	// ItemGitHubFor is the fleet's client for host; a nil func or client means none.
	ItemGitHubFor func(fleet, host string) ItemGitHub
	// commodoreNow is the clock what the list read about Commodore is aged by; nil is time.Now.
	commodoreNow   func() time.Time
	commodoreLooks commodoreLooks
	// itemsNow is the clock an answer about a pull request or issue is aged by; nil is time.Now.
	itemsNow func() time.Time
	// StationOf is the paired station making a request, empty for any other caller.
	StationOf func(*http.Request) string
	// PostFollowingCard puts the Following card in the fleet's chat; nil posts nothing.
	PostFollowingCard func(fleet string, c FollowingCard) error
	// PostLaunchLine puts a chat launch's line in its fleet's chat; nil posts nothing.
	PostLaunchLine func(fleet string, l LaunchLine) error
	// PostStallLine puts the line for a stalled ship Admiral gave up on in its fleet's chat; nil posts nothing.
	PostStallLine func(fleet string, l StallLine) error
	// boatReads holds each boat's settled launchRead, since the list is rebuilt on every host event.
	boatReads sync.Map
	// answering holds one mutex per pane id, taken for the whole of an answer.
	answering sync.Map
	// unreadSince is when each such pane's transcript stopped being readable, by pane id.
	unreadSince sync.Map
	// terminalStops is what each Copilot pane without a server last waited on, by pane id.
	terminalStops sync.Map
	// terminalPanes remembers, by pane id and launch, whether it runs without a server.
	terminalPanes sync.Map
	// sentAnswers is what Admiral's own answers to Copilot permission items came to, by session and item, so a repeat never reaches the keys; a card answer is written under the pane's answer lock, a rule's answer without it.
	sentAnswers sentAnswers
	// ruled holds, by pane a rule answered, until when a permission stop there is taken for that answer's.
	ruled sync.Map
	// returning holds the ships a Return to port step is running for.
	returning sync.Map
	// handing holds the ships a Hand to Commodore step is running for; hands holds each hand's entry.
	handing sync.Map
	hands   sync.Map
	// drafters is the ships Admiral launched as drafting ships, by session and first launch stamp, in memory only: a ship can rewrite its own pane options.
	// It is lost when Admiral restarts, so a drafting ship that outlives a restart is no longer followed or reported.
	drafters sync.Map
	// FollowDrafted follows the campaign a drafting ship of the fleet filed and returns its id and the title Admiral read; its error is the reason it was refused and is shown on the ship.
	FollowDrafted func(fleet, ref string) (id, title string, err error)
	// Ended is told of a ship, or with a boat's name of a crew boat, that a request ended, before the response; nil tells nobody.
	Ended    func(session, crew string)
	Host     sessionhost.SessionHost
	Launcher *launcher.Launcher
	State    *state.Store
	Hub      *server.Hub
	// MergeGuard wraps the Merge route with its token check; with none the route refuses everything.
	MergeGuard func(http.Handler) http.Handler
	// CampaignAutoMerge gives the ids of a fleet's open campaign commitments with auto-merge on; nil means none.
	CampaignAutoMerge func(fleet string) map[string]bool
	// SaveMergeMethod saves a fleet's merge method for one repository; an empty method removes it. Nil refuses the route.
	SaveMergeMethod func(fleet, repo, method string) error
	Orders          Orders
	// OnChange must not block.
	OnChange func()
	// StationShips is the connected stations' ships, listed after this Admiral's own for every caller but a station.
	StationShips func() []json.RawMessage
	// StationComplete is the stations whose list is held whole.
	StationComplete func() []string
	// StationOffline is the offline stations, told to the same callers as StationShips.
	StationOffline func() map[string]server.OfflineStation
	// StationListing is one station's ships, and whether it has listed them on its current connection.
	StationListing func(station string) (ships []json.RawMessage, listed bool)
	// StationUnlisted is when a station last had no list (its pairing or last disconnect), and false while it is listed.
	StationUnlisted func(station string) (since time.Time, ok bool)
	// OfflineWindow is how long a station may stay unlisted before a feedback round stops waiting for it.
	OfflineWindow func() time.Duration
	// PairedStations is the paired stations' names by ID; nil keeps every sent order whatever is paired.
	PairedStations func() map[string]string
	// sentNow is the clock an order sent to another station ages by; nil is time.Now.
	sentNow func() time.Time
	// PostAdmiralBotMessage puts AdmiralBot's message to a ship in its fleet's chat; nil posts nothing.
	PostAdmiralBotMessage func(fleet, session, id, text, nudge string, at time.Time) error
	// OnMessageStatus tells a fleet's chat that a message of AdmiralBot's to a ship is no longer as it was.
	OnMessageStatus func(fleet string)
	// messageNow is the clock AdmiralBot's messages are limited by; nil is time.Now.
	messageNow func() time.Time
	msgMu      sync.Mutex             // orders the check of a message's limits with its record
	unposted   sync.Map               // ids of AdmiralBot's messages the chat doesn't have yet
	msgSent    map[string][]time.Time // by fleet and session: AdmiralBot's messages of the last hour; under msgMu
	stalls     map[string]*stall      // by session; only Run touches it
	startedIDs map[string]startedID   // by session; only Run touches it
	// delivering holds the ships a message is being typed into; deliverErrs each one's last logged failure.
	delivering  sync.Map
	deliverErrs sync.Map
	// ticks replaces Run's ticker so a test decides when a tick happens; nil is a real ticker.
	ticks   <-chan time.Time
	sentMu  sync.Mutex      // orders the changes to sent orders; never taken while mu is held
	sending map[string]bool // by record: the sent orders whose call is open; under sentMu

	// EventShip reports whether a ship was launched restricted or from an outside event, and the trigger's tier
	// ("T0" to "T3"); nil means it never was.
	EventShip func(fleet, session string) (restricted, fromEvent bool, tier string, err error)
	// Tail gives a ship's conversation tail from a cache; it must not block.
	Tail    func(session string) string
	Sandbox func(session string) *Sandbox // nil: no ship carries the warning
	// SandboxedAt is when a ship's latest sandboxed tool call was written, zero when there is none.
	SandboxedAt func(session string) time.Time
	// CopilotPromptOpen is whether a Copilot ship's server or transcript shows a prompt that Enter could answer.
	CopilotPromptOpen func(session string) bool
	// CopilotDelivery notes the prompts a Copilot ship's or boat's transcript holds; what it returns says whether one
	// of that text has been written since.
	CopilotDelivery func(session, crew string) (written func(text string) bool)
	// Candidates gives the PR URLs a ship and its crew boats printed in tool results, in order of first appearance.
	// It must not be called under mooredMu: it re-enters Get.
	Candidates func(session string) []string
	// KeepCandidates tells Candidates which ships are live, so it can forget the rest.
	KeepCandidates func(live []string)
	// Titling reports whether the titler is working out the ship's title.
	Titling func(session string) bool
	// Questions gives the pending questions of a ship's conversation, or of a crew boat's when crew is set, oldest first.
	Questions func(session, crew string) []conversation.Item
	// OpenHandle gives the ship's open answer handle for a Copilot call, when its --ui-server holds one.
	OpenHandle func(session, toolCallID string) (conversation.AnswerHandle, bool)
	// ServerAnswer sends an answer to a ship's open request through its --ui-server.
	ServerAnswer func(ctx context.Context, session, requestID string, a conversation.Answer) conversation.AnswerOutcome
	// Approving is whether a Codex ship's app-server is waiting on an approval: a bell then may be for it, not for a question.
	Approving func(session, crew string) bool
	// PermissionOpen is whether a permission prompt is open on a ship's server.
	PermissionOpen func(session string) bool
	// ServerHandle is the open permission answer handle for a ship's conversation item, as the client received its id.
	ServerHandle func(session, itemID string) (conversation.AnswerHandle, bool)
	// ServerItemSettled says whether an item's prompt ended, as the ship's server reader saw it.
	ServerItemSettled func(session, itemID string) bool
	// ServerPermissionOpen says whether a permission prompt other than the one named is open on the ship's server.
	ServerPermissionOpen func(session, except string) bool
	// ServerPrompts is the request ids of the permission prompts Admiral hasn't answered on the ship's server.
	ServerPrompts func(session string) []string
	// ServerOvertaken names a permission prompt still open after something beside it finished, under a mark that is new each time.
	ServerOvertaken func(session string) (mark int64, requestID string, ok bool)
	// TranscriptPrompts is the permission prompts the transcript of a Copilot ship or boat has open; applies is false
	// when it runs a server, which is asked instead.
	TranscriptPrompts func(session, crew string) (p conversation.Prompts, applies bool)
	keyedPast         sync.Map // by session: the mark a keystroke has seen
	restored          sync.Map // by ruledPane: the restoredStop
	// ServerAnswerWait bounds the server's reply to a permission answer; zero is DefaultServerAnswerWait.
	ServerAnswerWait time.Duration
	Outcomes         *outcomes.Writer
	botSends         botSends
	// originSlug reads a checkout's origin as owner/repo; nil reads it with git.
	originSlug func(dir string) string
	originMu   sync.Mutex
	origins    map[string]originEntry
	// worktreeList reads a checkout's git worktrees; nil reads them with git.
	worktreeList func(dir string) []gitWorktree
	// worktreesNow is the clock the worktree cache ages by; nil is time.Now.
	worktreesNow func() time.Time
	worktreesMu  sync.Mutex
	worktrees    map[string]worktreesEntry

	// hostGone bounds a hand's wait for a closing host; a test ends it on a signal. Nil waits hostGoneWithin.
	hostGone func() (context.Context, context.CancelFunc)

	findingsOnce  sync.Once
	findingsStore *findings.Store
	findingsHome  string
	// PromptKey reads the engineer chat turn a fleet's chat is on; nil records none. Unlike ChatPrompt it keys no hold, so a launch with anyway records it too.
	PromptKey func(fleet string) string
	// ChatPrompt names the prompt a fleet's chat is answering; an actor's freeform launch is keyed on it.
	ChatPrompt func(fleet string) string
	// UsageRead replaces the transcript reading at a ship's exit, for tests.
	UsageRead func(ctx context.Context, sess sessionhost.Session) ExitUsage
	// Quota holds each login's plan windows; the quota hold reads it. Nil holds nothing.
	Quota *usage.Store
	// LastLive gives a ship's last live figures when its transcript has none; nil when nothing keeps them.
	LastLive func(session string) (usage.Figures, bool)
	// ForgetLive drops a ship's live figures once its usage record has read them, so a later round or a ship of the same name starts from nothing.
	ForgetLive func(session string)
	// Reserve takes a unit of each named resource, or none: it returns the
	// release, or why the first is not ready (busy, missing or pending). Nil
	// when there are no resources to hold.
	Reserve func(names []string) (release func(), name, why string)
	// GitHub is the client of the fleet's built-in GitHub source; nil when the
	// fleet has none, and the ship then sails off.
	GitHub func(fleet string) moor.GitHub
	// The delays below shorten in tests; zero keeps each one's default.
	// WakeDebounce is every wake decision's moor.WakeInput Debounce.
	WakeDebounce time.Duration
	// MoorRetry is the moor.Check RetryWindow of every count of a ship's PRs.
	MoorRetry time.Duration
	// DetailTimeout bounds one fresh read of a pull request; zero is 15 seconds.
	DetailTimeout time.Duration
	// ReRequestBudget bounds a whole Re-request review; zero is 45 seconds.
	ReRequestBudget time.Duration
	// OpenRetryFirst is the first wait before an unanswered check of a report's PRs is retried; zero is 30 seconds.
	OpenRetryFirst time.Duration
	// Log takes the service's log lines; nil writes them to stderr.
	Log io.Writer
	// StackChecker says whether a stack's top conflicts with its base; nil means the check never runs.
	StackChecker moor.StackChecker
	stackBase    stackBaseState
	// CaptureResume keeps the answered items' resume text before a report is deleted.
	CaptureResume func(session string)
	// KickCrewCheck tells the check job a run's crew proposals were queued; it must not block, and nil leaves them to the next start.
	KickCrewCheck func()

	// admitMu is held from an autopilot launch's cap check until its ship is launched,
	// so two cannot both see the last free slot. Interactive launches never take it.
	admitMu sync.Mutex
	// replayMu lets one Accept at a time replay held launches, so each starts at most once.
	replayMu sync.Mutex
	pass     sync.Mutex        // one observe at a time
	mu       sync.Mutex        // guards tracks and what they point to
	tracks   map[string]*track // the ships the log follows, by session
	// launching: a name is not known before Launch returns, so removeShipFiles
	// keeps the files while any launch is under way.
	launching   int
	launches    int                  // how many have started
	relaunching map[string]bool      // by session: stopped to be launched again
	unseen      map[string]time.Time // by session: when a launch returned before tmux listed it
	// launchingOrders holds the orders with a launch under way, so a second
	// launch of one is refused.
	launchingOrders map[OrderKey]bool
	// listing keeps an order hidden from the end of its launch until the host
	// lists its ship.
	listing map[OrderKey]unlisted
	// settling holds the exit-0 ships whose PRs are being checked, by session.
	settling map[string]bool
	// ending holds a lock per ship so a Stop, a Moor and an automatic moor do not run together.
	ending   map[string]*sync.Mutex
	settleWG sync.WaitGroup
	// open is what each live ship's report says of its open PRs, by session; under openMu.
	openMu sync.Mutex
	open   map[string]*openState
	// waking holds the moored ships with a wake under way, by session.
	waking map[string]bool
	// closing holds each ship's closeLock, by session.
	closing sync.Map
	// killing counts, by session, the kills under way; recordsMu makes each change of a launch record whole.
	killing   map[string]int
	recordsMu sync.Mutex
	removalMu sync.Mutex // one removed station's ships are taken over at a time
	// saveFailed and forgetting are under recordsMu, by session: a record's write has failed, a ship is being removed.
	saveFailed, forgetting map[string]bool
	// relaunchingLost holds the lost record of each ship whose Resume or Relaunch is past the point a Dismiss can stop.
	relaunchingLost sync.Map
	// missedRollouts holds each lost Codex ship whose rollout the list already looked for and did not find.
	missedRollouts sync.Map
	// drops counts, under recordsMu, each removal of a session's record, so a backfill read before one writes nothing.
	drops map[string]int
	// keepDue: a launch record has gone, or keep could not finish, so state is still to be pruned.
	keepDue atomic.Bool
	// stationsRev moves when GET /api/stations may answer differently.
	stationsRev atomic.Uint64
	// unlogged holds the sessions whose lost `ended` failed to write.
	unlogged sync.Map
	// started is closed by markStarted; made on first use under mu.
	started     chan struct{}
	markStarted sync.Once
	// roundLogged is each session's last round whose end is written, by launch and round, so a retried end writes none.
	roundLogged map[string]string

	mooredMu     sync.Mutex
	moored       []moor.Record // read from $ADMIRAL_HOME/moored on first use
	mooredLoaded bool
	readySeen    map[string]string   // by session: the mooring seen ready to merge; under mooredMu
	mooredPolls  map[string]polled   // by session
	itemsSeen    map[itemOf]seenItem // what a launch's lookup was answered; under mooredMu
	running      map[string]*running // live ships' PRs by session; under mooredMu
	committed    map[string]bool     // by session: a wake is making the session, so no ending takes the record; under mooredMu
	moorKick     chan struct{}
	peerStateMu  sync.Mutex
	peerSeen     string                 // the last peers' state a kick was judged on; under peerStateMu
	mergeMethods map[string]repoMethods // by fleet and repository: what GitHub says; under mooredMu
	merging      map[string]bool        // by session: a merge is under way; under mooredMu
	// autoFailed is, by session and PR, the polled status a failed auto-merge saw, so only a change retries it; under mooredMu
	autoFailed map[string]map[string]moor.Status
	// failedMethods is, by fleet and repository, the method a merge failed with, until the next read of GitHub; under mooredMu
	failedMethods map[string]string
	autoLogged    map[string]string // under mooredMu
	autoMu        sync.Mutex        // orders a switch against a mooring
	landings      sync.WaitGroup    // auto-merges under way
	pollMu        sync.Mutex        // one poll at a time
	wakeMu        sync.Mutex        // every read-modify-write of a ship's wake state; taken after mooredMu is released, never inside it
	// issueLocks holds the GitHub issues (by ClaimKey) with a launch under way, each with who holds it.
	issueLocks map[string]string
	chatLocks  map[string]string
}

type unlisted struct {
	orderStation string
	// launchingStation and launchingFleet are set on a launch another station's fleet made.
	launchingStation, launchingFleet string
	sentByStation                    string
	// source and orderID name another station's order, whose entry is keyed by the session.
	source, orderID string
	session         string
	panel           string
	at              time.Time
	resources       []string
	url             string
	issues          []string
	chat            string
	routine         string
	commitment      string
	fleet           string
}

// listedWithin: a ship killed before the host saw it must not hold its order for good.
const listedWithin = 30 * time.Second

const NotKnownMsg = "ships are not known yet"

func (s *Service) ship(sess sessionhost.Session) Ship {
	sh := FromSession(sess, time.Now())
	s.launchedConversations(sess.Name, sh.Crew)
	sh.Station = s.StationID
	sh.AutoMerge = s.State.AutoMerge(sess.Name)
	if s.Launcher != nil {
		sh.Worktree, _ = launcher.WorktreeOf(s.Launcher.Home, sess.Name)
	}
	// The lookup can read the disk, so a ship that cannot be handed anyway skips it.
	if sh.HandRefusal == "" && sh.SkillKind != "commodore" && sh.Status != StatusAnchored && sh.Status != StatusSailingOff {
		sh.HandRefusal = s.handNoCommodore(sh.Fleet, sh.Harness, sh.Dir, s.listedCommodore)
	}
	var skill string
	if sh.Skill != nil {
		skill = *sh.Skill
	}
	sh.CommodoreReason = s.commodoreReason(sh.Fleet, sh.Harness, sh.Dir, sh.SkillKind, skill, "", s.listedRefusal)
	sh.OriginRepo = s.originRepo(CheckoutOf(sh))
	s.showDrafting(&sh)
	if sh.Status == StatusNeedsYou {
		// The track's Since is set in the same pass as its status; before that
		// pass the stop is just beginning.
		since := time.Now()
		sh.StopUnknown = true
		s.mu.Lock()
		if tr := s.tracks[sess.Name]; tr != nil && !tr.Since.IsZero() {
			since, sh.StopUnknown = tr.Since, false
			sh.Seen = tr.looked.Equal(tr.Since)
		}
		s.mu.Unlock()
		sh.StopSince = since.UTC().Format(time.RFC3339Nano)
	}
	if sh.Status == StatusNeedsYou {
		var stop string
		sh.Terminal, stop = s.terminalWait(sh.Harness, sh.Launched, sh.Reason, sessionhost.PaneID(sess.PaneID))
		// A hook mints a stop id at every write, so the record's says whether this is another prompt.
		if stop != "" {
			sh.StopID = stop
		}
	}
	for i, b := range sh.Crew {
		if b.Status != sessionhost.CrewNeedsYou {
			continue
		}
		if t, stop := s.terminalWait(b.Harness, b.Launched, b.Reason, b.pane); t != nil {
			sh.Crew[i].Terminal = t
			if stop != "" {
				sh.Crew[i].StopID = stop
			}
		}
	}
	// Only the wire counts the crew: the ship's own status stays what FromSession
	// gives, for the CLI, the outcome log and every decision about the ship.
	if _, reason, since, ok := wireStatus(sh.Status, sh.Crew); ok {
		sh.Status, sh.Reason, sh.StopSince = StatusNeedsYou, reason, since
	}
	if StandsBy(sh.Status, sh.Reason, s.reportResult(sess.Name), sh.Crew) {
		sh.Status = StatusStandingBy
	}
	if p, ok := s.State.Position(sess.Name); ok {
		sh.Position = &p
	}
	prs, p := s.runPRs(sess)
	if len(prs) > 0 {
		sh.PRs, sh.Stale = prs, p.stale
		sh.CarriesPRs = slices.ContainsFunc(prs, func(p moor.PR) bool { return p.State == "OPEN" })
		if !p.at.IsZero() {
			sh.PolledAt = p.at.Format(time.RFC3339)
		}
	}
	sh.OpenPRs = withCarried(s.carriedOpen(sess), s.openPRsOf(sess.Name))
	if len(sh.OpenPRs) == 0 {
		sh.OpenPRs = nil
	}
	if sh.OpenDir = sh.Worktree; sh.OpenDir == "" {
		heads := s.openHeadsOf(sess.Name)
		head := ownHead(sh.OpenPRs, prs, func(u string) string { return cmp.Or(p.status[u].HeadBranch, heads[u]) })
		sh.OpenDir = s.openDir(sh.Dir, sess.PanePaths, head)
	}
	if s.Tail != nil {
		sh.Tail = s.Tail(sess.Name)
	}
	if s.Sandbox != nil && !sess.PaneDead {
		sh.Sandbox = s.Sandbox(sess.Name)
	}
	if s.Titling != nil && !sh.Titled {
		sh.Titling = s.Titling(sess.Name)
	}
	return sh
}

func roundOf(o map[string]string) int {
	n, err := strconv.Atoi(o["round"])
	if err != nil { // out of range answers the largest int, which a +1 turns negative
		return 0
	}
	return max(n, 0)
}

// FromSession has no position; the CLI uses it when the server is not running.
func FromSession(sess sessionhost.Session, now time.Time) Ship {
	o, session := sess.Options, sess.Name
	sh := Ship{Session: session, Name: o["name"], Fleet: o["fleet"], FleetName: o["fleet-name"],
		FleetColor: o["fleet-color"], Harness: o["harness"], Dir: o["dir"], Repo: filepath.Base(o["dir"]),
		Source: o["source"], Panel: o["panel"], Title: o["title"], URL: o["url"], Link: o["link"], Titled: o["titled"] != "", OrderID: o["order"], Launched: o["launched"], FirstLaunched: firstLaunched(o), Via: o["via"], Chat: o["chat"], Routine: o["routine"], Commitment: o["commitment"], Scout: o["scout"] != "", PromptKey: o["prompt-key"], Round: roundOf(o), Status: status(sess, now), Returning: o[sessionhost.OptReturning] != "",
		Handing: o[sessionhost.OptHanding] != "", OrderStation: o["order_station"], LaunchingStation: o["launching-station"], LaunchingFleet: o["launching-fleet"], SentByStation: o["sent-by-station"], HandRefusal: handHarnessRefusal(session, o["harness"]), HandFailed: o[sessionhost.OptHandFailed], Unsent: o[sessionhost.OptUnsent], SkillKind: o["skill-kind"]}
	if o["local-only"] != "" {
		// The option only says the ship has a worktree: the name is Admiral's own, never text a ship could set.
		sh.LocalOnly = true
		if o["branch"] != "" {
			sh.Branch = "admiral/" + session
		}
	}
	sh.ExitCode, sh.ExitSignal = exit(sess)
	if sh.Status == "anchored" {
		sh.StoppedBy = o[sessionhost.OptStoppedBy]
	}
	sh.Crew, sh.Agents = crewBoats(sess.Crew, now), sess.Subagents
	if sh.Agents == nil {
		sh.Agents = []sessionhost.Subagent{}
	}
	sh.Subagents = runningSubagents(sh.Agents)
	sh.CrewLive = crewLive(sh.Crew)
	if sh.Status == StatusNeedsYou {
		sh.Reason = reasonOf(sess)
		if id := o[sessionhost.OptStopID]; sessionhost.ValidStopID(id) {
			sh.StopID = id
		}
	}
	if id, via, _ := strings.Cut(o[sessionhost.OptStopAnswered], " "); sessionhost.ValidStopID(id) && (via == "" || via == "admiralbot") {
		sh.StopAnswered = &StopAnswered{StopID: id, Via: via}
	}
	if o["dir"] == "" {
		sh.Repo = ""
	}
	if sk := o["skill"]; sk != "" {
		sh.Skill = &sk
	}
	if is := o["issues"]; is != "" {
		sh.Issues = strings.Split(is, ",")
	}
	if r := o["resources"]; r != "" {
		sh.Resources = strings.Split(r, ",")
	}
	return sh
}

func (s *Service) List() []Ship {
	out := []Ship{}
	live := map[string]bool{}
	records := s.launchRecords()
	byName := map[string]moor.LaunchRecord{}
	for _, r := range records {
		byName[r.Session] = r
	}
	for _, sess := range s.sessions() {
		r := byName[sess.Name]
		if leftover(r, sess) { // listed with the lost ships
			continue
		}
		// Until a brought-back session has its ship options, the lost ship is what is listed.
		if _, back := s.relaunchingLost.Load(sess.Name); sess.IsShip() || !back {
			live[sess.Name] = true
		}
		if !sess.IsShip() {
			continue
		}
		sh := s.ship(sess)
		if !r.Resuming.IsZero() {
			sh.Resuming = true
			if sess.PaneDead && !s.resumeStarted(context.Background(), sess, r) { // not anchored: the next pass calls it lost
				sh.Status = StatusUnderway
			}
		}
		out = append(out, sh)
	}
	return append(out, append(s.mooredShips(live), s.lostShips(live, records)...)...)
}

func (s *Service) message() any {
	return map[string]any{"type": "ships", "ships": s.List()}
}

// messageFor is the ships message c gets. Stations' ships go only to a /ws/v1 browser: the classic UI on /ws acts by
// session alone, and a station would be sent its own ships back.
func (s *Service) messageFor(c *server.Client) any {
	if _, station := c.Station(); station {
		read := s.Host.ReadAll() // before the list, which is then at least as whole
		return map[string]any{"type": "ships", "ships": s.List(), "complete": read}
	}
	if !c.Versioned() || s.StationShips == nil {
		return s.message()
	}
	rev := s.stationsRev.Load()
	// Read before the ships, which are then at least as new as what it says of them.
	whole := []string{}
	if s.StationComplete != nil {
		whole = append(whole, s.StationComplete()...)
	}
	all := []any{}
	for _, sh := range s.List() {
		all = append(all, sh)
	}
	for _, sh := range s.StationShips() {
		all = append(all, sh)
	}
	m := map[string]any{"type": "ships", "ships": all, "complete_stations": whole, "stations_rev": rev}
	if s.PairedStations != nil {
		// Never null: an empty list is how an open page learns this station left its group.
		m["paired"] = append([]string{}, slices.Sorted(maps.Keys(s.PairedStations()))...)
	}
	if s.StationOffline != nil {
		if offline := s.StationOffline(); len(offline) > 0 {
			m["offline"] = offline
		}
	}
	encoded, err := server.Encode(m)
	if err != nil {
		return m
	}
	return encoded
}

// BumpStationsRev makes open pages read the stations again with the next ships message.
func (s *Service) BumpStationsRev() { s.stationsRev.Add(1) }

// StationShipsChanged sends the sockets that list stations' ships the new list.
func (s *Service) StationShipsChanged() {
	s.takeOverUnpaired()
	s.sweepSentOrders()
	s.Hub.BroadcastOnceEach("ships", s.messageFor)
	s.kickOnPeerChange()
}

func (s *Service) broadcast() {
	s.Hub.BroadcastOnceEach("ships", s.messageFor)
	if s.OnChange != nil {
		s.OnChange()
	}
}

func (s *Service) Connected(c *server.Client) {
	_ = c.SendOnce("ships", func() any { return s.messageFor(c) })
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ships", s.serveList)
	mux.HandleFunc("POST /api/ships", s.serveLaunch)
	mux.HandleFunc("PUT /api/ships/{session}/position", s.servePosition)
	mux.HandleFunc("POST /api/ships/{session}/ready-seen", s.serveReadySeen)
	mux.HandleFunc("POST /api/ships/{session}/input-seen", s.serveInputSeen)
	mux.HandleFunc("POST /api/ships/{session}/seen", s.serveSeen)
	mux.HandleFunc("POST /api/ships/{session}/dismiss", s.serveDismiss)
	mux.HandleFunc("POST /api/ships/{session}/unfollow", s.serveUnfollow)
	mux.HandleFunc("POST /api/ships/{session}/wake", s.serveWake)
	mux.HandleFunc("POST /api/ships/{session}/resume", s.serveResume)
	mux.HandleFunc("POST /api/ships/{session}/relaunch", s.serveRelaunch)
	mux.HandleFunc("POST /api/lost/resume", s.serveResumeAll)
	mux.HandleFunc("POST /api/ships/{session}/answer-review", s.serveAnswerReview)
	mux.HandleFunc("POST /api/ships/{session}/fix", s.serveFix)
	mux.HandleFunc("POST /api/ships/{session}/next", s.serveNext)
	mux.HandleFunc("POST /api/ships/{session}/admiralbot-messages", s.serveAdmiralBotMessage)
	mux.HandleFunc("POST /api/ships/{session}/rereview", s.serveRereview)
	mux.HandleFunc("POST /api/ships/{session}/pr/rerequest", s.serveReRequest)
	mux.HandleFunc("GET /api/outcomes", s.serveOutcomes)
	mux.HandleFunc("GET /api/ships/{session}/findings", s.serveFindings)
	mux.Handle("POST /api/ships/{session}/merge", s.stationOrGuarded(http.HandlerFunc(s.serveMerge)))
	mux.Handle("PUT /api/ships/{session}/auto-merge", s.autoMergeSwitch(http.HandlerFunc(s.serveAutoMerge)))
	mux.Handle("PUT /api/ships/{session}/merge-method", s.stationOrGuarded(http.HandlerFunc(s.serveMergeMethod)))
	mux.Handle("POST /api/ships/{session}/update-branch", s.stationOrGuarded(http.HandlerFunc(s.serveUpdateBranch)))
	mux.Handle("POST /api/ships/{session}/ready-for-review", s.stationOrGuarded(http.HandlerFunc(s.serveReadyForReview)))
	mux.HandleFunc("GET /api/ships/{session}/stack", s.serveStackShape)
	mux.Handle("POST /api/ships/{session}/stack", s.stationOrGuarded(http.HandlerFunc(s.serveStackLink)))
	mux.HandleFunc("POST /api/moored/refresh", s.serveMooredRefresh)
	mux.HandleFunc("POST /api/ships/{session}/crew/{name}/close", s.serveCrewClose)
	mux.HandleFunc("POST /api/ships/{session}/messages", s.serveSendInput)
	mux.HandleFunc("POST /api/ships/{session}/interrupt", s.serveInterrupt)
	mux.HandleFunc("POST /api/ships/{session}/paste-image", s.servePasteImage)
	mux.HandleFunc("POST /api/ships/{session}/sandbox-off", s.serveSandboxOff)
	mux.HandleFunc("POST /api/ships/{session}/answer", s.serveAnswer)
	mux.HandleFunc("POST /api/ships/{session}/crew/{name}/answer", s.serveAnswer)
	mux.HandleFunc("POST /api/ships/{session}/stop", s.serveStop)
	mux.HandleFunc("POST /api/ships/{session}/return", s.serveReturn)
	mux.HandleFunc("POST /api/ships/{session}/commodore", s.serveHand)
	mux.HandleFunc("GET /api/ships/{session}/pr", s.servePRDetail)
	mux.HandleFunc("POST /api/ships/{session}/crew/{name}/messages", s.serveSendInput)
	mux.HandleFunc("POST /api/ships/{session}/crew/{name}/interrupt", s.serveInterrupt)
	mux.HandleFunc("POST /api/ships/{session}/crew/{name}/paste-image", s.servePasteImage)
}

// A paired station applied its own merge guard to its engineer's request before forwarding it.
func (s *Service) stationOrGuarded(h http.Handler) http.Handler {
	guarded := s.mergeGuarded(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.StationOf != nil && s.StationOf(r) != "" {
			h.ServeHTTP(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// autoMergeSwitch also takes AdmiralBot's request without the merge token: the guard fenced it to its fleet's ships.
func (s *Service) autoMergeSwitch(h http.Handler) http.Handler {
	other := s.stationOrGuarded(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := actor.FleetOf(r.Context()); ok {
			h.ServeHTTP(w, r)
			return
		}
		other.ServeHTTP(w, r)
	})
}

// tick catches changes no tmux event announces: NoHookWait and the end of the sail-off.
var tick = 500 * time.Millisecond

func (s *Service) Run(ctx context.Context) {
	events, cancel := s.Host.Subscribe()
	defer cancel()
	defer s.settleWG.Wait()
	var seen string
	select {
	case <-s.Host.Ready():
		// A ship that died while Admiral was stopped gets its `ended` first.
		// Before any pass: a failed Resume it marks logs itself, and would be read here before its line is written.
		s.repairLost()
		s.baselineAll()
		s.observe(ctx)
		// An exit-0 ship from before a restart is checked at once, not after another sail-off delay.
		for _, sess := range s.sessions() {
			if sess.IsShip() && exitedCleanly(sess) && !s.unresumed(sess) {
				s.settle(ctx, sess)
			}
		}
		_ = s.Host.Sync(ctx)
		s.checkLaunches(ctx)
		s.takeOverUnpaired()
		s.keep()
		seen = s.broadcastSeen()
		s.markStarted.Do(func() { close(s.startedCh()) })
	case <-ctx.Done():
		return
	}
	sailing := map[string]time.Time{} // exit-0 ships by when they were first seen dead
	ticks := s.ticks
	if ticks == nil {
		timer := time.NewTicker(tick)
		defer timer.Stop()
		ticks = timer.C
	}
	for {
		var bells []sessionhost.Event
		resumed := false
		gone, changed := false, false
		select {
		case ev := <-events:
			for more := true; more; { // one push for a burst
				gone = gone || prunes(ev)
				resumed = resumed || ev.Kind == sessionhost.Resumed
				if ev.Kind == sessionhost.Bell {
					bells = append(bells, ev)
				}
				select {
				case ev = <-events:
				default:
					more = false
				}
			}
			changed = true
		case <-ticks:
			changed = s.signature() != seen
		case <-ctx.Done():
			return
		}
		for _, ev := range bells {
			s.bell(ctx, ev)
		}
		if resumed {
			s.baselineAll()
		}
		s.clearLateRuleStops()
		s.restoreOvertakenStops()
		s.settleGonePrompts()
		s.observe(ctx)
		changed = s.checkLaunches(ctx) || changed
		s.advanceReturns()
		s.advanceScouts()
		s.advanceHands()
		s.advanceDrafting()
		s.refreshOpenPRs(ctx)
		s.autoMoor(ctx)
		s.finishLocal(ctx)
		s.sailOff(ctx, sailing)
		s.advanceMessages() // after the steps that moor or finish a ship, which win over a message
		s.advanceStalls()
		due := s.keepDue.Swap(false) // before keep reads the records, so one removed meanwhile is not missed
		if (gone || due) && !s.keep() {
			s.keepDue.Store(true)
		}
		if changed {
			seen = s.broadcastSeen()
		}
	}
}

func prunes(ev sessionhost.Event) bool {
	return ev.Kind == sessionhost.SessionRemoved || ev.Kind == sessionhost.Resumed || ev.Kind == sessionhost.Gone
}

// broadcastSeen takes the signature before sending, so a change made while sending differs from it and goes out again.
func (s *Service) broadcastSeen() string {
	sig := s.signature()
	s.broadcast()
	return sig
}

func (s *Service) signature() string {
	var b strings.Builder
	// A server read with no ship to show still changes what stations are told.
	b.WriteString(strconv.FormatBool(s.Host.ReadAll()))
	for _, sh := range s.List() {
		b.WriteString(sh.Session + "=" + sh.Status + ":" + sh.Reason + ":" + sh.Recover + crewSignature(sh) + "|" + sh.Tail + "|" + strconv.FormatBool(sh.Titling) + sh.Title + "|" + sh.Link + "|" + sh.HandRefusal + "|" + sh.CommodoreReason + ";")
		if sh.Sandbox != nil {
			b.WriteString(sh.Sandbox.Platform + ":" + sh.Sandbox.Cause + ";")
		}
	}
	return b.String()
}

// bell exists because Codex has no waiting hook. The state goes into the pane so
// it has one source of truth and survives a restart.
func (s *Service) bell(ctx context.Context, ev sessionhost.Event) {
	// The event names its own server: two servers may hold a ship by one name.
	var sess sessionhost.Session
	found := false
	for _, row := range s.sessions() {
		if row.Name == ev.Session && row.IsShip() && (ev.Socket == "" || row.Socket == ev.Socket) {
			sess, found = row, true
			break
		}
	}
	if !found || sess.Options["harness"] != "codex" || sess.PaneDead || sess.State == "needs_you" {
		return
	}
	if err := s.setPaneState(ctx, sess.PaneID, "needs_you", "bell"); err == nil {
		_ = s.Host.SyncSession(ctx, sess.Name)
	}
}

// Asking puts a Codex ship or crew boat (crew empty for the ship) at needs_you with the bell's reason while its server
// waits on a question, and back to working once it does not. Only a pane the hooks have not put at needs_you for
// something else is written, and only the observer's own mark is cleared.
func (s *Service) Asking(session, crew string, asking bool) {
	sess, ok := s.find(session)
	if !ok {
		return
	}
	harness, dead, state, reason, boatPane := sess.Options["harness"], sess.PaneDead, sess.State, sess.Reason, ""
	if crew != "" {
		i := slices.IndexFunc(sess.Crew, func(c sessionhost.Crew) bool { return c.Name == crew })
		if i < 0 {
			return
		}
		b := sess.Crew[i]
		harness, dead, state, reason, boatPane = b.Harness, b.State == sessionhost.CrewAnchored, b.State, b.Reason, b.PaneID
	}
	if harness != "codex" || dead {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mark := func(state, reason string) {
		var err error
		if crew == "" {
			err = s.setShipState(ctx, session, state, reason)
		} else {
			err = s.setPaneState(ctx, boatPane, state, reason)
		}
		if err == nil {
			_ = s.Host.SyncSession(ctx, session)
		}
	}
	switch {
	case asking && state != "needs_you":
		mark("needs_you", "bell")
	case !asking && state == "needs_you" && reason == "bell":
		mark("working", "")
	}
}

// TerminalAnswered settles a ship's permission needs-you stop after the terminal answered the prompt: an approval clears it, a denial leaves the ship needing the engineer.
func (s *Service) TerminalAnswered(session string, denied bool) {
	sess, ok := s.find(session)
	if !ok || sess.PaneDead || sess.PaneID == "" {
		return
	}
	// Under the answer's lock and on the pane's own options, so a deny or a hook that just wrote a stop is not cleared.
	mu, _ := s.answering.LoadOrStore(string(sess.PaneID), new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	// A prompt that opened while this waited for the lock still needs the engineer.
	if s.ServerPermissionOpen != nil && s.ServerPermissionOpen(session, "") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, err := s.readPaneOption(ctx, sessionhost.PaneID(sess.PaneID), "state")
	if err != nil || state != "needs_you" {
		return
	}
	if reason, err := s.readPaneOption(ctx, sessionhost.PaneID(sess.PaneID), "reason"); err != nil || reason != "notification:permission_prompt" {
		return
	}
	next, why := "working", ""
	if denied {
		// The pane sits at its prompt after a deny, as after Admiral's own.
		next, why = "needs_you", "stop"
	}
	if err := s.setShipState(ctx, session, next, why); err == nil {
		_ = s.Host.SyncSession(ctx, session)
		s.broadcast()
	}
}

func (s *Service) sailOff(ctx context.Context, since map[string]time.Time) {
	now := time.Now()
	live := map[string]bool{}
	for _, sess := range s.sessions() {
		if !sess.IsShip() || !exitedCleanly(sess) || s.unresumed(sess) {
			continue
		}
		live[sess.Name] = true
		if _, ok := since[sess.Name]; !ok {
			since[sess.Name] = now
		}
		if now.Sub(since[sess.Name]) >= SailOffDelay {
			s.settle(ctx, sess)
		}
	}
	for name := range since {
		if !live[name] {
			delete(since, name)
		}
	}
}

func (s *Service) find(session string) (sessionhost.Session, bool) {
	for _, sess := range s.sessions() {
		if sess.Name == session && sess.IsShip() {
			return sess, true
		}
	}
	return sessionhost.Session{}, false
}

// keep says whether it pruned all it can: a lost server or a launch under way leaves some for later.
func (s *Service) keep() bool {
	s.mu.Lock()
	launches, busy := s.launches, s.launching > 0 // before the sessions are read, so a launch meanwhile is noticed
	s.mu.Unlock()
	live := map[string]bool{}
	all := s.Host.ReadAll() // before the sessions are read, so they are complete
	rows, lost := s.Host.Snapshot()
	// By design one lost member pauses keep for every fleet.
	if len(lost) > 0 {
		return false // a lost fleet's ships are only unlisted, not over
	}
	for _, sess := range rows {
		live[sess.Name] = true
	}
	for _, name := range s.Host.Unreadable() { // alive, only unreadable
		live[name] = true
	}
	launched, err := moor.ListLaunches(s.Launcher.Home)
	if err != nil {
		return false // which ships are lost is not known
	}
	kept := maps.Clone(live)
	for _, r := range launched { // a ship whose session is gone keeps its place
		kept[r.Session] = true
	}
	s.State.Keep(kept)
	return !busy && s.keepShips(live, launches, all)
}

// keepShips prunes what state holds of a ship past its session: a moored, launching or relaunching ship is not over.
func (s *Service) keepShips(live map[string]bool, launches int, all bool) bool {
	launched, err := moor.ListLaunches(s.Launcher.Home) // before the moored records, which take a ship over before its launch record goes
	if err != nil {
		return false
	}
	records, err := moor.List(s.Launcher.Home)
	if err != nil {
		return false
	}
	ships := maps.Clone(live)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.launching > 0 || s.launches != launches {
		return false
	}
	s.addUnlisted(ships, live, records, launched)
	s.State.KeepShips(ships)
	if all {
		// An anchored ship is still listed and polled, so its record stays until its session goes.
		over := func(b state.BuildRecord) bool { return !s.stillAround(ships, b) }
		s.State.PruneBuildRecords(over, time.Now())
	}
	s.State.DropSettledMessages(ships, s.messageTime().Add(-messageSettledFor))
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeRefusal answers a refused launch or resume with its body, so a client can act on the cause.
func writeRefusal(w http.ResponseWriter, r *http.Request, lerr *launcher.Error) {
	body := lerr.Body()
	// The session would name a ship AdmiralBot is told only the fleet of.
	if _, ok := actor.FleetOf(r.Context()); ok {
		delete(body, "held_by")
	}
	writeJSON(w, lerr.Status, body)
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request) {
	// home says whose ships these are, for the commands that find a server by port.
	list := s.List()
	if fleet, ok := actor.FleetOf(r.Context()); ok {
		list = slices.DeleteFunc(list, func(sh Ship) bool { return sh.Fleet != fleet })
		// The fleet's crossed ships run on another station, so only the relayed list shows them.
		if s.StationShips != nil {
			list = append(list, LaunchedFrom(s.StationShips(), s.StationID, fleet)...)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ships": list, "home": home.ID(s.Launcher.Home)})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// releaseWhenListed keeps the reservation until the host lists the ship, which
// holds the resources from then on, so a failed sync after the launch doesn't free them early.
func (s *Service) releaseWhenListed(session string, release func()) {
	if _, ok := s.find(session); ok {
		release()
		return
	}
	go func() {
		defer release()
		for i := 0; i < 100; i++ {
			time.Sleep(100 * time.Millisecond)
			if _, ok := s.find(session); ok {
				return
			}
		}
	}()
}

// gate is the autopilot check; a QuietGate launch leaves its refusal to the caller, with no Inbox notice.
func (s *Service) gate(fleet config.Fleet, req launcher.Request) error {
	if req.QuietGate {
		return autopilotgate.CheckQuiet(s.Launcher.Home, fleet, req.Harness)
	}
	return autopilotgate.Check(s.Launcher.Home, fleet, req.Harness)
}

// scoutGate is a scout's check: the scout and autopilot probes, then the advisor an autopilot ship needs too.
// It posts no Inbox notice: the caller shows the 400.
func (s *Service) scoutGate(fleet config.Fleet, req launcher.Request) error {
	scout := s.Launcher.ScoutGate
	if scout == nil {
		scout = func(fleet config.Fleet, harness string) error {
			return autopilotgate.CheckScout(s.Launcher.Home, fleet, harness)
		}
	}
	if err := scout(fleet, req.Harness); err != nil {
		return err
	}
	return autopilotgate.CheckQuiet(s.Launcher.Home, fleet, req.Harness)
}

// admit checks what a launch over HTTP may claim and takes its resources: autopilot
// mode needs a guarded harness and room under max_ships. The caller holds admitMu
// for an autopilot launch until LaunchOrder returns.
func (s *Service) admit(req launcher.Request) (release func(), lerr *launcher.Error) {
	release = func() {}
	if lerr := s.riskGate(req); lerr != nil {
		return release, lerr
	}
	cfg := s.Launcher.Config()
	if req.Unattended {
		if hold, held := s.QuotaHold(req.Fleet, req.Harness); held {
			why := hold.Why(config.HarnessName(req.Harness), time.Now(), time.Local)
			return release, &launcher.Error{Status: http.StatusConflict, Msg: why, Wait: why, Cause: launcher.CauseQuota}
		}
	}
	if req.Autopilot {
		fleet, ok := cfg.Fleet(req.Fleet)
		if !ok {
			return release, &launcher.Error{Status: http.StatusNotFound, Msg: "fleet " + strconv.Quote(req.Fleet) + " not found"}
		}
		if _, ok := fleet.Harness(req.Harness); !ok {
			return release, &launcher.Error{Status: http.StatusNotFound, Msg: "fleet " + fleet.Name + " has no " + req.Harness + " dock"}
		}
		check := s.gate
		if req.Scout {
			check = s.scoutGate
		}
		if err := check(fleet, req); err != nil {
			return release, &launcher.Error{Status: http.StatusBadRequest, Msg: err.Error()}
		}
	}
	for _, name := range req.Resources {
		if _, ok := cfg.Resources[name]; !ok {
			return release, &launcher.Error{Status: http.StatusBadRequest, Msg: "no resource named " + strconv.Quote(name)}
		}
	}
	// A Resume or relaunch is a ship that already counted. A proposal launch and an instruction launch are the engineer's own act: like a hand wake they count toward the cap and are never blocked by it. A scout counts, and is never blocked.
	if req.Autopilot && req.By != "proposal" && !req.OnInstruction && !req.Scout && !req.Resume() && !req.Relaunch() {
		// Ships the host lists, ships launched but not listed yet, and launches
		// still running (a hand launch is not counted twice by much: it errs
		// towards refusing).
		n := 0
		for _, sh := range append(s.List(), s.Pending()...) {
			if IsLive(sh.Status) {
				n++
			}
		}
		s.mu.Lock()
		n += s.launching
		s.mu.Unlock()
		if n >= cfg.MaxShips {
			return release, &launcher.Error{Status: http.StatusConflict, Msg: launcher.AutopilotCapText + " of " +
				strconv.Itoa(cfg.MaxShips) + plural(cfg.MaxShips, " ship", " ships") + " (Autopilot ships at once, max_ships)", Wait: WaitCap, Cause: launcher.CauseCap}
		}
	}
	if len(req.Resources) > 0 && s.Reserve != nil {
		rel, name, why := s.Reserve(req.Resources)
		if rel == nil {
			return release, &launcher.Error{Status: http.StatusConflict, Msg: "resource " + strconv.Quote(name) + " is " + why,
				Wait: "Waiting for " + name + " (" + why + ")", Cause: launcher.CauseResources}
		}
		release = rel
	}
	return release, nil
}

// needsHost says a launch's refusal rules read the ship list, so an empty one before the host's first read would let a held order start twice.
func needsHost(req launcher.Request) bool {
	return !req.KeepsOwnClaims() && (req.Source != "" || len(req.Issues) > 0 || req.ChatOption() != "" || req.RoutineKey != "" || req.CommitmentKey != "")
}

// LaunchOrder serves hand launches and autopilot alike, so the refusal rules
// cannot drift. A source's order launches with the source's text, whatever the request holds.
func (s *Service) LaunchOrder(req launcher.Request) (Ship, *launcher.Error) {
	got, lerr := s.launchOrder(req)
	if lerr == nil {
		s.settleHeld(req)
		// Only now is the launch no longer in flight, so this poll can give the ship its build's PRs.
		if _, resumes := resumedRun(req); resumes && req.Session == "" {
			s.RefreshMoored()
		}
	}
	return got, lerr
}

func (s *Service) launchOrder(req launcher.Request) (Ship, *launcher.Error) {
	// Another station's order arrives resolved, and its holds are that station's.
	theirs := req.OrderStation != ""
	if theirs && req.Order != nil {
		req.Text, req.Title, req.URL, req.Panel = req.Order.Text, req.Order.Title, req.Order.URL, req.Order.View
	}
	var layerPRs []string
	if theirs && req.Order != nil { // only the order's own station reads its stack, so the layers arrive with it
		layerPRs = slices.Clone(req.Order.Layers[:min(len(req.Order.Layers), maxFreshPerPoll)])
	}
	own := req.Source != "" && !req.KeepsRecordedOrder() && !theirs
	stack := req.Stack && own
	layer, stackTitle := req.OrderID, ""
	if stack { // the order becomes the GitHub stack's URL before the held-order check, so any layer's launch meets the same hold
		url, title, lerr := s.stackOf(req.Source, layer)
		if lerr != nil {
			return Ship{}, lerr
		}
		stackTitle, req.URL, req.OrderID = title, url, url
		layerPRs = s.Orders.StackPRs(req.Source, layer)
	}
	key := OrderKey{req.Source, req.OrderID}
	if req.Source == "" && !req.KeepsRecordedOrder() { // only a source's order sets a title and URL, so a client's never stand
		req.Title, req.URL = "", req.EventURL // EventURL is json:"-", so only the scheduler can set it
	}
	if req.Source == "" && !req.KeepsRecordedOrder() && !req.Scout {
		req.LaunchPRs = conversation.PRURLsInText(req.Note + "\n" + req.Text)
		req.LaunchPRs = req.LaunchPRs[:min(len(req.LaunchPRs), maxFreshPerPoll)] // a pasted list must not become a flood of GitHub asks
	}
	if len(req.Issues) > 0 {
		if req.Source == "" && !req.KeepsRecordedOrder() {
			hosts := []string{github.DefaultHost}
			if fleet, ok := s.Launcher.Config().Fleet(req.Fleet); ok {
				hosts = launcher.GitHubHosts(s.Launcher.Config(), fleet)
			}
			var lerr *launcher.Error
			if req.Issues, lerr = CheckIssueURLs(req.Issues, hosts); lerr != nil {
				return Ship{}, lerr
			}
		} else {
			for _, u := range req.Issues {
				if _, ok := ClaimKey(u); !ok {
					return Ship{}, &launcher.Error{Status: http.StatusBadRequest, Msg: "issues must be GitHub issue URLs, not " + strconv.Quote(u)}
				}
			}
		}
		req.Issues = distinctIssues(req.Issues)
		req.URL = req.Issues[0]
	}
	chat := req.ChatOption()
	self := "" // a wake's own moored record holds its key and claims
	if req.KeepsOwnClaims() {
		self = cmpName(req.Name, req.Session)
	}
	if needsHost(req) && !s.Host.ReadFor(s.fleetKey(req.Fleet)) {
		return Ship{}, &launcher.Error{Status: http.StatusServiceUnavailable, Msg: NotKnownMsg, Wait: WaitHost, Cause: launcher.CauseHost}
	}
	// A hand launch's anyway opens a second ship on a held order or issue; AdmiralBot's never does.
	another := req.Anyway && req.ByFleet == ""
	if own {
		if !s.lockOrder(key) {
			return Ship{}, s.orderRefused(req, key)
		}
		defer s.unlockOrder(key)
		if _, elsewhere := s.orderElsewhere(key); !another && !req.Relaunch() && (elsewhere || HiddenOrders(s.List())[key]) {
			return Ship{}, s.orderRefused(req, key)
		}
		order, lerr := s.ResolveOrder(req.Source, layer)
		if lerr != nil {
			if req.Relaunch() {
				return Ship{}, orderUnread(lerr)
			}
			return Ship{}, lerr
		}
		if stack {
			order.Text, order.Title, order.URL = req.URL, stackTitle, req.URL
		}
		req.Text, req.Title, req.URL = order.Text, order.Title, order.URL
		if req.Panel == "" {
			req.Panel = order.View
		}
		if len(req.Issues) > 0 {
			req.URL = req.Issues[0]
		}
	}
	if issues := claimed(req); len(issues) > 0 {
		if holder, ok := s.lockIssues(issues, "a launch in flight"); !ok {
			return Ship{}, issueHeld(holder, "")
		}
		defer s.unlockIssues(issues)
		if sh, held := s.ownHolder(issues, self); held && !another {
			return Ship{}, issueHeld(holderOf(req, sh), sh.Session)
		}
	}
	// Only a launch by hand gets past another station's claim, and a ship's own round is not a new claim.
	// A stack's layers and the pull requests a freeform launch names are held like an order's own.
	if byHand := another && !req.Automated(); !req.KeepsOwnClaims() && !byHand {
		urls := slices.Concat(claimed(req), layerPRs, req.LaunchPRs)
		// To the station that sent the launch, this station's moored pull requests are another's claim.
		if req.SentByStation != "" {
			if sh, ok := s.mooredCarrier(urls); ok {
				return Ship{}, held("PR", holderOf(req, sh), sh.Session)
			}
		}
		var peers map[string]Holder
		for _, u := range urls {
			k := groupKeyOf(u)
			if k == "" {
				continue
			}
			if peers == nil {
				peers = s.peerClaims()
			}
			if h, held := peers[k]; held {
				what := "issue"
				if claimKeyOf(u) == "" {
					what = "PR"
				}
				return Ship{}, peerHeld(req, h, what)
			}
		}
	}
	if chat != "" && !req.KeepsOwnClaims() {
		if holder, ok := s.lockChat(chat, "a launch in flight"); !ok {
			return Ship{}, chatHeld(holder)
		}
		defer s.unlockChat(chat)
		for _, sh := range append(s.List(), s.Pending()...) {
			if sh.Chat == chat {
				return Ship{}, chatHeld(holderOf(req, sh))
			}
		}
	}
	if req.RoutineKey != "" && !req.KeepsOwnClaims() {
		if holder, ok := s.lockChat(req.RoutineKey, "a launch in flight"); !ok {
			return Ship{}, routineHeld(holder)
		}
		defer s.unlockChat(req.RoutineKey)
		for _, sh := range append(s.List(), s.Pending()...) {
			if sh.Routine == req.RoutineKey {
				return Ship{}, routineHeld(holderOf(req, sh))
			}
		}
	}
	if req.CommitmentKey != "" && !req.KeepsOwnClaims() {
		if holder, ok := s.lockChat(req.CommitmentKey, "a launch in flight"); !ok {
			return Ship{}, commitmentHeld(holder)
		}
		defer s.unlockChat(req.CommitmentKey)
		for _, sh := range append(s.List(), s.Pending()...) {
			if sh.Commitment == req.CommitmentKey {
				return Ship{}, commitmentHeld(holderOf(req, sh))
			}
		}
	}
	s.mu.Lock()
	s.launching++
	s.launches++
	s.mu.Unlock()
	defer s.launchDone()
	clock := time.Now
	if s.launchNow != nil {
		clock = s.launchNow
	}
	at := clock().UTC().Truncate(time.Second) // GitHub's PR times are whole seconds
	mark := s.State.LaunchedOnMark()
	got, err := s.Launcher.Launch(req)
	if err != nil {
		if le, ok := err.(*launcher.Error); ok {
			return Ship{}, le
		}
		return Ship{}, &launcher.Error{Status: http.StatusInternalServerError, Msg: err.Error()}
	}
	s.State.SetLastDir(req.Fleet, req.Harness, got.Options["dir"]) // the cleaned path the launch used
	// Before the writes below: each saves the whole store, so none reaches disk without this record.
	s.recordLaunch(got.Session, req, mark)
	if req.Resume() {
		s.keepResumed(req, got)
	} else {
		s.keepLaunch(req, got, layerPRs)
	}
	// Set on every launch, so a reused name inherits nothing.
	if err := s.State.SetAutoMerge(got.Session, req.AutoMerge); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its auto-merge switch cannot be written: %v\n", got.Session, err)
	}
	// Only a wake or a hand names its session; their round and key come from options the ship can write.
	if req.Session == "" {
		if err := s.State.SetFirstLaunch(got.Session, at); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its first launch cannot be written, so a restart turns auto-merge away: %v\n", got.Session, err)
		}
		if err := s.State.SetCommitmentKey(got.Session, req.CommitmentKey); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its commitment cannot be written, so a restart loses its campaign's auto-merge: %v\n", got.Session, err)
		}
		s.recordBuild(got.Session, at, req)
	}
	s.launched(req, got, req.Panel)
	if own && !stack && !req.Relaunch() {
		s.Orders.Launched(req.Source, req.OrderID)
	}
	// Not the request's context: a client that hangs up must not abandon the read.
	syncCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = s.Host.Sync(syncCtx)
	cancel()
	if _, _, _, ok := moor.ParsePR(req.URL); ok || len(req.LaunchPRs) > 0 {
		s.RefreshMoored() // a review ship is found by the next poll, not after the poll interval
	} else if _, _, _, _, ok := moor.ParseStack(req.URL); ok {
		s.RefreshMoored()
	}
	sess := sessionhost.Session{Name: got.Session, Options: got.Options}
	now, listed := s.find(got.Session)
	if !listed {
		s.holdUnseen(got.Session)
	}
	if listed {
		sess = now
	} else if req.Source != "" || len(req.Issues) > 0 || chat != "" || req.RoutineKey != "" || req.CommitmentKey != "" {
		// The pending listing is keyed by this station's order, so a launch of none is keyed by its session.
		if req.Source == "" || theirs {
			key = OrderKey{OrderID: got.Session}
		}
		s.holdUnlisted(key, got.Session, req.Panel, req.Resources)
		if theirs {
			s.setUnlistedOrder(key, req.OrderStation, req.Source, req.OrderID)
		}
		s.setUnlistedLaunching(key, req)
		s.setUnlistedIssues(key, req.URL, req.Issues, chat, req.RoutineKey, req.CommitmentKey, req.Fleet)
	}
	// Its station may have been removed while it was launching.
	s.takeOverUnpaired()
	if now, ok := s.find(got.Session); ok {
		sess = now
	}
	s.broadcast()
	return s.ship(sess), nil
}

// claimed is the issues a launch holds: its slice, else its one URL when it came from a source's order, else the issue or pull request of the event that started it.
// A pull request is checked against other stations' claims alone.
func claimed(req launcher.Request) []string {
	if len(req.Issues) > 0 {
		return req.Issues
	}
	if req.Source != "" && req.URL != "" {
		return []string{req.URL}
	}
	if groupKeyOf(req.EventURL) != "" {
		return []string{req.EventURL}
	}
	return nil
}

func routineHeld(holder string) *launcher.Error {
	return &launcher.Error{Status: http.StatusConflict, Msg: "this routine's last ship is still here (" + holder + ")", Cause: launcher.CauseRoutineHeld}
}

func commitmentHeld(holder string) *launcher.Error {
	return &launcher.Error{Status: http.StatusConflict, Msg: "this commitment's ship is still here (" + holder + ")", Cause: launcher.CauseAlreadyLaunched}
}

func chatHeld(holder string) *launcher.Error {
	return &launcher.Error{Status: http.StatusConflict, Msg: "this chat message already has a ship (" + holder + ")", Cause: launcher.CauseAlreadyLaunched}
}

// orderRefused is the 409 for an order that already has a ship; a slice's refusal names the ship holding its issues.
func (s *Service) orderRefused(req launcher.Request, key OrderKey) *launcher.Error {
	all := append(s.List(), s.Pending()...)
	if len(req.Issues) > 0 {
		claims := claimingShips(all)
		for _, u := range req.Issues {
			if sh, held := claims[claimKeyOf(u)]; held {
				return issueHeld(holderOf(req, sh), sh.Session)
			}
		}
		return issueHeld("a launch in flight", "")
	}
	for _, sh := range all {
		if sh.Source == key.Source && sh.OrderID == key.OrderID && sh.OrderStation == "" {
			return &launcher.Error{Status: http.StatusConflict, Msg: "this order already has a ship (" + holderOf(req, sh) + ")", Cause: launcher.CauseAlreadyLaunched}
		}
	}
	if holder, held := s.orderElsewhere(key); held {
		return &launcher.Error{Status: http.StatusConflict, Msg: "this order already has a ship (" + holder + ")", Cause: launcher.CauseAlreadyLaunched}
	}
	return &launcher.Error{Status: http.StatusConflict, Msg: "this order already has a ship (a launch in flight)", Cause: launcher.CauseAlreadyLaunched}
}

// lockChat takes the in-flight hold on a chat key; when another launch has it, ok is false and holder names it.
func (s *Service) lockChat(key, holder string) (heldBy string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, taken := s.chatLocks[key]; taken {
		return h, false
	}
	if s.chatLocks == nil {
		s.chatLocks = map[string]string{}
	}
	s.chatLocks[key] = holder
	return "", true
}

func (s *Service) unlockChat(key string) {
	s.mu.Lock()
	delete(s.chatLocks, key)
	s.mu.Unlock()
}

// holdUnseen keeps what state holds of a launched ship until tmux lists it.
func (s *Service) holdUnseen(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unseen == nil {
		s.unseen = map[string]time.Time{}
	}
	s.unseen[session] = time.Now()
}

// setUnlistedOrder names the other station's order an entry keyed by its session runs.
func (s *Service) setUnlistedOrder(key OrderKey, station, source, orderID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.listing[key]; ok {
		u.orderStation, u.source, u.orderID = station, source, orderID
		s.listing[key] = u
	}
}

// setUnlistedLaunching names the station and fleet that launched an unlisted entry's ship.
func (s *Service) setUnlistedLaunching(key OrderKey, req launcher.Request) {
	if req.SentByStation == "" && req.LaunchingStation == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.listing[key]; ok {
		u.launchingStation, u.launchingFleet, u.sentByStation = req.LaunchingStation, req.LaunchingFleet, req.SentByStation
		s.listing[key] = u
	}
}

func (s *Service) holdUnlisted(key OrderKey, session, panel string, resources []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listing == nil {
		s.listing = map[OrderKey]unlisted{}
	}
	s.listing[key] = unlisted{session: session, panel: panel, at: time.Now(), resources: resources}
}

// Pending reports unlisted launches as underway, so a count of running ships
// includes them.
func (s *Service) Pending() []Ship {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Ship
	for key, u := range s.listing {
		if _, listed := s.find(u.session); listed || time.Since(u.at) >= listedWithin {
			if key.Source == "" { // only lockOrder ever drops an order's entry; a session key would stay for good
				delete(s.listing, key)
			}
			continue
		}
		source, orderID := key.Source, key.OrderID
		if key.Source == "" {
			source, orderID = u.source, u.orderID
		}
		out = append(out, Ship{Session: u.session, Source: source, OrderID: orderID, Chat: u.chat, Routine: u.routine, Commitment: u.commitment, Fleet: u.fleet, Panel: u.panel, Resources: u.resources, URL: u.url, Issues: u.issues, Status: StatusUnderway, OrderStation: u.orderStation, LaunchingStation: u.launchingStation, LaunchingFleet: u.launchingFleet, SentByStation: u.sentByStation,
			Crew: []CrewBoat{}, Subagents: []sessionhost.Subagent{}, Agents: []sessionhost.Subagent{}})
	}
	return out
}

func (s *Service) lockOrder(key OrderKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.launchingOrders[key] {
		return false
	}
	if u, ok := s.listing[key]; ok {
		if _, listed := s.find(u.session); !listed && time.Since(u.at) < listedWithin {
			return false
		}
		delete(s.listing, key)
	}
	if s.launchingOrders == nil {
		s.launchingOrders = map[OrderKey]bool{}
	}
	s.launchingOrders[key] = true
	return true
}

func (s *Service) unlockOrder(key OrderKey) {
	s.mu.Lock()
	delete(s.launchingOrders, key)
	s.mu.Unlock()
}

func (s *Service) servePosition(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	var p state.Position
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "position is not valid JSON: "+err.Error())
		return
	}
	if !(p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1) {
		writeError(w, http.StatusBadRequest, "x and y must be between 0 and 1, got "+
			strconv.FormatFloat(p.X, 'g', -1, 64)+" and "+strconv.FormatFloat(p.Y, 'g', -1, 64))
		return
	}
	found := false
	for _, sess := range s.sessions() {
		found = found || (sess.Name == session && sess.IsShip())
	}
	if !found {
		writeError(w, http.StatusNotFound, "ship "+strings.TrimSpace(session)+" not found")
		return
	}
	s.State.SetPosition(session, p)
	s.broadcast()
	writeJSON(w, http.StatusOK, map[string]any{"position": p})
}

func (s *Service) Get(session string) (Ship, bool) {
	sess, ok := s.find(session)
	if !ok {
		return Ship{}, false
	}
	return s.ship(sess), true
}

// FleetOf is the fleet of a live or moored ship, and false when it is neither or has none.
func (s *Service) FleetOf(session string) (string, bool) {
	if sess, ok := s.find(session); ok {
		return sess.Options["fleet"], sess.Options["fleet"] != ""
	}
	if r, ok := s.mooredRecord(session); ok {
		return r.Fleet, r.Fleet != ""
	}
	if r, ok := s.lostRecord(session); ok {
		return r.Fleet, r.Fleet != ""
	}
	return "", false
}

// ShipPane is the fleet and the tmux pane id of a live ship; a moored ship has no pane.
func (s *Service) ShipPane(session string) (fleet, pane string, ok bool) {
	sess, ok := s.find(session)
	if !ok {
		return "", "", false
	}
	// PaneID is "%N@<socket>", and only the part before the @ is what the ship's own environment names.
	pane, _, _ = strings.Cut(sess.PaneID, "@")
	return sess.Options["fleet"], pane, sess.Options["fleet"] != "" && sessionhost.ValidPaneID(pane)
}

// Exists is whether a live or moored ship goes by this session name.
func (s *Service) Exists(session string) bool {
	if _, ok := s.find(session); ok {
		return true
	}
	if _, ok := s.mooredRecord(session); ok {
		return true
	}
	_, ok := s.lostRecord(session)
	return ok
}

var ErrExited = errors.New("ship has exited")

// InputSeen clears needs you in Admiral's view only, until the next waiting hook.
func (s *Service) InputSeen(session string) (Ship, error) {
	// Not a request's context: a client that hangs up must not abandon the write.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, ok := s.find(session)
	if !ok {
		return Ship{}, ErrNotFound
	}
	s.keyed(session) // before the write, so no restore comes between
	st := status(sess, time.Now())
	// A key is no answer: only the transcript says a terminal prompt ended.
	if st == StatusNeedsYou && promptReason(reasonOf(sess)) && s.terminalOnly(sess.Options["harness"], sess.Options["launched"], sessionhost.PaneID(sess.PaneID)) {
		st = StatusUnderway
	}
	switch st {
	case StatusAnchored, StatusSailingOff:
		return s.ship(sess), ErrExited
	case StatusNeedsYou:
		if err := s.typedWorking(ctx, sess); err != nil {
			return Ship{}, err
		}
		_ = s.syncShip(ctx, session)
		s.broadcast()
	}
	sess, _ = s.find(session)
	return s.ship(sess), nil
}

// typedWorking is setShipWorking for the engineer's own keys, in the same write as their mark.
func (s *Service) typedWorking(ctx context.Context, sess sessionhost.Session) error {
	pane, err := s.shipPane(ctx, sess.Name)
	if err != nil {
		return err
	}
	opts := sessionhost.StateOptions("", false, "working")
	return s.Host.SetOptions(ctx, sessionhost.PaneTarget(pane), opts)
}

var ErrNotFound = errors.New("ship not found")

// MarkSeen marks the ship's stop that began at since as looked at. It leaves the pane needing
// you, so its question can still be answered and its ended turn resumed; a later stop shows again.
func (s *Service) MarkSeen(session, since string) (Ship, error) {
	sess, ok := s.find(session)
	if !ok {
		return Ship{}, ErrNotFound
	}
	marked := false
	if at, err := time.Parse(time.RFC3339Nano, since); err == nil && status(sess, time.Now()) == StatusNeedsYou {
		s.mu.Lock()
		if tr := s.tracks[session]; tr != nil && tr.Since.Equal(at) && !tr.looked.Equal(at) {
			tr.looked, marked = at, true
		}
		s.mu.Unlock()
	}
	if marked {
		s.broadcast()
	}
	return s.ship(sess), nil
}

func (s *Service) serveSeen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		StopSince string `json:"stop_since"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	sh, err := s.MarkSeen(r.PathValue("session"), body.StopSince)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "ship "+r.PathValue("session")+" not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ship": sh})
}

func (s *Service) serveInputSeen(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	sh, err := s.InputSeen(session)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
	case errors.Is(err, ErrExited):
		writeError(w, http.StatusConflict, "ship "+session+" has exited")
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ship": sh})
	}
}

// Dismiss ends an anchored or moored ship; a live one is ended by Stop.
func (s *Service) serveDismiss(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	if _, ok := s.mooredRecord(session); ok {
		s.endByRequest(w, r, session, "dismissed", "dismissed")
		return
	}
	s.lostResume(session) // before the check below: a failed Resume reads anchored or sailing off until judged
	if rec, ok := s.lostRecord(session); ok {
		s.dismissLost(w, r, rec)
		return
	}
	// Not the request's context: a client that hangs up must not abandon the write.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, ok := s.find(session)
	if !ok {
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	if st := status(sess, time.Now()); st != StatusAnchored {
		writeError(w, http.StatusConflict, "ship "+session+" is "+st+", and only an anchored ship can be dismissed")
		return
	}
	drafted := s.captureDraftEnd(sess)
	s.observe(ctx)                            // the ship's `ended` goes into the log before `dismissed`
	if rec, ok := s.lostRecord(session); ok { // that pass found it was a Resume that had just failed
		s.dismissLost(w, r, rec)
		return
	}
	s.retryEnded(sess)
	s.record(outcomes.Record{Ship: session, Event: "dismissed", Fields: withVia(nil, viaOf(r))}, nil)
	if err := s.killShip(ctx, session, false); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.endDrafted(drafted)
	if name := sess.Options["name"]; name != "" { // an anchored woken ship's mooring will not come back
		s.removeWake(name)
	}
	_ = s.Host.Sync(ctx)
	s.keep()
	s.broadcast()
	s.tellEnded(session, "")
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": session})
}

func (s *Service) tellEnded(session, crew string) {
	if s.Ended != nil {
		s.Ended(session, crew)
	}
}

// No other record of a ship comes before `launched`.
func (s *Service) launched(req launcher.Request, got *launcher.Launched, panel string) {
	o := got.Options
	if req.Round > 0 || req.Resume() || req.Relaunch() {
		fields := map[string]any{"round": req.Round, "by": req.By, "launched": o["launched"]}
		if req.PR != "" {
			fields["pr"] = req.PR
		}
		if req.Relaunch() { // By and PR stay the wake's on the request, which the launch record keeps
			delete(fields, "pr")
			fields["by"], fields["fresh"] = lostReason, true
		}
		var written func(error)
		if sent := req.BotSent; sent != nil {
			fields["sent"] = sent
			written = func(error) { s.dropBotSend(got.Session, *sent) }
		}
		s.record(outcomes.Record{Ship: got.Session, Event: "woken", Fields: withVia(fields, req.WokenVia)}, written)
		s.track(got.Session)
		return
	}
	fields := map[string]any{
		"fleet": o["fleet"], "harness": req.Harness, "skill": map[string]string{"kind": req.Skill.Kind, "name": o["skill"]},
		"source": req.Source, "panel": panel, "order_id": req.OrderID, "order_url": o["url"], "title": o["title"],
		"dir": o["dir"], "autopilot": req.Autopilot, "launched": o["launched"],
	}
	if len(req.Issues) > 0 {
		fields["order_urls"] = req.Issues
	}
	if req.OrderStation != "" {
		fields["order_station"] = req.OrderStation
	}
	if req.LaunchingStation != "" {
		fields["launching_station"], fields["launching_fleet"] = req.LaunchingStation, req.LaunchingFleet
	}
	if req.TriggerID != "" {
		fields["trigger"] = map[string]string{"fleet": o["fleet"], "id": req.TriggerID}
	}
	s.record(outcomes.Record{Ship: got.Session, Event: "launched", Fields: withVia(fields, req.Via)}, nil)
	s.track(got.Session)
}

func (s *Service) track(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tracks == nil {
		s.tracks = map[string]*track{}
	}
	s.tracks[session] = &track{tally: tally{Status: StatusUnderway}, saved: map[string]string{}}
}

func (s *Service) launchDone() {
	s.mu.Lock()
	s.launching--
	s.mu.Unlock()
}

// Holder is the listed ship holding the launch key, in any status.
func (s *Service) Holder(key string) (Ship, bool) {
	for _, sh := range append(s.List(), s.Pending()...) {
		if sh.Routine == key || sh.Commitment == key {
			return sh, true
		}
	}
	return Ship{}, false
}

// QuotaHold says whether unattended launches of the fleet on the harness are held for quota, read from its login's plan windows.
func (s *Service) QuotaHold(fleet, harness string) (standing.QuotaHold, bool) {
	if s.Quota == nil || s.Launcher == nil || s.Launcher.Config == nil {
		return standing.QuotaHold{}, false
	}
	f, ok := s.Launcher.Config().Fleet(fleet)
	if !ok {
		return standing.QuotaHold{}, false
	}
	q, _, have := s.Quota.Quota(s.dockConfig(fleet, harness))
	hold := standing.CheckQuotaHold(f.Limits, q, have)
	return hold, hold.Held
}

func (s *Service) log() io.Writer {
	if s.Log == nil {
		return os.Stderr
	}
	return s.Log
}
