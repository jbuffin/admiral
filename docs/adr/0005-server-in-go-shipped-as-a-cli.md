# 5. The server is written in Go and shipped as a CLI

Status: accepted, amended 2026-12-03 for Windows 11 (targets, install channels, the service, signing), amended 2026-12-17 for Linux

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
- **Install channels on Windows.** WinGet (`jbuffin.Admiral`, a zip with a nested portable exe, per user, no admin), and `install.ps1` (`irm … | iex`), the twin of the `curl` script. Both install the same release zip: `admiral.exe`, the `admiralw.exe` supervisor, LICENSE and THIRD_PARTY_NOTICES. The WinGet manifest declares `Git.Git` as a dependency; `install.ps1` only warns and prints `winget install Git.Git`, as `install.sh` does for tmux. An owned Scoop bucket is not offered.
- **`admiral service` on Windows** registers one per-user Task Scheduler logon task in Admiral's own task folder (interactive token, least privilege, no time limit, battery flags off, `IgnoreNew`, restart on failure). It runs `admiralw.exe`, a windowless supervisor that starts `admiral.exe serve` with `CREATE_NO_WINDOW` and restarts it with backoff after a non-zero exit, the twin of launchd's `KeepAlive { Crashed = true }`. No elevation is needed. `admiral service` gains `start`, `stop` and `restart` on both platforms.
- **`$ADMIRAL_HOME`** is `%USERPROFILE%\.admiral` on Windows. The server gives every child a fresh user environment (`CreateEnvironmentBlock`), the Windows twin of the login shell's `PATH`.
- **Upgrades.** There is still no self-replacing `admiral update`. The update banner prints the commands for the install method: `admiral service stop`, `winget upgrade jbuffin.Admiral`, `admiral service start` for WinGet, or run `install.ps1` again, which renames the running exes aside before unpacking. Ships stay alive because the session host runs from its own copy ([ADR 0062](0062-windows-ships-run-in-admirals-own-conpty-host.md)).
- **Unsigned on Windows.** Unsigned binaries pass WinGet, and the script leaves no Mark of the Web. Smart App Control in enforcement mode is the known block. Code signing is a later effort.
- **Releases.** Windows builds share the Mac's tags and trail it, published by hand ([ADR 0064](0064-windows-builds-are-published-by-hand-after-the-mac-release.md)).

Amended 2026-12-09 (Homebrew update button): on a Homebrew install on the Mac, Admiral now runs `brew update` and `brew upgrade admiral` itself when the engineer clicks Update, and re-executes itself from the stable Homebrew path when they click Restart Admiral, keeping its process ID and its ships. Script and source installs, and Windows, still have no self-replacing upgrade: the banner prints the commands.

Amended 2026-12-17 ([Linux port spec](https://github.com/jbuffin/admiral/issues/1512)): Admiral also targets **Linux on amd64 and arm64**, at full parity with the Mac.

- **Targets.** Any glibc Linux with systemd; it is tested on Ubuntu 24.04, and the docs say so rather than list distros.
- **Install channels on Linux.** The same Homebrew tap (Homebrew on Linux), which brings `tmux` and `python3`, and `install.sh`, which never uses `sudo` and warns with the command for a missing `tmux`, `python3` or `bubblewrap`. No distro packages.
- **`admiral service` on Linux** writes a systemd user unit (`Restart=on-failure`), the twin of the LaunchAgent, and `start`, `stop` and `restart` use `systemctl --user`. It prints the `loginctl enable-linger` note for a machine nobody logs in to and never runs it.
- **Upgrades.** A Linuxbrew install upgrades and restarts from the Update button as on the Mac; a script install's banner prints the commands.
- **Releases.** Linux ships in the Mac's release run ([ADR 0064](0064-windows-builds-are-published-by-hand-after-the-mac-release.md)).
