# 86. The Mac release is signed with a Developer ID and notarized

Status: accepted. Amends [ADR 0005](0005-server-in-go-shipped-as-a-cli.md) (signing on the Mac).

## Context

The Mac binary was ad hoc signed. Apple's [notarization](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution) needs a Developer ID certificate, the hardened runtime, a secure timestamp and no `get-task-allow` entitlement. `notarytool` takes a zip, disk image or signed flat package, not a tar.gz, and [no ticket can be stapled](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow) to a bare executable or a zip.

## Decision

**Every macOS artifact the Release workflow publishes is signed with the Developer ID Application certificate and notarized, or nothing is published.**

- `packaging/sign-macos.sh` signs the binary in the darwin tarball with the hardened runtime and the identifier `dev.jasonbuffin.admiral`, sends a zip of it to Apple, checks the answer with `packaging/verify-macos.sh`, and only then replaces the tarball and its `.sha256`.
- It runs in a job of its own, `sign-macos`, on a fresh runner in the `macos-signing` environment, which allows `main` only. The build's npm, Go and Homebrew code never runs beside the credentials, and nothing else reads the build's output in that job: a job with no environment, `package`, renders the formula and checks the binary's version.
- **One entitlement, `com.apple.security.automation.apple-events`, and no other** (`packaging/admiral.entitlements`). Ships run as Admiral's child processes, and macOS can hold Admiral responsible for them. A hardened program without this entitlement is refused Apple Events without a prompt, so a ship's `osascript` could stop working. Terminal apps that run other programs, such as Ghostty and VS Code, carry it. macOS still asks the user first. With a signed and notarized build, macOS held Admiral responsible for a ship's `osascript`, asked, and let it control Finder once allowed. It ties the answer to the program's full path, so a Homebrew upgrade, whose path has a new version, asks again.
- **No stapling.** Gatekeeper finds the ticket online.
- **Fail closed.** A submission passes only when `notarytool` exits 0 and answers `Accepted`, and `codesign` then finds the notarized binary signed by the expected team. The release checks it again before it tags, and after both installs.
- `make build` on a Mac signs ad hoc with the same runtime flag, identifier and entitlement, so development and the e2e runs have a release's restrictions. `make release` still leaves ad hoc signed binaries.

## Considered options

- **Sign inside `make release`.** The credentials would sit beside every dependency the build runs.
- **Ship a .pkg or .dmg so the ticket can be stapled.** A new artifact for both install channels, only to spare a browser download one online check.

## Consequences

- A release needs the Apple credentials, a dry run included. Pull requests, forks and local builds don't.
- The certificate expires. Software signed before then keeps running; a new release needs a new certificate. Revoking one stops what it signed from being installed or launched ([Developer ID](https://developer.apple.com/support/developer-id/)).
- A tarball downloaded in a browser needs the Mac online the first time it runs.
