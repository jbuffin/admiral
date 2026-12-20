import { signal } from '@preact/signals';
import { fleetRef, refIn, refOf } from './fleetAddress';
import { useEffect, useId, useRef, useState } from 'preact/hooks';
import { fetchChatSession, sendChatMessage, setCampaignAutoMerge, fetchCampaign, followCampaign, setCampaignMaxShips, setCampaignOverride, setCampaignWorkRepo, unfollowCampaign, type Result } from './api';
import { Actions, Button } from './Button';
import { runPending } from './busy';
import { isRunning, runningFor } from './shipList';
import { useNow } from './useNow';
import {
  blockerLine,
  campaignMeta,
  canJoinSlice,
  childShipsKey,
  groupChildren,
  hasUnreadable,
  keepSelectable,
  labelsDisagree,
  overrideBody,
  safeHref,
  kindLabel,
  leaves,
  modeLabel,
  FAST_POLL_MS,
  nextPoll,
  SLOW_POLL_MS,
  shipOfChild,
  skillLabel,
  statusLabel,
  typeLabel,
  type Campaign,
  type CampaignNode,
  type Mode,
  type Row,
} from './campaign';
import { campaignFrom, campaignList, campaignsReadFrom, endedOpen, noteCampaign, refreshCampaigns, reorderCampaigns } from './campaignsLink';
import { useCardDrag } from './cardDrag';
import { AddCampaign } from './AddCampaign';
import { activeFleet, activeFleetAddress, activeFleetRef, fleetPaint, fleetPending, fleets, openableFleets } from './fleets';
import { Choice } from './Choice';
import { Icon } from './Icon';
import { Link } from './NavLink';
import { surfaceById } from './surfaces';
import { Failure } from './PeekItem';
import { IssueLabels } from './IssueLabels';
import { LaunchForm } from './LaunchDialog';
import { campaignPath, go } from './router';
import { bridgeSearch } from './peekLink';
import { usePollUntil } from './hooks/poll';
import { useWatch } from './hooks/watch';
import { Sheet } from './Sheet';
import { MessageSheet } from './ModuleActions';
import { commitmentMarks } from './chatSettings';
import { ships } from './shipsLink';
import { when } from './when';
import { shipPath, shipKey, otherStation } from './shipAddress';
import type { FleetAddress } from './fleetAddress';
import { onlyOn } from './stations';
import { OfflineFleet, StationPill } from './StationPill';

function Ring({ done, total }: { done: number; total: number }) {
  const r = 5.5;
  const c = 2 * Math.PI * r;
  const frac = total > 0 ? done / total : 0;
  return (
    <svg class="ring" width="15" height="15" viewBox="0 0 15 15" aria-hidden="true">
      <circle cx="7.5" cy="7.5" r={r} fill="none" stroke="var(--color-line2)" stroke-width="2" />
      <circle cx="7.5" cy="7.5" r={r} fill="none" stroke="var(--color-ok)" stroke-width="2" stroke-dasharray={`${frac * c} ${c}`} transform="rotate(-90 7.5 7.5)" />
    </svg>
  );
}

const search = (fleet: string) => `?fleet=${encodeURIComponent(fleet)}`;

function open(e: MouseEvent, c: Campaign) {
  if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  go(campaignPath(c.id), search(refIn(c)));
}

export const addOpen = signal(false);

// The digit is hidden from assistive tech so the link's name reads "2 ready, with you", not a bare number.
function ReadyBadge({ n }: { n: number }) {
  if (n <= 0) return null;
  return (
    <span class="camp-ready">
      <span aria-hidden="true">{n}</span>
      <span class="visually-hidden">{n} ready, with you</span>
    </span>
  );
}

function UnderwayCount({ n }: { n: number }) {
  if (n <= 0) return null;
  return (
    <span class="camp-underway">
      <span aria-hidden="true">{n}</span>
      <span class="visually-hidden">{n} underway</span>
    </span>
  );
}

// The mark before the skill's name; one place to change if the skill's own mark is wanted.
const SKILL_MARK = '/';

function draftingShips(fleet: string | undefined) {
  return ships.value.filter((s) => s.drafting && s.fleet === fleet);
}

function DraftingRows({ fleet, cls }: { fleet: string | undefined; cls: string }) {
  const here = draftingShips(fleet);
  // The shown fleet, not the ship's: a same-named fleet's ship must not switch fleets.
  const shown = search(activeFleetRef.value ?? '');
  if (here.length === 0) return null;
  return (
    <ul class="camp-list drafting-list">
      {here.map((s) => (
        <li key={shipKey(s)}>
          <a
            class={`${cls} drafting-row`}
            href={shipPath(s) + shown}
            onClick={(e) => {
              if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
              e.preventDefault();
              go(shipPath(s), shown);
            }}
          >
            <span class="drafting-dot" aria-hidden="true" />
            <span class="camp-name">Drafting a campaign</span>
            <span class="visually-hidden"> · </span>
            <span class="camp-meta">
              {s.skill ? `${SKILL_MARK}${s.skill} · ` : ''}
              {s.name}
            </span>
          </a>
        </li>
      ))}
    </ul>
  );
}

