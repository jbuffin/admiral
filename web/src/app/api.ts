// The only place the shell builds /api/v1 URLs.
import { fleetApi, isLocalFleet, onStation, type CampaignAddress, type FleetAddress, type LocalFleet, type SourceAddress } from './fleetAddress';
import type { CommodoreState } from './launchForm';
import type { Limits } from './limitsForm';
import { signedOut } from './session';
import { shipApi, itemApi, otherStation, type ShipAddress } from './shipAddress';
export interface Dock {
  harness: string;
  executable: string;
  executable_found: boolean;
  warnings: string[];
  models: string[];
  models_source: 'listed' | 'built_in';
}
export interface FleetChat {
  harness: string;
  model: string;
  effort: string;
  context_threshold: number | 'never';
  on: boolean;
  off_reason: string;
  /** The harnesses this fleet's chat may run on right now. */
  harnesses: string[];
  /** Every harness the fleet has a dock for, offered or not (with why not), and the models and efforts its chat takes. */
  harness_options: ChatHarnessOption[];
  /** The models and efforts of the fleet's own chat harness. */
  models: string[];
  efforts: string[];
}
export interface ChatHarnessOption {
  harness: string;
  offered: boolean;
  /** One line naming the harness and the missing capability; empty when offered. */
  reason: string;
  capability: string;
  models: string[];
  efforts: string[];
}
export interface Fleet {
  /** Set on a fleet of another station, as on Ship. */
  station?: string;
  key: string;
  name: string;
  color: string;
  ink: string;
  color_index?: number;
  search_roots: string[];
  owners: string[];
  wake_reviewers: string[];
  clone_root: string;
  can_launch: boolean;
  docks: Dock[];
  chat: FleetChat;
  /** Whether this fleet pushes and alerts; on unless config.json says false. */
  notify: boolean;
  crew_sharing: { enabled: boolean; share_repo: string; sources: string[] };
  preset: 'work' | 'home';
  limits: Limits;
  /** One sentence per Limit in catalog order, then two fixed ones with an empty field. */
  sentences: { field: string; sentence: string }[];
  /** The Limits this fleet stores over its preset, as sentence fields. */
  overridden: string[];
}

export interface PRActor {
  login: string;
  bot: boolean;
}
export interface PRStackEntry {
  position: number;
  number: number;
  url: string;
  state: string;
  head: string;
}
export interface PRStack {
  number: number;
  size: number;
  base: string;
  url: string;
  entries: PRStackEntry[];
}
/** One PR a ship carries, read fresh from GitHub: GET /api/ships/<session>/pr?url=<PR URL>. */
export interface PRDetail {
  number: number;
  url: string;
  title: string;
  body: string;
  state: string;
  draft: boolean;
  head: string;
  base: string;
  review: string;
  checks: string;
  mergeable: string;
  merge_state: string;
  failing_checks: { name: string; url: string }[];
  author: PRActor;
  reviews: { author: PRActor; state: string }[];
  requested: PRActor[];
  threads: { path: string; line: number; resolved: boolean; comments: { author: PRActor; body: string; url: string; created_at: string }[] }[];
  comments: { author: PRActor; body: string; url: string; created_at: string }[];
  stack: PRStack | null;
  // The command Answer all reviews would send, only when the ship is moored and the whole stack has feedback.
  answer_all?: string;
}
/** A ship's PR shape: GET /api/ships/<session>/stack. `prs` is bottom to top for stacked and chained, the ship's own order otherwise. */
export interface StackShape {
  shape: 'stacked' | 'chained' | 'independent' | 'mixed' | 'none';
  stack_number?: number;
  prs: string[];
}
export type ShipStatus = 'needs_you' | 'standing_by' | 'underway' | 'moored' | 'anchored' | 'sailing_off' | 'lost';
export interface MooredPR {
  url: string;
  state: string;
  review: string;
  checks: string;
  mergeable: string;
  conflicts: boolean;
  /** The branch the whole stack conflicts with, set on its top PR when the server's check found it. */
  conflicts_with_base?: string;
  ready?: boolean;
  /** True while an order's PR is a draft; only orders carry it, a ship's PR tab reads its PR detail. */
  draft?: boolean;
  // New waking events since the ship's last round, and the command that answers them; both only on a moored ship's open PR.
  feedback?: number;
  answer?: string;
  author?: string;
  reviewing?: boolean;
  responded?: boolean;
  // Merge problems besides a conflict, on an open PR the ship opened.
  behind?: boolean;
  failing_checks?: string[];
  /** Every reason Admiral won't merge it now, by code, in the server's order. */
  merge_reasons?: string[];
}
/** What keeps one open PR from merging that its ship can fix. */
export interface PRProblems {
  pr: string;
  conflicts?: boolean;
  behind?: boolean;
  failing_checks?: string[];
  /** The branch the whole stack conflicts with, set on its top PR. */
  conflicts_with_base?: string;
}
/** The Fix PR / Fix stack offer on a moored ship: the PR the round is on, the command it sends and every PR's problems. */
export interface FixOffer {
  pr: string;
  /** The round covers more than one PR. */
  stack?: boolean;
  command: string;
  problems: PRProblems[];
}
export type MergeMethod = 'merge' | 'squash' | 'rebase';

/** A prompt Admiral can't answer, so it waits in the terminal. */
export interface TerminalWait {
  permission: boolean;
  /** Set when Admiral can't read what Copilot is doing, so it may not be waiting at all. */
  uncertain?: boolean;
  /** What each open permission asks: a command, file, URL or path. */
  asks?: string[];
  question?: string;
  choices?: string[];
}

export interface Ship {
  terminal?: TerminalWait;
  /** Set while the harness's command sandbox is on. */
  sandbox?: { platform: string; cause?: 'saved' | 'policy' };
  /** The 32-hex ID of the station the ship runs on. */
  station?: string;
  /** The station whose order the ship works, when that is not the one it runs on. */
  order_station?: string;
  /** The station and fleet that launched the ship across a fleet link; unset on a ship that was not crossed. */
  launching_station?: string;
  launching_fleet?: string;
  session: string;
  name: string;
  fleet: string;
  harness: string;
  status: ShipStatus;
  /** Set only on a lost ship: what brings it back, and when it was lost. */
  recover?: 'resume' | 'fresh';
  lost_at?: string;
  resume_failed?: boolean;
  failed_exit?: number;
  order_id: string;
  title: string;
  tail: string;
  fleet_name?: string;
  fleet_color: string;
  launched: string;
  // The first launch's stamp: a wake or a hand relaunch moves `launched` but not this.
  first_launched?: string;
  // "admiralbot" for a ship AdmiralBot launched.
  via?: string;
  // When a needs-you ship started waiting; omitted otherwise.
  stop_since?: string;
  // The engineer has looked at this stop; the ship still needs you, so its question can be answered.
  seen?: boolean;
  // Set from Return to port until the ship is stopped.
  returning?: boolean;
  // Set from Hand to Commodore until the ship is relaunched or the hand fails.
  handing?: boolean;
  // Why the ship cannot be handed to Commodore, when its own options say so.
  hand_refusal?: string;
  // Why this Commodore ship's Commodore can't run on its station.
  commodore_reason?: string;
  // Why the last hand failed on a ship that stayed live, until the next hand starts.
  hand_failed?: string;
  unsent?: string;
  // The skill the ship was launched with; null when none.
  skill?: string | null;
  // `commodore` on a Commodore ship.
  skill_kind?: string;
  // Set while the ship drafts a campaign, until its campaign is followed, it is handed to Commodore, or it ends.
  drafting?: boolean;
  // Why a drafting ship's campaign was not followed; omitted when empty.
  drafting_notice?: string;
  // A live ship woken from its mooring: it returns to port by itself once its PRs are merged.
  carries_prs?: boolean;
  // A live ship whose report lists PRs GitHub confirms open: it can be moored.
  open_prs?: string[];
  crew_live: number;
  // Set on a moored ship; `stale` is omitted while false.
  moored_at?: string;
  polled_at?: string;
  stale?: boolean;
  no_resume?: boolean;
  waiting?: string;
  prs?: MooredPR[];
  fix?: FixOffer;
  stack_ready?: boolean;
  // This mooring's Ready to merge entry was looked at, so it is out of the Inbox.
  ready_seen?: boolean;
  auto_merge?: boolean;
  ready_up_to?: string;
  merge_method?: MergeMethod;
  // The methods the repository allows on GitHub and its default there; absent until known.
  merge_methods?: MergeMethod[];
  merge_method_default?: MergeMethod;
  url?: string;
  // The main link of a ship launched without an order, from its first prompt; it claims no issue.
  link?: string;
  // Set while Admiral works out the ship's title.
  titling?: boolean;
  // Every issue a slice ship holds, `url` first; a single-issue ship omits it.
  issues?: string[];
  source?: string;
  dir: string;
  // Where the ship works when it has a worktree of its own; absent when it works in `dir`.
  worktree?: string;
  /** The folder "Open in VS Code" opens. */
  open_dir?: string;
  repo: string;
  // The owner/repo of the origin remote of the checkout; absent without a github.com origin.
  origin_repo?: string;
  reason?: string;
  exit_code: number | null;
  exit_signal: string | null;
  // Why Admiral ended the harness: wall_clock:<minutes>.
  stopped_by?: string;
  crew: CrewBoat[];
  /** Every stored subagent, teammate and background task, running or finished; absent from an older server. */
  agents?: Agent[];
}

