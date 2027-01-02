# `config.json` reference

`config.json` holds Admiral's fleets, order sources and machine-wide settings. This page lists every key Admiral reads from it.

- [Example](#example)
- [The file](#the-file)
- [Top-level keys](#top-level-keys)
- [`fleets`](#fleets)
- [`sources`](#sources)
- [`resources`](#resources)
- [`remote`](#remote)
- [Retired keys](#retired-keys)

## Example

One fleet that launches Claude Code, with a GitHub order source:

```json
{
  "version": 1,
  "default_fleet": "acme",
  "max_ships": 3,
  "fleets": {
    "acme": {
      "name": "Acme",
      "search_roots": ["~/code/acme"],
      "owners": ["acme"],
      "claude": {}
    }
  },
  "sources": {
    "github": {
      "plugin": "github",
      "fleet": "acme",
      "settings": {
        "views": [
          { "id": "for-you", "hidden": false },
          { "id": "assigned-to-me", "hidden": false },
          { "id": "review-requested", "hidden": false },
          { "id": "my-prs", "hidden": false }
        ]
      }
    }
  }
}
```

## The file

The file is `$ADMIRAL_HOME/config.json`. `ADMIRAL_HOME` is `~/.admiral` unless you set it.

Admiral writes the file when you change a setting in the app, run `admiral setup` or `admiral fleet`, or use a few other controls. It keeps your key order, writes 2-space indented JSON, creates the file readable only by you and keeps the mode of an existing file. A symlinked `config.json` stays a symlink.

You can also edit it by hand. A running Admiral watches the file and applies your edit without a restart.

The file must be a single JSON object with no comments and no duplicate keys. If it is invalid, Admiral keeps the last good settings, shows the error in the app and refuses to write the file until you fix it. If the file is invalid when Admiral starts, it runs on default settings and listens on `127.0.0.1` only. `admiral config edit` opens the file and saves it only if it loads, and `admiral config validate` checks it.

Admiral ignores an unknown top-level key and leaves it in the file. Unknown keys inside a source's `settings` don't make the file invalid, and the GitHub source ignores them, so a typo there silently leaves the default. The retired limits are [ignored too](#retired-keys). An unknown key anywhere else makes the file invalid.

Secrets: `env` values and source `settings` are stored in the file as plain text. The app is never sent `env` or `args`. It gets a masked source setting back as `__admiral_unchanged__`, and saving that text keeps the stored value. A plugin setting that its schema declares as a plain string is sent to the app as it is, even if it holds a secret. The [plugin guide](plugins.md) says which settings are masked.

## Top-level keys

In the tables below, "file only" means no screen or command sets the key.

| Key | Type, default | What it does | Set in |
| --- | --- | --- | --- |
| `version` | integer, required | Must be `1`. A higher number is from a newer Admiral and is rejected. | Admiral |
| `default_fleet` | fleet key; the first fleet | The fleet Admiral uses when a choice has no other. An unknown key falls back to the first fleet. | Preferences, Fleet page; `admiral fleet`; `admiral setup` |
| `home_station` | station id; unset | A copy of the home station, which your joined [stations](../GLOSSARY.md) share. Admiral overwrites a hand edit with the shared value. | Preferences, Stations page, **Home station**; `admiral stations home` |
| `max_ships` | positive integer; `3` | How many ships, counting every ship underway or needing you, before autopilot stops launching. Your own launches are never refused. | Preferences, Ships page, **Autopilot ships at once** |
| `campaign_max_ships` | 1 to 100; `3` | How many of one campaign's ships run at once, unless the campaign sets its own number. | Preferences, Ships page, **Ships per campaign** |
| `update_check` | `true` or `false`; `true` | Whether Admiral checks for a newer Admiral and a newer Commodore. | file only |
| `fleets` | object; empty | Your [fleets](#fleets). The order in the file is their order in the app. | see below |
| `sources` | object; empty | Your [order sources](#sources). | see below |
| `resources` | object; empty | Limited things ships take turns with. See [`resources`](#resources). | file only |
| `remote` | object; off | Access from your tailnet. See [`remote`](#remote). | see below |

## `fleets`

Each key is a fleet's key: letters, digits, `-` and `_`. Don't use two keys that differ only in case: the later fleet's AdmiralBot chat is turned off.

```json
"fleets": {
  "acme": { "name": "Acme", "search_roots": ["~/code/acme"], "claude": {} }
}
```

### Fleet keys

Each row is under `fleets.<key>`. A path must be absolute or start with `~/`.

| Key | Type, default | What it does | Set in |
| --- | --- | --- | --- |
| `name` | non-empty string, required | The fleet's name. | `admiral setup`, `admiral fleet` |
| `color` | `#RRGGBB`; next default color | The fleet's color. Fleets without one take blue, orange, violet, teal and rose in turn. | Preferences, Fleet page |
| `search_roots` | list of paths; empty | Folders Admiral searches for the fleet's repos. A fleet with none cannot launch. | Preferences, Fleet page; `admiral fleet` |
| `clone_root` | path; first search root | Where Admiral clones a repo the fleet doesn't have yet. | Preferences, Fleet page |
| `owners` | list of strings; empty | GitHub organizations and users whose work belongs to the fleet. | Preferences, Fleet page |
| `wake_reviewers` | list of GitHub logins; empty | Reviewers whose feedback can wake a moored ship, added to those who always can: you, people whose review was requested by name (not through a team), and bots that leave a review or a review-thread comment. A `[bot]` suffix is allowed. | Preferences, Fleet page |
| `env` | object of strings; empty | Environment for the fleet's order sources and `gh` calls. It does not reach ships: use a dock's `env` for that. A leading `~/` is expanded. | file only |
| `notify` | `true` or `false`; `true` | Whether this fleet's ships send notifications and alerts. | Preferences, Fleet page |
| `merge_methods` | object of `"owner/repo"` to `merge`, `squash` or `rebase`; empty | The merge method for a repo. A repo without an entry uses its GitHub default. | the **Merge method** picker where you merge a PR |
| `drafting.skill` | string; no skill | The skill used to draft a campaign's plan. | the new-campaign flow |
| `crew_sharing.enabled` | `true` or `false`; `false` | Turns on publishing for [crew sharing](crew-sharing.md). Import and updates work without it. | Preferences, Fleet page |
| `crew_sharing.share_repo` | `owner/name` or empty; empty | The repo the fleet publishes crew members and missions to. | Preferences, Fleet page |
| `crew_sharing.sources` | list of `owner/name`; empty | The share repos the fleet imports from. | the Crew and Missions import screens |
| `claude`, `copilot`, `codex` | object; no dock | The fleet's [docks](#docks). | `admiral setup`, `admiral fleet` |
| `chat` | object | The fleet's [AdmiralBot chat](#chat). | Preferences, AdmiralBot page |
| `preset` | `work` or `home`; `work` | The starting values for [limits](#preset-and-limits). Changing it in the app drops your stored limits except quiet hours. | Preferences, Limits and quiet hours page |
| `limits` | object; the preset's values | What unattended work may do. See [preset and limits](#preset-and-limits). | Preferences, Limits and quiet hours page |

### Docks

A fleet has a dock for each of `claude`, `copilot` and `codex` that it names. `{}` is enough.

| Key | Type, default | What it does | Set in |
| --- | --- | --- | --- |
| `executable` | name or absolute path; the harness's name | The program Admiral starts. A bare name is looked up on the dock's `PATH` if it sets one, otherwise on Admiral's. A relative path is refused. Windows never runs a batch file. | `admiral fleet --executable`, `admiral setup` |
| `args` | list of strings; empty | Extra arguments for the harness. | `admiral fleet --arg` |
| `env` | object of strings; empty | Environment for the harness, on top of Admiral's own. `CLAUDE_CONFIG_DIR`, `CODEX_HOME` or `COPILOT_HOME` here gives the fleet its own harness login. | `admiral fleet --env`, `--unset-env`, `admiral setup` |

Two fleets whose docks use the same harness configuration folder get a warning. They still work.

On Windows, a Claude dock needs Git Bash. Set `CLAUDE_CODE_GIT_BASH_PATH` in the dock's `env` to choose which one.

### `chat`

Each row is under `fleets.<key>.chat`. A value Admiral doesn't accept falls back to the default with a warning in the log. An unknown key or a wrong type makes the file invalid.

| Key | Type, default | What it does |
| --- | --- | --- |
| `harness` | `claude`, `codex` or `copilot`; `claude` | The harness AdmiralBot runs on. The fleet needs that dock, and Admiral may need to have checked the harness's capabilities first. |
| `model` | model name; see below | The model for the chat. |
| `effort` | `low`, `medium`, `high` or `""`; `""` | Reasoning effort. `""` is the harness's own default, and the only value Copilot takes. |
| `context_threshold` | `100000`, `150000`, `300000` or `"never"`; `150000` | The number of context tokens at which Admiral refreshes the chat. |

The default model is `sonnet` for Claude, `gpt-6.1-sol` for Codex and `gpt-5.6-sol` for Copilot. Once a dock has listed its models, the app offers that list.

### Preset and limits

Limits bound what starts without you, such as routines reacting to events. Leave out a limit to take the preset's value: `work` is the cautious one.

| Limit, under `fleets.<key>.limits` | Allowed values | `work` | `home` |
| --- | --- | --- | --- |
| `ceilings.t1` | ceiling | `A5`, asks first | `A5` |
| `ceilings.t2` | ceiling | `A1` | `A3`, `draft_fix` |
| `ceilings.t3` | ceiling, at most `A1` | `A0` | `A1` |
| `ceilings.fleet` | ceiling | `A5` | `A5` |
| `sender_allowlist` | list of logins; with none, every sender but you is `T3`, which can only propose | empty | empty |
| `repo_allowlist` | list of `owner/name`; empty allows every repo | empty | empty |
| `rates.launches_per_hour` | 1 to 1000 | 2 | 4 |
| `rates.launches_per_sender_per_day` | 1 to 1000 | 1 | 3 |
| `rates.concurrent` | 1 to 100 | 2 | 3 |
| `quiet_hours` | list of up to 100 windows | empty | empty |
| `wall_clock_minutes` | 1 to 1440 | 60 | 60 |
| `quota_hold_percent` | 1 to 100 | 90 | 90 |
| `skip.labels`, `skip.senders`, `skip.dedupe_keys` | list of entries | empty | empty |

A list holds at most 5000 entries, each only once.

A ceiling is an object. `level` is `A0`, `A1`, `A3`, `A4` or `A5` (there is no `A2`). `restricted` is `investigate` or `draft_fix`: it is required at `A3` and not allowed at other levels. `asks_first` is `true` or `false` and only `t1` takes it. `A0` only shows a card, `A1` proposes, `A3` launches a restricted ship, `A4` a normal ship and `A5` a Commodore team. The [glossary](../GLOSSARY.md) says what the sender tiers mean.

A quiet hours window has `start` and `end` as `HH:MM`, which must differ, and `weekdays`, a list of `mon` to `sun`. Times are in the station's time zone.

A skip entry is `{ "value": "..." }`, with an optional `"routine"` to limit it to one routine. Muting from an event's card adds one.

```json
"limits": {
  "ceilings": { "t2": { "level": "A3", "restricted": "investigate" } },
  "rates": { "concurrent": 1 },
  "quiet_hours": [{ "start": "22:00", "end": "07:00", "weekdays": ["mon", "tue"] }],
  "skip": { "senders": [{ "value": "dependabot[bot]" }] }
}
```

## `sources`

Each key names one order source. It may hold letters, digits, `-` and `_`, and `campaign` is reserved.

| Key | Type, default | What it does | Set in |
| --- | --- | --- | --- |
| `plugin` | string, required | `github` for the built-in source, or an installed [plugin](plugins.md). | Preferences, Plugin sources page |
| `fleet` | fleet key, required | The fleet the source belongs to. The fleet must exist. | Preferences |
| `name` | string; the plugin's name | The name shown in the app. | Preferences |
| `settings` | object; none | The plugin's own settings. | Preferences, GitHub or Plugin sources page |
| `panel_order` | list of view ids; the plugin's order | The order of a plugin source's views. The GitHub source uses the order of its `views` list instead. | file only |
| `default_tab` | view id; For you | The tab the Orders screen opens on. | the Orders screen, **Make default** |

When Admiral itself adds a fleet, it also adds a GitHub source for it.

In a GitHub source you write by hand, list all four built-in views in `settings.views`, as the [example](#example) does, and set `"hidden": true` on the ones you don't want. Admiral treats a GitHub source without them as one from an older version: the next time it starts, it rewrites the file and keeps a copy (see [retired keys](#retired-keys)). If the source has no `views` at all, it also adds a GitHub source to every fleet without one.

### GitHub source settings

| Key, under `settings` | Type, default | What it does |
| --- | --- | --- |
| `host` | string; `github.com` | The GitHub host. |
| `account` | string; the host's active account | The `gh` user to sign in as. |
| `views` | list; the four built-in views | The tabs, in order. Include all four built-in views. A built-in view is `{ "id": "...", "hidden": false }`, with the id `for-you`, `assigned-to-me`, `review-requested` or `my-prs`, and an optional `title` that renames the tab. A view of your own is `{ "title": "...", "query": "..." }`, where `query` is a GitHub search, with an optional `id` and `hidden`. |
| `hotLabels` | list of strings; `priority: high`, `P0`, `P1`, `urgent` | Labels that mark an order hot, in any case. |
| `refreshMinutes` | integer; `5` | Minutes between searches. |

## `resources`

A resource is something ships take turns with, such as a simulator or a test device. A ship holds one unit of each resource it named until it ends. A name is 1 to 64 letters, digits, `.`, `-` or `_`. See `admiral lock` in the [command line reference](cli.md).

| Key, under `resources.<name>` | Type, default | What it does |
| --- | --- | --- |
| `capacity` | positive integer; `1` | How many ships can hold it at once. |
| `check` | non-empty list of strings; none | A command that says whether the resource is there: exit code 0 means yes. It runs without a shell. |

```json
"resources": {
  "ipad": { "capacity": 1, "check": ["/usr/local/bin/ipad-connected"] }
}
```

## `remote`

| Key, under `remote` | Type, default | What it does | Set in |
| --- | --- | --- | --- |
| `tailscale` | `true` or `false`; `false` | Tailscale mode: Admiral listens on `127.0.0.1` and `tailscale serve` puts it on your tailnet. Off, Admiral listens on `0.0.0.0:7420` on Mac and Linux and `127.0.0.1:7420` on Windows. `--listen` overrides either. | Preferences, Remote access page; `admiral setup` |
| `allowedLogins` | list of strings; empty | The Tailscale logins that may use Admiral. Empty lets no tailnet device in. | Preferences, Remote access page; `admiral setup` |

Note the spelling: `allowedLogins`, not `allowed_logins`.

## Retired keys

Older versions of Admiral used these. When the server starts it moves or drops them and keeps a copy of the old file as `config.json.pre-<version>`. Until then, other `admiral` commands ask you to start Admiral once.

- `autopilot`, at the top level and on a source.
- `chat` at the top level. It moved onto a fleet.
- A GitHub source without all four built-in views in `settings.views`, or with the older `panels` list.
- A source without a `fleet`: it gets the default fleet.
- A source using the removed `freeform` plugin: it is removed.
- `panel_order` on a GitHub source: the order moves into `views`.
- Top-level `favorite_skills`, and the limits `spend`, `write_deny` and `ceilings.t4`. Admiral ignores them and drops them when it next writes that part of the file.
