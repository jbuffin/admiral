# How each harness logs in on a headless remote box

This is read-only research for the "ships run on remote compute" map. It checks the logins that [the Codespaces findings](https://github.com/jbuffin/admiral/blob/research/cloud-ships-scouts/docs/research/cloud-ships-codespaces.md) (section 3a) took from memory against each vendor's own docs, read on 2026-12-16. Facts about Admiral cite files in this repository. This is not legal advice: where terms are quoted, the reading of them is mine.

## Verdict

All four logins work on a Linux box with no person at its screen, and each has one documented token path for it:

| Tool | Headless login | What the vendor says about unattended use |
|---|---|---|
| Claude Code | `claude setup-token` (one-year token) in `CLAUDE_CODE_OAUTH_TOKEN`, or `ANTHROPIC_API_KEY` | The docs offer `setup-token` "for CI pipelines, scripts, or other environments where interactive browser login isn't available", and say it needs a Pro, Max, Ultra, Team or Enterprise plan. The consumer terms forbid automated access "except … where we otherwise explicitly permit it". |
| Copilot CLI | `COPILOT_GITHUB_TOKEN` holding a fine-grained PAT with **Copilot Requests**; device-code `/login` otherwise | Env tokens are "recommended for CI/CD pipelines, containers, and non-interactive environments". |
| Codex | `OPENAI_API_KEY` via `codex login --with-api-key` (recommended for automation); a ChatGPT login by device code, SSH-forwarded callback, or a copied `auth.json` | Copying `auth.json` is documented. One `auth.json` must not be shared across machines. |
| gh and git | A fine-grained PAT in `GH_TOKEN`: Contents write and Pull requests write on the chosen repos (Workflows write too if a ship may touch `.github/workflows`) | `GH_TOKEN` "takes precedence over previously stored credentials". |

**Admiral does not refuse `setup-token` as a login.** `hookargs.go` refuses the bare word `setup-token` as a `--arg`, because Claude would run that subcommand in place of the session. A `CLAUDE_CODE_OAUTH_TOKEN` already in Admiral's or the fleet's environment rides into every unrestricted ship today. Nothing in `internal/` sets, stores or reads it. What would change is where the token lives, and that touches Anthropic's rule on third-party tools storing Claude credentials (below).

**Codex hook trust comes back on every new box**, because it lives in `config.toml` under each `CODEX_HOME`, keyed to the hook's hash. Codex documents two ways around it: `--dangerously-bypass-hook-trust` per invocation (which Admiral refuses today) and managed hooks from `requirements.toml`, which are "trusted by policy".

## 1. Claude Code

Source: [Authentication](https://code.claude.com/docs/en/authentication), [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance), [Consumer Terms](https://www.anthropic.com/legal/consumer-terms) (effective Oct 8, 2025).

- **`claude setup-token`** "opens the same browser authorization flow as `/login`, and the token prints to the terminal". It is a **one-year OAuth token**, saved nowhere; you set it as `CLAUDE_CODE_OAUTH_TOKEN`. It "authenticates with your Claude subscription and requires a Pro, Max, Ultra, Team, or Enterprise plan".
  - It **cannot** establish Remote Control sessions or fetch claude.ai connectors. Locally configured MCP servers still work.
  - `--bare` does not read it. Admiral already refuses `--bare` (`hookargs.go`), so this does not bite.
  - The browser step happens once, on any machine with a browser. The token is then copied to the box.
- **Precedence** (highest first): cloud-provider flags, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY`, `apiKeyHelper`, `CLAUDE_CODE_OAUTH_TOKEN`, Anthropic profiles, then the `/login` subscription login. A stray `ANTHROPIC_API_KEY` on the box silently wins over the subscription token, and bills the API. In interactive mode Claude asks once whether to use the key; in `-p` mode it always does.
- **`ANTHROPIC_API_KEY`** is a Console key billed at API rates under the Commercial Terms.
- **Linux storage.** A `/login` on Linux writes `~/.claude/.credentials.json` (mode 0600), or under `CLAUDE_CONFIG_DIR` when that is set. So on Linux, a per-fleet `CLAUDE_CONFIG_DIR` can also just hold a normal `/login` done once over SSH (the login prints a URL and accepts a pasted code). That login expires and must be renewed; `claude auth status --text` shows when.
- **Login expiry matters for unattended runs.** The docs warn that "a background session … stops making progress if you have no other saved credential" once the login ends. `setup-token` sidesteps the refresh dance for a year.

### What the terms allow

- The Consumer Terms (Free, Pro, Max, Ultra) bar access "through automated or non-human means, whether through a bot, script, or otherwise", "except when you are accessing our Services via an Anthropic API Key or where we otherwise explicitly permit it". They also bar sharing "Account login information … or Account credentials with anyone else".
- Anthropic's own Claude Code docs present `setup-token` for "CI pipelines, scripts, or other environments where interactive browser login isn't available", and name Pro and Max among the plans it works with. I read that as the "explicitly permit" carve-out for the engineer's own Claude Code on the engineer's own machines. I found no sentence that says so in those words.
- The Legal page adds two limits:
  - "Advertised usage limits for Pro, Max, and Ultra plans assume ordinary, individual usage of Claude Code and the Agent SDK." A box running ships around the clock is one person's usage, but heavy.
  - "Anthropic does not permit third-party developers to offer Claude.ai login into their own applications, or to route requests through Free, Pro, Max, or Ultra plan credentials on behalf of their users. Moreover, developers may not collect, store, or intermediate Claude.ai credentials or session tokens — sign-in to a Claude account must complete through Anthropic's own flow." It does not prevent "an end user from signing in to the unmodified Claude Code binary with their own Claude subscription".

**What this means for Admiral.** The engineer running `claude setup-token` and putting the token in the box's environment (shell profile, systemd unit, Codespaces secret) is the engineer signing in with their own subscription through Anthropic's flow. **Admiral taking that token into its own secret store and injecting it into ships** is closer to a third-party app that will "store … Claude.ai credentials". Admiral is open source and used by others, so that is the line to stay behind until Anthropic says otherwise. The safe shape is to read a token the box's environment already provides, and never to prompt for, save or sync one.

### What Admiral does today

- `internal/launcher/hookargs.go` lists `setup-token` among Claude's subcommands, refused as a bare `--arg` because it "would run that subcommand in place of the session, with none of Admiral's hooks". That is the only mention of it in `internal/`. It is not a login refusal.
- A ship's env is the tmux server's environment plus the fleet's `env` (`internal/config/parse.go` `Env`), with only Admiral's own names set or unset (`ownedEnv`, `internal/launcher/launcher.go`). So `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` set for Admiral passes through to ships. A **restricted** ship drops only the GitHub tokens, git config, askpass and the SSH agent (`ScrubRestrictedEnv`, `internal/launcher/restricted.go`), so it also keeps a Claude or OpenAI key.
- The fleet chat builds its env from `shipEnv` and drops `ADMIRAL_*` names and a fixed list (`internal/launcher/chat.go`); it does not name these keys either.
- `admiral setup`'s login hint assumes a Keychain `/login` (`internal/cli/setup_probe.go` `loginHint`). On a token-only box the probe would pass (the token works), so no change is needed there, but the hint's text is macOS-shaped.

## 2. Copilot CLI

Source: [Authenticate Copilot CLI](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli).

- **Env tokens**, "in order of precedence": `COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN`. Then the saved OAuth login, then the `gh` CLI's login. "An environment variable silently overrides a stored OAuth token."
- **Token type.** A fine-grained PAT "owned by your personal account (not an organization) with the **Copilot Requests** account permission". Classic PATs (`ghp_`) are "Not supported by Copilot CLI."
- **The Codespaces gotcha, corrected.** The docs carve out an exception: a stored `/login` takes precedence when `GITHUB_TOKEN` has a `ghu_` or `ghs_` prefix and neither `COPILOT_GITHUB_TOKEN` nor `GH_TOKEN` is set. So a codespace's own `GITHUB_TOKEN` no longer blocks a stored login. It still wins over nothing, though, and a `GH_TOKEN` set for `gh` (say a repo-only PAT) is picked up ahead of everything but `COPILOT_GITHUB_TOKEN`. **Set `COPILOT_GITHUB_TOKEN` explicitly** on any box that also sets `GH_TOKEN`.
- **Device code** is the default login flow in "known remote or headless environments (including SSH, GitHub Codespaces, dev containers, and CI)". Force it with `--device-code`.
- **Linux storage.** The saved login goes to Secret Service (GNOME Keyring, KWallet). With no keychain, "the CLI prompts you to store the token in a plaintext configuration file", by default `~/.copilot/config.json`. On a server with no Secret Service, that prompt is a stop a ship would hit, so the env token is the dependable path.
- **One token for both.** Copilot Requests is an account permission and Contents/Pull requests are repository permissions, so one user-owned fine-grained PAT can carry all three and serve as both `COPILOT_GITHUB_TOKEN` and `GH_TOKEN`. Whether to merge them is a blast-radius choice.

**Admiral today.** Admiral's Copilot probe runs with an empty `COPILOT_HOME` because "the login is in the Keychain" (`internal/probes/copilot_probes.go`). With `COPILOT_GITHUB_TOKEN` in the env the probe should pass the same way, since the env token comes first. A restricted ship drops `GH_TOKEN` and `GITHUB_TOKEN` but not `COPILOT_GITHUB_TOKEN`, so the scrub list needs a look if Copilot gets the env path.

## 3. Codex

Source: [Codex auth](https://learn.chatgpt.com/docs/auth) (developers.openai.com/codex/auth now redirects there), [Maintain Codex account auth in CI/CD](https://learn.chatgpt.com/docs/auth/ci-cd-auth.md), [Codex hooks](https://learn.chatgpt.com/docs/hooks).

- **API key.** `printenv OPENAI_API_KEY | codex login --with-api-key`. Billed at API rates, not plan credits, and "some features are limited". "API keys are still the recommended default for automation." I found no `CODEX_API_KEY` on these pages.
- **ChatGPT login, headless.** Three documented ways:
  1. **Device code** (`codex login --device-auth`), still labeled beta, and it must first be enabled in ChatGPT security settings (or by a workspace admin).
  2. **SSH-forwarded callback:** `ssh -L 1455:localhost:1455 user@remote`, then `codex login` on the remote.
  3. **Copy the cache:** `codex login` on a machine with a browser, then copy `~/.codex/auth.json` to the box. "Treat `~/.codex/auth.json` like a password."
- **Credential store.** `cli_auth_credentials_store` is `file` (`auth.json` under `CODEX_HOME`), `keyring`, `auto` (keyring if available, else file) or `ephemeral`. On a headless Linux box `auto` falls back to the file.
- **Refresh, and the one-copy rule.** "Codex refreshes tokens automatically during use before they expire". The CI/CD guide refreshes when `last_refresh` is older than about 8 days, says to "seed `auth.json` only if it is missing", and says "Do not share the same file across concurrent jobs or multiple machines." It limits that pattern to "trusted private infrastructure". Community reports say the refresh token is single-use, so two boxes running from one copied `auth.json` will log each other out. I could not confirm single-use from an OpenAI page; the "don't share" rule is official either way.
- **Enterprise access tokens.** `printenv CODEX_ACCESS_TOKEN | codex login --with-access-token`, granted by Enterprise admins, "intended for trusted scripts, schedulers, and private CI runners". Not available on a personal plan.

### Hook trust on a new box

- "Before a non-managed hook can run, Codex requires you to review and trust the exact hook definition", and "Codex records trust against the hook's current hash". The page does not say where. Admiral's own code shows it: `codexHooksTrusted` (`internal/chat/service.go`) looks for the `:session_start:` trust entry in the home's `config.toml`. ADR 0007 records that trust is "once per fleet" in that fleet's `CODEX_HOME`.
- So **yes, it comes back on every new box** (and every new fleet), and the first Codex ship there stops at Codex's "Hooks need review" dialog until the engineer trusts it in the terminal. Admiral already surfaces this as a needs-you (`CodexTrustHooks`, `CodexUntrusted` in `internal/chat/service.go`; the `not_started` rule in ADR 0007).
- Codex documents two ways around it:
  - **`--dangerously-bypass-hook-trust`**, "for one-off automation that already vets hook sources outside Codex", per invocation. Admiral refuses this flag today (`internal/launcher/chat_codex_test.go` checks it is banned) and ADR 0007 says Admiral "never bypasses trust".
  - **Managed hooks** "from system, MDM, cloud, or `requirements.toml` sources are marked as managed, trusted by policy". A box Admiral provisions could install Admiral's hooks as managed hooks. That trusts them without a dialog and without a bypass flag. I did not check where `requirements.toml` lives on Linux or whether it can be per-`CODEX_HOME`.
- Copying a trusted `config.toml` along with `auth.json` would probably carry the trust, since it is keyed to the hook's hash and Admiral keeps the hook command identical across launches. That holds only if the hook command (which includes the `admiral` binary path) is byte-identical on the new box. Unverified.

## 4. gh and git: the smallest token that pushes and opens a PR

Source: [Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens), [Permissions required for fine-grained PATs](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens), [gh environment](https://cli.github.com/manual/gh_help_environment).

- A **fine-grained PAT** limited to the chosen repos ("Under **Repository access**, select which repositories you want the token to access"), owned by the engineer's account, with:
  - **Pull requests: write**: `POST /repos/{owner}/{repo}/pulls` needs it, with no other permission.
  - **Contents: write**: for `git push`. The PAT is used "instead of your password when performing Git operations over HTTPS". The permissions page lists Contents write for the git-data endpoints but does not name `git push`; that a push needs Contents write is standard but not stated there.
  - **Metadata: read**. GitHub's UI adds it to every fine-grained token as far as I know; the docs I read list it but do not say it is mandatory.
  - **Workflows: write** only if a ship may change `.github/workflows/*` ("Includes permission to edit workflow files for Actions"). That a push touching workflows is refused without it is from memory, not these pages. Admiral's own repo has ships that touch workflows, so this fleet needs it.
  - Lifetime: 1–366 days or none (an org can cap it). A fine-grained token also always has read access to all public repos.
- Put it in **`GH_TOKEN`**: it "takes precedence over previously stored credentials", and `gh auth setup-git` (listed in the manual, not described on that page) is the usual way to make git use gh's credential for HTTPS pushes. `GH_PROMPT_DISABLED` stops gh prompting.
- Inside a codespace, the codespace's own `GITHUB_TOKEN` already pushes and opens PRs on its source repo (from the Codespaces findings), so no PAT is needed there for that one repo.
- **Admiral today** injects no GitHub token. Ships use whatever `gh` and git the environment has, and restricted ships drop all of it (`githubTokenVars`, `internal/launcher/restricted.go`).

## What would change in Admiral

None of this needs code to try by hand: set the four env tokens for the user Admiral runs as on the box, and an unrestricted ship inherits them. To make it a feature:

1. **Read, never store, Claude's token.** Document "set `CLAUDE_CODE_OAUTH_TOKEN` in the box's environment"; don't add it to Admiral's secret store or setup flow (Anthropic's Legal page, above). The setup probe's login hint needs a non-Keychain wording on Linux.
2. **Scrub decisions for restricted ships.** Today they keep `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY`, `COPILOT_GITHUB_TOKEN` and `OPENAI_API_KEY`. They need the harness's own login to run at all, so this is likely right, but it should be a decision, not an accident.
3. **Copilot:** set `COPILOT_GITHUB_TOKEN` whenever `GH_TOKEN` is set, so Copilot never picks up a repo-only PAT.
4. **Codex:** one `auth.json` per box, logged in on that box by device code or SSH-forwarded callback, never copied between two live boxes. Or use an API key.
5. **Codex hook trust:** either the engineer trusts once per box and fleet from the terminal (works today), or Admiral installs its hooks as managed hooks via `requirements.toml`. That is a change to ADR 0007's "never writes trust" stance, though it writes policy, not a trust hash.

## Open questions

- Does Anthropic count a third-party tool reading `CLAUDE_CODE_OAUTH_TOKEN` from the environment (not storing it) as "intermediating" credentials? The Legal page does not say. Contact sales is the documented route.
- Is the ChatGPT refresh token really single-use? Only community sources say so.
- Where does Codex read `requirements.toml` on Linux, and can managed hooks be scoped to one `CODEX_HOME`?
- Does a copied `config.toml` carry Codex hook trust when the `admiral` path differs between boxes?
- Is device-code login for Codex enabled for the engineer's ChatGPT account? It is off until turned on in security settings.