export interface Agent {
  id: string;
  type: string;
  start: string;
  /** subagent, teammate, shell or monitor; absent reads as subagent. */
  kind?: string;
  /** Set once it has finished. */
  end?: string;
}

export type CrewAccess = 'readonly-sandbox' | 'readonly-tools' | 'writer' | 'unknown';

export interface CrewBoat {
  name: string;
  terminal?: TerminalWait;
  stop_id?: string;
  role?: string;
  /** What it may write, from its launch flags; a station that doesn't say leaves it out, which reads as unknown. */
  access?: CrewAccess;
  launch_args?: string[];
  conversation: boolean;
  harness: string;
  dir?: string;
  reason?: string;
  status: string;
  launched?: string;
  last_activity?: string;
  exit_code: number | null;
  exit_signal: string | null;
}

export interface ToolCall {
  name: string;
  summary?: string;
  input?: string;
  output?: string;
  error?: boolean;
  done: boolean;
  /** Told by the Codex app-server, which also marks the one call an approval it waits on names. */
  live?: boolean;
  approving?: boolean;
  /** Set while the ship's UI server holds an open permission handle for this call. */
  answerable?: boolean;
}
export interface Question {
  header?: string;
  text: string;
  options?: { label: string; description?: string }[];
  answer?: string;
  pending: boolean;
  multiSelect?: boolean;
  /** A Copilot form's fields in schema order. */
  fields?: CardField[];
  /** Why Admiral can't answer this form; set means the engineer answers it in the terminal. */
  unanswerable?: string;
}
export type FieldKind = 'choice' | 'choices' | 'boolean' | 'text' | 'number' | 'unknown';
export interface CardField {
  name: string;
  title?: string;
  kind: FieldKind;
  required: boolean;
  integer?: boolean;
  choices?: { value: string; label: string }[];
}
export type ItemKind = 'user' | 'assistant' | 'tool_call' | 'question' | 'turn_end' | 'compaction' | 'notice' | 'round' | 'interrupted';
export interface Item {
  id: string;
  kind: ItemKind;
  at?: string;
  text?: string;
  meta?: boolean;
  tool?: ToolCall;
  question?: Question;
  durationMs?: number;
  round?: number;
  state?: 'none' | 'gone' | 'unreadable';
  from?: 'admiralbot';
  // A wake's first prompt that holds AdmiralBot's words, in the stretches `text` is made of.
  parts?: { text: string; from?: 'admiralbot' }[];
}
export type ConversationState = 'ok' | 'none' | 'unreadable' | 'gone';
export interface ConversationPage {
  state: ConversationState;
  items: Item[] | null;
  more: boolean;
}

const API = '/api/v1';

/** A ship's URL, or its crew boat's when one is named. */
export const shipUrl = (a: ShipAddress, crew?: string) => `${API}${shipApi(a, crew === undefined ? '' : `/crew/${encodeURIComponent(crew)}`)}`;

export const conversationUrl = (a: ShipAddress, before?: string, crew?: string) =>
  `${shipUrl(a, crew)}/conversation${before === undefined ? '' : `?before=${encodeURIComponent(before)}`}`;

/** An ended drafting ship's conversation, read through its Inbox item since the ship is gone. */
export const itemConversationUrl = (a: ShipAddress, id: string, before?: string) =>
  `${API}${itemApi(a, id, `/conversation${before === undefined ? '' : `?before=${encodeURIComponent(before)}`}`)}`;

const fleetsOf = (body: { fleets?: Fleet[] | null }): Fleet[] =>
  (body.fleets ?? []).map((f) => ({
    ...f,
    search_roots: f.search_roots ?? [],
    owners: f.owners ?? [],
    wake_reviewers: f.wake_reviewers ?? [],
    docks: (f.docks ?? []).map((d) => ({ ...d, warnings: d.warnings ?? [], models: d.models ?? [], models_source: d.models_source ?? 'built_in' })),
    chat: { ...f.chat, harnesses: f.chat?.harnesses ?? [], harness_options: f.chat?.harness_options ?? [], models: f.chat?.models ?? [], efforts: f.chat?.efforts ?? [] },
    notify: f.notify ?? true,
    crew_sharing: { enabled: f.crew_sharing?.enabled ?? false, share_repo: f.crew_sharing?.share_repo ?? '', sources: f.crew_sharing?.sources ?? [] },
    preset: f.preset ?? 'work',
    sentences: f.sentences ?? [],
    overridden: f.overridden ?? [],
  }));

type ViewBody = { fleets?: Fleet[] | null; default_fleet?: string; default_fleet_fallback?: boolean; home_station?: string };
const viewOf = (body: ViewBody): FleetsView => ({ fleets: fleetsOf(body), default_fleet: body.default_fleet ?? '', default_fleet_fallback: body.default_fleet_fallback ?? true, home_station: body.home_station ?? '' });

export async function fetchFleetsView(station?: string): Promise<FleetsView> {
  const res = await fetch(API + onStation(station, '/config'));
  if (!res.ok) throw new Error(`config: ${res.status}`);
  return viewOf(await res.json());
}

export const logoUrl = (harness: string) => `${API}/logos/${encodeURIComponent(harness)}`;

export type Result<T> = { ok: true; data: T } | { ok: false; error: string; status?: number; field?: string; problems?: { field: string; message: string }[]; note?: string; kind?: string; reason?: string; parent?: string; linked?: string[]; output?: string; commands?: string[]; command?: string; state?: string; loose?: boolean; path?: string; aborted?: boolean; timedOut?: boolean; use_existing?: string; suggested?: string; code?: string; cause?: string; held_by?: string; stale?: string[]; change?: string; over_limit?: { scope: string; after: number; limit: number; excess: number }; held_station?: string; held_station_id?: string; fleet?: string; harness?: string; platform?: string; fields?: unknown };

export const DEFAULT_TIMEOUT_MS = 30_000;
export const SLOW_TIMEOUT_MS = 3 * 60_000;
/** Above the server's 45 s budget for a re-request, so its timeout message reaches the page. */
const REREQUEST_TIMEOUT_MS = 60_000;
/** Above the relay's 3 min for another station's slow routes, so its station-named 504 reaches the page. */
const RELAYED_SLOW_TIMEOUT_MS = SLOW_TIMEOUT_MS + 30_000;
export const LAUNCH_TIMEOUT_MS = 10 * 60_000;
/** Above the relay's wait for a launch that clones first, which is the clone's limit on top of its slow one. */
const RELAYED_CLONE_TIMEOUT_MS = LAUNCH_TIMEOUT_MS + RELAYED_SLOW_TIMEOUT_MS;

const overLimit = (v: unknown) => {
  const o = v as { scope?: unknown; after?: unknown; limit?: unknown; excess?: unknown } | null | undefined;
  return typeof o?.scope === 'string' && typeof o.after === 'number' && typeof o.limit === 'number' && typeof o.excess === 'number' ? { over_limit: { scope: o.scope, after: o.after, limit: o.limit, excess: o.excess } } : {};
};

/** What a Commodore refusal says it found on the dock. */
function dockState(v: unknown): { state?: string; loose?: boolean; path?: string } {
  const s = v as { state?: unknown; loose?: unknown; path?: unknown } | null | undefined;
  if (typeof s?.state !== 'string') return {};
  return { state: s.state, ...(s.loose === true && { loose: true }), ...(typeof s.path === 'string' && { path: s.path }) };
}

const limitText = (ms: number) => (ms % 60_000 === 0 ? `${ms / 60_000} min` : `${ms / 1000} s`);

export interface CallOptions {
  signal?: AbortSignal;
  timeoutMs?: number;
}

/** The wait for a ship's Wake, Stop, Return to port or answer; `local` is what this station's ship gets. */
export const relayBudget = (a: { station?: string }, local?: CallOptions): CallOptions | undefined => (otherStation(a) ? { ...local, timeoutMs: RELAYED_SLOW_TIMEOUT_MS } : local);

