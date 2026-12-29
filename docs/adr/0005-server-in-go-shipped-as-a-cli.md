# 5. The server is written in Go and shipped as a CLI

Status: accepted, amended 2026-12-03 for Windows 11 (targets, install channels, the service, signing), amended 2026-12-17 for Linux (targets, install channels, the service, upgrades, signing), amended 2026-12-28 for Mac signing

## Context

The Admiral server runs all day on the engineer's Mac, so it must be very light on memory, and other people must be able to install it. Most of its work is glue: serving the UI over HTTP and WebSocket, starting harnesses in tmux, reading config and running order-source plugins. Measurements of a minimal HTTP + WebSocket server in each candidate stack (see [Server stack options for a lean local server](https://github.com/jbuffin/admiral/issues/18)) put idle memory at about 3 MB for Rust, 11 MB for Go, 12 MB for Bun and 70 MB for Node. Talking to tmux in control mode (`tmux -C`) means no stack needs a PTY, and a `tmux attach` client per browser would have cost about 5 MB on its own, so the gap between Rust and Go is small next to the rest of the system. No stack has a maintained tmux control-mode parser.

## Decision

The server is written in Go. It ships as one `admiral` binary for macOS on Apple Silicon, with the built UI embedded, and talks to Admiral's tmux socket in control mode through a parser of its own.

It installs from a Homebrew tap or a `curl` install script. The tap brings `tmux` and `python3`; the `curl` script only warns when they are missing and prints the `brew install` command, because it never uses `sudo` or installs system packages. `admiral service install` writes a LaunchAgent so the server runs at login. The binary is ad-hoc signed, and neither install path is quarantined, so the MVP needs no Developer ID or notarization.

## Considered options

- **Rust.** The lightest (about 3 MB idle, 1 MB binary) and could build a menu-bar app in the same language, but needs the most code and iterates slowest.
- **Go** (chosen). About 11 MB idle and a 5.6 MB binary. The standard library covers HTTP, embedding the UI and running processes.
- **Bun.** Least code and shares TypeScript with the UI, but a 71 MB binary, a young PTY API, a JIT entitlement when signed, and a second technology for any menu-bar app.
- **Node.** Bun's model with five to six times the memory.

## Consequences

- The MVP targets macOS on Apple Silicon only. Linux is not a target but stays possible: launchd lives behind the `service` command, and the server core uses no macOS-only APIs.
- A menu-bar Mac app comes after the MVP, as a small Swift shell that registers the same binary with `SMAppService`. That is when a Developer ID and notarization are needed.
- The UI's build output is embedded in the binary, whatever the front-end stack.

