#!/bin/sh
# Installs Admiral from a release tarball. Needs no admin rights and writes only under PREFIX.
#
#   curl --proto '=https' --tlsv1.2 -fsSL https://github.com/jbuffin/admiral/releases/latest/download/install.sh | sh
#
# PREFIX           where bin/admiral goes (default ~/.local)
# ADMIRAL_VERSION  the release to download (default: the newest that carries a
#                  tarball for this machine)
# ADMIRAL_TARBALL  a local tarball to install instead; its checksum is the
#                  file next to it with ".sha256" appended
# ADMIRAL_RELEASES_URL, ADMIRAL_OS_RELEASE  test seams: where to read the release
#                  list, and the os-release file that names the distro
set -eu

repo=jbuffin/admiral
prefix=${PREFIX:-$HOME/.local}

fail() { echo "install.sh: $*" >&2; exit 1; }
warn() { echo "warning: $*" >&2; }

# platform sets os and arch for this machine, or fails: Apple silicon Macs and
# Linux on x86_64 and aarch64 are the machines a release carries a tarball for.
platform() {
	case "$(uname -s)" in
	Darwin)
		os=darwin
		# uname -m says x86_64 for a shell running under Rosetta; sysctl knows the hardware.
		sysctl=$(command -v sysctl || echo /usr/sbin/sysctl)
		[ "$("$sysctl" -n hw.optional.arm64 2>/dev/null || echo 0)" = 1 ] || fail "Admiral needs an arm64 (Apple silicon) Mac"
		arch=arm64
		;;
	Linux)
		os=linux
		case "$(uname -m)" in
		x86_64 | amd64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		*) fail "Admiral has no Linux tarball for $(uname -m): it runs on x86_64 and aarch64" ;;
		esac
		;;
	*) fail "Admiral runs on macOS and Linux only" ;;
	esac
}

# fetch downloads a URL to a file; only the test seam may name a file: URL.
fetch() {
	case "$1" in
	file://*) [ -n "${ADMIRAL_RELEASES_URL:-}" ] || fail "refusing to download $1"; proto='=https,file' ;;
	*) proto='=https' ;;
	esac
	curl --proto "$proto" --tlsv1.2 -fsSL -o "$2" "$1"
}

# newest_url prints the download URL of the newest release's tarball for this
# platform. GitHub lists releases newest first; one that lacks the platform's
# tarball is skipped.
newest_url() {
	fetch "${ADMIRAL_RELEASES_URL:-https://api.github.com/repos/$repo/releases?per_page=100}" "$work/releases.json" || return 1
	grep -o "\"browser_download_url\": *\"[^\"]*/admiral-[^/\"]*-$os-$arch\.tar\.gz\"" "$work/releases.json" |
		head -n 1 | sed 's/.*: *"//; s/"$//'
}

# missing_packages names the distro packages for the tools Admiral needs on Linux.
missing_packages() {
	command -v tmux >/dev/null 2>&1 || printf ' tmux'
	command -v python3 >/dev/null 2>&1 || printf ' %s' "$python_pkg"
	command -v bwrap >/dev/null 2>&1 || printf ' bubblewrap'
	command -v socat >/dev/null 2>&1 || printf ' socat'
}