export async function call<T>(method: string, path: string, body?: unknown, headers?: Record<string, string>, opts: CallOptions = {}): Promise<Result<T>> {
  const limit = opts.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const ctl = new AbortController();
  let timedOut = false;
  const onCallerAbort = () => ctl.abort();
  if (opts.signal?.aborted) ctl.abort();
  else opts.signal?.addEventListener('abort', onCallerAbort);
  const timer = setTimeout(() => {
    timedOut = true;
    ctl.abort();
  }, limit);
  try {
    const res = await fetch(path.startsWith(`${API}/`) ? path : API + path, {
      method,
      headers: body === undefined && headers === undefined ? undefined : { ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...headers },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: ctl.signal,
    });
    const text = await res.text();
    let data: unknown = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch {
      /* not JSON: the status speaks */
    }
    if (res.status === 401) signedOut.value = true;
    if (!res.ok) {
      const body = data as { error?: string; field?: string; note?: unknown; stale?: unknown; kind?: unknown; fleet?: unknown; harness?: unknown; platform?: unknown; reason?: unknown; parent?: unknown; linked?: unknown; output?: unknown; commands?: unknown; command?: unknown; state?: unknown; use_existing?: unknown; suggested?: unknown; code?: unknown; cause?: unknown; held_by?: unknown; held_station?: unknown; held_station_id?: unknown; change?: unknown; over_limit?: unknown; problems?: unknown; fields?: unknown } | null;
      return {
        ok: false,
        status: res.status,
        error: body?.error ?? `${method} ${path}: ${res.status}`,
        ...(typeof body?.code === 'string' && { code: body.code }),
        ...(typeof body?.cause === 'string' && { cause: body.cause }),
        ...(typeof body?.fleet === 'string' && { fleet: body.fleet }),
        ...(typeof body?.harness === 'string' && { harness: body.harness }),
        ...(typeof body?.platform === 'string' && { platform: body.platform }),
        ...(typeof body?.held_by === 'string' && { held_by: body.held_by }),
        ...(typeof body?.held_station === 'string' && { held_station: body.held_station }),
        ...(typeof body?.held_station_id === 'string' && { held_station_id: body.held_station_id }),
        ...(typeof body?.use_existing === 'string' && { use_existing: body.use_existing }),
        ...(body && 'suggested' in body && { suggested: typeof body.suggested === 'string' ? body.suggested : '' }),
        ...(body?.field && { field: body.field }),
        ...(Array.isArray(body?.problems) && { problems: body.problems as { field: string; message: string }[] }),
        ...(typeof body?.note === 'string' && { note: body.note }),
        ...(Array.isArray(body?.stale) && { stale: body.stale.filter((s): s is string => typeof s === 'string') }),
        ...(typeof body?.kind === 'string' && { kind: body.kind }),
        ...(typeof body?.reason === 'string' && { reason: body.reason }),
        ...(typeof body?.change === 'string' && { change: body.change }),
        ...overLimit(body?.over_limit),
        ...(typeof body?.parent === 'string' && { parent: body.parent }),
        ...(Array.isArray(body?.linked) && body.linked.every((x) => typeof x === 'string') && { linked: body.linked as string[] }),
        ...(typeof body?.output === 'string' && { output: body.output }),
        ...(Array.isArray(body?.commands) && body.commands.every((x) => typeof x === 'string') && { commands: body.commands as string[] }),
        ...(typeof body?.command === 'string' && { command: body.command }),
        ...(body?.fields !== undefined && { fields: body.fields }),
        ...dockState(body?.state),
      };
    }
    return { ok: true, data: data as T };
  } catch (e) {
    if (timedOut) return { ok: false, error: `Admiral didn't answer in ${limitText(limit)}. It may still finish, so check before trying again.`, timedOut: true };
    if (ctl.signal.aborted) return { ok: false, error: 'The request was stopped.', aborted: true };
    return { ok: false, error: e instanceof Error ? e.message : 'The request failed.' };
  } finally {
    clearTimeout(timer);
    opts.signal?.removeEventListener('abort', onCallerAbort);
  }
}

let fetchedToken: Promise<string> | undefined;

// A page opened by another site's link is served without the token, since the browser sends no cookie with it.
async function withMergeToken<T>(send: (headers: Record<string, string>) => Promise<T>): Promise<T> {
  const inPage = document.querySelector<HTMLMetaElement>('meta[name="admiral-merge-token"]')?.content;
  if (inPage) return send({ 'X-Admiral-Merge-Token': inPage });
  fetchedToken ??= call<{ token: string }>('GET', '/merge-token').then((r) => {
    const token = r.ok ? r.data.token : '';
    if (!token) fetchedToken = undefined;
    return token;
  });
  return send({ 'X-Admiral-Merge-Token': await fetchedToken });
}

/** Merges a moored ship's single PR, its whole stack, or with `pr` one independent PR by URL. The token changes when Admiral restarts. */
export function mergeShip(a: ShipAddress, pr?: string): Promise<Result<unknown>> {
  return withMergeToken((token) => call('POST', shipApi(a, '/merge'), pr ? { pr } : undefined, token, { timeoutMs: SLOW_TIMEOUT_MS }));
}

/** Chooses the merge method for the ship's repository; '' goes back to GitHub's default. Sends the merge token like Merge. */
export function setMergeMethod(a: ShipAddress, method: MergeMethod | ''): Promise<Result<Pick<Ship, 'merge_method' | 'merge_methods' | 'merge_method_default'>>> {
  return withMergeToken((token) => call('PUT', shipApi(a, '/merge-method'), { method }, token));
}

/** Turns auto-merge on or off for a ship. Sends the merge token like Merge. */
export function setAutoMerge(a: ShipAddress, on: boolean): Promise<Result<{ auto_merge: boolean }>> {
  return withMergeToken((token) => call('PUT', shipApi(a, '/auto-merge'), { on }, token));
}

/** The same switch for a campaign AdmiralBot works on. */
export function setCampaignAutoMerge(fleet: FleetAddress, commitment: string, on: boolean): Promise<Result<{ auto_merge: boolean }>> {
  return withMergeToken((token) => call('PUT', chatPath(fleet, `commitments/${encodeURIComponent(commitment)}/auto-merge`), { on }, token));
}

/** Launches a ship; only a launch that turns auto-merge on sends the merge token. A launch on another station gets the relayed limit, whatever was asked. */
export function launchShip<T>(path: string, body: Record<string, unknown>, asked?: CallOptions): Promise<Result<T>> {
  const station = /^\/stations\/([^/]+)\//.exec(path)?.[1];
  const opts = otherStation({ station }) ? { ...asked, timeoutMs: body.clone === true ? RELAYED_CLONE_TIMEOUT_MS : RELAYED_SLOW_TIMEOUT_MS } : asked;
  if (body.auto_merge !== true) return call<T>('POST', path, body, undefined, opts);
  return withMergeToken((token) => call<T>('POST', path, body, token, opts));
}

/** Updates a moored ship's PR branch with its base, through the fleet's gh. Sends the merge token like Merge. */
export function updateBranch(a: ShipAddress, pr: string): Promise<Result<unknown>> {
  return withMergeToken((token) => call('POST', shipApi(a, '/update-branch'), { pr }, token, { timeoutMs: SLOW_TIMEOUT_MS }));
}

/** What marking one PR ready for review came to. */
export interface ReadyForReviewResult {
  url: string;
  outcome: 'marked_ready' | 'already_ready_for_review' | 'failed';
  error?: string;
}

/** Takes the named draft PRs, bottom to top, out of draft through the fleet's gh, and answers each one's outcome. Sends the merge token like Merge. */
export function markReadyForReview(a: ShipAddress, prs: string[]): Promise<Result<{ results: ReadyForReviewResult[] }>> {
  return withMergeToken((token) => call('POST', shipApi(a, '/ready-for-review'), { prs }, token, { timeoutMs: SLOW_TIMEOUT_MS }));
}

/** How a ship's PRs relate on GitHub; 404 for a ship that is anchored or has no PRs. */
export function fetchStackShape(a: ShipAddress): Promise<Result<StackShape>> {
  return call<StackShape>('GET', shipApi(a, '/stack'));
}

/** Links the ship's chained PRs into one GitHub stack and answers the shape it then reads. */
export function linkStack(a: ShipAddress): Promise<Result<StackShape>> {
  return withMergeToken((token) => call<StackShape>('POST', shipApi(a, '/stack'), undefined, token, { timeoutMs: SLOW_TIMEOUT_MS }));
}

/** Links a source's chained PRs, bottom to top, into one GitHub stack and answers the shape it then reads. */
export function linkSourceStack(source: SourceAddress, prs: string[]): Promise<Result<StackShape>> {
  return withMergeToken((token) => call<StackShape>('POST', src(source, '/stack'), { prs }, token, { timeoutMs: SLOW_TIMEOUT_MS }));
}

