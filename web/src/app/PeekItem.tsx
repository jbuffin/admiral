import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { refIn } from './fleetAddress';
import { call, SLOW_TIMEOUT_MS, type Result } from './api';
import { Actions, Button } from './Button';
import { refreshCampaigns } from './campaignsLink';
import { rememberFleet } from './fleets';
import { ConfirmStep, type Filed } from './NewCampaign';
import { campaignPath, go } from './router';
import { MarkdownView } from './MarkdownView';
import type { Entry } from './inbox';
import { prLink } from '../inbox';
import { createDecisions, type Decisions, type FindingCard, readCards, type Verdict } from '../findings';
import type { PendingKey } from './busy';
import { REMOVED_FOLD } from './itemActions';
import { MuteRule } from './MuteRule';
import { ReviewerNoteView } from './ReviewerNoteView';
import type { ReviewerFields } from './reviewerNote';
import { itemApi, shipKey } from './shipAddress';

// Item files are written by ships and are untrusted: the prose fields (summary, finding quote, reason and reply) go
// through MarkdownView, whose renderer allows no raw HTML and only safe links; the rest renders as text.

export type ReviewStep = 'idle' | 'choose' | 'confirm' | 'discard';
export interface ReviewUi {
  step: ReviewStep;
  event: string;
  edited: boolean;
}
export const blankReview = (): ReviewUi => ({ step: 'idle', event: '', edited: false });

export const EVENTS: [string, string][] = [
  ['COMMENT', 'Leave comments without approving or blocking.'],
  ['APPROVE', 'Approve the changes.'],
  ['REQUEST_CHANGES', 'Block the merge until changes are made.'],
];

/** Names a request on an item for the busy store; item ids repeat across ships. */
export const itemKey = (entry: Entry, verb: string): PendingKey => ['item', shipKey(entry), entry.id!, verb];

/** What an action on the open item is doing; `locked` is a refusal that cannot be retried. */
export interface Acting {
  busy: boolean;
  error: string;
  /** The note a refusal names, else ''. */
  note: string;
  locked: boolean;
  /** How many answers were refused, so that the same reason twice is shown twice. */
  refusals?: number;
  /** The last refused answer, for what it says can be done next. */
  refusal?: Extract<Result<unknown>, { ok: false }> | null;
  run: (verb: string, body: unknown, fold: (data: never) => string) => Promise<void>;
  clear: () => void;
}

