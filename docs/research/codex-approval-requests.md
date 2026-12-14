# Codex's other two prompts: permissions/requestApproval and MCP elicitations

Research for [Research: do Codex ships raise permissions/requestApproval or MCP elicitations](https://github.com/jbuffin/admiral/issues/1436), part of the [Codex and Copilot missed questions map](https://github.com/jbuffin/admiral/issues/1372). [ADR 0073](../adr/0073-admiral-answers-codex-prompts-over-its-app-server.md) leaves both requests to the terminal "because no ship has been seen to raise them". This note answers what triggers each one, what the TUI shows, the response shape, and whether a ship has raised one.

Sources: codex-cli 0.175.0 installed on this Mac; the [openai/codex](https://github.com/openai/codex) source at tag `rust-v0.175.0`; the protocol from `codex app-server generate-ts` and `generate-json-schema` run on that binary; Admiral's `~/.admiral/outcomes/*.jsonl` and `~/.admiral/permissions/*.jsonl`; and the rollouts under `~/.codex/sessions` and `~/.codex/archived_sessions`, read on 2026-12-14. Source links below point at that tag.

## Answer

- **`item/permissions/requestApproval`: no ship raises it today.** Only the model's `request_permissions` tool sends it, and that tool exists only with the `request_permissions_tool` feature, which is "under development" and off by default. Admiral never turns it on. No rollout on this Mac has a `request_permissions` call.
- **`mcpServer/elicitation/request`: ships do raise it.** Codex asks for approval of an MCP tool call as an MCP elicitation. That routing is on by default (`tool_call_mcp_elicitation`, stable). Any MCP or connector tool that isn't marked read-only needs approval under `on-request`. Two Codex ships have reached that approval: wicker-wherry on 2026-11-17 (`mcp__codex_apps__github__create_issue`) and gannet-grace on 2026-12-02 (nine `mcp__codex_apps__github__*` write calls). Codex's auto-reviewer answered gannet-grace's ten approvals because the engineer's config sets `approvals_reviewer = "auto_review"`. With the default reviewer (the user), each one would have reached the TUI as an elicitation. That would also happen whenever the auto-reviewer can't decide, or if a fleet drops that setting.
- **So a follow-up is needed for MCP tool-call elicitations, and not for `permissions/requestApproval`.** The tool-call approval form is fixed: an empty schema, with `_meta.codex_approval_kind = "mcp_tool_call"`. Admiral can answer it with the same Allow once and Reject as a command approval. Elicitations that an MCP server raises itself, which can carry an arbitrary form or a URL, can stay in the terminal.

## permissions/requestApproval

### What triggers it

- The model calls the built-in `request_permissions` tool ([`core/src/tools/handlers/request_permissions.rs`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/tools/handlers/request_permissions.rs)). It is registered only when `Feature::RequestPermissionsTool` is on ([`core/src/tools/spec_plan.rs` line 1394](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/tools/spec_plan.rs#L1394)). That feature is key `request_permissions_tool`, `Stage::UnderDevelopment`, `default_enabled: false` ([`features/src/lib.rs` line 1678](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/features/src/lib.rs#L1678)). It is the only producer of `EventMsg::RequestPermissions` ([`core/src/session/mod.rs` line 3896](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/session/mod.rs#L3896)), and the app-server turns that event into `item/permissions/requestApproval` ([`app-server/src/bespoke_event_handling.rs` line 939](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/bespoke_event_handling.rs#L939)).
- The approval policy filters it first ([`core/src/session/mod.rs` lines 3778-3797](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/session/mod.rs#L3778)). Under `never`, or a granular policy without `request_permissions`, Codex grants nothing and sends no request. Under `on-request`, `untrusted` or a granular policy that allows it, the configured reviewer is tried first (`request_guardian_approval`). The client is asked only when no reviewer decides.
- `exec_permission_approvals` (also under development, off by default) is a different path. It attaches `additionalPermissions` to an ordinary `item/commandExecution/requestApproval` and does not use this method.
- Admiral passes no `--enable`. Codex ships start with `codexFlags()` in `internal/launcher/bundle.go` (hooks and `tui.notification_method` only), so a ship gets the tool only if the engineer's `CODEX_HOME` `config.toml` enables it. This Mac's config doesn't.

### Request and response

From `codex app-server generate-ts` on 0.175.0:

```ts
// item/permissions/requestApproval params
{ threadId, turnId, itemId, environmentId: string | null, startedAtMs: number,
  cwd, reason: string | null,
  permissions: { network: { enabled: boolean | null } | null,
                 fileSystem: { read: string[] | null, write: string[] | null,
                               globScanMaxDepth?, entries?: FileSystemSandboxEntry[] } | null } }

// response
{ permissions: { network?: {...}, fileSystem?: {...} },   // what is granted; {} grants nothing
  scope: "turn" | "session",
  strictAutoReview?: boolean }                             // turn scope only
```

There is no accept or decline field. You deny by granting an empty profile. A client error, or a response that doesn't parse, is treated as an empty grant for the turn ([`bespoke_event_handling.rs` lines 1908-1940](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/bespoke_event_handling.rs#L1908)). The model receives the granted profile as the tool's output, and the turn goes on.

### What the TUI shows

"Would you like to grant these permissions?" with the reason, the environment and a "Permission rule:" line, then four options ([`tui/src/bottom_pane/approval_overlay.rs` line 1083](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/tui/src/bottom_pane/approval_overlay.rs#L1083)):

1. Yes, grant these permissions for this turn: the requested profile, `scope: "turn"`.
2. Yes, grant for this turn with strict auto review (`r`): the same, with `strictAutoReview: true`.
3. Yes, grant these permissions for this session: `scope: "session"`.
4. No, continue without permissions: an empty profile. Esc sends the same thing.

### Has a ship raised one?

No. None of the 226 rollouts on this Mac contains a `request_permissions` function call. Rollouts don't keep the request event itself ([`rollout/src/policy.rs` line 205](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/rollout/src/policy.rs#L205)), but they do keep the model's tool call. Admiral's permission log wouldn't record the request either: `permlog.CodexApproval` knows only the command and file-change methods.

## mcpServer/elicitation/request

### What triggers it

Two sources share this one method.

1. **Codex's own approval of an MCP tool call.** This is the common one. Before an MCP or connector (`codex_apps`) tool runs, Codex decides whether it needs approval ([`core/src/mcp_tool_call.rs` lines 2991-3017](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/mcp_tool_call.rs#L2991)). The tool's `approval_mode` comes from `[mcp_servers.<name>]` `default_tools_approval_mode` or a per-tool `approval_mode`, or from the app's policy for connectors. It defaults to `auto`. Under `auto`, a tool needs approval unless it has `readOnlyHint: true`, and it does need approval when its `destructiveHint` or `openWorldHint` is true or missing. `prompt` always asks, `writes` asks unless the tool is read-only, and `approve` never asks. The approval policy then decides: `never` refuses the call ("MCP tool call requires approval, but approval policy is never"), and `on-request`, `untrusted` or a granular policy that allows MCP elicitations goes on to the reviewer and then the user ([`mcp_tool_call.rs` lines 1860-2135](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/mcp_tool_call.rs#L1860)). With `tool_call_mcp_elicitation` on (stable, default on; [`features/src/lib.rs` line 2502](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/features/src/lib.rs#L2502)), the user prompt goes out as an elicitation with an empty schema and `_meta.codex_approval_kind = "mcp_tool_call"`. With it off, it goes out as `item/tool/requestUserInput`, which Admiral already answers.
2. **An MCP server's own `elicitation/create`.** Codex handles these in [`codex-mcp/src/elicitation.rs`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/codex-mcp/src/elicitation.rs). It auto-declines tool suggestions, and it auto-declines everything under `never` or a granular policy that disallows it ([line 712](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/codex-mcp/src/elicitation.rs#L712)). Under full access it auto-accepts an empty-schema confirmation. It offers the rest to the reviewer, and then the user. These can be a typed form (`mode: "form"`, with a `requestedSchema`), an OpenAI form, or a URL (`mode: "url"`). Codex's own `auth_elicitation` (stable, on) also uses this path to ask the engineer to install or sign in to a connector ([`mcp_tool_call.rs` line 997](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/mcp_tool_call.rs#L997)).

### Request and response

```ts
// mcpServer/elicitation/request params
{ threadId, turnId: string | null, serverName: string, environmentId: string | null }
& ( { mode: "form", _meta, message, requestedSchema: McpElicitationSchema }
  | { mode: "openai/form" | "openaiForm", _meta, message, requestedSchema: JsonValue }
  | { mode: "url", _meta, message, url, elicitationId } )

// response
{ action: "accept" | "decline" | "cancel", content: JsonValue | null, _meta: JsonValue | null }
```

An MCP tool-call approval has `mode: "form"`, `requestedSchema: {"type":"object","properties":{}}`, and a `_meta` holding `codex_approval_kind: "mcp_tool_call"`, `tool_name`, the tool's annotations, its parameters (`tool_params`, `tool_params_display`), the connector's name and description, and `persist` when remembering is allowed (`"session"`, `"always"` or both) ([`mcp_tool_call.rs` lines 2473-2560](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/mcp_tool_call.rs#L2473)). Codex reads the reply like this ([`mcp_tool_call.rs` lines 2651-2694](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/mcp_tool_call.rs#L2651)):

| Reply | Decision |
| --- | --- |
| `accept`, `content: null`, `_meta: null` | approved once |
| `accept`, `_meta: {"persist":"session"}` | approved for the session |
| `accept`, `_meta: {"persist":"always"}` | approved, and the rule is saved to config |
| `decline` | denied: the model is told "user rejected MCP tool call" |
| `cancel` | aborted. The TUI adds `_meta: {"codex_approval_cancellation_reason":"user"}` |

A reply that doesn't parse becomes `decline`. A turn transition becomes `cancel` ([`bespoke_event_handling.rs` lines 1803-1830](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/bespoke_event_handling.rs#L1803)). The app-server sends `serverRequest/resolved` for this request as it does for the others ([line 1763](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/bespoke_event_handling.rs#L1763)), so ADR 0073's race rule carries over unchanged.

### What the TUI shows

For an MCP tool-call approval ([`tui/src/bottom_pane/mcp_server_elicitation.rs` lines 240-296](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/tui/src/bottom_pane/mcp_server_elicitation.rs#L240)), the message ("Allow … to run …?" or the connector's template), the parameters, and these options: **Allow** ("Run the tool and continue"), **Allow for this session** and **Always allow** when `persist` offers them, and **Cancel** ("Cancel this tool call"). There is no Deny option for tool calls. Esc is always Cancel.

A server's own empty-schema confirmation has Allow, Deny ("Decline this request and continue") and Cancel. A form with fields shows the fields and replies `accept` with `content` set to the field values. A URL elicitation shows the link.

### Has a ship raised one?

Yes, the MCP tool-call kind. Admiral's outcomes show the `PermissionRequest` hook firing for MCP tools on two Codex ships:

| Ship | Fleet | Date | Tools | Answered by |
| --- | --- | --- | --- | --- |
| wicker-wherry | personal | 2026-11-17 | `mcp__codex_apps__github__create_issue` | not recorded: the permission log has no entry |
| gannet-grace | work | 2026-12-02 | `create_branch` ×2, `create_commit` ×2, `update_ref` ×2, `create_pull_request` ×2, `create_blob`, `create_tree` | Codex's auto-reviewer, all 10 allowed (`~/.admiral/permissions/gannet-grace.jsonl`, `codex-review-*` ids, `by: "reviewer"`) |

These are approvals that Codex routes to an elicitation once no reviewer decides. Neither ship's rollout is in `~/.codex/sessions`, so this note can't show the elicitation frame itself. None of the 226 rollouts here came from a Codex TUI session that hit an elicitation. All the elicitation hits are Codex Desktop sessions. No ship has been seen to get a server-initiated elicitation.

## What Admiral does with them today

- `internal/conversation/codexlive.go` treats any method ending in `requestApproval` as an approval, so `item/permissions/requestApproval` shows as a non-plain approval with "answer in the terminal". `mcpServer/elicitation/request` matches no case and is ignored. The ship still shows as needing the engineer through the `PermissionRequest` hook (`permission:mcp__…`), but the card names no call and offers no answer.
- `internal/permlog` logs neither request: `CodexApproval` returns false for both. An MCP approval appears in the permission log only when the auto-reviewer decides it (`item/autoApprovalReview/completed`).
- Keys can't answer an MCP tool-call elicitation either. ADR 0073's key fallback covers only the plain command and patch menus.

## Follow-up

One ticket: **answer Codex MCP tool-call approvals from Admiral.** Under ADR 0073's rules, show an `mcpServer/elicitation/request` whose `_meta.codex_approval_kind` is `mcp_tool_call` as an approval card (tool name, connector, `tool_params_display`). Allow once replies `{"action":"accept","content":null,"_meta":null}`. Reject replies `decline`, which is a plain "no" that the model hears, matching command approvals. Reject with feedback replies `cancel` and then sends the text. Never send `persist`, for the same reason ADR 0073 never offers `acceptForSession`. Record the ask and answer in the permission log. Other elicitations, and `item/permissions/requestApproval`, stay in the terminal. Revisit `permissions/requestApproval` when Codex makes `request_permissions_tool` stable or default-on.
