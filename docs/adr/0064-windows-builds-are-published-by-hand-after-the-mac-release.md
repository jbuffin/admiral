# 64. Windows builds are published by hand after the Mac release

Status: accepted, amended 2026-12-17 (Linux ships in the Mac's release run; the hand-published rule stays for Windows only)

## Context

The Release workflow builds, tests and publishes the Mac binary from a tag (`docs/agents/releasing.md`). Admiral now also targets Windows 11 on x64 and arm64 (ADR 0005), with no Windows e2e suite at first. The engineer validates a Windows build by hand on an arm64 VM and an x64 PC before it reaches anyone. [#879](https://github.com/jbuffin/admiral/issues/879) decided how a Windows build is released without holding back the Mac's.

## Decision

**Windows builds use the Mac release's tags and versions, and are published by a hand-started workflow after hand validation, so a Windows build can trail the Mac release. Every installer and update check counts only releases that carry its own platform.**

- **Building.** `make release` takes `GOOS` and `GOARCH`. One cross-compiled (`CGO_ENABLED=0`) target builds `admiral-<v>-windows-{amd64,arm64}.zip`, each with its `.sha256`, plus `install.ps1`. The Mac release keeps building darwin/arm64 only.
- **Publishing.** `windows-release.yml` is started by hand with an existing tag. With `dry_run` it builds the zips as workflow artifacts on a `windows-2025` runner and smoke-checks `admiral --version` and `install.ps1` against them. The engineer then checks the build on the arm64 VM and the x64 PC, from a hand checklist that includes pairing the PC with a Mac. A non-dry run attaches the files to the existing GitHub release and opens the winget-pkgs PR with `winget-releaser`. The first WinGet submission is made by hand with `wingetcreate`.
- **Newest release with my platform.** `install.ps1` resolves the newest release that carries a zip for its architecture, never `releases/latest/download/…`. A Windows server's update checker counts only releases that carry its own platform's zip.

## Considered options

- **A hand-started, trailing publish** (chosen). The Mac release never waits on Windows, and nothing reaches Windows users without a person checking it on both architectures.
- **One release job for both platforms.** Always in step, but a Windows failure would hold back the Mac, and without a Windows e2e suite nothing would check a Windows build before it ships.
- **Separate Windows tags or versions.** No trailing rule needed, but two version lines to explain, and stations compare capabilities, not versions, anyway (ADR 0054).

## Consequences

- A release can carry a Mac binary and no Windows zip for a while. Each platform's install and update see the release only once it has their file.
- The Windows release needs the engineer's two machines for every version, until a Windows e2e suite exists.
- PR CI cross-compiles for Windows and runs `go test -short` and the session host conformance suite on a Windows runner, so the build breaks on a PR, not at release.

Amended 2026-12-17 ([Linux port spec](https://github.com/jbuffin/admiral/issues/1512)): **Linux builds ship in the Mac's tag-triggered Release run, all or nothing.** The hand-published, trailing rule stays for Windows only. This supersedes "darwin/arm64 only" in Building.

- **One run, all or nothing.** The Release run builds `admiral-<v>-linux-{amd64,arm64}.tar.gz`, each with its `.sha256`, alongside the Mac binary. Any failure fails the whole release, so a release never carries a Mac binary without its Linux tarballs.
- **Checked before it ships.** The run smoke-checks the arm64 tarball on an `ubuntu-24.04-arm` runner, and a Linux e2e job on amd64 joins the merge gate.
- **Why the rejected option is right for Linux.** "One release job for both platforms" was rejected because a Windows failure would hold back the Mac with no Windows e2e suite to check the build. Linux has an e2e job in the merge gate and Windows has no e2e suite, so a Linux failure shows on the PR, and holding back the Mac for it is the intent.
- **Newest release with my platform.** The rule holds for Linux: `install.sh` resolves the newest release that carries a tarball for its own platform, and a Linux server's update checker counts only releases that carry its own platform's tarball.
