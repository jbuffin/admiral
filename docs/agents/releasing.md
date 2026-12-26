# Releasing

## Cutting a release

Tag `v<x.y.z>`; the version is `<x.y.z>`. `make release` drops the leading `v` once, so the tarball name, `admiral --version`, `install.sh`'s URL and the formula's `url` all use `<x.y.z>`.

Run the **Release** workflow on `main` (Actions → Release → Run workflow, or `gh workflow run release.yml -f bump=patch`). It refuses any other branch, and only one release runs at a time.

- `bump` is `patch`, `minor` or `major`. The workflow raises the highest `v<x.y.z>` tag (with none, the first release is `0.1.0`). `version` takes an exact `x.y.z` instead and must not be tagged yet. `packaging/next-version.sh` does this; run it locally to see what a bump would give.
- It first runs `macos.yml` (build, `go vet`, the Go unit tests and `make e2e-critical`, which adds the packaging checks: the `packaging` build tag on `e2e/release_test.go`, `install_script_test.go`, `formula_test.go` and `service_test.go`, and `windows_release_test.go` for the Windows zips) and `linux.yml` (every unit test and `make e2e-go`, the same packaging checks, on `ubuntu-24.04` with tmux). Both also run on every pull request and push to main; `make e2e` leaves the packaging checks out. To run them by hand: `go test -count=1 -tags packaging -run 'Packaging|Service' ./e2e/`. Any failure in either stops the release before anything is built.
- `linux.yml` also runs the `linux-package` job: `packaging/smoke-linux.sh` on amd64 tarballs built as version `0.0.0`, which installs them both ways and drives the real systemd service.
- Of those two, a pull request runs `macos.yml` only when a label is added to it, not on each push: see "The merge gate" in [`AGENTS.md`](../../AGENTS.md#the-merge-gate).
- The `build` job then runs `make release`, which builds the darwin/arm64, linux/amd64 and linux/arm64 tarballs, renders the formula with `packaging/homebrew/render.sh`, and checks it with `brew style` and an offline `brew audit --strict`. It uploads `dist/` (the tarballs, their `.sha256` files, `install.sh` and the rendered `admiral.rb`) as the `dist` artifact.
- The `smoke-linux` job runs `packaging/smoke-linux.sh` on the `dist` tarballs cross-built on the Mac, amd64 on `ubuntu-24.04` and arm64 on `ubuntu-24.04-arm`. For each it checks the checksum and `admiral --version`, installs with `install.sh` (`ADMIRAL_RELEASES_URL` points at a releases list naming the built file) and with `brew install` from the rendered formula, then drives the systemd service through install, stop, start, restart, a crash and uninstall. A failure in `build` or in either smoke job tags and publishes nothing, so a release carries all three tarballs or none.
- The `release` job then tags the commit, creates the GitHub release with generated notes, the three tarballs, their `.sha256` files and `install.sh`, and commits the formula to `Formula/admiral.rb` in the tap `jbuffin/homebrew-admiral`. It runs `brew audit --strict --online` before pushing to the tap's `main`.
- Last, it installs the release with `brew install jbuffin/admiral/admiral` and `brew test admiral` on the Mac, and again with the published `install.sh`, and checks that both print the version.
- `dry_run` runs everything through both smoke jobs and skips the `release` job, so it builds, audits and smokes but tags, publishes and pushes nothing.

If the run fails in **Tag and publish the GitHub release**, the tag is already pushed, and there may be a draft release that `gh` could not delete. A rerun picks the next version above that tag, so it skips a number. Before you run it again, delete the draft and the tag (`gh release delete v<x.y.z> --cleanup-tag --yes`, or `git push origin :refs/tags/v<x.y.z>` when there is no release), then rerun with the same `version`. A 5xx from `api.github.com` or `uploads.github.com` in that step is GitHub's side, so check githubstatus.com and wait for the incident to clear before you rerun.

One-time setup: the public tap repo `jbuffin/homebrew-admiral`, a deploy key with write access on it, and that key's private half in this repo's secret `HOMEBREW_TAP_DEPLOY_KEY`. To replace the key:

```sh
ssh-keygen -t ed25519 -N '' -C "admiral release workflow" -f tap-key
gh repo deploy-key add tap-key.pub -R jbuffin/homebrew-admiral --allow-write --title "admiral Release workflow"
gh secret set HOMEBREW_TAP_DEPLOY_KEY -R jbuffin/admiral < tap-key
rm tap-key tap-key.pub
```

Then delete the old key with `gh repo deploy-key delete <id> -R jbuffin/homebrew-admiral`.

By hand, if the workflow can't run:

1. Tag the commit, `git tag -a v<x.y.z> -m "Admiral <x.y.z>"`, with no files in `web/logos/official/` and a clean tree, and push the tag.
2. Run `npm --prefix web ci` and `make release`. It rebuilds the UI from clean, builds each target with `-trimpath`, stamped with the version (`VERSION=x.y.z` on the command line overrides `git describe`) and the commit, and writes `dist/admiral-<x.y.z>-<os>-<arch>.tar.gz` with its `.sha256` for each, plus a copy of `install.sh`. On a Mac the targets are darwin/arm64 (checked with `codesign -v`), linux/amd64 and linux/arm64; on Linux only the two Linux ones. Each tarball holds `admiral`, `LICENSE`, and `THIRD_PARTY_NOTICES` listing the modules that target links. `uname` picks the set, so a `GOOS` or `GOARCH` in your environment changes nothing. Never `strip` the darwin binary: that breaks its signature. `make release` overwrites `bin/admiral` with the build for the machine you run it on (darwin/arm64 on a Mac, linux with its own architecture on Linux), untagged, so run `make build` before the Go e2e or the `-tags packaging` suite.
   - `make release GOOS=windows`, as a make argument, builds the Windows zips (each with `admiral.exe` and `admiralw.exe`) and their `.sha256` files and copies `install.ps1` instead (`GOARCH=amd64` or `arm64` builds one). On Windows it also leaves both programs in `bin`. The Release workflow builds no Windows files.
   - `packaging/make-tarball.sh` packs each tarball with `--no-xattrs`, so one built on a Mac carries none of the Apple attributes GNU tar warns about. `TestPackagingTarballCarriesNoExtendedAttributes` plants one and checks.
3. Create the GitHub release for the tag `v<x.y.z>` and upload everything in `dist/`: the three tarballs, their `.sha256` files and `install.sh`.
4. In the tap repo, write `sh packaging/homebrew/render.sh <x.y.z> <darwin-arm64 sha256> <linux-amd64 sha256> <linux-arm64 sha256>` to `Formula/admiral.rb`, then run `brew style`, `brew trust --formula jbuffin/admiral/admiral` and `brew audit --strict --online jbuffin/admiral/admiral`. Homebrew 7.0.11 and later refuse to audit a formula from a tap you haven't trusted. The formula has no `version` line because Homebrew reads it from the `url`; if the audit disagrees, the audit decides.
