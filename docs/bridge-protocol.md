# The bridge protocol

The bridge is the terminal a browser opens on a ship. Each ship has its own WebSocket, `GET /ws/bridge/<the ship's tmux session name>` (also `/ws/v1/bridge/<...>`), behind the same device-token and Origin checks as `/ws`. The bridge also accepts `_setup` (the setup terminal) and `_chat-<fleet>` (a fleet's AdmiralBot chat, ADR 0019) while those sessions exist, each as a stand-in ship that is underway and has no needs-you state to clear. A session that is none of these (gone, a strict prefix of a live one, `_admiral`) is refused at the handshake with 404. This page calls it the bridge socket (the terminal of the Bridge view).

Each crew boat (a teammate, an entry of the ship's `crew`) has a WebSocket too, `GET /ws/bridge/<session>/crew/<name>` (also `/ws/v1/bridge/<session>/crew/<name>`), behind the same checks. The handshake answers 404 when `<session>` is not a current ship (`_setup` and every `_chat-<fleet>` have no crew) or the ship has no crew boat named exactly `<name>`. The name never reaches tmux: the bridge looks the boat up by name at the handshake and from then on holds its window and pane ids, so a boat relaunched under the same name is a new boat. The messages are the ship bridge's, message for message; the rest of this page says where they differ on a crew boat. Subagents have no pane and no bridge.

- **One control client per session.** A ship with a visible browser has one tmux control client, shared by the ship's bridge and the bridge on each of its crew boats, and by every browser on them. It starts with the first visible browser on any of them and detaches as soon as the last one leaves or is hidden. It attaches without a say in any window's size, so attaching changes no window. Each browser takes only the output of its own pane.
- **Focus.** A pane that asked for focus reporting (`?1004`) is told it has focus while at least one visible browser is on it, and that it lost focus when the last one leaves or is hidden.
- **Pane and window.** The ship's bridge always targets the ship's own pane, never the session's current window, which moves when anyone attaches to or selects a crew window. A crew boat's bridge targets the boat's pane. The bridge names a pane only by its id.
- **Sizing is per window** (`resize-window`). The latest active browser on a bridge sizes that bridge's window alone: a browser on the ship never resizes a crew window, and the reverse. The pane keeps its last size after the detach.
- **Gates follow the boat.** On a crew boat's bridge, input, resize and `refused` follow the crew boat's status, never the ship's: an anchored ship keeps its live crew boats, and they stay typeable and sizable. Input to an anchored crew boat is refused with its status as the reason. Input on a crew boat's bridge that holds more than [terminal reports](#terminal-reports) clears that boat's needs you (it writes `@admiral-state` `working` on its pane by pane id) and leaves the ship's alone; input on the ship's bridge clears only the ship's.
- **The `ship` object** on a crew boat's bridge (in `join` and the `ship` message) describes the crew boat: `status` (`underway`, `idle`, `needs_you` or `anchored`; a boat with no hook since launch reads `needs_you` after 10 seconds), and `exit_code` or `exit_signal` once it is anchored. The field keeps the name `ship`, so a client reads both bridges the same way.
- **It closes with the boat.** When the crew boat's window is gone (the close route, `admiral crew close`, the harness's window closed by hand, or the ship ending), the bridge on it closes at once (as soon as tmux reports the window closed, so a boat closed and relaunched under the same name inside one poll still ends the old bridge) with a normal close; the ship's bridge and the other crew boats' stay open.

## A ship on another station

A browser reaches a ship that runs on a paired station through the Admiral it opened, never the other one: `GET /ws/stations/<id>/bridge/<session>` and `.../crew/<name>` (also under `/ws/v1/`), where `<id>` is the station that runs the ship and the names are path-escaped. For this station's own `<id>`, its own bridge socket answers.

- **Messages are passed as they are,** text and binary, in order, in both directions. The opened station reads none of them, so everything on this page holds as it does on the ship's own station.
- **One socket per browser.** Each browser socket has its own socket to the ship's station, so `join`, `resize`, `active` and `visible` stay per browser. Sizing follows the browser's size, and the latest active browser wins whether it is relayed or connected to the ship's station directly. The size of the relaying Mac plays no part.
- **The ship's station is dialled first,** at `/ws/v1/bridge/...` with the station token as `Authorization: Bearer`, and the browser is upgraded only once it accepts. The browser's `Origin`, cookies and query are not forwarded.
- **A station token opens** the bridge socket of that station's ships and crew boats, on an unescaped path. It never opens `_setup`, `_chat` or `_chat-<fleet>` through the ship path, which are shells on that station, nor a relayed path. A fleet's AdmiralBot terminal opens only through the fleet path below. Removing the station or pairing it again closes the sockets it opened.
- **Limits.** One message is at most 1 MiB from the browser and 16 MiB from the ship's station; a larger one ends the bridge socket. Nothing is queued: a side that reads slowly stalls the sender, and one that takes no message for 10 seconds is dropped.
- **Closing.** When either side closes, the other gets the same code and reason (a close with no code becomes 1000). When either side drops without a close frame, the other is closed with 1001. When the paired station is removed, or its token or address changes, both sides are closed with 1001. The opened station never reconnects: the browser does, as above.

## AdmiralBot's terminal on another station

A fleet's AdmiralBot terminal on a paired station opens through `GET /ws/stations/<id>/chat/<fleet>/bridge` (also under `/ws/v1/`). It behaves as the ship's bridge socket does above, with the station's `GET /ws/v1/chat/<fleet>/bridge` behind it. That path takes only a fleet key (letters, digits, `_` and `-`), and the station builds the session name `_chat-<fleet>` itself, so a station token reaches no other stand-in, no ship and no crew boat through it. A key that is not valid, or a fleet whose chat session isn't running, gets 404. For this station's own `<id>`, its own `GET /ws/chat/<fleet>/bridge` answers. The ship path refuses every session starting `_` with 404 at the relay, so `_chat-<fleet>` goes only through the fleet path.

A station without the `fleet-chat-bridge` capability answers this path 401, since its auth refuses before routing, and the relay turns that into 502. A page decides from the capability, because it can't read a failed handshake's status.

A refused handshake is a plain HTTP answer with `{"error"}`:

| Status | When |
| --- | --- |
| 401 | A paired station called, so a call is never relayed twice (auth answers with its HTML page, not `{"error"}`; the relay's own 403 is a second layer behind it) |
| 404 | `<id>` is neither this station nor a paired one; `<session>` or `<name>` is `.` or `..`; or the ship's station has no such ship or crew boat; `<session>` starts with `_`; or the fleet's station has no running chat session for `<fleet>` |
| 426 | The request is not a WebSocket upgrade (the ship's station is not dialled) |
| 502 | The ship's station is offline or [can't be looked up](api.md#reaching-another-station-by-name), answered 401 or 403 to the token, or redirected (redirects are not followed) |
| 503 | The station hasn't finished joining; or `<id>` is this station and it cannot serve its ships yet |
| 504 | The ship's station did not answer within 20 seconds |

Any other 4xx or 5xx from the ship's station keeps its status. A browser can't read the status of a failed handshake.

## Messages

Browser to server, JSON text frames:

| message | meaning |
| --- | --- |
| `{"type":"join","api":1,"cols":C,"rows":R}` | First message. The browser's size; it becomes the active browser. `api` is the API version the client speaks and is optional: missing means 1, so older clients keep working. Every `join` on a socket is checked, not only the first. |
| `{"type":"resize","cols":C,"rows":R}` | A new size. The browser becomes active and the pane takes its size. |
| `{"type":"active"}` | The browser was tapped, clicked or typed in. It sets the pane to the size it last reported. |
| `{"type":"visible","visible":false}` | The tab is hidden: it stops receiving output and can't become active. `true` makes it rejoin like a joining browser. |
| `{"type":"input","data":"..."}` | Bytes for the pane, exactly as given. Each input clears needs you first, unless it holds only [terminal reports](#terminal-reports), then the session host sends it to the pane byte for byte. |

Server to browser:

| message | meaning |
| --- | --- |
| `{"type":"join","screen","scrollback","cursor":{"x","y","visible"},"modes":{"alternate","application_cursor","bracketed_paste","mouse","focus"},"size":{"cols","rows"},"ship":{"status","exit_code","exit_signal"},"answers_queries"}` | Sent after `join`, and again after `visible: true`. `screen` and `scrollback` (at most 2,000 lines) come from `capture-pane -p -e`, with SGR colors, lines joined by `\n`. `modes.focus` says the pane asked for focus reporting; it is always false on tmux older than 3.8, which cannot say, and `modes.bracketed_paste` is always false on tmux older than 3.7. A pane in the alternate screen, or with no history yet, has an empty `scrollback`. Output frames follow with nothing missing or repeated. `answers_queries` is true when the session host answers the programs' terminal queries itself (Windows), and absent on tmux: the browser then sends only what the person typed, pasted, clicked or scrolled, mouse reports in the old encoding included, and drops its terminal's replies and focus reports. |
| binary frame | The pane's output bytes, as the session host delivers them. Write them to xterm.js as bytes: a UTF-8 character can be split across two frames. |
| `{"type":"size","cols","rows"}` | The pane's size changed. The browsers that didn't set it resize xterm.js to this grid and scale it, never reflowing. |
| `{"type":"ship","status","exit_code","exit_signal"}` | The ship's status changed (the crew boat's, on a crew boat's bridge). A ship's `status` is `underway`, `needs_you`, `standing_by` (its turn ended with nothing to answer) or `anchored`; the bridge works for `standing_by` as for `underway` and `needs_you`. (Not `status`: that is the ship's own field.) |
| `{"type":"error","error":"unsupported api version <v>"}` | A `join` asked for an `api` the server doesn't serve, or sent one that isn't an integer. The server closes the socket right after with code 1008 and the same text as the reason. |
| `{"type":"refused","reason":"anchored"}` | Input to a ship, or a crew boat, that has exited. The reason is its status. |

The page itself takes the ship's status from the main `/ws` socket; the `ship` and `refused` messages are for other clients of the bridge.

The first line of an order's title rides the ship as `title` (the eleventh session option, `@admiral-title`, set at launch with control characters, bidi controls and line separators dropped). A dock launch takes the first line of its text instead; a launch with an order ID but no source has none.

The order's web URL rides the ship as `url` (the twelfth session option, `@admiral-url`, taken at launch from the source's order (sources keep only http and https URLs); empty for a launch with no source, an order without one, or a ship launched before this option existed).

When the server goes away an open bridge keeps its last screen, dims, says "Reconnecting…", disables input and queues nothing. The page's own socket and the bridge retry after 1 s, doubling to 10 s, and the bridge rejoins as a new browser. Browsers don't expose why a WebSocket handshake failed, so each failed reconnect asks `GET /api/ships` (a v1 client asks `GET /api/v1/ships`): a 401 stops every retry and shows "Open the URL Admiral printed"; a ship missing from the list closes the bridge.

The terminal is xterm.js (MIT) with the fit and WebGL addons, loaded when the first bridge opens.

### Terminal reports

An `input` made only of what a terminal sends without an answer from the person goes to the pane like any other and leaves needs you set. Exited and gone ships and crew boats get the same replies as for any input. The reports, in the forms xterm.js sends:

- mouse reports (motion, press, release, wheel): SGR (`ESC [ <`), and the older `ESC [ M` with three characters;
- focus reports (`ESC [ I`, `ESC [ O`);
- replies to a program's queries: cursor position, device attributes and status, mode, window size, color and status string. A cursor position in row 1, columns 2 to 16, has the bytes of F3 with a modifier, so it counts as a key.

One `input` may hold several. Anything else in it, a report cut short included, makes it a key, and nothing is carried over from one `input` to the next. In the alternate screen of a program with no mouse mode, xterm.js sends the wheel as arrow keys, which count as keys.