function CampaignSidebar() {
  const fleet = activeFleetRef.value;
  const mine = campaignList.value.filter((c) => refIn(c) === fleet);
  const active = mine.filter((c) => !c.ended);
  const ended = mine.filter((c) => c.ended).length;
  const here = typeof location === 'undefined' ? '' : location.pathname;
  return (
    <div class="camp-side">
      <DraftingRows fleet={activeFleet.value?.key} cls="camp-row" />
      <ul class="camp-list">
        {active.map((c) => (
          <li key={c.id}>
            <a class="camp-row" href={campaignPath(c.id) + search(refIn(c))} aria-current={here.endsWith(`/campaigns/${c.id}`) ? 'page' : undefined} onClick={(e) => open(e, c)}>
              <Ring done={c.progress.closed} total={c.progress.total} />
              <span class="camp-name">{c.title}</span>
              <span class="camp-meta">{campaignMeta(c)}</span>
              <ReadyBadge n={c.ready_with_you} />
            </a>
          </li>
        ))}
      </ul>
      {ended > 0 ? (
        <button
          type="button"
          class="camp-ended"
          onClick={() => {
            endedOpen.value = true;
            go('/app/campaigns', `?fleet=${encodeURIComponent(fleet ?? '')}`);
          }}
        >
          Ended ({ended})
        </button>
      ) : null}
    </div>
  );
}

function AddCampaignModal() {
  const fleet = activeFleetAddress.value;
  if (!addOpen.value || !fleet) return null;
  return <AddCampaign fleet={fleet} onClose={() => (addOpen.value = false)} />;
}

/** The desktop sidebar's Campaigns row and what follows it. */
export function CampaignsNav() {
  return (
    <>
      <div class="nav-row">
        <Link surface={surfaceById('campaigns')} class="nav-link">
          <Icon name="campaigns" />
          Campaigns
        </Link>
        <Button variant="quiet" icon label="Add campaign" expanded={addOpen.value} onClick={() => (addOpen.value = !addOpen.value)}>
          <Icon name="plus" size={14} />
        </Button>
      </div>
      <CampaignSidebar />
      <AddCampaignModal />
    </>
  );
}

/** The Campaigns surface: the followed campaigns of the fleet, or the ended ones; the phone also gets the Add campaign button. */
export function CampaignsList({ phone, title }: { phone: boolean; title: boolean }) {
  return (
    <OfflineFleet name="Campaigns" title={title}>
      <CampaignsFollowed phone={phone} title={title} />
    </OfflineFleet>
  );
}

function CampaignsFollowed({ phone, title }: { phone: boolean; title: boolean }) {
  const fleet = activeFleetRef.value;
  const mine = campaignList.value.filter((c) => refIn(c) === fleet);
  const ended = mine.filter((c) => c.ended);
  const showEnded = endedOpen.value;
  const list = showEnded ? ended : mine.filter((c) => !c.ended);
  const [error, setError] = useState('');
  const station = activeFleetAddress.value?.station;
  const unread = !showEnded && !!station && !campaignsReadFrom.value.includes(station);
  // The fleet a reorder was just tried on; only a station orders its own campaigns.
  const [refused, setRefused] = useState<string | null>(null);
  const sort = useCardDrag(async (ids) => {
    if (station) return;
    setError('');
    setError((await reorderCampaigns(ids)) ?? '');
  });
  // Another station's cards never lift: a try at it only says why.
  const press = (e: PointerEvent, id: string) => {
    if (!station) return sort.press(e, id);
    if (e.button === 0 && e.isPrimary && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) setRefused(activeFleetRef.value);
  };
  const key = (e: KeyboardEvent, id: string) => {
    if (!station) return sort.key(e, id);
    if (!e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) return;
    e.preventDefault();
    setRefused(activeFleetRef.value);
  };
  const held = showEnded ? undefined : sort.held;
  const shown = held ? [...list].sort((a, b) => (held.indexOf(a.id) + 1 || Infinity) - (held.indexOf(b.id) + 1 || Infinity)) : list;
  return (
    <main class="panel">
      {title ? <h1>Campaigns</h1> : null}
      {phone ? (
        <>
          <Button label="Add campaign" onClick={() => (addOpen.value = true)} />
          <AddCampaignModal />
        </>
      ) : null}
      <div class="camp-tabs">
        <Button label={`Following (${mine.length - ended.length})`} pressed={!showEnded} onClick={() => (endedOpen.value = false)} />
        <Button label={`Ended (${ended.length})`} pressed={showEnded} onClick={() => (endedOpen.value = true)} />
      </div>
      {showEnded ? null : <DraftingRows fleet={activeFleet.value?.key} cls="camp-card" />}
      {list.length === 0 && (showEnded || draftingShips(activeFleet.value?.key).length === 0) && !unread ? <p class="line">{showEnded ? 'No campaign has ended.' : 'Follow a campaign with Add campaign, or with Follow on an order.'}</p> : null}
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      <ul class={`camp-cards${showEnded || station ? '' : ' sortable'}${sort.lifted ? ' sorting' : ''}`} ref={sort.list}>
        {shown.map((c) => (
          <li key={c.id}>
            <a
              class="camp-card"
              href={campaignPath(c.id) + search(refIn(c))}
              draggable={false}
              data-card={c.id}
              data-lifted={sort.lifted === c.id ? '' : undefined}
              style={{ transform: sort.offset(c.id) ?? '' }}
              onPointerDown={showEnded ? undefined : (e) => press(e, c.id)}
              onKeyDown={showEnded ? undefined : (e) => key(e, c.id)}
              onClick={(e) => (!showEnded && sort.swallowed(e, c.id) ? e.preventDefault() : open(e, c))}
            >
              <Ring done={c.progress.closed} total={c.progress.total} />
              <span class="camp-name">{c.title}</span>
              <span class="camp-meta">{campaignMeta(c)}</span>
              <ReadyBadge n={c.ready_with_you} />
              <UnderwayCount n={c.counts.underway ?? 0} />
            </a>
          </li>
        ))}
      </ul>
      {/* Below the cards, so showing it on a press can't move the card under the finger. */}
      {station && !showEnded && refused === activeFleetRef.value ? (
        <p role="tooltip" class="menu-tip">
          {onlyOn(station)}
        </p>
      ) : null}
    </main>
  );
}

