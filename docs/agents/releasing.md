# Releasing

## Cutting a release

Tag `v<x.y.z>`; the version is `<x.y.z>`. `make release` drops the leading `v` once, so the tarball name, `admiral --version`, `install.sh`'s URL and the formula's `url` all use `<x.y.z>`.

Run the **Release** workflow on `main` (Actions → Release → Run workflow, or `gh workflow run release.yml -f bump=patch`). It refuses any other branch, and only one release runs at a time.

- `bump` is `patch`, `minor` or `major`. The workflow raises the highest `v<x.y.z>` tag (with none, the first release is `0.1.0`). `version` takes an exact `x.y.z` instead and must not be tagged yet. `packaging/next-version.sh` does this; run it locally to see what a bump would give.
- The first job, `signing-ready`, fails in seconds when the run isn't on `main` or a signing secret is missing, and names each one. See [Signing setup](#signing-setup).
- It then runs `macos.yml` (build, `go vet`, the Go unit tests and `make e2e-critical`, which adds the packaging checks: the `packaging` build tag on `e2e/release_test.go`, `install_script_test.go`, `formula_test.go`, `service_test.go`, `sign_macos_test.go` and `next_version_test.go`, and `windows_release_test.go` for the Windows zips) and `linux.yml` (every unit test and `make e2e-go`, the same packaging checks, on `ubuntu-24.04` with tmux). Both also run on every pull request and push to main; `make e2e` leaves the packaging checks out. To run them by hand: `go test -count=1 -tags packaging -run 'Packaging|Service' ./e2e/`. Any failure in either stops the release before anything is built.
- `linux.yml` also runs the `linux-package` job: `packaging/smoke-linux.sh` on amd64 tarballs built as version `0.0.0`, which installs them both ways and drives the real systemd service.
- Of those two, a pull request runs `macos.yml` only when a label is added to it, not on each push: see "The merge gate" in [`AGENTS.md`](../../AGENTS.md#the-merge-gate).
- The `build` job then runs `make release`, which builds the darwin/arm64, linux/amd64 and linux/arm64 tarballs, and uploads them, their `.sha256` files and `install.sh` as the `dist-unsigned` artifact.
- The `sign-macos` job, on a fresh Mac runner, imports the certificate into a temporary keychain, signs and notarizes the darwin tarball with `packaging/sign-macos.sh`, and deletes the keychain and key file. It warns when the certificate expires within 30 days, and uploads `dist/` as the `dist-signed` artifact.
- The `package` job, with no environment or secrets, checks each tarball against its `.sha256`, renders the formula with `packaging/homebrew/render.sh`, checks it with `brew style` and an offline `brew audit --strict`, checks that the macOS binary's `admiral --version` says the version being released, and uploads `dist/` (the tarballs, their `.sha256` files, `install.sh` and the rendered `admiral.rb`) as the `dist` artifact.
- The `smoke-linux` job runs `packaging/smoke-linux.sh` on the `dist` tarballs cross-built on the Mac, amd64 on `ubuntu-24.04` and arm64 on `ubuntu-24.04-arm`. For each it checks the checksum and `admiral --version`, installs with `install.sh` (`ADMIRAL_RELEASES_URL` points at a releases list naming the built file) and with `brew install` from the rendered formula, then drives the systemd service through install, stop, start, restart, a crash and uninstall. A failure in `build`, `sign-macos`, `package` or either smoke job tags and publishes nothing, so a release carries all three tarballs or none.
- The `release` job checks the darwin binary with `packaging/verify-macos.sh`, then tags the commit, creates the GitHub release with generated notes, the three tarballs, their `.sha256` files and `install.sh`, and commits the formula to `Formula/admiral.rb` in the tap `jbuffin/homebrew-admiral`. It runs `brew audit --strict --online` before pushing to the tap's `main`.
- Last, it installs the release with `brew install jbuffin/admiral/admiral` and `brew test admiral` on the Mac, and again with the published `install.sh`, and checks that both print the version and that both binaries pass `verify-macos.sh`.
- `dry_run` runs everything through both smoke jobs and skips the `release` job, so it builds, signs, notarizes, audits and smokes but tags, publishes and pushes nothing. It needs the signing secrets too.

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
   - `make release GOOS=windows`, as a make argument, builds the Windows zips (each with `admiral.exe` and `admiralw.exe`) and their `.sha256` files and copies `install.ps1` instead (`GOARCH=amd64` or `arm64` builds one). On Windows it also leaves both programs in `bin`. The Release workflow builds no Windows files; see [Windows releases](#windows-releases).
   - `packaging/make-tarball.sh` packs each tarball with `--no-xattrs`, so one built on a Mac carries none of the Apple attributes GNU tar warns about. `TestPackagingTarballCarriesNoExtendedAttributes` plants one and checks.
3. On a Mac with the certificate in your keychain and the API key file ([Signing setup](#signing-setup)), sign and notarize the darwin tarball before you upload anything or take its sha256:

   Find the identity's SHA-1 and the team id, which follows the name in parentheses:

   ```sh
   security find-identity -v -p codesigning
   ```

   Then sign, with the key id and issuer id from App Store Connect:

   ```sh
   SIGN_IDENTITY=<SHA-1> APPLE_TEAM_ID=<team id> NOTARY_KEY_FILE=<path to the .p8> \
     NOTARY_KEY_ID=<key id> NOTARY_ISSUER_ID=<issuer id> \
     sh packaging/sign-macos.sh dist/admiral-<x.y.z>-darwin-arm64.tar.gz
   ```

4. Create the GitHub release for the tag `v<x.y.z>` and upload everything in `dist/`: the three tarballs, their `.sha256` files and `install.sh`.
5. In the tap repo, write `sh packaging/homebrew/render.sh <x.y.z> <darwin-arm64 sha256> <linux-amd64 sha256> <linux-arm64 sha256>` to `Formula/admiral.rb`, then run `brew style`, `brew trust --formula jbuffin/admiral/admiral` and `brew audit --strict --online jbuffin/admiral/admiral`. Homebrew 7.0.11 and later refuse to audit a formula from a tap you haven't trusted. The formula has no `version` line because Homebrew reads it from the `url`; if the audit disagrees, the audit decides.

## Signing setup

The Mac binary is signed with a Developer ID Application certificate and notarized with an App Store Connect API key ([ADR 0086](../adr/0086-the-mac-release-is-signed-with-a-developer-id-and-notarized.md)). Both need a paid Apple Developer Program membership. Do these once, in this order.

1. **Create the environment first.** In the repository's **Settings > Environments**, choose **New environment** and name it `macos-signing`. Under **Deployment branches and tags** choose **Selected branches and tags** and add only `main`. Set this before any secret: it is what keeps a workflow edited on another branch from reading them, and a run that names a missing environment creates it with no restriction.
2. **Certificate request.** In **Keychain Access**, choose **Keychain Access > Certificate Assistant > Request a Certificate From a Certificate Authority**. Enter your email and a name, choose **Saved to disk**, and save the request.
3. **Certificate.** Only the Account Holder can create it. At [Certificates](https://developer.apple.com/account/resources/certificates/list) click **+**, choose **Developer ID Application**, choose the **G2 Sub-CA**, upload the request and download the `.cer`. Double-click it to add it to your login keychain.
4. **Export and set the certificate.** In **Keychain Access > My Certificates**, right-click the **Developer ID Application** certificate, choose **Export**, pick **.p12** and give it a strong password that your password manager holds. Then set the certificate:

   ```sh
   base64 -i <path to the .p12> | gh secret set MACOS_CERTIFICATE_P12 --env macos-signing -R jbuffin/admiral
   ```

   Set its password, pasting it at the prompt:

   ```sh
   gh secret set MACOS_CERTIFICATE_PASSWORD --env macos-signing -R jbuffin/admiral
   ```

5. **API key.** In App Store Connect, **Users and Access > Integrations > App Store Connect API > Team Keys**, click **+**, give it the **Developer** role and generate it. Download the `.p8`: Apple offers it once. Then set the key:

   ```sh
   gh secret set APPLE_NOTARY_KEY --env macos-signing -R jbuffin/admiral < <path to the .p8>
   ```

   Set the key's Key ID, pasting it at the prompt:

   ```sh
   gh secret set APPLE_NOTARY_KEY_ID --env macos-signing -R jbuffin/admiral
   ```

   Set the Issuer ID shown above the list of keys, pasting it at the prompt:

   ```sh
   gh secret set APPLE_NOTARY_ISSUER_ID --env macos-signing -R jbuffin/admiral
   ```

   Don't set any of the five as a repository secret, which every branch's workflows can read.
6. **Back up.** Keep the `.p12` (it holds the certificate's private key, which Apple can't give you again), its password and the `.p8` in your password manager or on encrypted offline storage.
7. **Clean up.** Delete the other copies of the `.p12`, the `.p8` and the certificate request from Downloads and anywhere else.
8. Check it with a dry run: `gh workflow run release.yml -f dry_run=true`.

### Renewing the certificate

Developer ID certificates of the G2 authority last a year. What was signed before the expiry keeps running, but a new release needs a new certificate, and `sign-macos` warns in the last 30 days. Repeat steps 2 to 4, 6 and 7, and export only the new certificate, picked by its expiry date: `sign-macos` refuses a `.p12` that holds two valid identities. Don't revoke the old one.

### Replacing or revoking a credential

- **API key lost or leaked:** revoke it in App Store Connect (**Team Keys**), then repeat steps 5 to 7. Revoking it affects nothing already notarized.
- **Certificate's private key lost:** create a new certificate (steps 2 to 4, 6 and 7). Don't revoke: the released builds stay fine.
- **Certificate's private key leaked:** ask Apple to revoke it ([Developer ID](https://developer.apple.com/support/developer-id/)). **Revoking stops everything it signed from being installed or launched**, including releases people already downloaded, so revoke only for a leak, and publish a release signed with the new certificate.

## Windows releases

`make release` builds the Windows zips, and **Windows release** (`windows-release.yml`) publishes them for a tag that already has its release, after the hand checks below. It runs on `main` only and never creates a tag or a release. It refuses a tag without the Windows port: every tag up to `v2.14.0`, so the first Windows release needs a new one.

1. Dry run: `gh workflow run windows-release.yml -f tag=v<x.y.z>`. On `windows-2025` it builds the tag's code, checks the checksums, both zips' machine types and `admiral --version` of the amd64 program, installs that zip with `install.ps1`, and keeps the files for 30 days. The runner can't run the arm64 program, so only the hand checks do.
2. Download those files with `gh run download <run id> -n windows-v<x.y.z> -D <folder>` and run [the hand checks](#hand-checks) with them.
3. Publish: `gh workflow run windows-release.yml -f tag=v<x.y.z> -f dry_run=false -f dry_run_id=<run id>`. It builds nothing. It takes the files of that run, refuses them unless the run was this workflow's successful dry run on `main` of the commit the tag names now, and attaches the two zips, their `.sha256` files and `install.ps1` to the release. It never replaces an attached file, and running it again finishes a half-done upload. A failed upload can leave a half-uploaded file behind: the run refuses it and prints the `gh release delete-asset` command to run first. Use only a first attempt of a dry run; after a re-run, make a new one.
4. WinGet. Once `jbuffin.Admiral` is in [winget-pkgs](https://github.com/microsoft/winget-pkgs) and the `WINGET_FORK_USER` variable is set, the same run opens the version's pull request with `winget-releaser`. Otherwise the run's summary says so, and you submit [by hand](#submitting-to-winget-by-hand). With the variable set and no token, the `winget` job fails and says so; the release keeps its files.

**Read the winget-pkgs pull request before you trust it.** Its installer manifest must still hold `NestedInstallerFiles` with `admiral\admiral.exe`, `Dependencies` with `Git.Git` and both architectures. `winget-releaser` installs the newest released Komac, and Komac 2.17.2 may drop the nested file of a zip that holds two programs; nobody has tried it on these zips. If the pull request is wrong, close it and submit by hand.

### Before the first Windows publish

Each step is the maintainer's: it needs their GitHub account, or changes the repository's settings. None is needed before the first WinGet submission is merged, and publishing without them still attaches the files.

1. **Maintainer:** pick the GitHub account that will open winget-pkgs pull requests. An account that holds nothing but the fork is safest, because the token below can write to every public repository of its account.
2. **Maintainer:** signed in as that account, fork `microsoft/winget-pkgs`.
3. **Maintainer:** name that account, also when it is `jbuffin`: `gh variable set WINGET_FORK_USER -R jbuffin/admiral --body <account>`. This is what tells the run to open a pull request.
4. **Maintainer:** as that account, create a classic personal access token with the `public_repo` scope and an expiry date. Add `workflow` too, unless you sync the fork by hand before each release.
5. **Maintainer:** in the repository's **Settings > Environments**, create the environment `winget`. Under **Deployment branches and tags** choose **Selected branches and tags** and allow only `main`.
6. **Maintainer:** `gh secret set WINGET_TOKEN --env winget -R jbuffin/admiral`, and paste the token at the prompt. Don't also set it as a repository secret, which every branch's workflows can read.

The token reaches only the `winget` job, which has a read-only repository token and no Actions cache. Its action still downloads an unpinned `cargo-binstall` and the newest Komac and runs them beside the token. A bad release of either could use the token on every public repository of its account. The job's `cache-mode: none` keeps it from leaving files in a cache that a later release build would restore. To do without a stored token, skip these steps and submit every version by hand.

### Submitting to WinGet by hand

This is how the first version is submitted, and the fallback afterwards. The manifests name the release's public URLs, so publish the files first.

1. Render the three manifests (in Git Bash on Windows):

   ```sh
   gh release download v<x.y.z> -R jbuffin/admiral -p '*-windows-*.zip.sha256' -D sums
   sh packaging/winget/render.sh <x.y.z> sums manifests
   ```

2. On Windows, check them: `winget validate --manifest manifests`.
3. To install from them before they are public, first allow it: `winget settings --enable LocalManifestFiles` from an elevated prompt (the maintainer's own change to the PC), then `winget install --manifest manifests` from a normal one. When done, `winget settings --disable LocalManifestFiles`, again from an elevated prompt.
4. `wingetcreate submit manifests` (`winget install wingetcreate`) signs you in to GitHub and opens the pull request from your fork.

A local-manifest install lands in another package folder than one from the public source. Run `admiral service uninstall` and `winget uninstall --manifest manifests` before you install the public package.

To try manifests before the files are public, give `render.sh` a fourth argument, the base URL of a server holding the zips, such as `http://localhost:8000`. Whether WinGet downloads from such a URL is untried; if it refuses, run step 3 after publishing the files.

Install from a normal prompt and without `--scope machine`: Admiral is meant for one user, and the manifest can't say so for a portable program.

`winget` adds an `admiral` command through a symlink. Where Windows won't let it make one, it puts the package's folder on `PATH` instead, and then `admiralw` is a command there too.

### Hand checks

Before every Windows publish, on an arm64 PC or VM and an x64 PC. File each failure as its own issue.

- [ ] Install by WinGet (from the rendered manifests) and by `install.ps1` (`ADMIRAL_ZIP` set to the dry run's zip).
- [ ] `admiral service install`, then a crash: end `admiral.exe` and it comes back.
- [ ] Launch a ship in each harness from the browser and work it: type, paste with Ctrl+V, click, scroll, resize.
- [ ] An unattended Codex ship rings.
- [ ] Upgrade with ships running: they keep running and can be boarded.
- [ ] No console window flashes under the logon task.
- [ ] Pair the x64 PC with a Mac, launch from the Mac onto the PC, and board from both sides.
- [ ] `admiral` from an admin terminal refuses with "Admiral runs as you, not as administrator", and `admiral service start` from it starts an unelevated server.