export function useActing(entry: Entry, fold: (text: string) => void, lockedBy: (status: number | undefined, message: string) => boolean): Acting {
  const [state, setState] = useState<Pick<Acting, 'busy' | 'error' | 'note' | 'locked' | 'refusal' | 'refusals'>>({ busy: false, error: '', note: '', locked: false, refusal: null, refusals: 0 });
  const busy = useRef(false);
  return {
    ...state,
    clear: () => setState((s) => ({ ...s, error: '', note: '', refusal: null })),
    async run(verb, body, text) {
      if (busy.current) return;
      busy.current = true;
      setState((s) => ({ ...s, busy: true, error: '', note: '', refusal: null }));
      const r = await call<Record<string, unknown>>('POST', itemApi(entry, entry.id!, `/${verb}`), body, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
      busy.current = false;
      if (r.ok) return fold(text((r.data ?? {}) as never));
      setState((s) => ({ busy: false, error: r.error, note: r.note ?? '', locked: lockedBy(r.status, r.error), refusal: r, refusals: (s.refusals ?? 0) + 1 }));
    },
  };
}

function PrLine({ pr }: { pr: ReturnType<typeof prLink> }) {
  if (!pr) return null;
  return (
    <span class="inbox-pr">
      <a href={pr.href} target="_blank" rel="noopener noreferrer">
        {pr.label} ↗
      </a>
      <span class="inbox-host"> {pr.host}</span>
    </span>
  );
}

/** AdmiralBot's campaign draft: the modal's confirm step, then Create files the parent issue and Dismiss throws the draft away. */
export function CampaignDraftBody({ entry, acting, fold, createWith }: { entry: Entry; acting: Acting; fold: (text: string) => void; createWith?: (body: { repo: string; title: string; body: string }) => Promise<Result<unknown>> }) {
  const d = entry.item?.campaign_draft;
  const fleet = d?.fleet || entry.fleet?.key || '';
  const [filed, setFiled] = useState<Filed | null>(null);
  const [busy, setBusy] = useState(false);
  const here = useRef(true);
  useLayoutEffect(() => () => void (here.current = false), []);
  // The item's own Create follows the campaign here, not in the step: the Inbox push can unmount this Peek before the answer arrives.
  const create = createWith ?? (async (body: { repo: string; title: string; body: string }) => {
    const r = await call<{ campaign: { id: string; url: string } }>('POST', itemApi(entry, entry.id!, '/create'), body, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (r.ok) {
      void refreshCampaigns();
      const ref = refIn({ station: entry.station, fleet });
      rememberFleet(ref);
      go(campaignPath(r.data.campaign.id), `?fleet=${encodeURIComponent(ref)}`);
      return r;
    }
    // The Inbox push usually closes the Peek before this answer: the folded row is then the one place the engineer sees the filed parent.
    if (r.parent && !here.current) fold(`Filed ${r.parent} but did not follow it: ${r.error}`);
    return !r.ok && r.status === 409 && !r.parent ? { ...r, error: 'This draft is being created already. Wait a moment and try again.' } : r;
  });
  return (
    <div class="campaign-draft">
      <ConfirmStep
        fleet={{ station: entry.station, key: fleet }}
        start={{ title: d?.title ?? '', body: d?.body ?? '', drafted: { title: false, body: false }, note: '' }}
        filed={filed}
        onFiled={setFiled}
        onClose={() => {}}
        locked={acting.busy || acting.locked}
        onBusy={setBusy}
        onCreate={create}
        repoSeed={d?.repo ?? ''}
        autoFocus={false}
        foot={<Button label="Dismiss" pending={itemKey(entry, 'dismiss')} disabled={acting.locked || busy} onClick={() => acting.run('dismiss', {}, () => 'Dismissed')} />}
      />
    </div>
  );
}

/** A held routine run: Launch runs it now, Dismiss lets it pass. */
export function RoutineProposalBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  const p = entry.item?.routine_proposal;
  const expires = p?.expires_at ? new Date(p.expires_at) : null;
  return (
    <div class="routine-proposal">
      {p?.action ? <p class="line">{p.action}</p> : null}
      {p?.reason ? <p class="line">{p.reason}</p> : null}
      {expires && !Number.isNaN(expires.getTime()) ? <p class="line">Open until {expires.toLocaleString()}</p> : null}
      <Actions class="peek-actions">
        <Button label="Launch" variant="primary" pending={itemKey(entry, 'launch')} disabled={acting.locked} onClick={() => acting.run('launch', {}, () => 'Launched')} />
        <Button label="Dismiss" pending={itemKey(entry, 'dismiss')} disabled={acting.locked} onClick={() => acting.run('dismiss', {}, () => 'Dismissed')} />
      </Actions>
    </div>
  );
}

interface EventDetail extends ReviewerFields {
  summary: string;
  title: string;
  sender: string;
  link: string;
  dedupe_key?: string;
  metadata: boolean;
  mute_by: string[];
}

/** An Ask first outside event: the Lookout's summary, marked untrusted, with Launch, Dismiss and Mute rule. */
export function EventProposalBody({ entry, acting }: { entry: Entry; acting: Acting }) {
  const p = entry.item?.event_proposal;
  const [detail, setDetail] = useState<EventDetail | null>(null);
  const [missing, setMissing] = useState(false);
  const who = shipKey(entry);
  const held = useRef(entry);
  held.current = entry;
  useEffect(() => {
    let live = true;
    void call<EventDetail>('GET', itemApi(held.current, entry.id!, '/event')).then((r) => {
      if (!live) return;
      if (r.ok && r.data) setDetail(r.data);
      else setMissing(true);
    });
    return () => void (live = false);
  }, [who, entry.id]);
  const off = acting.busy || acting.locked;
  const expires = p?.expires_at ? new Date(p.expires_at) : null;
  return (
    <div class="routine-proposal event-proposal">
      <p class="inbox-eyebrow">Untrusted</p>
      {detail ? (
        <>
          <p class="line">{detail.summary}</p>
          {detail.sender ? <p class="line">From {detail.sender}</p> : null}
          {p?.tier ? <p class="line">Tier {p.tier}</p> : null}
          <ReviewerNoteView r={detail} />
          {detail.link.startsWith('https://') ? (
            <a href={detail.link} target="_blank" rel="noopener noreferrer">
              {detail.link} ↗
            </a>
          ) : null}
        </>
      ) : missing ? (
        <p class="line">The event's text is no longer available.</p>
      ) : null}
      {expires && !Number.isNaN(expires.getTime()) ? <p class="line">Open until {expires.toLocaleString()}</p> : null}
      <Actions class="peek-actions">
        <Button label="Launch" variant="primary" pending={itemKey(entry, 'launch')} disabled={acting.locked} onClick={() => acting.run('launch', {}, () => 'Launched')} />
        <Button label="Dismiss" pending={itemKey(entry, 'dismiss')} disabled={acting.locked} onClick={() => acting.run('dismiss', {}, () => 'Dismissed')} />
      </Actions>
      {detail && p?.fleet && p.routine ? <MuteRule disabled={off} target={{ fleet: { station: entry.station, key: p.fleet },routine: p.routine, sender: detail.sender, dedupe_key: detail.dedupe_key, mute_by: detail.mute_by }} /> : null}
    </div>
  );
}

export function Failure({ message }: { message: string }) {
  return message ? (
    <p class="inbox-error" role="alert">
      {message}
    </p>
  ) : null;
}

export function ReviewBody({ entry, ui, set, acting, submit, discard }: { entry: Entry; ui: ReviewUi; set: (p: Partial<ReviewUi>) => void; acting: Acting; submit: () => unknown; discard: () => unknown }) {
  const r = entry.item?.review;
  const pr = prLink(r?.pr_url);
  const off = acting.busy || acting.locked;
  const go = (step: ReviewStep, extra: Partial<ReviewUi> = {}) => {
    acting.clear();
    set({ step, ...extra });
  };
  return (
    <>
      <div class="inbox-summary">
        <span class="inbox-eyebrow">Summary</span>
        <MarkdownView src={typeof r?.summary === 'string' ? r.summary : ''} class="inbox-summary-text" />
      </div>
      <div class="inbox-prrow">
        <PrLine pr={pr} />
        <span class="inbox-hint">{r?.review_id === undefined ? 'Pending review, not yet submitted' : `Pending review #${String(r.review_id)}, not yet submitted`}</span>
      </div>
      {(ui.step === 'idle' || acting.locked) && (
        <div class="inbox-send-row">
          <Button label="Submit" variant="primary" disabled={off} onClick={() => go('choose')} />
          {pr && <Button label="Edit ↗" href={pr.files} external onClick={() => set({ edited: true })} />}
          <Button label="Discard" variant="danger" disabled={off} onClick={() => go('discard')} />
        </div>
      )}
      {ui.step === 'choose' && (
        <div class="inbox-ask" role="group" aria-label="Submit the review as">
          {EVENTS.map(([ev, desc]) => (
            <button key={ev} type="button" class="inbox-option" onClick={() => go('confirm', { event: ev })}>
              <span class="inbox-option-text">
                <span class="inbox-option-label">{ev}</span>
                <span class="inbox-option-desc">{desc}</span>
              </span>
            </button>
          ))}
          <Button local label="Cancel" onClick={() => go('idle')} />
        </div>
      )}
      {ui.step === 'confirm' && (
        <div class="inbox-ask confirm">
          <p>
            Submit this review as <b>{ui.event}</b>? It is posted to the PR as you.
          </p>
          <Actions class="inbox-send-row">
            <Button label={`Submit ${ui.event}`} variant="primary" pending={itemKey(entry, 'submit')} disabled={acting.locked} onClick={() => submit()} />
            <Button local label="Change" disabled={acting.locked} onClick={() => go('choose')} />
          </Actions>
        </div>
      )}
      {ui.step === 'discard' && (
        <div class="inbox-ask discard">
          <p>Discard this pending review? The draft comments are deleted from GitHub.</p>
          <Actions class="inbox-send-row">
            <Button label="Discard review" variant="danger" pending={itemKey(entry, 'discard')} disabled={acting.locked} onClick={() => discard()} />
            <Button local label="Keep it" disabled={acting.locked} onClick={() => go('idle')} />
          </Actions>
        </div>
      )}
      {acting.busy && (
        <p class="inbox-hint" role="status" aria-live="polite">
          Asking GitHub…
        </p>
      )}
    </>
  );
}

const VERDICT: Record<Verdict, string> = { agree: 'Agree', disagree: 'Disagree', unclear: 'Unclear' };
const DECISIONS = [
  ['Approve', 'approved'],
  ['Edit', 'edited'],
  ['Reject', 'rejected'],
] as const;

interface CardProps {
  card: FindingCard;
  n: number;
  d: Decisions;
  draft: string | undefined;
  setDraft: (text: string | undefined) => void;
  locked: boolean;
  changed: () => void;
}

function FindingCardView({ card, n, d, draft, setDraft, locked, changed }: CardProps) {
  const dec = d.decision(card.id);
  const shown = d.proposal(card.id);
  const press = (name: string) => {
    if (name === 'Approve') d.approve(card.id);
    else if (name === 'Reject') {
      setDraft(undefined);
      d.reject(card.id);
    } else setDraft(shown?.content ?? '');
    changed();
  };
  return (
    <section class="inbox-finding" aria-label={`Finding card ${n}`}>
      <div class="inbox-finding-head">
        <span class="inbox-kind">{VERDICT[card.verdict]}</span> <span class="inbox-source">{card.source}</span>
      </div>
      <MarkdownView tag="blockquote" src={card.quote} class="inbox-quote" />
      <span class="inbox-eyebrow">Why:</span>
      <MarkdownView src={card.reason} class="inbox-why" />
      {shown && (
        <div class="inbox-proposal">
          <span class="inbox-eyebrow">{shown.kind === 'reply' ? 'Proposed reply' : 'Proposed change'}</span>
          {draft === undefined ? (
            shown.kind === 'reply' ? (
              <MarkdownView src={shown.content} class="inbox-reply" />
            ) : (
              <pre class="inbox-pre">{shown.content}</pre>
            )
          ) : (
            <>
              <textarea class="inbox-note" aria-label={`Edit the proposal for card ${n}`} rows={5} value={draft} readOnly={locked} onInput={(e) => setDraft((e.target as HTMLTextAreaElement).value)} />
              <div class="inbox-send-row">
                <Button
                  label="Save"
                  variant="primary"
                  disabled={draft.trim() === '' || locked}
                  onClick={() => {
                    d.save(card.id, draft);
                    setDraft(undefined);
                    changed();
                  }}
                />
                <Button local label="Cancel" onClick={() => setDraft(undefined)} />
              </div>
            </>
          )}
        </div>
      )}
      {card.evidence.length > 0 && (
        <div class="inbox-evidence">
          <span class="inbox-eyebrow">Evidence</span>
          {card.evidence.map((e, i) => (
            <code key={i}>{e}</code>
          ))}
        </div>
      )}
      <div class="inbox-send-row" role="group" aria-label={`Decision for card ${n}`}>
        {DECISIONS.filter(([name]) => name !== 'Edit' || (shown && (shown.kind === 'diff' || shown.kind === 'reply'))).map(([name, value]) => (
          <Button local key={name} label={name} pressed={dec === value} disabled={locked} onClick={() => press(name)} />
        ))}
      </div>
    </section>
  );
}

/** The findings decisions and open edits; the open Peek holds them so they survive its conversation changing shape. */
export function useFindings(entry: Entry) {
  const made = useRef<{ cards: FindingCard[]; d: Decisions } | undefined>(undefined);
  if (!made.current) {
    const cards = readCards(entry.item?.findings?.cards);
    made.current = { cards, d: createDecisions(cards) };
  }
  const [, setRev] = useState(0);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  return { ...made.current, drafts, setDrafts, changed: () => setRev((n) => n + 1) };
}
export type Findings = ReturnType<typeof useFindings>;

export function FindingsBody({ entry, acting, state }: { entry: Entry; acting: Acting; state: Findings }) {
  const { cards, d, drafts, setDrafts, changed } = state;
  const pr = prLink(entry.item?.findings?.pr_url);
  const { decided, total } = d.progress();
  const open = Object.keys(drafts).length > 0;
  const off = acting.busy || acting.locked;
  const send = () => {
    if (!d.canSend() || open) return;
    const summary = d.summary();
    return acting.run('findings', d.payload(), () => summary);
  };
  return (
    <>
      <PrLine pr={pr} />
      {cards.map((c, i) => (
        <FindingCardView
          key={c.id}
          card={c}
          n={i + 1}
          d={d}
          draft={drafts[c.id]}
          setDraft={(text) =>
            setDrafts((m) => {
              const next = { ...m };
              if (text === undefined) delete next[c.id];
              else next[c.id] = text;
              return next;
            })
          }
          locked={off}
          changed={changed}
        />
      ))}
      <div class="inbox-send-row">
        <Button label="Send" variant="primary" pending={itemKey(entry, 'findings')} disabled={!d.canSend() || open || off} onClick={send} />
        <span class="inbox-progress">
          {decided} of {total} decided
        </span>
        {open && <span class="inbox-hint">Save or Cancel the open edit first.</span>}
      </div>
    </>
  );
}

const removeCopy = (kind: string | undefined, review: boolean) =>
  kind === 'drafting_ended'
    ? 'Remove this item from the inbox? The ship is already gone.'
    : kind === 'allow_rules'
    ? 'Remove this proposal? Nothing is added or skipped, so its rules can be proposed again.'
    : kind === 'consolidation'
    ? 'Remove this item? It counts as Drop: no crew notes change.'
    : kind === 'crew_notes'
    ? 'Remove this item? It counts as Drop: its notes are discarded.'
    : kind === 'mission'
      ? 'Remove this item? It counts as Drop: nothing is saved.'
      : kind === 'crew_member'
        ? 'Remove this item? It counts as Drop: its notes are discarded and the ad hoc file is deleted if unchanged.'
        : review
          ? 'Remove this review from the inbox? Nothing changes on GitHub: the pending review stays there.'
          : 'Remove this item from the inbox? The ship never gets an answer from here.';

/** Any item can leave the inbox unanswered; a review's draft stays on GitHub. */
export function RemoveRow({ entry, confirm, setConfirm, acting, fold = () => REMOVED_FOLD }: { entry: Entry; confirm: boolean; setConfirm: (on: boolean) => void; acting: Acting; fold?: (data: never) => string }) {
  const review = entry.item?.kind === 'review';
  const kind = entry.item?.kind;
  if (!confirm) {
    return (
      <div class="inbox-remove-row">
        <Button
          label="Remove from inbox"
          variant="quiet"
          onClick={() => {
            acting.clear();
            setConfirm(true);
          }}
        />
      </div>
    );
  }
  return (
    <div class="inbox-ask discard">
      <p>{removeCopy(kind, review)}</p>
      <Actions class="inbox-send-row">
        <Button label="Remove" variant="danger" pending={itemKey(entry, 'remove')} disabled={acting.locked} onClick={() => acting.run('remove', undefined, fold)} />
        <Button
          label={kind === 'crew_notes' || kind === 'crew_member' || kind === 'mission' || kind === 'allow_rules' || kind === 'consolidation' ? 'Cancel' : 'Keep it'}
          disabled={acting.locked}
          local
          onClick={() => {
            acting.clear();
            setConfirm(false);
          }}
        />
      </Actions>
    </div>
  );
}