// The root's mode and skill come from its labels and change nothing a hand launch does, so its sheet only reads them.
function Detail({ campaign, node, canStart, onClose, onLaunch, onSaved }: { campaign: Campaign; node: CampaignNode; canStart: boolean; onClose: () => void; onLaunch: (how: { startAnyway: boolean; another?: boolean }) => void; onSaved: (c: Campaign) => void }) {
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const saveOverride = async (mode: Mode | null) => {
    setError('');
    setBusy(true);
    const r = await setCampaignOverride<Campaign>({ station: campaign.station, id: campaign.id }, overrideBody(node, mode));
    setBusy(false);
    if (!r.ok) return setError(r.error);
    onSaved(r.data);
  };
  const status = node.status ?? 'ready';
  const canLaunch = canStart && !campaign.ended && (status === 'ready' || status === 'claimed-no-ship');
  // A child held on another station names no local ship, even one of the same name.
  const ship = status === 'underway' && !node.ship_station ? (shipOfChild(node, ships.value, campaign.station) ?? ships.value.find((s) => otherStation(s) === campaign.station && (s.name === node.ship || s.session === node.ship))) : undefined;
  const canLaunchAnother = (!!ship || (status === 'underway' && !!node.ship_station)) && canStart && !campaign.ended;
  return (
    <Sheet label={node.title} onClose={onClose}>
      <Actions class="detail">
        <p class="mono">
          {node.repo ? `${node.repo}#${node.number}` : `#${node.number}`} · {statusLabel(status)}
          {node.ship ? ` · ${node.ship}` : ''}
          {node.ship_station ? ` on ${node.ship_station}` : ''}
        </p>
        <IssueLabels labels={node.labels} />
        {safeHref(node.url) ? (
          <a href={safeHref(node.url)!} target="_blank" rel="noopener noreferrer">
            Open the issue on GitHub
          </a>
        ) : null}
        {(node.blockers ?? []).length > 0 ? (
          <div>
            <h3 class="detail-head">Waits on</h3>
            <ul class="blockers">
              {node.blockers!.map((b) => {
                const l = blockerLine(b);
                return (
                  <li key={b.url + l.text}>
                    {l.kind === 'link' && safeHref(l.url) ? (
                      <a href={safeHref(l.url)!} target="_blank" rel="noopener noreferrer">
                        {l.text}
                      </a>
                    ) : (
                      <span class={l.kind === 'note' ? 'muted' : undefined}>{l.text}</span>
                    )}
                  </li>
                );
              })}
            </ul>
          </div>
        ) : null}
        <p>
          {modeLabel(node.mode ?? 'with-you')} · {skillLabel(node.default_skill)}
        </p>
        {status !== 'done' && node !== campaign.root ? (
          <>
            <Choice
              legend="Mode"
              help="With you waits for you, one at a time per fleet. Without you can start on its own while AdmiralBot works the campaign."
              values={['with-you', 'without-you'] as Mode[]}
              value={node.mode ?? 'with-you'}
              label={modeLabel}
              disabled={busy}
              onPick={saveOverride}
            />
            {labelsDisagree(node) ? (
              <p class="note">
                Labels say {modeLabel(labelsDisagree(node)!)}.{' '}
                <Button variant="link" class="use-labels" label="Use labels" disabled={busy} onClick={() => saveOverride(null)} />
              </p>
            ) : null}
          </>
        ) : null}
        {error ? (
          <p class="alert" role="alert">
            {error}
          </p>
        ) : null}
        {canLaunch || canLaunchAnother ? <p class="note">A launch from here runs with you watching, with autopilot off.</p> : null}
        <div class="actions">
          <Button label="Close" onClick={onClose} />
          {canLaunchAnother ? <Button label="Launch another ship" onClick={() => onLaunch({ startAnyway: false, another: true })} /> : null}
          {ship ? (
            <Button
              variant="primary"
              label="Open bridge"
              href={shipPath(ship) + bridgeSearch(refIn(ship))}
              onClick={(e) => {
                if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                go(shipPath(ship), bridgeSearch(refIn(ship)));
              }}
            />
          ) : null}
          {canLaunch ? <Button variant="primary" label={status === 'claimed-no-ship' ? 'Start anyway' : 'Launch'} onClick={() => onLaunch({ startAnyway: status === 'claimed-no-ship' })} /> : null}
        </div>
      </Actions>
    </Sheet>
  );
}