/** One PR a ship carries, read from GitHub: 404 when the ship doesn't carry it, 502 when GitHub fails. */
export function fetchPRDetail(a: ShipAddress, url: string): Promise<Result<PRDetail>> {
  return call<PRDetail>('GET', shipApi(a, `/pr?url=${encodeURIComponent(url)}`));
}

/** One PR read from GitHub through a GitHub source, for an order's flyout: 409 when the source can't read, 422 off its host, 502 when GitHub fails. */
export function fetchSourcePR(source: SourceAddress, url: string): Promise<Result<PRDetail>> {
  return call<PRDetail>('GET', src(source, `/pr?url=${encodeURIComponent(url)}`));
}

/** Ask GitHub to request another review from `login`, a GitHub reviewer who already reviewed the PR. */
export function reRequestReview(a: ShipAddress, pr: string, login: string): Promise<Result<unknown>> {
  return call<unknown>('POST', shipApi(a, '/pr/rerequest'), { pr, login }, undefined, { timeoutMs: REREQUEST_TIMEOUT_MS });
}

export interface Source {
  key: string;
  name: string;
  plugin: string;
  fleet: string;
  /** The browser sets it from the message that carried the source, never the server. */
  station?: string;
  icon_url: string;
  has_schema: boolean;
  state: string;
  error: string | null;
  warnings: string[];
  /** The kinds of event the source raises; absent until it has listed them. */
  events?: { kind: string; title: string; panel?: string }[];
  /** A GitHub source's sign-in status; absent for any other source. */
  connection?: Connection;
}
export type ConnectionState = 'checking' | 'connected' | 'signed_out' | 'gh_missing' | 'unreachable';
export interface Connection {
  state: ConnectionState;
  host: string;
  account?: string;
  login?: string;
  /** RFC 3339; absent until a check has run. */
  checked_at?: string;
  /** The commands that turn a signed-out or gh-missing state into a connected one, in order. */
  fix: string[];
  message?: string;
}
export interface Repos {
  repos: string[];
  owners: string[];
  default: boolean;
  warnings: string[];
}
export interface PluginInfo {
  name: string;
  description: string;
  icon_url: string;
  valid: boolean;
  error: string;
}

