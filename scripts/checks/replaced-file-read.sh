#!/bin/sh
set -u
name=$(basename "$0" .sh)
# The files that read something Admiral replaces. On Windows a plain open blocks the replace.
# A file that only a harness or the engineer writes does not belong here.
hits=$(git grep -nE '(^|[^A-Za-z0-9_.])os\.(ReadFile|Open)\(' -- \
	internal/allowrules/store.go \
	internal/attention/attention.go \
	internal/auth/devices.go \
	internal/auth/spread.go \
	internal/auth/stations.go \
	internal/auth/stations_home.go \
	internal/auth/stations_links.go \
	internal/auth/stations_recents.go \
	internal/campaigns/follow/store.go \
	internal/capabilities/store.go \
	internal/chat/needcard.go \
	internal/chat/shipcard.go \
	internal/chat/turns.go \
	internal/cli/configcmd.go \
	internal/cli/hookperm.go \
	internal/cli/mcp.go \
	internal/cli/statusline.go \
	internal/commodore/commodore.go \
	internal/commodore/marketplace.go \
	internal/config/manager.go \
	internal/config/migrate.go \
	internal/config/write.go \
	internal/crew/adhoc.go \
	internal/crew/pin.go \
	internal/findings/findings.go \
	internal/harnessmodels/store.go \
	internal/inbox/event_proposal.go \
	internal/inbox/risk_held.go \
	internal/launcher/allowrules.go \
	internal/launchorders/skilluses.go \
	internal/moor/launch.go \
	internal/moor/record.go \
	internal/moor/rounds.go \
	internal/moor/wakestate.go \
	internal/relay/store.go \
	internal/riskaccept/riskaccept.go \
	internal/routines/hold.go \
	internal/routines/routines.go \
	internal/routines/standingorders.go \
	internal/ships/readyseen.go \
	internal/skillindex/plugins.go \
	internal/skillindex/skillindex.go \
	internal/probes/restricted.go \
	internal/crew/notes.go \
	internal/crew/shared.go \
	internal/crewapi/files.go \
	internal/state/state.go \
	internal/station/setname.go \
	internal/station/station.go)
status=$?
[ "$status" -le 1 ] || exit 2
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "read a file Admiral replaces with savefile.ReadFile or savefile.Open, which let Windows replace it while it is open" >&2
printf '%s\n' "$hits" >&2
exit 1