function stateOf(r: Row, ship: string | undefined, ended: boolean, clock: string): string {
  const n = r.node;
  const running = clock ? ` · ${clock}` : '';
  if (n.status === 'done') return 'closed';
  if (n.status === 'blocked') return '';
  if (n.status === 'underway' && n.ship_station) return `Underway · ${n.ship ?? ''} on ${n.ship_station}${running}`;
  if (n.status === 'underway') return `Underway · ${ship ?? n.ship ?? ''}${running}`;
  if (ship) return `Underway · ${ship}${running}`;
  if (ended) return '';
  return n.status === 'claimed-no-ship' ? 'Start anyway' : 'Start';
}

function WorkRepo({ campaign, onSaved }: { campaign: Campaign; onSaved: (c: Campaign) => void }) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(campaign.work_repo);
  const [error, setError] = useState('');
  const workRepoKey = ['campaign', campaign.id, 'work-repo'] as const;
  const save = async () => {
    const r = await setCampaignWorkRepo<Campaign>({ station: campaign.station, id: campaign.id }, text.trim());
    if (!r.ok) return setError(r.error);
    setError('');
    setEditing(false);
    onSaved(r.data);
  };
  if (!editing)
    return (
      <button type="button" class="pill mono" onClick={() => setEditing(true)}>
        {campaign.work_repo ? campaign.work_repo.replace(/^https?:\/\//, '') : 'Set work repo'}
      </button>
    );
  return (
    <span class="work-repo">
      <input
        type="text"
        aria-label="Work repo"
        value={text}
        placeholder="github.com/owner/repo"
        onInput={(e) => setText((e.target as HTMLInputElement).value)}
        onKeyDown={(e) => e.key === 'Enter' && void runPending(workRepoKey, save)}
      />
      <Button label="Save work repo" pending={workRepoKey} onClick={save} />
      {error ? (
        <span class="alert" role="alert">
          {error}
        </span>
      ) : null}
    </span>
  );
}

function MaxShips({ campaign, onSaved }: { campaign: Campaign; onSaved: (c: Campaign) => void }) {
  const own = campaign.max_ships == null ? '' : String(campaign.max_ships);
  const [text, setText] = useState(own);
  const [error, setError] = useState('');
  const key = ['campaign', campaign.id, 'max-ships'] as const;
  const send = async (value: number | null) => {
    const r = await setCampaignMaxShips<Campaign>({ station: campaign.station, id: campaign.id }, value);
    if (!r.ok) return setError(r.error);
    setError('');
    onSaved(r.data);
  };
  // An empty field saves nothing: only "Use default" clears the campaign's own Ships per campaign.
  const save = async () => (text.trim() ? send(Number(text)) : undefined);
  return (
    <div class="max-ships">
      <label>
        Ships per campaign
        <input
          type="number"
          inputMode="numeric"
          min={1}
          max={100}
          value={text}
          placeholder={String(campaign.max_ships_default ?? '')}
          onInput={(e) => setText((e.target as HTMLInputElement).value)}
          onKeyDown={(e) => e.key === 'Enter' && void runPending(key, save)}
        />
      </label>
      <Button label="Save ships per campaign" pending={key} onClick={save} />
      <Button variant="quiet" label={`Use default (${campaign.max_ships_default ?? ''})`} disabled={campaign.max_ships == null} pending={[...key, 'default']} onClick={() => send(null)} />
      {error ? (
        <span class="alert" role="alert">
          {error}
        </span>
      ) : null}
    </div>
  );
}

function CampaignAutoMerge({ fleet, commitment, onSaved }: { fleet: FleetAddress; commitment: { id: string; auto_merge?: boolean }; onSaved: (on: boolean) => void }) {
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);
  const busy = useRef(false);
  const on = !!commitment.auto_merge;
  const id = useId();
  const labelId = `${id}-label`;
  const hintId = `${id}-hint`;
  const toggle = async () => {
    if (busy.current) return;
    busy.current = true;
    setError('');
    setStale(false);
    const r = await setCampaignAutoMerge(fleet, commitment.id, !on);
    busy.current = false;
    if (r.ok) {
      onSaved(r.data.auto_merge);
      return;
    }
    const refused = r.status === 403;
    setStale(refused);
    setError(refused ? 'Admiral restarted, reload to change auto-merge' : r.error);
  };
  return (
    <div class="pr-auto">
      <div class="set">
        <div class="t">
          <span id={labelId} class="label">
            Auto-merge
          </span>
          <span id={hintId}>Merges the PRs this campaign's ships opened, once GitHub allows it and checks pass. It uses each repository's merge method, which you set beside Merge on a ship's PR.</span>
        </div>
        <button type="button" class="switch" role="switch" aria-checked={on} aria-labelledby={labelId} aria-describedby={hintId} onClick={() => void toggle()}>
          <span class="track" aria-hidden="true" />
        </button>
      </div>
      {error ? (
        <div class="peek-form">
          {stale ? <Button label="Reload" onClick={() => location.reload()} /> : null}
          <Failure message={error} />
        </div>
      ) : null}
    </div>
  );
}

