#!/bin/sh
# Installs a built release on this Linux machine both ways and drives the systemd service.
# It changes the machine (installs packages and Homebrew, enables lingering, runs a service on
# port 7420): run it only on a throwaway runner.
#
#   sh packaging/smoke-linux.sh <x.y.z> <amd64|arm64>
#
# Run it from the repo root. It reads dist/: admiral.rb, install.sh, the tarball and its .sha256.
set -eu

usage() { echo "usage: smoke-linux.sh <x.y.z> <amd64|arm64>" >&2; exit 1; }
[ $# -eq 2 ] || usage
VERSION=$1 ARCH=$2
case $ARCH in amd64 | arm64) ;; *) usage ;; esac
tarball=admiral-$VERSION-linux-$ARCH.tar.gz
for f in admiral.rb install.sh "$tarball" "$tarball.sha256"; do
	[ -f "dist/$f" ] || { echo "smoke-linux.sh: dist/$f is missing" >&2; exit 1; }
done

tmp=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/smoke.XXXXXX")
export ADMIRAL_HOME="$tmp/home"
sock=$ADMIRAL_HOME/tmux.sock
BREW_ADMIRAL=
tmux_bin=
failed=

cleanup() {
	status=$?
	set +e
	if [ "$status" -ne 0 ] && [ -n "$BREW_ADMIRAL" ]; then
		echo "--- systemctl --user status admiral"
		systemctl --user status admiral --no-pager
		echo "--- $ADMIRAL_HOME/logs/admiral.log"
		cat "$ADMIRAL_HOME/logs/admiral.log"
	fi
	[ -z "$BREW_ADMIRAL" ] || "$BREW_ADMIRAL" service uninstall >/dev/null 2>&1
	[ -z "$tmux_bin" ] || "$tmux_bin" -S "$sock" kill-server 2>/dev/null
	rm -rf "$tmp"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

fail() { echo "FAIL: $*" >&2; exit 1; }

# await runs a command until it succeeds, for at most a minute.
await() {
	what=$1
	shift
	tries=0
	until "$@"; do
		tries=$((tries + 1))
		[ "$tries" -lt 120 ] || fail "timed out waiting for $what"
		sleep 0.5
	done
}

check_version() {
	"$1" --version | grep -q "^admiral $VERSION " || fail "$1 --version does not say $VERSION"
}

echo "=== Check the tarball and run it"
(cd dist && sha256sum -c "$tarball.sha256")
mkdir "$tmp/unpacked"
tar -xzf "dist/$tarball" -C "$tmp/unpacked"
check_version "$tmp/unpacked/admiral-$VERSION-linux-$ARCH/admiral"

# The release isn't published yet, so install.sh reads a releases list that points at the built files.
echo "=== Install with install.sh"
sudo rm -f /etc/apt/sources.list.d/microsoft-prod.list /etc/apt/sources.list.d/microsoft-prod.sources
sudo apt-get update
sudo apt-get install -y tmux python3 bubblewrap socat
printf '[{"assets":[{"browser_download_url":"file://%s/dist/%s"}]}]\n' "$PWD" "$tarball" >"$tmp/releases.json"
ADMIRAL_RELEASES_URL="file://$tmp/releases.json" PREFIX="$tmp/script-install" sh dist/install.sh
check_version "$tmp/script-install/bin/admiral"

# The formula's download URLs point at the files built here, not the not-yet-published release.
echo "=== Install with Homebrew"
if ! command -v brew >/dev/null; then
	test -x /home/linuxbrew/.linuxbrew/bin/brew || NONINTERACTIVE=1 /bin/bash -c "$(curl --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
	eval "$(/home/linuxbrew/.linuxbrew/bin/brew shellenv)"
fi
export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1
brew tap-new --no-git jbuffin/admiral-smoke
sed "s|https://github.com/jbuffin/admiral/releases/download/v$VERSION/|file://$PWD/dist/|" dist/admiral.rb \
	>"$(brew --repository)/Library/Taps/jbuffin/homebrew-admiral-smoke/Formula/admiral.rb"
brew trust --formula jbuffin/admiral-smoke/admiral
brew install jbuffin/admiral-smoke/admiral
prefix=$(brew --prefix)
check_version "$prefix/bin/admiral"

# The runner user has no login session, so lingering gives it the systemd user manager that admiral service needs.
echo "=== Start the systemd user manager"
sudo loginctl enable-linger "$(id -un)"
uid=$(id -u)
sudo systemctl start "user@$uid.service"
export XDG_RUNTIME_DIR="/run/user/$uid"

main_pid() { systemctl --user show -p MainPID --value admiral; }
answers() { curl --fail --silent --max-time 5 http://127.0.0.1:7420/api/version >/dev/null; }
status_is() {
	out=$("$BREW_ADMIRAL" service status)
	echo "$out" | grep -qx "Service: $1" || fail "service status does not say '$1': $out"
}
new_main_pid() {
	pid=$(main_pid)
	[ "$pid" != 0 ] && [ "$pid" != "$1" ]
}
read_tmux_pid() { tmux_now=$("$tmux_bin" -S "$sock" display-message -p '#{pid}' 2>/dev/null) && [ -n "$tmux_now" ]; }

# This is the station's tmux server, standing in for the per-fleet ones ships run on (ADR 0070):
# KillMode covers both. A failure is recorded so the later steps still run.
check_tmux_survived() {
	await "the tmux server after $1" read_tmux_pid
	if [ "$tmux_now" = "$tmux_pid" ] && kill -0 "$tmux_pid" 2>/dev/null; then
		echo "tmux server $tmux_pid survived $1"
	else
		echo "FAIL: tmux server $tmux_pid did not survive $1 (now $tmux_now)" >&2
		# Printed here because the unit is uninstalled by the time the script fails.
		systemctl --user status admiral --no-pager >&2 || true
		failed=1
		tmux_pid=$tmux_now
	fi
}

echo "=== service install"
unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/admiral.service
BREW_ADMIRAL=$prefix/bin/admiral
"$BREW_ADMIRAL" service install
status_is "installed, running"
[ -f "$unit" ] || fail "no unit at $unit"
await "/api/version" answers

# Ask with the tmux the service found, which its PATH decides.
service_path=$(tr '\0' '\n' <"/proc/$(main_pid)/environ" | sed -n 's/^PATH=//p')
tmux_bin=$(PATH=$service_path && command -v tmux) || fail "no tmux on the service's PATH: $service_path"
await "the tmux server" read_tmux_pid
tmux_pid=$tmux_now

echo "=== service stop and start"
"$BREW_ADMIRAL" service stop
status_is "installed, not running"
"$BREW_ADMIRAL" service start
status_is "installed, running"
await "/api/version after start" answers
check_tmux_survived "service stop and start"

echo "=== service restart"
old=$(main_pid)
"$BREW_ADMIRAL" service restart
new_main_pid "$old" || fail "service restart kept MainPID $old"
await "/api/version after restart" answers
check_tmux_survived "service restart"

echo "=== crash"
old=$(main_pid)
[ "$old" != 0 ] || fail "no MainPID to kill"
kill -9 "$old"
await "systemd to restart Admiral after kill -9" new_main_pid "$old"
await "/api/version after the crash" answers
check_tmux_survived "a crash"

echo "=== service restart repairs a unit from before KillMode"
kill_mode() { systemctl --user show -p KillMode --value admiral; }
sed -i -e "/^# Admiral's tmux server/d" -e '/^KillMode=/d' "$unit"
systemctl --user daemon-reload
[ "$(kill_mode)" = control-group ] || fail "the old unit's KillMode is $(kill_mode), not control-group"
# systemd allows 5 starts in 10 seconds, and the steps above used 4.
systemctl --user reset-failed admiral
old=$(main_pid)
"$BREW_ADMIRAL" service restart
new_main_pid "$old" || fail "service restart kept MainPID $old"
[ "$(kill_mode)" = process ] || fail "service restart left KillMode=$(kill_mode)"
await "/api/version after restarting the old unit" answers
check_tmux_survived "service restart of an old unit"

echo "=== service uninstall"
old=$(main_pid)
[ "$old" != 0 ] || fail "no MainPID before uninstall"
"$BREW_ADMIRAL" service uninstall
status_is "not installed"
[ ! -e "$unit" ] || fail "$unit is still there"
gone() { ! kill -0 "$1" 2>/dev/null; }
silent() { ! answers; }
await "Admiral (pid $old) to exit after uninstall" gone "$old"
await "/api/version to stop answering after uninstall" silent

[ -z "$failed" ] || fail "the tmux server did not survive every step"
echo "=== Smoke passed"