Amended 2026-10-18 (MVP build, [spec #45](https://github.com/jbuffin/admiral/issues/45)): the `curl` installer warns about a missing `tmux` or `python3` instead of installing them (story 11 is met in full by the Homebrew path only). Admiral is MIT-licensed.

Amended 2026-12-03 ([Windows port spec](https://github.com/jbuffin/admiral/issues/1150)): Admiral also targets **Windows 11 on x64 and arm64**, natively, with no WSL and no tmux ([Map: Admiral runs natively on Windows](https://github.com/jbuffin/admiral/issues/872)).

- **Targets.** macOS on Apple Silicon, and Windows 11 x64 and arm64, build 26100 (24H2) or later. Linux is still not a target, and still possible.
- **Install channels on Windows.** WinGet (`jbuffin.Admiral`, a zip with a nested portable exe, per user, no admin), and `install.ps1` (`irm … | iex`), the twin of the `curl` script. Both install the same release zip: `admiral.exe`, the `admiralw.exe` supervisor, LICENSE and THIRD_PARTY_NOTICES, in a top folder named `admiral` in every version, because WinGet unpacks an upgrade into the same package folder and the logon task stores the full path of `admiralw.exe`. The WinGet manifest declares `Git.Git` as a dependency; `install.ps1` only warns and prints `winget install Git.Git`, as `install.sh` does for tmux. An owned Scoop bucket is not offered.
- **`admiral service` on Windows** registers one per-user Task Scheduler logon task in Admiral's own task folder (interactive token, least privilege, no time limit, battery flags off, `IgnoreNew`, restart on failure). It runs `admiralw.exe`, a windowless supervisor that starts `admiral.exe serve` with `CREATE_NO_WINDOW` and restarts it with backoff after a non-zero exit, the twin of launchd's `KeepAlive { Crashed = true }`. No elevation is needed. `admiral service` gains `start`, `stop` and `restart` on both platforms.
- **`$ADMIRAL_HOME`** is `%USERPROFILE%\.admiral` on Windows. The server gives every child a fresh user environment (`CreateEnvironmentBlock`), the Windows twin of the login shell's `PATH`.
- **Upgrades.** There is still no self-replacing `admiral update`. The update banner prints the commands for the install method: `admiral service stop`, `winget upgrade jbuffin.Admiral`, `admiral service start` for WinGet, or run `install.ps1` again, which renames the running exes aside before unpacking. Ships stay alive because the session host runs from its own copy ([ADR 0062](0062-windows-ships-run-in-admirals-own-conpty-host.md)).
- **Unsigned on Windows.** Unsigned binaries pass WinGet, and the script leaves no Mark of the Web. Smart App Control in enforcement mode is the known block. Code signing is a later effort.
- **Releases.** Windows builds share the Mac's tags and trail it, published by hand ([ADR 0064](0064-windows-builds-are-published-by-hand-after-the-mac-release.md)).

Amended 2026-12-09 (Homebrew update button): on a Homebrew install on the Mac, Admiral now runs `brew update` and `brew upgrade admiral` itself when the engineer clicks Update, and re-executes itself from the stable Homebrew path when they click Restart Admiral, keeping its process ID and its ships. Script and source installs, and Windows, still have no self-replacing upgrade: the banner prints the commands.

Amended 2026-12-17 ([Linux port spec](https://github.com/jbuffin/admiral/issues/1512)): Admiral also targets **Linux on amd64 and arm64**, natively. This supersedes the macOS-only binary and "The binary is ad-hoc signed" in the Decision, the LaunchAgent as the only service, "Linux is not a target" in the Consequences and the Windows amendment, start, stop and restart "on both platforms", and "no self-replacing upgrade" outside the Mac's Homebrew.

- **Targets.** `linux/amd64` and `linux/arm64`, on any glibc distro with systemd, tested on Ubuntu 24.04. The docs say what it is tested on and never list distros.
- **Install channels on Linux.** The Homebrew tap leads: Homebrew on Linux brings `tmux` and `python3`. `install.sh` is the other channel, and works on both architectures. There is no .deb, .rpm or apt repository. The installer resolves the newest release that carries a tarball for its own platform. It never uses `sudo`; it only warns, with the command to run, when `tmux`, `python3`, bubblewrap or `socat` is missing. On Linux Claude's sandbox needs bubblewrap and `socat`; without them Claude ships run unsandboxed. A missing bubblewrap or `socat` is only a warning, from the installer and from `admiral doctor`, and Admiral doesn't refuse.
- **`admiral service` on Linux** writes a systemd user unit with `Restart=on-failure`, so the server starts at login and restarts after a crash, the twin of the LaunchAgent. `start`, `stop`, `restart`, `status` and `uninstall` go through `systemctl --user`, and `start`, `stop` and `restart` now exist on all three platforms. The docs lead with Admiral on the engineer's own desktop; `loginctl enable-linger`, for a machine nobody logs in to, is a footnote in the docs, and `admiral service install` mentions it too.
- **Upgrades.** On a Linuxbrew install the Update button upgrades and restarts Admiral, as on the Mac. On a script install the banner prints the Linux commands.
- **Logins.** Each harness keeps its login in its own Linux store, as on the Mac. Admiral never stores one.
- **Unsigned on Linux.** There is no code signing.
- **Releases.** Linux builds ship in the Mac's own release run ([ADR 0064](0064-windows-builds-are-published-by-hand-after-the-mac-release.md)).

Amended 2026-12-28 ([ADR 0086](0086-the-mac-release-is-signed-with-a-developer-id-and-notarized.md)): the released Mac binary is signed with a Developer ID and notarized. This supersedes "The binary is ad-hoc signed" and "needs no Developer ID or notarization" in the Decision, and the Consequences' line that they are needed only for a menu-bar app.