// The button sends the chat message an engineer would type; AdmiralBot then records the commitment with its own tool call.
function WorkOnThis({ campaign, workRef, again, onSent }: { campaign: Campaign; workRef: string; again: boolean; onSent: () => void }) {
  const [autoMerge, setAutoMerge] = useState(false);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState<string | null>(null);
  const [notReady, setNotReady] = useState(false);
  const [error, setError] = useState('');
  const sending = useRef(false);
  const id = useId();
  const labelId = `${id}-label`;
  const hintId = `${id}-hint`;
  const address = { station: campaign.station, key: campaign.fleet };
  const chatHref = `/app/chat?fleet=${encodeURIComponent(fleetRef(address))}`;
  const text = `work on ${workRef}${autoMerge ? ' with auto-merge on' : ''}`;

  // An answer that lands after the page left this campaign, or this form unmounted, changes nothing.
  const live = useRef(true);
  useWatch(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  });

  const send = async (message: string) => {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setError('');
    setNotReady(false);
    // Never starts the chat: a chat that is not up yet is set up on its own screen.
    const state = await fetchChatSession<{ running?: boolean; error?: string }>(address);
    let ok = false;
    if (!state.ok) setError(state.error);
    else if (!state.data.running || state.data.error) setNotReady(true);
    else {
      const r = await sendChatMessage(address, { text: message });
      ok = r.ok;
      if (!r.ok) {
        if (r.status === 409) setNotReady(true);
        else setError(r.error);
      }
    }
    sending.current = false;
    if (!live.current) return;
    setBusy(false);
    setAsking(false);
    if (!ok) return;
    setSent(message);
    onSent();
  };

  const chatLink = (
    <a
      href={chatHref}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go('/app/chat', `?fleet=${encodeURIComponent(fleetRef(address))}`);
      }}
    >
      Open the chat
    </a>
  );

  if (sent !== null) {
    return (
      <p class="meta">
        Sent to AdmiralBot. {chatLink}
        {again ? <Button variant="quiet" label="Send again" busy={busy} onClick={() => send(sent)} /> : null}
        {error ? <Failure message={error} /> : null}
        {notReady ? (
          <span class="alert" role="alert">
            {' '}
            AdmiralBot's chat isn't ready yet. Open the chat to set it up.
          </span>
        ) : null}
      </p>
    );
  }
  return (
    <div class="pr-auto">
      <p class="meta">Admiral is only following this campaign; AdmiralBot isn't working on it. Tell AdmiralBot "work on {workRef}" to start.</p>
      <div class="set">
        <div class="t">
          <span id={labelId} class="label">
            Auto-merge
          </span>
          <span id={hintId}>Merges the PRs this campaign's ships opened, once GitHub allows it and checks pass.</span>
        </div>
        <button type="button" class="switch" role="switch" aria-checked={autoMerge} aria-labelledby={labelId} aria-describedby={hintId} onClick={() => setAutoMerge(!autoMerge)}>
          <span class="track" aria-hidden="true" />
        </button>
      </div>
      <Button label="Tell AdmiralBot to work on this" variant="primary" onClick={() => setAsking(true)} />
      {notReady ? (
        <p class="alert" role="alert">
          AdmiralBot's chat isn't ready yet. Open the chat to set it up. {chatLink}
        </p>
      ) : null}
      {error ? <Failure message={error} /> : null}
      {asking ? <MessageSheet label="Tell AdmiralBot to work on this" text={text} busy={busy} changed={false} onClose={() => setAsking(false)} onConfirm={() => void send(text)} /> : null}
    </div>
  );
}

