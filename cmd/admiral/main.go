package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/actorwire"
	"github.com/jbuffin/admiral/internal/allowrulesapi"
	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/bridge"
	"github.com/jbuffin/admiral/internal/cadence"
	"github.com/jbuffin/admiral/internal/campaigns/follow"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/cli"
	"github.com/jbuffin/admiral/internal/commitments"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/editors"
	"github.com/jbuffin/admiral/internal/elevation"
	"github.com/jbuffin/admiral/internal/fleetmap"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/harnesscaps"
	"github.com/jbuffin/admiral/internal/harnessmodels"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/launchorders"
	"github.com/jbuffin/admiral/internal/ledger"
	"github.com/jbuffin/admiral/internal/lockroute"
	"github.com/jbuffin/admiral/internal/lookout"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/needcard"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/push"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/repofinder"
	"github.com/jbuffin/admiral/internal/resources"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/routines"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/shipconv"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/sources"
	"github.com/jbuffin/admiral/internal/stackmerge"
	"github.com/jbuffin/admiral/internal/standing"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/station"
	"github.com/jbuffin/admiral/internal/stationload"
	"github.com/jbuffin/admiral/internal/tailscale"
	"github.com/jbuffin/admiral/internal/update"
	"github.com/jbuffin/admiral/internal/usage"
	"github.com/jbuffin/admiral/internal/usageapi"
	"github.com/jbuffin/admiral/internal/uselive"
	"github.com/jbuffin/admiral/internal/winservice"
	"github.com/jbuffin/admiral/web"
)

// version and commit are stamped by make release and make build (-ldflags -X).
var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var restart *restartRequest
		if errors.As(err, &restart) {
			// Only a failed exec returns.
			err = restart.exec(os.Args[1:])
		}
		var help *cli.HelpError
		if errors.As(err, &help) {
			fmt.Println(help)
			return
		}
		var exit *cli.ExitError
		if errors.As(err, &exit) {
			if exit.Msg != "" {
				fmt.Fprintln(os.Stderr, "admiral:", exit.Msg)
			}
			os.Exit(exit.Code)
		}
		// Guard has already written its reason to stderr, which is all the agent reads.
		var denied *cli.GuardDenied
		if errors.As(err, &denied) {
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "admiral:", err)
		var usage *cli.UsageError
		if errors.As(err, &usage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if err := elevation.Check(runtime.GOOS, args, isElevated()); err != nil {
		return &cli.ExitError{Code: refusalCode(args), Msg: err.Error()}
	}
	if len(args) == 1 && args[0] == "--version" {
		// The version the update check runs with, which the test build takes from its seam; a release's is the stamped one.
		running := version
		if _, v, on := updateSeam(version); on {
			running = v
		}
		fmt.Printf("admiral %s (%s)\n", running, commit)
		return nil
	}
	if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
		return serve(args)
	}
	std := cli.Std()
	if args[0] == "help" {
		printHelp(std.Out)
		return nil
	}
	cli.Version = version
	if cli.WantsHelp(args) {
		fmt.Println(cli.Usage(args[0]))
		return nil
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(args[1:], std)
		}
	}
	return &cli.UsageError{Msg: fmt.Sprintf("unknown command %q; `admiral help` lists the commands", args[0])}
}

// remoteRoutes puts /api/remote on the server's mux.
type remoteRoutes struct{ *tailscale.Route }

func (remoteRoutes) Connected(*server.Client) {}

// pushDevices is the sender's view of the device store.
type pushDevices struct{ guard *auth.Auth }

func (p pushDevices) Subscriptions() []push.Target {
	var out []push.Target
	for _, s := range p.guard.Subscriptions() {
		out = append(out, push.Target{Device: s.Device, Subscription: push.Subscription{Endpoint: s.Endpoint, P256dh: s.P256dh, Auth: s.Auth}})
	}
	return out
}

func (p pushDevices) Drop(device, endpoint string) { p.guard.DropSubscription(device, endpoint) }

// guardRoutes puts the device API on the server's mux.
type guardRoutes struct{ *auth.Auth }

func (guardRoutes) Connected(*server.Client) {}

// updateRoutes puts the update check's and the upgrade job's routes on the server's mux.
type updateRoutes struct {
	*update.Checker
	upgrader *update.Upgrader
}

func (r updateRoutes) Routes(mux *http.ServeMux) {
	r.Checker.Routes(mux)
	r.upgrader.Routes(mux)
}

func (updateRoutes) Connected(*server.Client) {}

// restartRequest is what serve returns when the engineer asked Admiral to restart onto path: main execs it once serve's
// deferred cleanup has flushed state and closed the logs.
type restartRequest struct{ path, bound string }

func (r *restartRequest) Error() string { return "restarting onto " + r.path }

// loadRoutes puts this station's load route on the server's mux.
type loadRoutes struct{ *stationload.Reader }

func (loadRoutes) Connected(*server.Client) {}

// pairingBase is read per call: in Tailscale mode it is the ts.net URL when serve has one.
func pairingBase(goos, port string, bound func() string, cfg func() *config.Config) string {
	if cfg().Remote.Tailscale {
		if base := tailscale.Base(context.Background(), port); base != "" {
			return base
		}
	}
	if goos == "windows" {
		host, _, _ := net.SplitHostPort(bound())
		if loopbackHost(host) {
			return "http://127.0.0.1:" + port
		}
		if specificHost(host) {
			return "http://" + net.JoinHostPort(host, port)
		}
	}
	if ip, ok := server.LANIPv4(); ok {
		return "http://" + net.JoinHostPort(ip, port)
	}
	return "http://127.0.0.1:" + port
}

// loopbackHost is whether a listen host answers this computer only.
func loopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// specificHost is whether a listen host names one address, not every one.
func specificHost(host string) bool {
	ip := net.ParseIP(host)
	return host != "" && (ip == nil || !ip.IsUnspecified())
}

// tailscaleLines is what startup says about other devices with Tailscale mode on.
func tailscaleLines(rep tailscale.Report, pairHint string) string {
	c, bad := rep.Failed()
	// Funnel outranks an earlier failed check: it makes Admiral public.
	if rep.Funnel {
		c, _ = rep.Check(tailscale.CheckFunnel)
	}
	if rep.URL == "" {
		return fmt.Sprintf("On other devices: Tailscale mode is on, but %s\n", c.Detail)
	}
	lines := fmt.Sprintf("On other devices: %s\n", rep.URL)
	if bad {
		lines += fmt.Sprintf("Warning: Tailscale mode has a failed check: %s\n", c.Detail)
	}
	return lines + pairHint
}

// listenAddr: an explicit --listen always wins; otherwise Windows and Tailscale mode keep Admiral off the LAN,
// and so does a config that couldn't be read, since it may have turned the mode on.
func listenAddr(goos, explicit string, cfg *config.Config, unreadable bool) string {
	port := "7420"
	if p := os.Getenv("ADMIRAL_PORT"); p != "" { // a test and advanced setting; --listen sets the whole address
		if n, err := strconv.Atoi(p); err == nil && n >= 1 && n <= 65535 {
			port = p
		} else {
			log.Printf("admiral: ignoring ADMIRAL_PORT=%q, which is not a port from 1 to 65535", p)
		}
	}
	switch {
	case explicit != "":
		return explicit
	// Loopback never raises the Windows Firewall prompt.
	case goos == "windows" || unreadable || cfg.Remote.Tailscale:
		return "127.0.0.1:" + port
	}
	return "0.0.0.0:" + port
}

