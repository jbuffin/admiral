# Mission file fixtures

Language-neutral cases for the mission file parser. Commodore's `skills/engineering/commodore/scripts/mission.py` and Admiral's Go validator (admiral#1798) both run every case, so the two stay in step. The rules are in `skills/engineering/commodore/references/mission-files.md`.

## Case layout

Each directory under `cases/` is one case:

- `case.json`: `{"description": "...", "admiral": true|false}`. `admiral` says whether the case runs inside an Admiral ship.
- `layers/<label>/`: the layer directories, labeled `built-in`, `user-global`, `fleet` and `repo`.
- `expected.json`: the stdout object of a layered `mission.py list` without any `message` or `path`, plus `"exit"` (the process exit code). Exit 0 has `missions` and `warnings`. Exit 1 has `errors` and `warnings`.

A `user-global`, `fleet` or `repo` layer with no directory is empty. The built-in layer is required, so every case has a non-empty `layers/built-in/` except `error-unreadable-built-in`, whose result is `unreadable`. The built-in layer is a small made-up set, not a copy of the shipped `missions/` directory.

Inside Admiral (`admiral: true`) the `user-global` layer is ignored. Outside it the `fleet` layer is ignored. Some cases put files in the ignored layer on purpose.

Every case about one file's format is in `layers/fleet/` with `admiral: true`. The other layers, and `admiral: false`, appear only in cases about the layer rules. In Admiral, `fleet` is the fleet's mission directory (`ADMIRAL_MISSIONS_DIR`) and `built-in` is the missions of the installed Commodore.

## Running a case

Copy the whole case directory, keeping symlinks, then pass each layer to the parser. Admiral's test takes the four directories by label. `mission.py` has no flag for a layer, so each directory has its own route:

| Layer | How `mission.py list` gets it |
| --- | --- |
| `built-in` | Copy `mission.py`, `crew.py` and `host_os.py` to `<skill>/scripts/`, and the layer to `<skill>/missions/`. Run the copy. |
| `user-global` | Copy it to `<xdg>/commodore/missions/` and set `XDG_CONFIG_HOME=<xdg>`. |
| `fleet` | Set `ADMIRAL_MISSIONS_DIR` to the copied `layers/fleet/`. Inside Admiral also set `ADMIRAL_SHIP`. |
| `repo` | Copy it to `<repo>/.commodore/missions/` and pass `--repo-dir <repo>`. |

Build the environment from scratch, so that no layer of your own machine is read. `evals/commodore/test_mission_fixtures.py` does all of this.

## Comparing results

Parse both JSON objects. Drop `message` from each error and warning and `path` from each mission, then compare the structures, list order included, and the exit code. Don't compare bytes: whitespace, key order and message text are free to differ.

`path` depends on the machine, so check it apart from the cases. It is the layer directory joined with the file name.

## Symlinks

`error-outside-layer` and `file-selection` hold committed git symlinks. Check out or copy a case with symlinks kept, or those cases give the wrong result. A case may hold extra directories, beside `layers/` or inside it, as symlink targets. Only the four labels are layers.

## Inputs to test yourself

These can't be committed safely, so each implementation generates them in its own tests. The results are for `list`:

| Input | Result of `list` |
| --- | --- |
| Content that is not UTF-8, or that starts with a byte order mark | `bad-frontmatter` |
| CRLF line endings | read, with CRLF turned into LF |
| A file with no read permission | `unreadable`, with the file's name |
| A saved layer directory that can't be listed | one `unreadable` error, with `file` null |
| A layer directory that is itself a symlink | followed |
| A FIFO | skipped (`mission.py validate` reports it as `unreadable`) |
| An upper-case extension, such as `.MD` | skipped |
| A file name that is not UTF-8 | skipped |
| A dangling symlink, or a symlink to a directory | skipped |

The last row is not a case because this repo's link check reads every tracked `.md` file.

Here, `evals/commodore/test_mission_files.py` and `test_mission_layers.py` cover many of these for `mission.py`. The FIFO and non-UTF-8 file name tests there run `mission.py validate`, not `list`.

## Bytes and Markdown lint

`cases/.gitattributes` turns line ending conversion off, because `valid-size-limit` is exactly 65536 bytes. `cases/.markdownlint-cli2.jsonc` turns markdownlint off under `cases/`, because the error cases hold invalid files on purpose.