export function CampaignPage({ id, title }: { id: string; title: boolean }) {
  const [campaign, setCampaign] = useState<Campaign | null>(null);
  const [missing, setMissing] = useState('');
  const [pickedUrl, setPickedUrl] = useState('');
  const [launching, setLaunching] = useState<{ node: CampaignNode; startAnyway: boolean; another?: boolean; slice?: CampaignNode[] } | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [refreshFailed, setRefreshFailed] = useState(false);
  const [followChangeError, setFollowChangeError] = useState('');
  const [doneOpen, setDoneOpen] = useState(false);
  const fastSince = useRef<number | null>(null);
  // Set when the engineer has just told AdmiralBot to work on this: reads stay fast until the commitment shows or a minute passes.
  const waitingSince = useRef<number | null>(null);
  const [waitOver, setWaitOver] = useState(false);
  usePollUntil(
    () => {
      if (waitingSince.current === null || Date.now() - waitingSince.current < SLOW_POLL_MS) return false;
      setWaitOver(true);
      return true;
    },
    [],
    { everyMs: 1000, active: waitingSince.current !== null && !waitOver },
  );
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // Replaced when the page moves on, so an answer for the campaign it left is dropped.
  const run = useRef<object>({});
  // The id alone doesn't say whose campaign this is: '' is this station, null not known yet.
  const from = fleetPending.value ? null : (activeFleetAddress.value?.station ?? '');

  const stillWaiting = () => waitingSince.current !== null && Date.now() - waitingSince.current < SLOW_POLL_MS;

  const load = async () => {
    if (from === null) return;
    const mine = run.current;
    const r = await fetchCampaign<Campaign>({ station: from || undefined, id });
    if (mine !== run.current) return;
    clearTimeout(timer.current);
    if (!r.ok) {
      setMissing(r.error);
      setRefreshFailed(true);
      timer.current = setTimeout(() => void load(), stillWaiting() ? FAST_POLL_MS : SLOW_POLL_MS);
    } else {
      setMissing('');
      setRefreshFailed(false);
      setCampaign(campaignFrom(r.data, from));
      noteCampaign(r.data, from);
      if (r.data.reading) fastSince.current ??= Date.now();
      else fastSince.current = null;
      const waiting = !r.data.commitment && stillWaiting();
      if (r.data.commitment) {
        waitingSince.current = null;
        setWaitOver(false);
      }
      timer.current = setTimeout(() => void load(), waiting ? FAST_POLL_MS : nextPoll({ reading: r.data.reading, fastForMs: fastSince.current ? Date.now() - fastSince.current : 0 }));
    }
  };
  const waitForCommitment = () => {
    waitingSince.current = Date.now();
    setWaitOver(false);
    void load();
  };

  useEffect(() => {
    setCampaign(null);
    waitingSince.current = null;
    setWaitOver(false);
    void load();
    return () => {
      run.current = {};
      clearTimeout(timer.current);
    };
  }, [id, from]);

  const children = leaves(campaign?.root);
  const shipsKey = childShipsKey(campaign?.root ? [campaign.root, ...children] : children, ships.value, campaign?.station);
  const first = useRef(true);
  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    void load();
  }, [shipsKey]);

  const fleet = openableFleets.value.find((f) => campaign && refOf(f) === refIn(campaign));
  const canStart = !!fleet && fleet.docks.length > 0;
  const sliceCtx = { ended: !!campaign?.ended, canStart, station: campaign?.station };
  const checked = keepSelectable(selected, children, sliceCtx, ships.value);
  useEffect(() => {
    if (checked.length !== selected.length) setSelected(checked);
  }, [checked.join(',')]);

  if (!campaign) {
    return (
      <main class="panel">
        <p class="line">{missing || 'Reading the campaign…'}</p>
      </main>
    );
  }

  const groups = campaign.root ? groupChildren(campaign.root) : [];
  const { closed, total } = campaign.progress;
  const localShip = (n: CampaignNode) => (n.ship_station ? undefined : shipOfChild(n, ships.value, campaign.station));
  const shipName = (n: CampaignNode) => localShip(n)?.name;
  const now = useNow();
  const clockOf = (n: CampaignNode) => {
    const s = localShip(n);
    return s && isRunning(s) ? runningFor(s.launched, now) : '';
  };
  const unreadable = hasUnreadable(campaign.root);
  const kind = kindLabel(campaign.root?.labels);
  const picked = [campaign.root, ...children].find((c) => c?.url === pickedUrl) ?? null;
  const toggle = (url: string) => setSelected(checked.includes(url) ? checked.filter((u) => u !== url) : [...checked, url]);

  // A write's answer never says whose campaign it is, so the station it was read from stays.
  const saved = (c: Campaign) => setCampaign({ ...campaign, ...c, station: campaign.station, root: c.root ?? campaign.root });

  const changeFollow = async (send: () => Promise<Result<Campaign>>) => {
    setFollowChangeError('');
    const r = await send();
    if (!r.ok) setFollowChangeError(r.error);
    else {
      setCampaign(campaignFrom({ ...r.data, root: r.data.root ?? campaign.root }, campaign.station));
      noteCampaign(r.data, campaign.station);
      void refreshCampaigns();
    }
  };

  const unfollow = () => changeFollow(() => unfollowCampaign<Campaign>({ station: campaign.station, id: campaign.id }));
  const followAgain = () => changeFollow(() => followCampaign<Campaign>({ reference: campaign.url, ...(campaign.station && { fleet: campaign.fleet }) }, campaign.station));

  const rootHref = safeHref(campaign.url);
  const ref = `${campaign.repo.replace(/^https?:\/\//, '')}#${campaign.number}`;
  const [workHost, ...workPath] = campaign.repo.replace(/^https?:\/\//, '').split('/');
  const workRef = workHost.toLowerCase() === 'github.com' ? `${workPath.join('/')}#${campaign.number}` : campaign.url;
  const heading = campaign.root ? (
    <button type="button" class="camp-title-open" onClick={() => setPickedUrl(campaign.root!.url)}>
      {campaign.title}
    </button>
  ) : (
    campaign.title
  );

  return (
    <main class="panel camp-page">
      <div class="camp-bar">
        <a
          href={`/app/campaigns${search(refIn(campaign))}`}
          class="crumb"
          onClick={(e) => {
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            endedOpen.value = campaign.ended;
            go('/app/campaigns', search(refIn(campaign)));
          }}
        >
          Campaigns
        </a>
        {rootHref ? (
          <a class="mono muted issue-link" href={rootHref} target="_blank" rel="noopener noreferrer">
            {ref}
          </a>
        ) : (
          <span class="mono muted">{ref}</span>
        )}
        {fleet ? (
          <span class="pill">
            <span class="dot" style={{ background: fleetPaint(fleet).fill }} aria-hidden="true" />
            {fleet.name}
          </span>
        ) : null}
        {campaign.ended ? <span class="pill ended">Ended</span> : null}
        <WorkRepo campaign={campaign} onSaved={saved} />
        {!campaign.ended ? (
          <Button variant="quiet" label="Unfollow" pending={['campaign', campaign.id, 'unfollow']} onClick={unfollow} />
        ) : campaign.end_reason === 'unfollowed' ? (
          <Button variant="quiet" label="Follow again" pending={['campaign', campaign.id, 'follow']} onClick={followAgain} />
        ) : null}
      </div>
      <p class="kind">{kind}</p>
      {title ? <h1>{heading}</h1> : <h2 class="camp-title">{heading}</h2>}
      <div class="progress" role="img" aria-label={`${closed} of ${total} done`}>
        <span style={{ width: `${total > 0 ? (closed / total) * 100 : 0}%` }} />
      </div>
      <p class="meta">
        {closed} of {total} done · {campaign.ready_with_you} ready, with you · {campaign.ready_without_you} ready, without you · {campaign.counts?.blocked ?? 0} blocked · {campaign.counts?.underway ?? 0} underway
      </p>
      <p class="meta">
        {campaign.reading ? 'Reading the tree…' : campaign.last_read ? `Last read ${when(campaign.last_read)}` : 'Not read yet'}
      </p>
      {!campaign.ended ? <MaxShips key={`${campaign.id}:${campaign.max_ships ?? ''}`} campaign={campaign} onSaved={saved} /> : null}
      {campaign.commitment ? (
        <p class="meta">{['AdmiralBot is working on this campaign', ...commitmentMarks(campaign.commitment)].join(' · ')}</p>
      ) : !campaign.ended ? (
        <WorkOnThis campaign={campaign} workRef={workRef} again={waitOver} onSent={waitForCommitment} />
      ) : null}
      {campaign.commitment ? (
        <CampaignAutoMerge
          key={campaign.commitment.id}
          fleet={{ station: campaign.station, key: campaign.fleet }}
          commitment={campaign.commitment}
          onSaved={(on) => setCampaign((c) => (c?.commitment ? { ...c, commitment: { ...c.commitment, auto_merge: on } } : c))}
        />
      ) : null}
      {followChangeError ? (
        <p class="alert" role="alert">
          {followChangeError}
        </p>
      ) : null}
      {refreshFailed ? <p class="note">Couldn't refresh; showing the last read.</p> : null}
      {campaign.read_error ? (
        <p class="alert" role="alert">
          The last read failed: {campaign.read_error}
        </p>
      ) : null}
      {unreadable ? <p class="note">Some sub-issues couldn't be read, so this list may be short.</p> : null}
      {groups.map((g) => {
        const folded = g.key === 'done' && !doneOpen;
        const joinable = new Set(g.rows.filter((r) => canJoinSlice(r.node, sliceCtx, ships.value)).map((r) => r.node.url));
        return (
          <section key={g.key} class="camp-group" aria-labelledby={`cg-${g.key}`}>
            <h2 id={`cg-${g.key}`} class="group-head">
              {g.key === 'done' ? (
                <button type="button" class="group-toggle" aria-expanded={doneOpen} onClick={() => setDoneOpen(!doneOpen)}>
                  <span class={`fold-chevron${doneOpen ? ' open' : ''}`}>
                    <Icon name="chevron" size={14} />
                  </span>
                  {g.title} <span class="count">{g.rows.length}</span>
                </button>
              ) : (
                <>
                  {g.title} <span class="count">{g.rows.length}</span>
                </>
              )}
              {g.note ? <span class="group-note">{g.note}</span> : null}
            </h2>
            {folded ? null : (
              <ul class="ti-list">
                {g.rows.map((r) => {
                  const ship = shipName(r.node);
                  const blockers = (r.node.blockers ?? []).map((b) => b.title || b.url);
                  return (
                    <li key={r.node.url} class="ti-row">
                      {joinable.has(r.node.url) ? (
                        <label class="ti-pick">
                          <input type="checkbox" aria-label={r.node.title} checked={checked.includes(r.node.url)} onChange={() => toggle(r.node.url)} />
                        </label>
                      ) : joinable.size > 0 ? (
                        // An empty cell keeps the group's columns lined up with the rows that have a checkbox.
                        <span class="ti-pick" aria-hidden="true" />
                      ) : null}
                      {safeHref(r.node.url) ? (
                        <a class="mono ti-num ti-num-link" href={safeHref(r.node.url)!} target="_blank" rel="noopener noreferrer" aria-label={`Open issue #${r.node.number} on GitHub`}>
                          #{r.node.number}
                        </a>
                      ) : (
                        <span class="mono ti-num ti-num-link">#{r.node.number}</span>
                      )}
                      <button type="button" class="ti" onClick={() => setPickedUrl(r.node.url)}>
                        <span class="ti-type">{typeLabel(r.node.labels)}</span>
                        <span class="ti-main">
                          <span class="ti-title">
                            {r.prefix ? <span class="muted">{r.prefix} / </span> : null}
                            {r.node.title}
                          </span>
                          {ship && !['done', 'blocked'].includes(r.node.status ?? '') ? <StationPill ship={localShip(r.node)!} /> : null}
                          {blockers.length > 0 ? <span class="ti-sub">Waits on {blockers.join(', ')}</span> : null}
                        </span>
                        <span class="ti-state">
                          {stateOf(r, ship, campaign.ended, clockOf(r.node))}
                          {!['ready', 'underway'].includes(r.node.status ?? '') && r.node.mode ? <span class="ti-mode">{r.node.mode === 'with-you' ? 'with you' : 'without you'}</span> : null}
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
            {g.key === 'ready-without-you' && checked.length >= 2 ? (
              <div class="slice-bar">
                <Button variant="primary" label={`Launch slice (${checked.length})`} onClick={() => setLaunching({ node: children.find((c) => c.url === checked[0])!, startAnyway: false, slice: checked.map((u) => children.find((c) => c.url === u)!) })} />
                <Button variant="quiet" label="Clear" onClick={() => setSelected([])} />
              </div>
            ) : null}
          </section>
        );
      })}
      {picked ? (
        <Detail
          campaign={campaign}
          node={picked}
          canStart={canStart}
          onClose={() => setPickedUrl('')}
          onLaunch={(how) => {
            setLaunching({ node: picked, ...how });
            setPickedUrl('');
          }}
          onSaved={(c) => {
            saved(c);
            noteCampaign(c, campaign.station);
          }}
        />
      ) : null}
      {launching && fleet && fleet.docks.length > 0 ? (
        <LaunchForm
          fleet={fleet}
          campaign={{ campaignId: campaign.id, url: launching.node.url, ...(launching.slice && { issues: launching.slice.map((c) => c.url) }), title: launching.slice ? `${launching.slice.length} children: ${launching.node.title}` : launching.node.title, mode: launching.node.mode ?? 'with-you', skill: launching.node.skill, ...(!launching.slice && { labels: launching.node.labels }), startAnyway: launching.startAnyway, another: launching.another }}
          onClose={() => setLaunching(null)}
          onLaunched={() => {
            if (launching.slice) setSelected([]);
            void load();
          }}
        />
      ) : null}
    </main>
  );
}