// The server names icons by their unversioned path; the shell asks for them under /api/v1.
export const iconSrc = (url: string, station?: string) => {
  // A station names its own icon URL, so only a plugin icon's path may become a request of this page.
  if (station && !/^\/api\/plugins\/[A-Za-z0-9_-]+\/icon$/.test(url)) return '';
  return url.replace(/^\/api\//, () => `${API}${onStation(station, '/')}`);
};

const src = (s: SourceAddress, rest: string) => onStation(s.station, `/sources/${encodeURIComponent(s.key)}${rest}`);

/** A listed source's address; null for another station's unlisted one, which must not read as this station's. */
export function sourceAddress(list: { key: string; station?: string }[], key: string, fleet: FleetAddress | null | undefined): SourceAddress | null {
  const row = list.find((s) => s.key === key);
  if (!row && fleet && otherStation(fleet)) return null;
  const station = row && otherStation(row);
  return station ? { station, key } : { key };
}

export async function fetchSources(station?: string): Promise<Result<Source[]>> {
  const r = await call<Source[] | null>('GET', onStation(station, '/sources'));
  return r.ok ? { ok: true, data: (r.data ?? []).map((s) => ({ ...s, warnings: s.warnings ?? [] })) } : r;
}
export interface FleetRepo {
  path: string;
  name: string;
  kind: string;
  /** `host/owner/repo` ids. */
  remotes: string[] | null;
}
export const fetchFleetRepos = (a: FleetAddress) => call<{ repos: FleetRepo[] | null }>('GET', fleetPath(a, '/repos'));
export const fetchPlugins = (station?: string) => call<PluginInfo[]>('GET', onStation(station, '/plugins'));
export const fetchSchema = (s: SourceAddress) => call<unknown>('GET', src(s, '/schema'));
export const fetchSettings = (s: SourceAddress) => call<{ name: string; settings: Record<string, unknown> }>('GET', src(s, '/settings'));
export const saveSource = (s: SourceAddress, body: { name?: string; fleet?: string; settings?: Record<string, unknown> }) => call<Source>('PUT', src(s, ''), body);
export const restartSource = (s: SourceAddress) => call<unknown>('POST', src(s, '/restart'));
/** Asks the source to search again now; the new answer arrives with the usual stream. */
/** Makes a view the tab Orders opens on; the server clears the fleet's other sources' default, and an empty tab clears this one's. */
export const setDefaultTab = (s: SourceAddress, tab: string) => call<{ tab: string }>('PUT', src(s, '/default-tab'), { tab });
export const refreshSource = (s: SourceAddress) => call<unknown>('POST', src(s, '/refresh'));
/** Asks the plugin to rebuild its page now; the new page arrives as a page version bump. */
export const refreshModulePage = (s: SourceAddress) => call<unknown>('POST', src(s, '/page/refresh'));
/** Asks GitHub now whether gh is signed in; a refusal with no `connection` (the source isn't running) keeps the last one. */
export const checkConnection = (s: SourceAddress) => call<Connection>('POST', src(s, '/connection/check'));
/** How many results a search has, as GitHub counts them. */
export const countSearch = (s: SourceAddress, query: string, signal?: AbortSignal) => call<{ count: number }>('POST', src(s, '/search-count'), { query }, undefined, { signal });
export const fetchRepos = (s: SourceAddress) => call<Repos>('GET', src(s, '/repos'));
export const removeSource = (s: SourceAddress) => call<unknown>('DELETE', src(s, ''));
export const addSource = (plugin: string, fleet: FleetAddress) => call<Source>('POST', onStation(fleet.station, '/sources'), { plugin, fleet: fleet.key });

/** Saves the fleet fields in the body; the server answers the new config view. */
export async function saveFleet(fleet: FleetAddress, body: Partial<Pick<Fleet, 'search_roots' | 'owners' | 'wake_reviewers' | 'clone_root' | 'color' | 'notify' | 'preset'>> | { crew_sharing: { enabled?: boolean; share_repo?: string } } | { limits: Record<string, unknown> } | { chat: Partial<Omit<FleetChat, 'on' | 'off_reason' | 'harnesses' | 'harness_options' | 'models' | 'efforts'>> }): Promise<Result<Fleet[]>> {
  const r = await call<{ fleets?: Fleet[] | null }>('PUT', fleetApi(fleet, `/fleets/${encodeURIComponent(fleet.key)}`), body);
  return r.ok ? { ok: true, data: fleetsOf(r.data) } : r;
}
export interface FleetsView {
  fleets: Fleet[];
  default_fleet: string;
  default_fleet_fallback: boolean;
  home_station: string;
}

/** Makes a fleet the default; the server answers the new config view. */
export async function saveDefaultFleet(fleet: FleetAddress): Promise<Result<FleetsView>> {
  const r = await call<ViewBody>('PUT', fleetApi(fleet, '/default-fleet'), { fleet: fleet.key });
  return r.ok ? { ok: true, data: viewOf(r.data) } : r;
}
/** Sets the group's home station, or clears it with ""; the server answers the new config view. */
export async function saveHomeStation(id: string): Promise<Result<FleetsView>> {
  const r = await call<ViewBody>('PUT', '/home-station', { station: id });
  return r.ok ? { ok: true, data: viewOf(r.data) } : r;
}
export interface ChatNote {
  id: string;
  kind: string;
  text: string;
  ts: string;
  via?: string;
}
export interface ChatCommitment {
  id: string;
  text: string;
  trigger: { kind: 'ship_sailed' | 'ship_anchored' | 'pr_merged' | 'pr_closed' | 'issue_closed' | 'time' | 'none' | 'campaign'; subject?: string; launched?: string };
  action: 'launch' | 'remind' | 'work';
  launch?: unknown;
  harness?: string;
  launched?: number;
  waiting_children?: number;
  held_reason?: string;
  children?: { url: string; state: string; reason?: string }[];
  proposal?: { url: string; question: string; held?: string };
  ts: string;
  via?: string;
  waiting?: boolean;
  wait_reason?: string;
  shown?: boolean;
}
export interface Instructions {
  text: string;
  max: number;
}
/** A route under `fleets/<key>`; `rest` starts with `/`. */
const fleetPath = (a: FleetAddress, rest: string) => fleetApi(a, `/fleets/${encodeURIComponent(a.key)}${rest}`);
const chatPath = (a: FleetAddress, rest: string) => fleetApi(a, `/chat/${encodeURIComponent(a.key)}/${rest}`);

export const fetchChatSession = <T>(a: FleetAddress) => call<T>('GET', chatPath(a, 'session'));
export const startChat = (a: FleetAddress) => call<unknown>('POST', chatPath(a, 'start'));
export const sendChatMessage = (a: FleetAddress, body: { text: string; need_card?: string }) => call<unknown>('POST', chatPath(a, 'messages'), body);
export const interruptChat = (a: FleetAddress) => call<unknown>('POST', chatPath(a, 'interrupt'));
export const newChatSession = (a: FleetAddress) => call<unknown>('POST', chatPath(a, 'new'));
export const answerChatQuestion = (a: FleetAddress, id: string, body: unknown) => call<unknown>('POST', chatPath(a, `questions/${encodeURIComponent(id)}/answer`), body);
/** `station` is the one the card's ship runs on, which the answer is relayed to. */
export const answerNeedCard = (a: FleetAddress, id: string, body: unknown, station?: string) =>
  call<unknown>('POST', chatPath(a, `need-cards/${encodeURIComponent(id)}/answer`), body, undefined, station ? { timeoutMs: RELAYED_SLOW_TIMEOUT_MS } : undefined);
export async function getNotes(a: FleetAddress): Promise<Result<ChatNote[]>> {
  const r = await call<{ notes?: ChatNote[] | null }>('GET', chatPath(a, 'notes'));
  return r.ok ? { ok: true, data: r.data.notes ?? [] } : r;
}
export const getInstructions = (a: FleetAddress) => call<Instructions>('GET', chatPath(a, 'instructions'));
export const saveInstructions = (a: FleetAddress, text: string) => call<Instructions>('PUT', chatPath(a, 'instructions'), { text });
export const restartChat = (a: FleetAddress) => call<{ deferred?: boolean }>('POST', chatPath(a, 'restart'));
export const deleteNote = (a: FleetAddress, id: string) => call<unknown>('DELETE', chatPath(a, `notes/${encodeURIComponent(id)}`));
export async function getCommitments(a: FleetAddress): Promise<Result<ChatCommitment[]>> {
  const r = await call<{ commitments?: ChatCommitment[] | null }>('GET', chatPath(a, 'commitments'));
  return r.ok ? { ok: true, data: r.data.commitments ?? [] } : r;
}
export const cancelCommitment = (a: FleetAddress, id: string) => call<unknown>('DELETE', chatPath(a, `commitments/${encodeURIComponent(id)}`));
export const promoteNote = (a: FleetAddress, id: string) => call<Instructions>('POST', chatPath(a, `notes/${encodeURIComponent(id)}/promote`));

export const fetchRoutines = <T>(a: FleetAddress) => call<T>('GET', fleetPath(a, '/routines'));
export const createRoutine = <T>(a: FleetAddress, body: unknown) => call<T>('POST', fleetPath(a, '/routines'), body);
const routinePath = (a: FleetAddress, routine: string, rest = '') => fleetPath(a, `/routines/${encodeURIComponent(routine)}${rest}`);
export const saveRoutine = <T>(a: FleetAddress, routine: string, body: unknown) => call<T>('PUT', routinePath(a, routine), body);
export const deleteRoutine = (a: FleetAddress, routine: string) => call<unknown>('DELETE', routinePath(a, routine));
export const setRoutineOn = <T>(a: FleetAddress, routine: string, on: boolean) => call<T>('POST', routinePath(a, routine, on ? '/on' : '/off'));
export const muteRoutine = (a: FleetAddress, routine: string, body: { by: 'sender' | 'dedupe_key'; value: string }) => call<unknown>('POST', routinePath(a, routine, '/mute'), body);
export const fetchRoutineRuns = <T>(a: FleetAddress, routine: string) => call<T>('GET', routinePath(a, routine, '/runs'));
const runPath = (a: FleetAddress, routine: string, trigger: string, rest = '') => routinePath(a, routine, `/runs/${encodeURIComponent(trigger)}${rest}`);
export const fetchRoutineRun = <T>(a: FleetAddress, routine: string, trigger: string) => call<T>('GET', runPath(a, routine, trigger));
export const promoteRoutineRun = (a: FleetAddress, routine: string, trigger: string) => call<{ promoted_ship?: string }>('POST', runPath(a, routine, trigger, '/promote'));
export const undoRoutineRun = (a: FleetAddress, routine: string, trigger: string) => call<unknown>('POST', runPath(a, routine, trigger, '/undo'));
export const draftRoutine = <T>(a: FleetAddress, prose: string) => call<T>('POST', fleetPath(a, '/routines/draft'), { prose }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
export const fetchRoutineDraft = <T>(a: FleetAddress, id: string) => call<T>('GET', fleetPath(a, `/routine-drafts/${encodeURIComponent(id)}`));

export const fetchFleetHoldFire = <T>(a: FleetAddress) => call<T>('GET', fleetPath(a, '/hold-fire'));
export const setFleetHoldFire = (a: FleetAddress, on: boolean) => call<unknown>('POST', fleetPath(a, `/hold-fire/${on ? 'on' : 'off'}`));

export interface RiskAcceptanceEntry {
  fleet: string;
  harness: string;
  platform: string;
  /** The current list. */
  risks: { id: string; title: string; wording: string }[];
  record: { ids: string[]; version: string; date: string } | null;
  counts: boolean;
  new: string[];
  /** The harness version this fleet runs now. */
  version?: string;
}

/** Every fleet's risk acceptances on a station, and its platform, the only one it writes. */
export const fetchRiskAcceptance = (fleet?: string, station?: string) => call<{ platform: string; entries: RiskAcceptanceEntry[] }>('GET', onStation(station, fleet ? `/risk-acceptance?fleet=${encodeURIComponent(fleet)}` : '/risk-acceptance'));

const riskPath = (a: FleetAddress, harness: string, platform: string) => fleetPath(a, `/risk-acceptance/${encodeURIComponent(harness)}/${encodeURIComponent(platform)}`);

/** What became of one launch held for the accepted risks. */
export interface HeldResult {
  key: string;
  what: string;
  outcome: 'started' | 'already_started' | 'dropped' | 'refused';
  ship?: string;
  message?: string;
}

/** Records the engineer's risk acceptance, and with launchHeld replays the held launches. Sends the merge token. */
export function acceptRisks(a: FleetAddress, harness: string, platform: string, ids: string[], opts: { launchHeld?: boolean } = {}): Promise<Result<RiskAcceptanceEntry & { held?: HeldResult[] }>> {
  // A replay launches each held ship in turn, so it gets the launch wait.
  return withMergeToken((token) => call('POST', riskPath(a, harness, platform), { ids, ...(opts.launchHeld && { launch_held: true }) }, token, opts.launchHeld ? relayBudget(a, { timeoutMs: LAUNCH_TIMEOUT_MS }) : {}));
}

/** Withdraws it. Sends the merge token. */
export function withdrawRisks(a: FleetAddress, harness: string, platform: string): Promise<Result<RiskAcceptanceEntry>> {
  return withMergeToken((token) => call('DELETE', riskPath(a, harness, platform), undefined, token));
}

export const fetchStandingOrders = <T>(a: FleetAddress) => call<T>('GET', fleetPath(a, '/standing-orders'));
export const saveStandingOrders = <T>(a: FleetAddress, body: { checks?: string[]; guidance?: string }) => call<T>('PUT', fleetPath(a, '/standing-orders'), body);
export const draftStandingOrders = <T>(a: FleetAddress, prose: string) => call<T>('POST', fleetPath(a, '/standing-orders/draft'), { prose }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
export const copyStandingOrders = <T>(a: FleetAddress, body: unknown) => call<T>('POST', fleetPath(a, '/standing-orders/copy'), body);

export const searchCampaigns = <T>(a: FleetAddress, q: string, opts?: CallOptions) => call<T>('GET', fleetPath(a, `/campaigns/search?q=${encodeURIComponent(q)}`), undefined, undefined, opts);
export const draftCampaign = <T>(a: FleetAddress, body: unknown) => call<T>('POST', fleetPath(a, '/campaigns/draft'), body, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
export const fetchCampaigns = <T>(station?: string) => call<T>('GET', onStation(station, '/campaigns'));
export const followCampaign = <T>(body: { reference: string; fleet?: string }, station?: string) => call<T>('POST', onStation(station, '/campaigns'), body);
export const createCampaign = <T>(body: object, station?: string) => call<T>('POST', onStation(station, '/campaigns/create'), body, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
const campaignRoute = (c: CampaignAddress, rest = '') => onStation(c.station, `/campaigns/${encodeURIComponent(c.id)}${rest}`);
export const fetchCampaign = <T>(c: CampaignAddress) => call<T>('GET', campaignRoute(c));
export const unfollowCampaign = <T>(c: CampaignAddress) => call<T>('POST', campaignRoute(c, '/unfollow'));
export const setCampaignOverride = <T>(c: CampaignAddress, body: object) => call<T>('PUT', campaignRoute(c, '/override'), body);
export const setCampaignWorkRepo = <T>(c: CampaignAddress, repo: string) => call<T>('PUT', campaignRoute(c, '/work-repo'), { repo });
export const setCampaignMaxShips = <T>(c: CampaignAddress, max: number | null) => call<T>('PUT', campaignRoute(c, '/max-ships'), { max_ships: max });
/** The path `launchShip` takes for a campaign's child. */
export const campaignLaunchPath = (c: CampaignAddress): string => campaignRoute(c, '/launch');

/** The path `launchShip` takes for a hand or order launch in a fleet. */
const fleetLaunchPath = (a: FleetAddress): string => (isLocalFleet(a) ? '/ships' : fleetApi(a, '/fleet-launch'));
export const launchInFleet = <T>(a: FleetAddress, body: Record<string, unknown>, opts?: CallOptions) => launchShip<T>(fleetLaunchPath(a), body, opts);
/** Where the launch form and the routine editor read a fleet's lists, to follow /api/v1. */
export const launchListsPath = (a: FleetAddress, list: 'dirs' | 'skills' | 'crew'): string =>
  // launch-orders/dirs reads a named order from this station; another station's fleet has its own, so its dirs go there.
  fleetApi(a, list === 'dirs' && !isLocalFleet(a) ? '/fleet-launch/dirs' : `/launch-orders/${list}`);

export interface AllowRule {
  harness: string;
  /** The remote's owner/repo or the checkout's path; a Codex rule has none, since it covers every repo of the fleet. */
  repo?: string;
  rule?: string;
  pattern?: string[];
  added?: string;
}
/** One rule of an allow rule proposal in the Inbox. */
export interface AllowRuleCard extends AllowRule {
  id: string;
  count: number;
  prompts?: { ship?: string; id?: string; command?: string }[];
  reason?: string;
  every_repo?: boolean;
}
export interface AllowRules {
  rules: AllowRule[];
  skipped: AllowRule[];
}
const allowRulesPath = (fleet: FleetAddress, rest = '') => fleetPath(fleet, `/allow-rules${rest}`);
export const getAllowRules = (fleet: FleetAddress) => call<AllowRules>('GET', allowRulesPath(fleet));
export const removeAllowRule = (fleet: FleetAddress, rule: AllowRule) => call<AllowRules>('POST', allowRulesPath(fleet, '/remove'), { rule });
export const unskipAllowRule = (fleet: FleetAddress, rule: AllowRule) => call<AllowRules>('POST', allowRulesPath(fleet, '/skipped/remove'), { rule });

export type CapabilityStatus = 'passed' | 'failed' | 'not_checked';
export interface Capability {
  id: string;
  label: string;
  status: CapabilityStatus;
  checked_at: string | null;
  detail: string;
}
export interface Feature {
  id: string;
  label: string;
  capabilities: Capability[];
}
export interface HarnessCapabilities {
  harness: string;
  version: string;
  detected_at: string | null;
  features: Feature[];
}
/** The fleet's judge harness with its models, or `harness: null` and why there is none. */
export interface JudgeHarness {
  harness: string | null;
  reason?: string;
  lookout_model?: string;
  strong_model?: string;
  json_schema?: boolean;
  call_cap?: boolean;
}
export interface FleetCapabilities {
  key: string;
  name: string;
  harnesses: HarnessCapabilities[];
  judge?: JudgeHarness;
  /** True when a harness in the fleet has proven both restricted-ship capabilities, the guard and the fleet has an advisor. */
  restricted?: boolean;
  /** Why this station can never run a restricted ship; absent when nothing says it can't. */
  restricted_reason?: string;
}
export type CheckAnswer = HarnessCapabilities & { judge?: JudgeHarness };

/** A station's harness capabilities, every fleet's; no station means this one. */
export async function fetchCapabilities(station?: string): Promise<FleetCapabilities[]> {
  const r = await call<{ fleets?: FleetCapabilities[] | null }>('GET', onStation(station, '/harness-capabilities'));
  if (!r.ok) throw new Error(r.status ? `harness-capabilities: ${r.status}` : r.error);
  return (r.data.fleets ?? []).map((f) => ({ ...f, harnesses: f.harnesses ?? [] }));
}

/** The longest a probe run can take on its station, which a browser wait must outlast. */
const CHECK_TIMEOUT_MS = 35 * 60_000;

/** A probe run that did not answer; `status` is the relay's 504 when another station's run outlasted its wait. */
export class CheckError extends Error {
  constructor(message: string, readonly status?: number) {
    super(message);
  }
}

/** Runs the probes and waits for them, which can take minutes. */
export async function checkHarness(fleet: FleetAddress, harness: string): Promise<CheckAnswer> {
  const r = await call<CheckAnswer>('POST', onStation(fleet.station, '/harness-capabilities/check'), { fleet: fleet.key, harness }, undefined, relayBudget(fleet, { timeoutMs: CHECK_TIMEOUT_MS }));
  if (!r.ok) throw new CheckError(r.status ? r.error : "Couldn't reach Admiral. Try again.", r.status);
  return r.data;
}

export interface UpdateStatus {
  current_version: string;
  latest_version: string | null;
  update_available: boolean;
  checked_at: string | null;
  enabled: boolean;
  install_method: 'homebrew' | 'script' | 'source' | 'winget';
  upgrade_commands: { label: string; command: string }[];
  restart_note: string;
  executable_path: string;
  release_url: string;
}

/** The update check's answer, or null when the server cannot give one. */
export async function fetchUpdateStatus(): Promise<UpdateStatus | null> {
  try {
    const res = await fetch(`${API}/update`, { cache: 'no-store' });
    return res.ok ? ((await res.json()) as UpdateStatus) : null;
  } catch {
    return null;
  }
}

export interface CommodoreDock {
  /** False when the dock's executable is not on this machine, so Commodore cannot be installed there. */
  executable_found: boolean;
  fleet: string;
  fleet_name: string;
  harness: string;
  state: CommodoreState;
  installed?: string;
  minimum?: string;
  /** The latest released version, while the station knows one. */
  latest?: string;
  /** Commodore loads from skill folders, not from the harness plugin. */
  loose?: boolean;
  path?: string;
  fix?: CommodoreFix;
}

/** A dock's last fix, which stays until the next one or until Admiral restarts. */
export interface CommodoreFix {
  state: 'running' | 'done' | 'failed';
  action: 'install' | 'update' | 'switch' | 'none';
  by: 'engineer' | 'AdmiralBot';
  started: string;
  finished?: string;
  code?: string;
  message?: string;
  backup?: string;
  steps?: string[];
}

export const fetchFleetCommodore = (fleet: LocalFleet) => call<{ docks: CommodoreDock[] }>('GET', `/fleets/${encodeURIComponent(fleet.key)}/commodore`);
export const startCommodoreFix = (fleet: LocalFleet, harness: string) => call<unknown>('POST', `/fleets/${encodeURIComponent(fleet.key)}/commodore/fix`, { harness });

/** Commodore's state on every dock of this station, or null when the server cannot give it. */
export async function fetchCommodoreStatus(): Promise<CommodoreDock[] | null> {
  try {
    const res = await fetch(`${API}/commodore/status`, { cache: 'no-store' });
    return res.ok ? ((await res.json()) as { docks: CommodoreDock[] }).docks : null;
  } catch {
    return null;
  }
}

export interface UpgradeStatus {
  state: 'idle' | 'running' | 'succeeded' | 'failed';
  kind?: string;
  error?: string;
  output?: string;
}

/** The Homebrew upgrade job's state, or null when the server cannot give one. */
export async function fetchUpgradeStatus(): Promise<UpgradeStatus | null> {
  try {
    const res = await fetch(`${API}/update/upgrade`, { cache: 'no-store' });
    return res.ok ? ((await res.json()) as UpgradeStatus) : null;
  } catch {
    return null;
  }
}

/** Starts `brew upgrade admiral` on the server. Sends the merge token, which only this page's Admiral accepts. */
export function startUpgrade(): Promise<Result<UpgradeStatus>> {
  return withMergeToken((token) => call('POST', '/update/upgrade', undefined, token));
}

/** Asks Admiral to re-run itself from the upgraded install; ships keep running. */
export function restartAdmiral(): Promise<Result<unknown>> {
  return withMergeToken((token) => call('POST', '/update/restart', undefined, token));
}

/** Ends an outdated session host and every program in it, answering once it has gone. */
export function restartSessionHost(): Promise<Result<unknown>> {
  return withMergeToken((token) => call('POST', '/session-host/restart', undefined, token, { timeoutMs: SLOW_TIMEOUT_MS }));
}

export const shipsSocketUrl = () => `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws/v1`;

const PROXY_DOWN = new Set([502, 503, 504]);

export type ShipsProbe = 'ok' | 'signed-out' | 'down' | 'unreachable';

// A failed WebSocket handshake doesn't say why, so a reconnect asks over HTTP first: 401 is a changed token.
export async function probeShips(): Promise<ShipsProbe> {
  try {
    const res = await fetch(`${API}/ships`, { cache: 'no-store' });
    if (res.status === 401) return 'signed-out';
    // Behind tailscale serve a stopped Admiral answers 502 from the proxy, which is as unreachable as a refused connection.
    if (PROXY_DOWN.has(res.status)) return 'unreachable';
    return res.ok ? 'ok' : 'down';
  } catch {
    // A rejected fetch is a network failure: no answer at all, unlike a 401 or a 5xx.
    return 'unreachable';
  }
}

export interface Order {
  id: string;
  // A pull request's state, as a ship's prs[] entry gives it, without the url.
  pr?: Omit<MooredPR, 'url'> & { failing_check_count?: number };
  title: string;
  text?: string;
  repo?: string;
  url?: string;
  sub_issues?: number;
  /** An issue's GitHub parent; `id` has the form of an order's id. Never on a pull request. */
  parent?: { id: string; title: string; url: string; repo?: string };
  /** A pull request's GitHub stack; `position` sorts layers ascending from the bottom and `size` is GitHub's own count. Never on an issue. */
  stack?: { number: number; url: string; position: number; size: number; /** The base branch the whole stack conflicts with, set when the server's check found it. */ conflicts_with_base?: string };
  /** A pull request chained by branch to others in its view but not in a GitHub stack; `id` is the bottom PR's URL and `position` counts from 1 at the bottom. Never with `stack`. */
  chain?: { id: string; position: number; size: number; head: string; base: string; mine: boolean; /** The base branch the whole chain conflicts with, set when the server's check found it. */ conflicts_with_base?: string };
  labels?: string[];
  hot?: boolean;
  author?: string;
  /** RFC 3339. */
  opened_at?: string;
  /** The start of the body as one line. */
  excerpt?: string;
  /** RFC 3339: when the viewer was last asked to review this pull request. */
  review_requested_at?: string;
  reviewed_since_push?: boolean;
}
export interface OrderView {
  id: string;
  title: string;
  orders: Order[];
  error?: string;
  /** RFC 3339: the view's last successful answer; absent before the first. */
  refreshed_at?: string;
}
export type PageState = 'starting' | 'ready' | 'auth_required' | 'error';
export interface PageAction {
  id: string;
  label: string;
  confirm?: string;
  summary?: string;
  url?: string;
  /** The id of the step in the row's detail a module action acts on. */
  step?: string;
  menu?: boolean;
  /** A built-in action: Admiral does it, not the module. Absent on a module action. */
  builtin?: 'open' | 'launch' | 'message';
}
export interface PageChip {
  label: string;
  tone?: string;
}
/** What a row's module actions act on; `step` names the step of the row's detail it is. */
export interface PageTarget {
  label: string;
  chips?: PageChip[];
  step?: string;
}
export interface PageRow {
  id: string;
  title: string;
  subtitle?: string;
  /** The row's own page upstream, linked from its subtitle in the detail. */
  url?: string;
  chips?: PageChip[];
  reason?: string;
  target?: PageTarget;
  action?: PageAction;
  actions?: PageAction[];
}
export interface PageGroup {
  id: string;
  title: string;
  rows: PageRow[];
}
export interface PageNotice {
  id: string;
  text: string;
  tone?: string;
  link?: { label: string; url: string } | null;
  action?: PageAction;
}
export interface ModulePageData {
  state: PageState;
  groups: PageGroup[];
  waiting: number;
  notices?: PageNotice[];
  auth?: { message: string; url?: string; code?: string };
  error?: string;
}
export interface RowLink {
  label: string;
  url: string;
  /** A second line, such as a pull request's title. */
  subtitle?: string;
  chips?: PageChip[];
}
export interface RowStep {
  id: string;
  title: string;
  subtitle?: string;
  chips?: PageChip[];
  action?: PageAction;
  actions?: PageAction[];
}
export type RowSection =
  | { kind: 'links'; title?: string; links?: RowLink[] }
  | { kind: 'steps'; title?: string; steps?: RowStep[] }
  | { kind: 'fields'; title?: string; fields?: { label: string; value: string }[] };
export interface RowDetail {
  sections: RowSection[];
}
export const fetchModuleRow = (s: SourceAddress, id: string) => call<RowDetail>('GET', src(s, `/rows/${encodeURIComponent(id)}`));
export interface FormField {
  id: string;
  label: string;
  type: 'choice' | 'checklist' | 'duration';
  options?: { id: string; label: string }[];
  default?: string | string[];
  min?: string;
}
export interface ModuleForm {
  title?: string;
  fields: FormField[];
}
export interface RunAnswer {
  message: string;
  url?: string;
}
/** Above the server's 60 s run timeout, so its own timeout message reaches the page. */
const RUN_TIMEOUT_MS = 90_000;
/** What a module action hangs on: a row, or a notice. */
export interface ActionTarget {
  notice?: boolean;
  id: string;
}
const actionPath = (s: SourceAddress, t: ActionTarget, action: string, leaf: string) =>
  src(s, `/${t.notice ? 'notices' : 'rows'}/${encodeURIComponent(t.id)}/actions/${encodeURIComponent(action)}/${leaf}`);
export const fetchModuleForm = (source: SourceAddress, target: ActionTarget, action: string) => call<ModuleForm>('POST', actionPath(source, target, action, 'form'), {});
export const runModuleAction = (source: SourceAddress, target: ActionTarget, action: string, values: Record<string, string | string[]>) =>
  call<RunAnswer>('POST', actionPath(source, target, action, 'run'), { values }, undefined, { timeoutMs: RUN_TIMEOUT_MS });
export interface LaunchTarget {
  url: string;
  fleet: string;
}
export interface MessagePreview {
  text: string;
  fleet: string;
  chat: string;
}
export const fetchLaunchTarget = (source: SourceAddress, row: string, action: string) => call<LaunchTarget>('GET', actionPath(source, { id: row }, action, 'launch'));
export const fetchMessagePreview = (source: SourceAddress, row: string, action: string) => call<MessagePreview>('GET', actionPath(source, { id: row }, action, 'message'));
/** Posts exactly the text the confirm showed; the server refuses it with 409 when the composed text has moved on. */
export const sendMessage = (source: SourceAddress, row: string, action: string, text: string) => call<{ sent: true; chat: string }>('POST', actionPath(source, { id: row }, action, 'message'), { text });
export const fetchModulePage = (source: SourceAddress) => call<ModulePageData>('GET', src(source, '/page'));

export interface Source {
  key: string;
  name: string;
  fleet: string;
  /** What the source can do, such as `refresh`. */
  capabilities?: string[];
  auth?: { message: string; url?: string; code?: string } | null;
  /** A module's page summary; absent for a source with no page. */
  page?: { state: PageState; waiting: number; version: number; rows?: string[] };
  /** True while the source pulls orders, asked for or on its timer; absent from an older server. */
  refreshing?: boolean;
  /** The login the source's account has on its service; only the GitHub source serves it, so a plugin's layers count as not yours. */
  viewer?: string;
  views: OrderView[];
  /** A GitHub source's visible views in tab order, For you included. */
  tabs?: { id: string; title: string }[];
  /** The view id Orders opens on when its URL names no tab; absent when the source sets none. */
  default_tab?: string;
}
export interface SessionHost {
  state: 'ok' | 'outdated' | 'down' | 'not_answering';
  version?: string;
  /** How many ships a restart of the host would end. */
  ships: number;
  /** The tmux servers that have stopped answering; a server with no fleet is the station's. */
  not_answering?: { fleet?: string; ships: number }[];
}
export interface Resource {
  name: string;
  capacity: number;
  in_use: number;
}
export interface DirEntry {
  path: string;
  name: string;
  kind: string;
  ships_here: number;
  /** Each remote's identity, host/owner/name. */
  remotes: string[];
}
export interface DirsAnswer {
  entries: DirEntry[];
  selected: string | null;
  clone: { repo: string; path: string; exists?: boolean } | null;
}

/** A bridge link's reconnect check, over /api/v1: which ships are listed, or why not. A crew link lists its ship only while the boat is in its crew. */
export async function probeShipList(crew?: string): Promise<{ kind: 'ok'; ships: { session: string }[] } | { kind: 'signed-out' } | { kind: 'down' }> {
  try {
    const res = await fetch(`${API}/ships`, { cache: 'no-store' });
    if (res.status === 401) return { kind: 'signed-out' };
    if (!res.ok) return { kind: 'down' };
    const body = (await res.json()) as { ships?: { session: string; crew?: { name: string }[] | null }[] | null };
    const listed = (body.ships ?? []).filter((s) => crew === undefined || (s.crew ?? []).some((c) => c.name === crew));
    return { kind: 'ok', ships: listed.map((s) => ({ session: s.session })) };
  } catch {
    return { kind: 'down' };
  }
}
/** A chat terminal's reconnect check: the fleet's chat session is listed only while it is running, so a session that ended returns to the conversation. */
export async function probeChatSession(a: FleetAddress): Promise<{ kind: 'ok'; ships: { session: string }[] } | { kind: 'signed-out' } | { kind: 'down' }> {
  try {
    const res = await fetch(`${API}${chatPath(a, 'session')}`, { cache: 'no-store' });
    if (res.status === 401) return { kind: 'signed-out' };
    // A fleet that is gone or whose chat is off has no session to rejoin.
    if (res.status === 404 || res.status === 409) return { kind: 'ok', ships: [] };
    if (!res.ok) return { kind: 'down' };
    const body = (await res.json()) as { running?: boolean };
    return { kind: 'ok', ships: body.running ? [{ session: `_chat-${a.key}` }] : [] };
  } catch {
    return { kind: 'down' };
  }
}
export interface Device {
  id: string;
  name: string;
  login: string;
  pairedAt: string;
  lastSeen: string | null;
  current?: boolean;
  thisMac?: boolean;
  notifications: boolean;
  forwarding?: 'on' | 'stopped' | null;
  lastFollowed?: string | null;
}
export interface PairingCode {
  code: string;
  url: string;
  expires: string;
}

export async function fetchDevices(): Promise<Result<Device[]>> {
  const r = await call<{ devices?: Device[] | null }>('GET', '/devices');
  return r.ok ? { ok: true, data: r.data.devices ?? [] } : r;
}

/** The browser's PushSubscription as JSON: what the Mac encrypts to. */
export interface PushSubscriptionJSON {
  endpoint: string;
  keys: { p256dh: string; auth: string };
}
export const fetchPushKey = () => call<{ key: string }>('GET', '/push/key');
/** Ok (204) when the server holds this endpoint for this device, a 404 failure when it does not. */
export const checkPushSubscription = (endpoint: string) => call<null>('GET', `/push/subscription?endpoint=${encodeURIComponent(endpoint)}`);
export const savePushSubscription = (sub: PushSubscriptionJSON) => call<null>('PUT', '/push/subscription', sub);
export const dropPushSubscription = (endpoint: string) => call<null>('DELETE', '/push/subscription', { endpoint });
export const mintPairingCode = () => call<PairingCode>('POST', '/pairing-codes');
export const renameDevice = (id: string, name: string) => call<unknown>('PATCH', `/devices/${encodeURIComponent(id)}`, { name });
export const revokeDevice = (id: string) => call<unknown>('DELETE', `/devices/${encodeURIComponent(id)}`);
export const revokeAllDevices = () => call<unknown>('DELETE', '/devices');

export interface RemoteCheck {
  id: string;
  ok: boolean;
  detail: string;
}
export interface RemoteView {
  tailscale: boolean;
  allowedLogins: string[];
  url: string;
  /** The command that stops serve, empty when none is known. */
  serveOff: string;
  /** True when --listen fixed Admiral's address, so the mode doesn't move it. */
  listenExplicit: boolean;
  /** True while the mode is on but Admiral still listens on the local network: the move is under way, or failed when `checks` has a failed `listen`. */
  lanOpen: boolean;
  checks: RemoteCheck[];
}
export const fetchRemote = () => call<RemoteView>('GET', '/remote');
export const editLogins = (change: { add: string } | { remove: string }) => call<RemoteView>('POST', '/remote/logins', change);
export const runTailscaleSetup = () => call<{ ok: boolean; checks: RemoteCheck[] }>('POST', '/remote/setup', { confirm: true }, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
export const turnOffTailscale = () => call<RemoteView>('POST', '/remote/off', { confirm: true });

export interface StationStatus {
  id: string;
  name: string;
  online: boolean;
  /** Why it counts as offline, when that is not its connection. */
  reason?: string;
  version: string;
  ships: number;
  fleets: { key: string; name: string; color?: string; ink?: string; color_index?: number; can_launch?: boolean }[];
  missing: string[];
}

export interface PairedStation extends StationStatus {
  login: string;
  node: string;
  pairedAt: string;
  lastSeen: string;
}

export interface LinkedFleet {
  station: string;
  fleet: string;
}

export interface FleetLink {
  id: string;
  fleets: LinkedFleet[];
}

export interface StationsView {
  /** `removed` is set on a computer another station took out of the group, until it pairs again. */
  self: StationStatus & { removed?: { by: string; at: string } };
  stations: PairedStation[];
  links: FleetLink[];
  recent: string[];
}

export interface StationDock {
  harness: string;
  /** This and `autopilot_ready` are absent from a station that doesn't say. */
  executable_found?: boolean;
  models: string[];
  models_source: Dock['models_source'];
  autopilot_ready?: boolean;
  autopilot_reason?: string;
  /** Accepting the harness's risks is all that autopilot lacks. */
  autopilot_needs_acceptance?: boolean;
}

export interface StationFleet {
  key: string;
  name: string;
  owners: string[];
  can_launch: boolean;
  reason?: string;
  docks: StationDock[];
}

/** What a station offers a launch from another one; fleet keys are its own. */
export interface LaunchView {
  fleets: StationFleet[];
  resources: { name: string; capacity: number; in_use: number }[];
}

export interface DiscoveredMac {
  dnsName: string;
  shortName: string;
  hostName: string;
  ok: boolean;
  reason: string;
  warning?: string;
}

// Station records, not ships, so these paths are not built by shipAddress.ts.
const STATIONS = '/stations';
export const fetchStations = () => call<StationsView>('GET', STATIONS);
/** What removing a station, or leaving, takes off the screen. `keeps_running_on` is empty when leaving. */
export interface StationRemoval {
  ships: number;
  moored: number;
  keeps_running_on: string;
  known: 'live' | 'last_known' | 'none';
}
export const fetchStationRemoval = (id: string) => call<StationRemoval>('GET', `${STATIONS}/${encodeURIComponent(id)}/removal`);
/** This computer's own id leaves the group. */
export const removeStation = (id: string) => call<null>('DELETE', `${STATIONS}/${encodeURIComponent(id)}`);
/** A station's load figures; one that could not be read is left out. */
export interface StationLoad {
  cpuPercent?: number;
  ramPercent?: number;
  memoryPressure?: number;
  ssdPercent?: number;
  load?: number[];
  cores?: number;
}
export const fetchOwnLoad = () => call<StationLoad>('GET', '/station/load');
export const fetchStationLoad = (id: string) => call<StationLoad>('GET', `${STATIONS}/${encodeURIComponent(id)}/load`);
const stationUpdatePath = (id: string) => `${STATIONS}/${encodeURIComponent(id)}/update`;
export const fetchStationUpdate = (id: string) => call<UpdateStatus>('GET', stationUpdatePath(id));
export const fetchStationUpgrade = (id: string) => call<UpgradeStatus>('GET', `${stationUpdatePath(id)}/upgrade`);
/** Sends this page's merge token, which the opened station checks before it asks the other one. */
export const startStationUpgrade = (id: string) => withMergeToken((token) => call<UpgradeStatus>('POST', `${stationUpdatePath(id)}/upgrade`, undefined, token));
export const restartStation = (id: string) => withMergeToken((token) => call<unknown>('POST', `${stationUpdatePath(id)}/restart`, undefined, token));
/** An empty `id` is this station. */
export const fetchLaunchView = (id: string) => call<LaunchView>('GET', `${id ? `${STATIONS}/${encodeURIComponent(id)}` : ''}/launch-orders/station`);
export const renameStation = (id: string, name: string) => call<{ id: string; name: string }>('PATCH', `${STATIONS}/${encodeURIComponent(id)}`, { name });
// The URL parser resolves "." and "..", even spelled %2E, so a dot id is encoded twice to stay on this route.
const linkPath = (id: string) => `${STATIONS}/links/${encodeURIComponent(/^\.\.?$/.test(id) ? id.replaceAll('.', '%2E') : id)}`;
export const linkFleets = (fleets: LinkedFleet[]) => call<FleetLink>('POST', `${STATIONS}/links`, { fleets });
export const changeLink = (id: string, fleets: LinkedFleet[]) => call<FleetLink>('PATCH', linkPath(id), { fleets });
export const unlink = (id: string) => call<null>('DELETE', linkPath(id));
export async function fetchDiscovered(): Promise<Result<DiscoveredMac[]>> {
  const r = await call<{ discovered: DiscoveredMac[] }>('GET', `${STATIONS}/discovered`);
  return r.ok ? { ok: true, data: r.data.discovered } : r;
}
export const addStation = (name: string, code: string) => call<{ station: { id: string; name: string }; warnings?: string[] }>('POST', STATIONS, { name, code });