// resolveListen offers setup when there are no fleets, then picks the address from the config as setup left it.
func resolveListen(goos string, cfg *config.Manager, explicit string, offer func() (bool, error)) (string, error) {
	// No configuration means no fleets (a valid file without any, or none yet).
	if cfg.View().Error == nil && len(cfg.Current().Fleets) == 0 {
		ran, err := offer()
		if err != nil {
			return "", err
		}
		if ran {
			// Setup may have turned Tailscale mode on; the watcher reloads later than listenAddr reads.
			cfg.Reload()
		}
	}
	unreadable := cfg.View().Error != nil
	if unreadable && explicit == "" {
		fmt.Fprintln(os.Stderr, "admiral: config.json couldn't be read, so Admiral listens on loopback only (127.0.0.1)")
	}
	return listenAddr(goos, explicit, cfg.Current(), unreadable), nil
}

func listenHelp(goos string) string {
	if goos == "windows" {
		return "address to listen on, host:port (default 127.0.0.1:7420, which no other device reaches; 0.0.0.0:7420 opens the local network)"
	}
	return "address to listen on, host:port (default 0.0.0.0:7420, or 127.0.0.1:7420 with Tailscale mode on)"
}

func serve(args []string) error {
	fs, listen := serverFlags()
	// The flag package prints its usage for --help as it does for a mistake, so hold it until we know which.
	var complaint strings.Builder
	fs.SetOutput(&complaint)
	// admiralw's mark for finding this process again, which is not an option to list.
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == winservice.SupervisedFlag })
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		printHelp(os.Stdout)
		return nil
	} else if err != nil {
		fmt.Fprint(os.Stderr, complaint.String())
		return err
	}

	dir, err := home.Resolve()
	if err != nil {
		return err
	}
	supervision := supervised(takeStdin(&os.Stdin), func(d time.Duration, f func()) { time.AfterFunc(d, f) }, os.Exit)
	// Before anything starts a program, so that none of them inherits the session Admiral was started in.
	restoreEnv, err := childenv.Serve()
	if err != nil {
		return err
	}
	defer restoreEnv()
	launcher.SweepRestrictedLinks(dir)
	ident, err := station.Load(dir, stationLookup())
	if err != nil {
		return fmt.Errorf("station: %w", err)
	}
	// Before the first load, so it sees the migrated file.
	migration, err := config.Migrate(dir, version)
	if err != nil {
		return fmt.Errorf("config migration: %w", err)
	}
	if migration != nil {
		// Posted after the rewrite: a crash between the two loses the notice but never
		// duplicates it, and the backup still holds the order texts.
		title, body := migration.Notice()
		entries := make([]inbox.NoticeEntry, 0, len(migration.Entries))
		for _, e := range migration.Entries {
			entries = append(entries, inbox.NoticeEntry{Key: e.Key, Name: e.Name, Panel: e.Panel, Fleet: e.Fleet})
		}
		if _, err := inbox.WriteNotice(dir, title, body, entries...); err != nil {
			fmt.Fprintln(os.Stderr, "admiral: could not post the migration notice:", err)
		}
	}
	cfg, err := config.Open(dir)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	defer cfg.Close()
	cfg.SetChatProbe(capabilities.ChatProbe(capabilities.Open(dir)))
	cfg.SetDeveloperMode(developerModeCheck())
	modelLists := harnessmodels.New(dir, 30*time.Second, cfg.NotifyModelsChanged)
	cfg.SetHarnessModels(modelLists.Models)
	cfg.SetRepoLookup(fleetRepos(cfg, ""))
	listenOn, err := resolveListen(runtime.GOOS, cfg, *listen, func() (bool, error) { return cli.OfferSetup(cli.Std()) })
	if err != nil {
		return err
	}
	ln, err := listenTCP(listenOn)
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	lis := newListener(ln, listenOn, *listen != "")

	// Only the mode runs tailscale; a public Admiral is the one check that stops startup.
	var ts tailscale.Report
	tsMode := cfg.Current().Remote.Tailscale
	if tsMode {
		ts = tailscale.Inspect(context.Background(), port)
		if ts.Funnel {
			_ = ln.Close()
			c, _ := ts.Check(tailscale.CheckFunnel)
			return errors.New(c.Detail)
		}
	}

	if err := launcher.WriteBundle(dir); err != nil {
		return fmt.Errorf("hook bundle: %w", err)
	}
	if exe, err := os.Executable(); err == nil {
		if err := launcher.LinkBinary(dir, exe); err != nil {
			return fmt.Errorf("hook binary link: %w", err)
		}
	}
	st, err := state.Open(dir)
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}
	hub := server.NewHub()
	fleetKeys := func() []string {
		var keys []string
		for _, f := range cfg.Current().Fleets {
			keys = append(keys, f.Key)
		}
		return keys
	}
	// Chat, conversations and the bridge read the same view of the ships as the dashboard.
	shipsOn, err := openShipHost(dir, fleetKeys)
	if err != nil {
		return err
	}
	sessionHost := shipsOn.sessions
	outcomeLog := outcomes.New(filepath.Join(dir, "outcomes"), func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "admiral: "+format+"\n", args...)
	})
	outcomeLog.OnFail = outcomeWriteFailed
	shipService := &ships.Service{StationID: ident.ID, Host: sessionHost, State: st, Hub: hub, Outcomes: outcomeLog, Launcher: &launcher.Launcher{
		Home: dir, Port: port, Build: version + " " + commit, Config: cfg.Current, Checkouts: launcher.GitCheckouts{}, Worktrees: launcher.GitWorktrees{},
		Kept: func(session string) bool { _, ok := st.KeptInbox(session); return ok },
		AutopilotGate: func(fleet config.Fleet, harness string) error {
			return autopilotgate.Check(dir, fleet, harness)
		},
		ScoutGate: func(fleet config.Fleet, harness string) error {
			return autopilotgate.CheckScout(dir, fleet, harness)
		}}}

	if err := sources.RemoveRetired(dir); err != nil {
		fmt.Fprintln(os.Stderr, "admiral: could not remove a retired plugin:", err)
	}
	supervisor := &sources.Supervisor{Home: dir, Config: cfg}
	sourceService := &sources.Service{Home: dir, Config: cfg, Sup: supervisor, Hub: hub}
	// The view autopilot engine kept its state here.
	_ = os.Remove(filepath.Join(dir, "autopilot.json"))
	// A ship launched but not yet listed by the host counts as running.
	allShips := func() []ships.Ship { return append(shipService.List(), shipService.Pending()...) }
	// A check, a lock or a reservation changing frees or fills a unit: the UI is told.
	var resourceService *resources.Service
	resourceSet := resources.New(resources.Options{Config: cfg.Current, Ships: allShips,
		OnChange: func() { resourceService.Broadcast() }})
	resourceService = &resources.Service{Set: resourceSet, Hub: hub}
	shipService.Reserve = func(names []string) (func(), string, string) {
		release, waits := resourceSet.Reserve(names)
		if waits != nil {
			return nil, waits[0].Name, waits[0].Why
		}
		return release, "", ""
	}
	supervisor.OnChange = func() { sourceService.Notify() }
	stopping := make(chan struct{})
	lockRoute := &lockroute.Route{Set: resourceSet, Stopping: stopping, OnTake: func() { resourceService.Broadcast() }}
	bridgeService := bridge.New(shipsOn.socket, shipService)
	shipsOn.wireBridge(bridgeService, dir)
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	shipOf := inboxShip(shipService, st)
	inboxService := &inbox.Service{Home: absDir, Hub: hub, Outcomes: outcomeLog, AllowRules: shipService.Launcher.AllowRules(), Kept: st, Ship: shipOf, Dock: func(session string) ([]string, string) {
		info, ok := shipOf(session)
		if !ok {
			return nil, "ship " + session + " is unknown"
		}
		fleet, harness := info.Fleet, info.Harness
		f, ok := cfg.Current().Fleet(fleet)
		if !ok {
			return nil, "the ship's fleet " + strconv.Quote(fleet) + " is not in the config"
		}
		dock, ok := f.Harness(harness)
		if !ok {
			return nil, "fleet " + strconv.Quote(fleet) + " has no " + harness + " dock in the config"
		}
		return dock.Environ(), ""
	}}
	shipsOn.wire(shipService.Launcher)
	// A ship still afloat reads its answers itself: its resume text is typed at
	// its prompt once its turn has ended, and no order launches a second ship.
	inboxService.Fleet = func(key string) (inbox.FleetInfo, bool) {
		f, ok := cfg.Current().Fleet(key)
		return inbox.FleetInfo{Key: f.Key, Name: f.Name, Color: f.Color}, ok
	}
	// Before anything reads the notes files: a swap a crash cut short leaves them half written.
	if err := inboxService.SettleCrewNotes(); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: inbox: %v\n", err)
	}
	if err := inbox.FoldLegacyCrewNotes(absDir, inboxService.Fleet); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: inbox: %v\n", err)
	}
	if err := inboxService.MigrateCrewPlans(); err != nil {
		fmt.Fprintln(os.Stderr, "admiral: crew notes items:", err)
	}
	inboxService.BuiltIns = func(key string) []string {
		f, ok := cfg.Current().Fleet(key)
		if !ok {
			return nil
		}
		return crewapi.BuiltInNames(f)
	}
	inboxService.BuiltInMissions = func(key string) []string {
		f, ok := cfg.Current().Fleet(key)
		if !ok {
			return nil
		}
		return crewapi.BuiltInMissionNames(f)
	}
	inboxService.Afloat = func(session string) bool {
		sh, ok := shipService.Get(session)
		return ok && ships.IsLive(sh.Status)
	}
	inboxService.TypeResume = shipService.TypeResume
	inboxService.Unsent = shipService.NoteUnsentAnswers
	inboxService.HostRefusal = shipService.Launcher.Outdated
	inboxService.AwaitHost = func(ctx context.Context) (int, string) {
		if lerr := shipService.AwaitHost(ctx); lerr != nil {
			return lerr.Status, lerr.Msg
		}
		return 0, ""
	}
	inboxService.LaunchProposal = func(ctx context.Context, p inbox.WakeProposal) (any, int, string) {
		got, lerr := shipService.LaunchProposal(ctx, p)
		if lerr != nil {
			return nil, lerr.Status, lerr.Msg
		}
		return got, 0, ""
	}
	shipService.CaptureResume = inboxService.CaptureResume
	shipService.KickCrewCheck = inboxService.KickCrewCheck
	shipService.GitHub = func(fleet string) moor.GitHub {
		if c := sources.FleetGitHub(cfg.Current(), fleet); c != nil {
			return c
		}
		return nil
	}
	stackCheck := stackmerge.New(dir, func(c moor.StackCheck) string { return stackRemote(dir, c) })
	// The fleet's own gh token, never Admiral's ambient login: FleetGitHub builds the client from the fleet's environment.
	stackCheck.Token = func(ctx context.Context, c moor.StackCheck) (string, error) {
		gh := sources.FleetGitHub(cfg.Current(), c.Fleet)
		if gh == nil || gh.Host() != c.Host {
			return "", fmt.Errorf("fleet %s has no GitHub access on %s", c.Fleet, c.Host)
		}
		return gh.Token(ctx)
	}
	shipService.StackChecker = stackCheck
	supervisor.StackChecker = stackCheck
	changed := supervisor.OnChange
	supervisor.OnChange = func() { changed(); inboxService.KickResume() }
	followStore, err := follow.OpenStore(dir)
	if err != nil {
		return fmt.Errorf("campaigns: %w", err)
	}
	// Campaign children answer their own orders; every other order goes to the sources.
	campaignService := &follow.Service{Store: followStore, Next: sourceService,
		Route:   func(host, nwo string) string { return github.RouterFromFleets(cfg.Current()).Route(host, nwo) },
		Clients: supervisor.GitHubClient, Ships: allShips,
		MaxShipsDefault: func() int { return cfg.Current().CampaignMaxShips },
		FleetScope: func(fleet string) (string, github.FleetClaims, bool) {
			current := cfg.Current()
			client := sources.FleetGitHub(current, fleet)
			if client == nil {
				return "", github.FleetClaims{}, false
			}
			return client.Host(), github.RouterFromFleets(current).Claims(fleet, client.Host()), true
		},
		Claims: shipService.Claims, GroupClaims: shipService.GroupClaims, Launch: shipService.Launch}
	defer campaignService.Close()
	shipService.Orders = campaignService
	shipService.FollowDrafted = campaignService.FollowDrafted
	// An unreadable key file is logged and leaves push off, never replaced: devices subscribe against the key.
	vapidKey, err := push.LoadKey(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "admiral: push is off: %v\n", err)
	}
	pushPublic := func() string {
		if vapidKey == nil {
			return ""
		}
		return vapidKey.Public()
	}
	stationDialer := &tailscale.Dialer{Peers: peersInTailscaleMode(func() bool { return cfg.Current().Remote.Tailscale }, tailscale.Peers)}
	var followers *push.Followers
	loadSource := stationLoadSource()
	capabilityList := []string{"ships", "sources", "inbox", "launch-orders", "bridge", "setup", "resources", "chat", "conversation", "campaigns", "ship-input", "usage", "chat-interrupt", "stations", "station-groups", "station-status", "fleet-links", "fleet-relay", "merge-method", "fleet-chat-bridge", "station-update", "station-remove", "missions"}
	if loadSource.Supported() {
		capabilityList = append(capabilityList, stationload.Capability)
	}
	guard, err := auth.New(dir, port, auth.WithStart(time.Now()), auth.WithFollowing(func(device string) bool { return followers != nil && followers.Connected(device) }), auth.WithBaseURL(func() string { return pairingBase(runtime.GOOS, port, lis.Addr, cfg.Current) }),
		auth.WithRemote(func() (bool, []string) {
			r := cfg.Current().Remote
			return r.Tailscale, r.AllowedLogins
		}), auth.WithPushKey(pushPublic), auth.WithStation(ident),
		auth.WithWhois(func(ctx context.Context, ip string) (auth.TailnetNode, error) {
			n, err := tailscale.Whois(ctx, ip)
			return auth.TailnetNode(n), err
		}), auth.WithSummary(func() auth.Summary {
			s := auth.Summary{Version: version, Ships: len(shipService.List()), Fleets: []auth.FleetSummary{}}
			for _, f := range cfg.Current().Fleets {
				can := launchorders.ReadyToLaunch(f)
				s.Fleets = append(s.Fleets, auth.FleetSummary{Key: f.Key, Name: f.Name, Color: f.Color, Ink: f.Ink, ColorIndex: f.ColorIndex, CanLaunch: &can})
			}
			return s
		}), auth.WithCapabilities(capabilityList), auth.WithPeers(tailnetPeers), auth.WithAPIVersions(server.APIVersions), auth.WithPeerURL(stationPeerURL()), auth.WithDial(stationDialer.DialContext),
		auth.WithHomeMirror(func() string { return cfg.Current().HomeStation }, func(stationID string) error {
			err := cfg.SetHomeStation(stationID)
			if errors.Is(err, config.ErrConflict) {
				return fmt.Errorf("%w: %w", auth.ErrMirrorConflict, err)
			}
			return err
		}), auth.WithConfigView(func() any { return cfg.View() }),
		auth.WithDefaultName(func() string { return station.ComputerDefault(stationLookup()) }),
		auth.WithRemovalCleanup(stationCleanup(campaignService.KeepStationPRs, shipService.ClearLaunchingFleet, inboxService.StationRemoved)))
	if err != nil {
		return fmt.Errorf("devices: %w", err)
	}
	var pushSinks []push.Sink
	if vapidKey != nil {
		client, err := pushClient()
		if err != nil {
			return fmt.Errorf("push: %w", err)
		}
		sender := push.NewSender(push.SenderConfig{Key: vapidKey, Client: client, Devices: pushDevices{guard}, Queue: 64, Timeout: 15 * time.Second})
		defer sender.Close()
		pushSinks = append(pushSinks, sender)
	}
	// A sink joins here: NewWatcher takes it after the notify func.
	// A push goes out without a count while a server is unread: a count that left its ships out would drop a badge.
	followers = push.NewFollowers(push.FollowersConfig{Ready: func() bool { return inboxService.Scanned() && sessionHost.ReadAll() }, Record: guard})
	pushSinks = append(pushSinks, followers)
	pushFeed := &push.Feed{Ships: shipService.List, Items: inboxService.List, InboxReady: inboxService.Scanned, ShipsReady: func() bool { return sessionHost.ReadFor("") }}
	// Set below, before anything feeds the watcher.
	var stationRelay *relay.Relay
	watched, decided, received := pushAcrossStations(hub, func(connected []string) bool { return stationRelay.WatchedElsewhere(connected) },
		append([]push.Sink{push.NewAlertSink(push.Async(hub))}, pushSinks...)...)
	pushFeed.Watcher = push.NewWatcher(watched, func(fleet string) bool {
		for _, f := range cfg.Current().Fleets {
			if f.Key == fleet {
				return f.Notify
			}
		}
		return true
	}, decided...)
	pushFeed.Watcher.Late = sessionHost.TakeLate
	pushFeed.Watcher.WithAnnouncements(shipService)
	pushFeed.Watcher.WithCards(needcard.Resolver{Configured: func(fleet string) bool { _, _, ok := cfg.Current().ChatFleet(fleet); return ok }})
	attentionService := &attention.Service{Hub: hub, Ships: shipService.List, Items: inboxService.List, Ready: func() bool { return inboxService.Scanned() && sessionHost.ReadFor("") }, Complete: sessionHost.ReadAll, Home: absDir}
	followers.SetBadge(attentionService.Badge)
	attentionService.Moved = followers.BadgeMoved

	minter, err := actor.NewMinter(absDir)
	if err != nil {
		return err
	}
	chatService := &chat.Service{Actor: minter, Host: sessionHost, Hub: hub, Launcher: shipService.Launcher, Config: cfg.Current, ConfigChanges: cfg.Subscribe, Tmux: shipsOn.tmux, Socket: shipsOn.socket, Home: absDir, Outcomes: outcomeLog}
	chatService.Inbox = inboxService
	inboxService.OnChange = func() { pushFeed.InboxChanged(); attentionService.Changed(); chatService.InboxChanged() }
	inboxService.OnSettled = chatService.InboxSettled
	shipService.Launcher.BeforeChat = chatService.WithdrawQuestions
	shipService.ChatPrompt = chatService.PromptKey
	shipService.PromptKey = chatService.PromptKey
	chatService.Findings = shipService.Findings()
	chatService.Ships, chatService.Campaigns = shipService.List, followStore.List
	chatService.StationID = ident.ID
	chatService.StationShips = func() []ships.Ship {
		if shipService.StationShips == nil {
			return nil
		}
		return ships.Decode(shipService.StationShips())
	}
	chatService.AnswerStop = shipService.AnswerStop
	sourceService.IssueClaims = shipService.Claims
	sourceService.SendChat = chatService.SendStatus
	chatService.SourceFleet = func(key string) (string, bool) {
		src, ok := cfg.Current().Source(key)
		return src.Fleet, ok
	}
	chatService.OrderRepo = func(source, id string) (string, string, bool) {
		text, _, repo, _, _, err := sourceService.Order(source, id)
		return text, repo, err == nil
	}
	chatService.OrderExists = func(source, id string) bool {
		_, _, _, _, _, err := sourceService.Order(source, id)
		return err == nil
	}
	inboxService.ChatQuestions = chatService.WaitingQuestions
	inboxService.AnswerChat = chatService.AnswerQuestion
	inboxService.RemoveChat = chatService.RemoveQuestion
	if err := chatService.RemoveOldLayout(); err != nil {
		fmt.Fprintf(os.Stderr, "admiral: chat: %v\n", err)
	}
	convService := &shipconv.Service{Ships: shipService, Config: cfg.Current, Asking: shipService.Asking, TerminalAnswered: shipService.TerminalAnswered, RuleAnswered: shipService.RuleAnswered, RuleSettled: shipService.RuleSettled}
	shipService.Ended = convService.End
	inboxService.DraftingConversation = func(d inbox.DraftingEnded, query string) (int, []byte) {
		return convService.RecordedConversation(d.Ship, d.Harness, d.Fleet, d.Transcript, d.StartCmd, d.Thread, d.Dir, query)
	}
	// Live figures live in memory only; a restart starts empty.
	liveUsage := usage.NewStore(time.Now)
	shipService.LastLive, chatService.LastLive = liveUsage.LastLive, liveUsage.LastLive
	shipService.Quota = liveUsage
	liveLogin := func(ship string) string {
		if sessionhost.IsChatSession(ship) {
			return chatService.Login(ship)
		}
		return shipService.Login(ship)
	}
	codexFeed := &uselive.Codex{Store: liveUsage, Login: liveLogin}
	forgetLive := func(ship string) { liveUsage.Forget(ship); codexFeed.Forget(ship) }
	shipService.ForgetLive, chatService.ForgetLive = forgetLive, forgetLive
	convService.LiveFrame = codexFeed.Frame
	convService.Permissions = func(ship string, evs []permlog.Event) {
		if err := permlog.Append(absDir, ship, evs...); err != nil {
			fmt.Fprintf(os.Stderr, "admiral: permission log of %s: %v\n", ship, err)
		}
	}
	liveTmux := &uselive.Tmux{Host: sessionHost, Dir: liveLogin, Harness: shipService.Harness}
	claudeFeed := &uselive.Claude{Store: liveUsage, Login: liveLogin, Panes: liveTmux.ClaudePanes}
	copilotFeed := &uselive.Copilot{Store: liveUsage, Files: liveTmux.CopilotFiles}
	// one store, so a scheduler built on it shares the write lock
	clock := routineClock() // the store stamps routines on the scheduler's timeline, which counts their runs from those stamps
	routineStore := &routines.Store{Home: absDir, Now: clock.Now, AllFleets: func() []config.Fleet { return cfg.Current().Fleets }, Fleets: func(k string) (config.Fleet, bool) { return cfg.Current().Fleet(k) },
		ResourceKnown: func(name string) bool { _, ok := cfg.Current().Resources[name]; return ok }}
	cfg.RoutineNamer = func(fleet string) standing.RoutineNamer { return routineStore.Namer(fleet) }
	routineScheduler := &routines.Scheduler{Store: routineStore, Clock: clock, Ships: routineShips{shipService}, Chat: chatService, Facts: newFleetFacts(routineStore, chatService, shipService.List, inboxService, campaignService), Proposer: routineProposer{inboxService}, Zone: time.Local, Ready: shipService.Started(), HostKnown: sessionHost.StationKnown,
		GitHubHosts: func(fleet string) []string {
			c := cfg.Current()
			if f, ok := c.Fleet(fleet); ok {
				return launcher.GitHubHosts(c, f)
			}
			return []string{github.DefaultHost}
		},
		QuotaHold: func(fleet, harness string) (string, bool) {
			if harness == "" { // a prompt run goes to the fleet's AdmiralBot
				f, ok := cfg.Current().Fleet(fleet)
				if !ok {
					return "", false
				}
				harness = f.Chat.Harness
			}
			hold, held := shipService.QuotaHold(fleet, harness)
			return hold.Why(config.HarnessName(harness), time.Now(), time.Local), held
		},
		Notifier: &push.RoutineNotifier{W: pushFeed.Watcher, FleetName: func(key string) string {
			f, _ := cfg.Current().Fleet(key)
			return f.Name
		}}}
	shipService.ItemGitHubFor = func(fleet, host string) ships.ItemGitHub {
		if c, ok := supervisor.GitHubClient(fleet, host); ok {
			return c
		}
		return nil
	}
	commitmentRunner := &commitments.Runner{Home: absDir, Ledger: chatService.Notes(), Clock: commitments.Clock{Now: time.Now, After: time.After},
		Ships: commitmentShips{svc: shipService, config: cfg.Current}, Cards: chatService, Proposals: chatService, SourceFleet: chatService.SourceFleet, Ready: shipService.Started(),
		GitHubFor: func(fleet, host string) commitments.GitHub {
			if c, ok := supervisor.GitHubClient(fleet, host); ok {
				return c
			}
			return nil
		},
		Fleets: func() []string {
			var keys []string
			for _, f := range cfg.Current().Fleets {
				keys = append(keys, f.Key)
			}
			return keys
		}}
	chatService.Notes().OnChange = commitmentRunner.Changed
	shipService.HeldWanted = commitmentRunner.Wanted
	shipService.PostLaunchLine = chatService.PostLaunchLine
	shipService.PostStallLine = chatService.PostStallLine
	shipService.PostFollowingCard = chatService.PostFollowingCard
	shipService.PostAdmiralBotMessage = chatService.PostAdmiralBotMessage
	shipService.OnMessageStatus = chatService.MessageStatusChanged
	chatService.AdmiralBotMessageStatus = func(session, id string) (string, bool) {
		for _, m := range st.AdmiralBotMessages(session) {
			if m.ID == id {
				return m.Status, true
			}
		}
		return "", false
	}
	shipCards := newShipCardRunner(absDir, chatService.PostShipCard, shipService.List, shipService.Started())
	shipCards.flush = outcomeLog.Flush
	shipCards.cards.QueueReports(shipReportHook(chatService.EnqueueShipReport, shipService.ReportResult))
	shipCards.cards.QueueScoutReports(chatService.EnqueueScoutReport)
	shipCards.cards.TurnOver(chatService.TurnOver)
	shipCards.cards.KeptFindings(chatService.KeptFindings)
	shipCards.cards.HostState(func() (bool, []string) { return hostState(sessionHost) })
	zoneAbbr, _ := time.Now().In(time.Local).Zone()
	routineService := &routines.Service{Store: routineStore, Zone: routines.ZoneName(time.Local.String(), zoneAbbr, os.Readlink), OnChange: routineScheduler.Changed, Stop: routineShips{shipService}.Stop, Launch: routineShips{shipService}.Launch}
	lookoutActs := &lookout.Acts{Cards: chatService, Proposals: inboxService}
	routineService.Listed = listedShips(allShips, ident.ID)
	shipService.EventShip = eventShip(routineStore, listedShips(allShips, ident.ID))
	chatService.ShipPane, chatService.EventShip = shipService.ShipPane, shipService.EventShip
	routineScheduler.EndHarness = wallClockEnderVia(shipService)
	lk := newLookout(absDir, cfg, fleetRepos(cfg, ""), supervisor)
	wireEvents(supervisor, routineStore, routineScheduler, allShips, shipService.GroupClaims, lk, newReviewer(lk), lookoutActs, shipsOn.available(), ident.ID)
	inboxService.LaunchEvent = launchEvent(routineScheduler)
	inboxService.Choose = lk.Choose
	wireStandingOrders(shipService.Launcher, routineStore, routineService, cfg)
	chatService.OnReply = reportReplyPush(chatService, func(fleet string) string {
		if f, _, found := cfg.Current().ChatFleet(fleet); found {
			return f.Name
		}
		return fleet
	}, pushFeed.Watcher.Emit)
	chatService.OnDigestReply = digestReplyPush(func(fleet string) string {
		if f, _, found := cfg.Current().ChatFleet(fleet); found {
			return f.Name
		}
		return fleet
	}, pushFeed.Watcher.Emit)
	chatService.OnQuestions = func() { inboxService.Changed(); commitmentRunner.Changed() }
	chatService.FollowCampaign, chatService.CampaignFleet, commitmentRunner.Campaign, campaignService.OnRead = campaignService.Follow, campaignService.Owner, campaignService.Snapshot, commitmentRunner.Changed
	chatService.FollowedCampaign = campaignService.Followed
	campaignService.Commitment = func(fleet, campaignID string) (follow.CampaignCommitment, bool) {
		open, err := chatService.Notes().Commitments(fleet)
		if err != nil {
			return follow.CampaignCommitment{}, false
		}
		c, ok := ledger.CampaignCommitment(open, campaignID)
		return campaignCommitmentOf(c), ok
	}
	inboxService.LaunchRoutine = func(ctx context.Context, p inbox.RoutineProposal) (any, int, string) {
		t, err := routineScheduler.Accept(ctx, p.Fleet, p.Routine, p.Trigger)
		switch {
		case errors.Is(err, routines.ErrBusy), errors.Is(err, routines.ErrOff), errors.Is(err, routines.ErrNotIssued):
			return nil, http.StatusConflict, err.Error()
		case errors.Is(err, routines.ErrNotFound):
			return nil, http.StatusGone, "the routine is gone"
		case err != nil:
			return nil, http.StatusBadGateway, err.Error()
		}
		return map[string]any{"session": t.Ship}, 0, ""
	}
	// A draft's repo is one of the fleet's github.com projects that route to it, so every draft can be created.
	inboxService.FleetRepos = func(fleet string) []string {
		router := github.RouterFromFleets(cfg.Current())
		var out []string
		for _, repo := range fleetRepos(cfg, github.DefaultHost)(fleet) {
			if router.Route(github.DefaultHost, repo) == fleet {
				out = append(out, repo)
			}
		}
		return out
	}
	inboxService.CreateCampaign = func(ctx context.Context, d inbox.CampaignDraft) (inbox.CreatedCampaign, int, string) {
		got, cerr := campaignService.CreateCampaign(ctx, follow.CreateRequest{Repo: d.Repo, Title: d.Title, Body: d.Body, Fleet: d.Fleet})
		if cerr != nil {
			return inbox.CreatedCampaign{URL: cerr.Parent}, cerr.Status, cerr.Msg
		}
		return inbox.CreatedCampaign{ID: got.ID, URL: got.URL}, 0, ""
	}
	inboxService.PostCampaignCard = func(fleet string, c inbox.CampaignCard) {
		if err := chatService.PostCampaignDraftCard(fleet, chat.CampaignDraftCard{ID: c.ID, Title: c.Title, URL: c.URL, Created: c.Created, Failed: c.Failed}); err != nil {
			log.Printf("admiral: campaign draft card for fleet %s: %v", fleet, err)
		}
	}
	hostReport := &ships.HostReport{Ships: shipService, Hub: hub}
	inboxService.DismissRoutine = func(p inbox.RoutineProposal) { routineScheduler.Dismiss(p.Fleet, p.Routine, p.Trigger) }
	shipService.OnChange = func() {
		campaignService.ShipsChanged()
		sourceService.Notify()
		bridgeService.ShipsChanged()
		resourceSet.Wake() // a ship that stopped holding a unit frees it
		resourceService.Broadcast()
		inboxService.Notify()
		pushFeed.ShipsChanged()
		attentionService.Changed()
		chatService.ShipsChanged() // a ship's fleet may only now be known, and a stop may have ended
		routineScheduler.Changed()
		commitmentRunner.Changed()
		shipCards.Changed()
		hostReport.Broadcast()
	}
	probeRunner := probes.NewDefault(dir)
	probeRunner.SetModelLister(modelLists)
	tails := convService.Tails()
	shipService.Tail = tails.Tail
	shipService.Sandbox = tails.Sandbox
	shipService.SandboxedAt = tails.SandboxedAt
	shipService.Candidates = convService.PRCandidates
	shipService.KeepCandidates = convService.KeepCandidates
	titler := newTitler(dir, cfg, shipService, tails, supervisor)
	shipService.Titling = titler.Titling
	shipService.Questions = convService.PendingQuestions
	shipService.OpenHandle = convService.OpenHandle
	shipService.ServerAnswer = convService.Answer
	shipService.Approving = convService.ApprovalPending
	shipService.CopilotPromptOpen = convService.CopilotPromptOpen
	shipService.CopilotDelivery = convService.CopilotDelivery
	shipService.ServerHandle = convService.OpenHandleOfItem
	shipService.ServerPermissionOpen = convService.PermissionOpen
	shipService.ServerPrompts = convService.OpenPermissions
	shipService.ServerOvertaken = convService.Overtaken
	shipService.TranscriptPrompts = convService.TranscriptPrompts
	shipService.ServerItemSettled = convService.ItemSettled
	shipService.PermissionOpen = convService.PermissionPending
	updateBase, updateVersion, updateReachable := updateSeam(version)
	updateExe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(updateExe); err == nil {
		updateExe = resolved
	}
	updateChanged, updateUnsubscribe := cfg.Subscribe()
	defer updateUnsubscribe()
	// A restart ends serve through the same path as a signal: the cause says which it was.
	restartCtx, requestRestart := context.WithCancelCause(context.Background())
	defer requestRestart(nil)
	context.AfterFunc(supervision, func() { requestRestart(nil) })
	upgrader := &update.Upgrader{Method: update.InstallFor(updateVersion, updateExe).Method, Version: updateVersion, Brew: findBrew, Run: update.RunCommand, Probe: update.ProbeVersion,
		Restart: func(path string) { requestRestart(&restartRequest{path: path}) }}
	if upgrader.Method == "homebrew" {
		upgrader.Stable, _ = update.StablePath(updateExe, brewPrefix, update.UsualStablePath(runtime.GOOS))
	}
	updateChecker := update.New(update.Options{BaseURL: updateBase, Version: updateVersion, Exe: updateExe, Changed: updateChanged,
		Enabled: func() bool { return updateReachable && cfg.Current().UpdateCheck }})
	commodoreBase, commodoreReachable := commodoreSeam()
	commodoreChanged, commodoreUnsubscribe := cfg.Subscribe()
	defer commodoreUnsubscribe()
	latestCommodore := commodore.NewLatestCheck(commodore.LatestOptions{BaseURL: commodoreBase, Changed: commodoreChanged,
		Enabled: func() bool { return commodoreReachable && cfg.Current().UpdateCheck }})
	crewService := &crewapi.Service{Home: absDir, Config: cfg, GitHub: sources.FleetGitHub}
	loadReader := stationload.New(loadSource, time.Now, func() []string {
		paths := []string{absDir}
		for _, f := range cfg.Current().Fleets {
			if f.CloneRoot != "" {
				paths = append(paths, f.CloneRoot)
			}
		}
		return paths
	})
	riskStore := &riskaccept.Store{Home: dir}
	riskService := &riskaccept.Service{Store: riskStore, Config: cfg.Current, Platform: riskPlatform(), Accepted: func(fleet, harness, platform string) {
		if err := inbox.SettleRiskUnaccepted(dir, fleet, harness, platform); err != nil {
			log.Printf("admiral: closing the risk acceptance item of %s on %s: %v", harness, fleet, err)
		}
	}, LaunchHeld: shipService.ReplayHeld}
	shipService.RiskAccepted = func(fleet, harness string) (string, bool, error) {
		st, err := riskService.State(fleet, harness)
		return riskPlatform(), st.Counts, err
	}
	shipService.SeeShips = func(sessions []sessionhost.Session) {
		if err := riskStore.SeeShips(sessions); err != nil {
			log.Printf("admiral: Copilot versions for risk acceptance: %v", err)
		}
	}
	stationOf := func(r *http.Request) string { id, _ := auth.StationID(r); return id }
	s := &server.Server{Path: auth.PathName, Known: auth.KnownBrowser, Version: version, Commit: commit, UI: web.UI(), Bearer: auth.BearerDevice, Device: func(r *http.Request) string { id, _ := auth.DeviceID(r); return id }, StationOf: stationOf, Messages: withMessage(withMessage(convService.Messages(), "push_follow", followers.Handle), "push_unfollow", followers.HandleUnfollow), Config: cfg,
		Hub: hub, Modules: []server.Module{shipService, sourceService, inboxService, attentionService,
			&launchorders.Service{Home: absDir, Config: cfg, State: st, Ships: shipService.List, Orders: campaignService, Resources: resourceSet.State, Latest: latestCommodore.Latest, StationOf: stationOf}, crewService, routineService, campaignService, bridgeService, resourceService, lockRoute, chatService, convService,
			&usageapi.Service{Home: absDir, Config: cfg.Current, Live: liveUsage, Ships: shipService.List, Now: time.Now, Zone: time.Local},
			&harnesscaps.Service{Home: dir, Config: cfg.Current, Runner: probeRunner}, riskService, &fleetmap.Service{Home: dir, Config: cfg.Current}, &allowrulesapi.Service{Config: cfg.Current, Store: shipService.Launcher.AllowRules()}, &editors.Service{Local: auth.IsLocal, VSCode: vscodeInstalled}, guardRoutes{guard}, loadRoutes{loadReader}, updateRoutes{updateChecker, upgrader}, remoteRoutes{&tailscale.Route{Config: cfg.Current, Set: cfg.SetRemote, Port: port, Local: auth.IsLocal, Listening: lis.Listening, Explicit: lis.explicit}}},
		Capabilities: capabilityList,
		Station:      guard.Self}
	hostReport.Restart, hostReport.Guard = shipsOn.restart, s.MergeGuard
	hostReport.StationOf = s.StationOf
	s.Modules = append(s.Modules, hostReport)
	stationRelay = &relay.Relay{Pushed: received, Self: ident.ID, Stations: guard, StationOf: s.StationOf, MergeGuard: s.MergeGuard, Listed: shipService.BumpStationsRev,
		Dial:     stationDialer.DialContext,
		SelfName: func() string { return guard.Self().Name }, OfflineAfter: delay.From("ADMIRAL_STATION_OFFLINE_AFTER", 30*time.Second),
		Store: &relay.FileStore{Path: filepath.Join(dir, "station-ships.json")},
		Links: guard, Recents: guard, Refused: guard.PeerRefused, HasFleet: func(key string) bool { _, ok := cfg.Current().Fleet(key); return ok }}
	shipService.StationShips, shipService.StationComplete = stationRelay.Ships, stationRelay.ShipsComplete
	shipService.StationListing = stationRelay.Listing
	shipService.StationName = func() string { return guard.Self().Name }
	wireStationLaunches(stationRelay, shipService)
	wireStationCards(stationRelay, chatService, shipService.StationShipsChanged, shipCards.Changed)
	shipService.PairedStations = func() map[string]string {
		names := map[string]string{}
		for _, st := range guard.PairedStations() {
			names[st.ID] = st.Name
		}
		return names
	}
	guard.OnStationsChanged(func() {
		shipService.BumpStationsRev()
		shipService.StationShipsChanged()
		shipCards.Changed()
		chatService.ShipsChanged()
	})
	crossedStations := func() []chat.CrossedStation {
		var out []chat.CrossedStation
		for _, st := range guard.PairedStations() { // every paired one: a station left out is taken as removed
			held, whole := stationRelay.Held(st.ID)
			out = append(out, chat.CrossedStation{ID: st.ID, Name: st.Name, Whole: whole, Ships: ships.Decode(held)})
		}
		return out
	}
	shipCards.cards.LaunchingStation(chatService)
	shipCards.follow(crossedStations, stationRelay.Outcomes)
	chatService.CrossedStations = crossedStations
	isPaired := pairedCheck(guard.PairedStations)
	shipService.IsPaired, commitmentRunner.IsPaired = isPaired, isPaired
	shipService.StationOffline = stationRelay.Offline
	shipService.StationUnlisted, shipService.OfflineWindow = stationRelay.Unlisted, stationRelay.OfflineWindow
	shipService.Launcher.Elsewhere = stationRelay.ShipSessions
	commitmentRunner.CrossedLog = stationRelay.Outcomes
	s.Messages = withMessage(withMessage(s.Messages, "fleet_open", s.FleetOpen), "fleet_close", s.FleetClose)
	s.Messages = stationRelay.Messages(s.Messages)
	inboxService.Self, inboxService.StationItems = ident.ID, stationRelay.Items
	inboxService.StationComplete = stationRelay.ItemsComplete
	stationRelay.ItemsChanged = inboxService.StationItemsChanged
	stationRelay.WentOffline = func(id, name string, at time.Time) {
		// A removed station's feed can report it down once more.
		if !isPaired(id) {
			return
		}
		if err := inboxService.StationWentOffline(id, name, at); err != nil {
			log.Printf("admiral: offline line for station %s: %v", id, err)
		}
	}
	stationRelay.CameBack = func(id string, at time.Time) {
		if err := inboxService.StationCameBack(id, at); err != nil {
			log.Printf("admiral: offline line for station %s: %v", id, err)
		}
	}
	attentionService.Remote = stationRelay.Attention
	stationRelay.AttentionChanged = attentionService.RemoteChanged
	attentionService.Paired = func() []string {
		var ids []string
		for _, st := range guard.PairedStations() {
			ids = append(ids, st.ID)
		}
		return ids
	}
	s.Modules = append(s.Modules, stationRelay)
	upgrader.MergeGuard = s.MergeGuard
	upgrader.StationOf = s.StationOf
	shipService.MergeGuard = s.MergeGuard
	shipService.StationOf = s.StationOf
	riskService.MergeGuard = s.MergeGuard
	riskService.StationOf = s.StationOf
	sourceService.MergeGuard = s.MergeGuard
	sourceService.StationOf = s.StationOf
	chatService.MergeGuard = s.MergeGuard
	chatService.StationOf = s.StationOf
	shipService.SaveMergeMethod = cfg.SetMergeMethod
	shipService.CampaignAutoMerge = func(fleet string) map[string]bool {
		open, err := chatService.Notes().Commitments(fleet)
		if err != nil {
			return nil
		}
		on := map[string]bool{}
		for _, c := range open {
			if c.AutoMerge {
				on[c.ID] = true
			}
		}
		return on
	}
	bg, stopBackground := context.WithCancel(context.Background())
	// In the background: a harness that hangs on --version must not delay the server.
	probeRunner.Refresh(bg, cfg.Current().Fleets)
	var background sync.WaitGroup
	supervisor.Start(bg)
	go pushFeed.Run(bg)
	convService.StartLive(bg)
	// Before anything below can launch or serve.
	shipsOn.start(bg, &background)
	// The ships' run stops first and the log closes next, while the host is
	// still up, so a written `ended` can still set its marker.
	shipsCtx, stopShips := context.WithCancel(bg)
	shipsDone := make(chan struct{})
	go func() {
		defer close(shipsDone)
		var run sync.WaitGroup
		run.Add(1)
		go func() { defer run.Done(); shipService.RunMoored(shipsCtx) }()
		shipService.Run(shipsCtx)
		run.Wait()
	}()
	lis.narrowed = func() {
		lis.DropOffLoopback()
		guard.CutLAN()
	}
	configChanges, unsubscribe := cfg.Subscribe()
	go func() {
		defer unsubscribe()
		for {
			select {
			case <-configChanges:
				// A raised ship cap launches the children that were held.
				commitmentRunner.Changed()
				moveListener(runtime.GOOS, lis, cfg, hub, guard, port)
				sourceService.Notify()
				resourceSet.Refresh()
				resourceSet.Wake()
				resourceService.Broadcast()
				inboxService.KickResume()
			case <-shipsCtx.Done():
				return
			}
		}
	}()
	// Before the spreader, which may finish a removal that reads the stored ships.
	stationRelay.Load()
	runs := []func(context.Context){stationRelay.Run, s.WatchConfig, updateChecker.Run, latestCommodore.Run, crewService.Run, sourceService.Run, campaignService.Run, bridgeService.Run, resourceSet.Run, inboxService.Run, chatService.Run, chatService.RunNeedCards, tails.Run, titler.Run, routineScheduler.Run, commitmentRunner.Run, shipCards.Run, guard.RunSpreader, func(ctx context.Context) {
		wakeOn(ctx, resourceSet.Changed, routineScheduler.Changed, commitmentRunner.Changed)
	}}
	if shipsOn.run != nil {
		runs = append(runs, func(ctx context.Context) { liveTmux.Run(ctx, claudeFeed.Poll, copilotFeed.Poll) })
	}
	runs = append(runs, hostReport.Run)
	for _, run := range runs {
		background.Add(1)
		go func() { defer background.Done(); run(bg) }()
	}
	defer func() {
		stopShips()
		<-shipsDone
		outcomeLog.Close()
		stopBackground()
		probeRunner.Close()
		probeRunner.Wait()
		background.Wait()
		supervisor.Wait()
		_ = st.Close()
	}()
	actorGuard := actorwire.Guard(actorwire.Deps{
		FleetKeys: func() []string {
			var keys []string
			for _, f := range cfg.Current().Fleets {
				keys = append(keys, f.Key)
			}
			return keys
		},
		ActorToken:  chatService.ActorToken,
		ShipFleet:   shipService.FleetOf,
		ShipFound:   shipService.Exists,
		TurnCantAct: chatService.TurnCantAct,
		Inbox:       inboxService.List,
		Source:      sourceService.FleetOf,
		Campaign:    followStore.Get,
	})
	routes := s.Handler()
	stationRelay.Local = routes
	srv := &http.Server{Handler: guard.Middleware(actorGuard.Middleware(routes))}
	checkLocalCallers(srv)
	srv.RegisterOnShutdown(func() { close(stopping) }) // a held lock would hold up the shutdown
	lis.serveWith(srv)

	fmt.Printf("Admiral is running at http://127.0.0.1:%s/\n", port)
	fmt.Print(otherDeviceLines(runtime.GOOS, listenOn, port, tsMode, ts))

	if c, ok := ts.Check(tailscale.CheckRunning); ok && !c.OK {
		looking, stopLooking := context.WithCancel(bg)
		background.Add(1)
		go func() {
			defer background.Done()
			defer stopLooking()
			late := tailscale.LookAgain(looking, cadence.Real{}, ts, func(ctx context.Context) tailscale.Report {
				// With the mode turned off since startup, Admiral runs no tailscale.
				if !cfg.Current().Remote.Tailscale {
					stopLooking()
					return ts
				}
				return tailscale.Inspect(ctx, port)
			})
			// A look that shutdown interrupted reports nothing true.
			bindHost, _, _ := net.SplitHostPort(listenOn)
			hint := pairHint(runtime.GOOS, bindHost, port)
			if lines := tailscaleLines(late, hint); looking.Err() == nil && lines != tailscaleLines(ts, hint) {
				fmt.Print(lines)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(restartCtx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		lis.Stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
		}
	}()
	lis.start()
	select {
	case <-ctx.Done():
		<-drained
		var restart *restartRequest
		if errors.As(context.Cause(ctx), &restart) {
			host, _, _ := net.SplitHostPort(lis.Addr()) // Addr is the address as asked for, so a :0 port is still 0 in it
			restart.bound = net.JoinHostPort(host, port)
			return restart
		}
		return nil
	case err = <-lis.fatal:
		return err
	}
}

// otherDeviceLines is what startup says about reaching Admiral from other devices; port is the bound one.
func otherDeviceLines(goos, listenOn, port string, tsMode bool, ts tailscale.Report) string {
	bindHost, _, _ := net.SplitHostPort(listenOn)
	lines := deviceURLLines(goos, bindHost, port, tsMode, ts)
	if goos == "windows" && !loopbackHost(bindHost) {
		// Only printed: Admiral never elevates and never reads the firewall.
		lines += fmt.Sprintf("To let other devices through Windows Firewall, run this in an administrator PowerShell:\n"+
			"  New-NetFirewallRule -DisplayName \"Admiral\" -Direction Inbound -Protocol TCP -LocalPort %s -Profile Private -Action Allow\n"+
			"It opens this port to devices on Private networks until removed: Remove-NetFirewallRule -DisplayName \"Admiral\"\n", port)
	}
	return lines
}

func pairHint(goos, bindHost, port string) string {
	// The CLI dials only 127.0.0.1, where a listener on one other address isn't.
	if goos == "windows" && specificHost(bindHost) && !loopbackHost(bindHost) {
		return fmt.Sprintf("Pairing a device needs --listen 0.0.0.0:%s\n", port)
	}
	return "To pair a device, run: admiral pair\n"
}

func deviceURLLines(goos, bindHost, port string, tsMode bool, ts tailscale.Report) string {
	hint := pairHint(goos, bindHost, port)
	switch {
	case tsMode:
		return tailscaleLines(ts, hint)
	case goos == "windows" && loopbackHost(bindHost):
		return fmt.Sprintf("On other devices: not reachable, Admiral listens only on %s (http://127.0.0.1:%s/)\n"+
			"Recommended: turn on Tailscale mode, with admiral setup or under Remote access in Preferences.\n"+
			"For the local network instead, start Admiral with --listen 0.0.0.0:%s\n", bindHost, port, port)
	case goos == "windows" && specificHost(bindHost):
		return fmt.Sprintf("On other devices: http://%s/\n", net.JoinHostPort(bindHost, port)) + hint
	case bindHost != "" && bindHost != "0.0.0.0" && bindHost != "::":
		return fmt.Sprintf("On other devices: not reachable, Admiral listens only on %s (http://127.0.0.1:%s/)\n", bindHost, port)
	}
	if ip, ok := server.LANIPv4(); ok {
		return fmt.Sprintf("On other devices: http://%s:%s/\n", ip, port) + hint
	}
	return cli.NoNetworkAddressLine(port) + "\n"
}

// moveListener applies a config change: it moves the listener when the mode changed where Admiral should
// listen, telling the browsers that move leaves behind first, then cuts the tailnet sockets the change no longer allows.
func moveListener(goos string, lis *listener, cfg *config.Manager, hub *server.Hub, guard *auth.Auth, port string) {
	c := cfg.Current()
	want := listenAddr(goos, "", c, false)
	switch {
	case lis.explicit || cfg.View().Error != nil || lis.Retarget(want) || want == lis.Attempted():
		guard.EnforceRemote()
		return
	case want == lis.Addr(): // back to where it is bound, after a move that failed
		lis.Settle()
		guard.EnforceRemote()
		return
	}
	// The browsers whose path stops working: the LAN ones when the mode turns on, the tailnet ones when it turns off.
	paths, url := []string{"tailnet"}, ""
	if c.Remote.Tailscale {
		paths = []string{"lan"}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		url = tailscale.Inspect(ctx, port).URL
		cancel()
	} else if ip, ok := server.LANIPv4(); ok {
		url = "http://" + net.JoinHostPort(ip, port)
	}
	hub.SendPaths(paths, map[string]string{"type": "move", "url": url}, 2*time.Second)
	guard.EnforceRemote()
	lis.Move(want)
}

// fleetRepos lists the owner/name of every remote of the checkouts a fleet's search roots find; a host keeps only its remotes.
func fleetRepos(cfg *config.Manager, host string) config.RepoLookup {
	return func(key string) []string {
		f, ok := cfg.Current().Fleet(key)
		if !ok {
			return nil
		}
		var out []string
		for _, e := range repofinder.List(repofinder.FleetRoots(f.SearchRoots, f.CloneRoot)) {
			for _, id := range e.Remotes {
				if h, nameWithOwner, ok := strings.Cut(id, "/"); ok && (host == "" || h == host) {
					out = append(out, nameWithOwner)
				}
			}
		}
		return out
	}
}

// reportReplyPush turns AdmiralBot's reply to a report turn into the push that opens the chat at it. It writes nothing
// else: a reply is no Inbox item.
func reportReplyPush(cards interface {
	ShipCardOf(fleet, id string) (name, result string, ok bool)
}, fleetName func(fleet string) string, emit func(push.Event)) func(string, chat.ReportReply) {
	return func(fleet string, r chat.ReportReply) {
		name, result, ok := cards.ShipCardOf(fleet, r.CardID)
		if !ok {
			return
		}
		emit(push.ReportReplyEvent(push.Reply{Fleet: fleet, FleetName: fleetName(fleet), Ship: name, Result: result, Card: r.CardID, Message: r.MessageID, Text: r.Text}))
	}
}

// digestReplyPush turns AdmiralBot's reply to a fleet digest turn into the push that opens the chat at it. A digest
// reply is a top-level message, so there is no ship card to look up, and it is no Inbox item.
func digestReplyPush(fleetName func(fleet string) string, emit func(push.Event)) func(string, chat.DigestReply) {
	return func(fleet string, r chat.DigestReply) {
		emit(push.DigestReplyEvent(push.Digest{Fleet: fleet, FleetName: fleetName(fleet), Turn: r.TurnID, Message: r.MessageID, Text: r.Text}))
	}
}

// withMessage adds one handler to a copy of the message table.
func withMessage(m map[string]server.MessageHandler, typ string, h server.MessageHandler) map[string]server.MessageHandler {
	out := make(map[string]server.MessageHandler, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	out[typ] = h
	return out
}

func tailnetPeers(ctx context.Context) ([]auth.TailnetPeer, error) {
	peers, err := tailscale.Peers(ctx)
	out := make([]auth.TailnetPeer, len(peers))
	for i, p := range peers {
		out[i] = auth.TailnetPeer(p)
	}
	return out, err
}