# copilot_snap_warning warns when the copilot on PATH is a snap (its resolved path is under the snap root, /snap unless a test says otherwise):
# a strict snap can't run admiral or write to ~/.admiral, so it can't run Admiral's hooks or tools.
copilot_snap_warning() {
	snap_root=${ADMIRAL_SNAP_ROOT:-/snap}
	cp=$(command -v copilot 2>/dev/null) || return 0
	real=$(readlink -f "$cp" 2>/dev/null) || real=$cp
	case "$cp $real" in
	"$snap_root"/* | *" $snap_root"/*)
		warn "copilot is installed as a snap ($cp), which can't run Admiral's hooks or tools. Install GitHub's Copilot CLI instead: npm install -g @github/copilot, or see https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli" ;;
	esac
}

# bwrap_try runs bwrap with the host's files read-only and a user namespace of its own, the sandbox Claude Code builds first.
# timeout caps a hung bwrap where the host has it; a Mac never gets here.
bwrap_try() {
	if command -v timeout >/dev/null 2>&1; then
		timeout 10 bwrap --ro-bind / / --dev /dev --proc /proc --unshare-user "$@"
	else
		bwrap --ro-bind / / --dev /dev --proc /proc --unshare-user "$@"
	fi
}

# claude_sandbox_warning warns when bwrap is installed but Claude's sandbox can't start under it: the step after bwrap's own
# user namespace is a nested one, which Ubuntu's AppArmor profile bwrap-userns-restrict denies. It only warns, and never changes AppArmor.
claude_sandbox_warning() {
	command -v bwrap >/dev/null 2>&1 && command -v unshare >/dev/null 2>&1 || return 0
	rc=0
	bwrap_try -- unshare --user --map-root-user true >/dev/null 2>&1 || rc=$?
	# 124 is timeout's own: a hung bwrap shows nothing about the kernel.
	[ "$rc" -ne 0 ] && [ "$rc" -ne 124 ] || return 0
	profile_docs=https://code.claude.com/docs/en/sandbox-troubleshooting#add-an-apparmor-profile-for-bubblewrap
	rc=0
	bwrap_try true >/dev/null 2>&1 || rc=$?
	if [ "$rc" -ne 0 ]; then
		warn "Claude's sandbox can't start: bubblewrap can't create a user namespace (setting up uid map: Permission denied), so restricted ships and Claude's sandbox probes fail. Fix: add the bwrap AppArmor profile from $profile_docs; if bubblewrap still can't start, run sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0 (see https://code.claude.com/docs/en/sandbox-troubleshooting#apparmor-restriction-stops-bubblewrap); that lifts the restriction for every program until you restart"
		return 0
	fi
	label=$(bwrap_try cat /proc/self/attr/current 2>/dev/null) || label=
	cause="bubblewrap's children can't create a nested user namespace"
	case "$label" in
	*unpriv_bwrap*) cause="Ubuntu's AppArmor profile bwrap-userns-restrict denies capabilities to bubblewrap's children (they run as unpriv_bwrap)" ;;
	esac
	warn "Claude's sandbox can't start: $cause, so restricted ships and Claude's sandbox probes fail. Fix: install the /etc/apparmor.d/bwrap profile from $profile_docs and disable bwrap-userns-restrict (sudo ln -s /etc/apparmor.d/bwrap-userns-restrict /etc/apparmor.d/disable/ && sudo apparmor_parser -R /etc/apparmor.d/bwrap-userns-restrict); this lifts the restriction for every program that uses bwrap."
}

# install_hint prints the command that installs the missing packages, for the distro in os-release.
install_hint() {
	id= like=
	if [ -r "${ADMIRAL_OS_RELEASE:-/etc/os-release}" ]; then
		id=$(. "${ADMIRAL_OS_RELEASE:-/etc/os-release}" && echo "${ID:-}")
		like=$(. "${ADMIRAL_OS_RELEASE:-/etc/os-release}" && echo "${ID_LIKE:-}")
	fi
	python_pkg=python3
	case " $id $like " in
	*" arch "*) python_pkg=python; echo "sudo pacman -S$(missing_packages)" ;;
	*" debian "* | *" ubuntu "*) echo "sudo apt install$(missing_packages)" ;;
	*" fedora "* | *" rhel "*) echo "sudo dnf install$(missing_packages)" ;;
	*" suse "* | *" opensuse "*) echo "sudo zypper install$(missing_packages)" ;;
	*) echo "install$(missing_packages) with your distro's package manager" ;;
	esac
}

main() {
	platform

	work=$(mktemp -d "${TMPDIR:-/tmp}/admiral-install.XXXXXX")
	trap 'rm -rf "$work"' EXIT INT TERM

	if [ -n "${ADMIRAL_TARBALL:-}" ]; then
		tarball=$ADMIRAL_TARBALL
		sumfile=$ADMIRAL_TARBALL.sha256
		[ -f "$tarball" ] || fail "$tarball not found"
		[ -f "$sumfile" ] || fail "$sumfile not found"
	else
		if [ -n "${ADMIRAL_VERSION:-}" ]; then
			version=${ADMIRAL_VERSION#v}
			name=admiral-$version-$os-$arch.tar.gz
			url=https://github.com/$repo/releases/download/v$version/$name
		else
			# Never releases/latest/download: the newest release may not carry this platform yet.
			url=$(newest_url) || fail "could not read the release list"
			[ -n "$url" ] || fail "no release carries a tarball for $os-$arch"
			name=${url##*/}
		fi
		# curl leaves no quarantine attribute, so Gatekeeper doesn't block the ad-hoc signed binary.
		fetch "$url" "$work/$name" || fail "could not download $url"
		fetch "$url.sha256" "$work/$name.sha256" || fail "could not download $url.sha256"
		tarball=$work/$name
		sumfile=$work/$name.sha256
	fi

	want=$(awk '{print $1}' "$sumfile")
	if command -v sha256sum >/dev/null 2>&1; then
		got=$(sha256sum "$tarball" | awk '{print $1}')
	else
		got=$(shasum -a 256 "$tarball" | awk '{print $1}')
	fi
	[ -n "$want" ] && [ "$want" = "$got" ] || fail "checksum mismatch for $tarball: expected '$want', got '$got'"

	tar -xzf "$tarball" -C "$work"
	bin=$(ls "$work"/admiral-*-$os-$arch/admiral 2>/dev/null | head -n 1)
	[ -n "$bin" ] || fail "the tarball has no admiral binary"

	mkdir -p "$prefix/bin"
	cp "$bin" "$prefix/bin/admiral.new"
	chmod 755 "$prefix/bin/admiral.new"
	mv -f "$prefix/bin/admiral.new" "$prefix/bin/admiral"
	echo "Installed $prefix/bin/admiral"

	case ":$PATH:" in
	*":$prefix/bin:"*) ;;
	*) warn "$prefix/bin is not on your PATH. Add it, for example: export PATH=\"$prefix/bin:\$PATH\"" ;;
	esac
	if [ "$os" = linux ]; then
		python_pkg=python3
		need=$(missing_packages)
		[ -z "$need" ] || warn "missing:$need. Admiral needs them; run: $(install_hint)"
		claude_sandbox_warning
		copilot_snap_warning
	else
		command -v tmux >/dev/null 2>&1 || warn "missing: tmux. Admiral needs it; run: brew install tmux"
	fi

	echo "Next: admiral setup, then admiral service install to start it at login."
}

main "$@"
