import { LostNotes, LostShipButtons, lostGoneTitle } from './lostActions';
import { useEffect, useRef, useState } from 'preact/hooks';
import { call, SLOW_TIMEOUT_MS, type CrewBoat, type Ship } from './api';
import { cardFor } from './answerCard';
import { DraftingEndedBody } from './PeekDraftingEnded';
import { useFocusWhenLost } from './hooks/focus';
import { InboxTitle } from './InboxTitle';
import { Composer, useComposer } from './Composer';
import { ConversationView } from './ConversationView';
import { fleetSearch } from './fleets';
import { refIn } from './fleetAddress';
import type { Entry } from './inbox';
import { rowShip, rowShipTitle, rowTitle, rowVerb, rowVia, titleLines } from './inboxRow';
import { REMOVED_FOLD, discardFold, lockedBy, submitFold } from './itemActions';
import { Actions, Button, ReasonContext } from './Button';
import { ContextView } from './ContextView';
import { AllowRulesBody } from './PeekAllowRules';
import { CrewMemberBody, CrewNotesBody, MissionBody, isCrewKind, type MemberStep, readCrew, useCrewNotes } from './PeekCrew';
import { crewRemoveFold, readMission } from './crewItems';
import { CrewPlanBody, useCrewPlan } from './PeekCrewPlan';
import { blankReview, CampaignDraftBody, EventProposalBody, FindingsBody, RoutineProposalBody, useFindings, Failure, RemoveRow, ReviewBody, type ReviewUi, useActing } from './PeekItem';
import { MergeBody } from './PeekMerge';
import { RiskUnacceptedBody } from './PeekRisk';
import { ReReviewBody } from './ReReview';
import { LostBody } from './PeekLost';
import { PeekQuestions } from './PeekQuestions';
import { ConsolidationBody } from './PeekConsolidate';
import { EVENTS } from './PeekItem';
import type { KeyAct } from './peekKeys';
import { bridgeSearch } from './peekLink';
import { go, surfacePath } from './router';
import { targetFor, useShipConversation } from './ShipView';
import { CrewTerminalWaits } from './TerminalWaiting';
import { lastTurn } from './turns';
import { useReadySeenOnLeave, useSeenOnLeave } from './seen';
import { chats, offlineStation, ships, shipsLoaded } from './shipsLink';
import { SURFACES } from './surfaces';
import { type AnswerBody, answeredQuestion, blankDraft, choose, foldText, pickOf, type Draft } from '../questions';
import { shipPath, itemApi, shipKey, shipAt, canTellLocal } from './shipAddress';
import { offlineReason, relayReason } from './stations';

export const isChatSession = (session: string) => session.startsWith('_chat');
const GONE = 'This question expired or was dismissed.';
const ANSWERED = 'This question was already answered.';
// Resume keeps the ship's inbox; a fresh start clears it.
const LOST_QUESTION = {
  resume: 'This ship is lost, so it can’t take an answer until it’s back.',
  fresh: 'This ship is lost, so it can’t take an answer. Relaunching it fresh drops this question.',
  none: 'This ship is lost and can’t come back, so this question can’t be answered.',
};
const inboxSurface = SURFACES.find((s) => s.id === 'inbox')!;
/** The open Peek's answer to a key the Inbox heard; the Inbox owns the listener. */
export const peekKeys: { current: ((a: KeyAct) => void) | null } = { current: null };

const toList = () => go(surfacePath(inboxSurface), fleetSearch.value);

/** The ship's last turn with its card and message box; a file item's form sits between the turn and the box. */
function ShipTurn({ ship, boat, fleetKey, item, primary, children }: { ship: Ship; boat?: CrewBoat; fleetKey?: string; item: boolean; primary: boolean; children?: preact.ComponentChildren }) {
  const { conv, loadOlder } = useShipConversation(ship, boat);
  const target = targetFor(ship, boat, conv);
  const box = useComposer(target, conv);
  // Only what the chat shows is cut; the card and the box read the whole conversation.
  const shown = { ...conv, items: lastTurn(conv.items), more: false };
  const readable = conv.state === 'ok';
  const openTerminal = (crew?: string) => go(shipPath(ship), bridgeSearch(fleetKey, 'terminal', crew));
  const crewWaits =
    !boat && ship.crew.some((b) => b.terminal) ? (
      <div class="crew-waits">
        <CrewTerminalWaits ship={ship} open={openTerminal} />
      </div>
    ) : null;
  if (item && !readable)
    return (
      <>
        {crewWaits}
        {children}
      </>
    );
  return (
    <>
      {crewWaits}
      <div class="convo-area">
        <ConversationView
          conv={shown}
          harness={(boat ?? ship).harness}
          card={item ? { kind: 'none' } : cardFor(ship, boat, conv)}
          ship={ship}
          crew={boat?.name}
          anchored={boat ? boat.status === 'anchored' : ship.status === 'anchored' || ship.status === 'lost'}
          working={(boat ?? ship).status === 'underway'}
          noneTitle={boat ? 'No conversation for this boat' : undefined}
          goneTitle={lostGoneTitle(ship)}
          openTerminal={() => openTerminal(boat?.name)}
          loadOlder={loadOlder}
        />
      </div>
      {children}
      <Composer target={target} box={box} primary={primary} />
    </>
  );
}

/** back leaves Peek for the surface that opened it; the Inbox when none is given. */
/** `primary` makes its message box take an unfocused paste; a page with another primary box leaves it off. */
export function Peek({ entry, fold, back, gone = false, primary = false, onBridge = false }: { entry: Entry; fold: (text: string) => void; back?: { href: string; go: () => void }; gone?: boolean; primary?: boolean; onBridge?: boolean }) {
  const ship = shipAt(ships.value, entry);
  // Without this station's ID a local ship can be missing from the lookup, so nothing is called gone yet.
  const settled = shipsLoaded.value && canTellLocal(ships.value);
  const boat = entry.crew ? ship?.crew.find((b) => b.name === entry.crew!.name) : undefined;
  const key = entry.fleet?.key ?? ship?.fleet;
  const fleetKey = key && refIn({ station: entry.station, fleet: key });
  const item = entry.type === 'item';
  const title = rowTitle(entry);
  const shipTitle = rowShipTitle(entry);
  const question = entry.item?.kind === 'question';
  const lostQuestion = question && ship?.status === 'lost';
  // The draft lives here, above the ship's arrival, so it survives ShipTurn replacing the bare form.
  const [draft, setDraft] = useState<Draft>(blankDraft);
  const [questionLocked, setQuestionLocked] = useState(false);
  const [review, setReview] = useState<ReviewUi>(blankReview);
  const [removing, setRemoving] = useState(false);
  const acting = useActing(entry, fold, lockedBy);
  useSeenOnLeave((entry.type === 'stop' || entry.type === 'standing_by') && !entry.crew ? ship : undefined, { relayed: true });
  useReadySeenOnLeave(entry, ship);
  const findings = useFindings(entry);
  const crewNotes = useCrewNotes(entry);
  const crewPlan = useCrewPlan(entry);
  const [member, setMember] = useState<MemberStep>('idle');
  const crew = readCrew(entry);
  const admiral = entry.session === '_admiral';
  const chat = isChatSession(entry.session);
  // A chat question's refusal is told plainly: the server's text names its ids and its internal session.
  const [chatEnd, setChatEnd] = useState<'gone' | 'answered' | null>(null);
  const answeredHere = entry.fleet?.key ? chats.value[refIn({ station: entry.station, fleet: entry.fleet.key })]?.questions?.some((q) => q.id === entry.id && q.answer) : false;
  const tidiedAway = gone && entry.item?.kind === 'crew_notes';
  const notice = !chat || !question ? '' : chatEnd === 'answered' || (gone && answeredHere) ? ANSWERED : chatEnd === 'gone' || gone ? GONE : '';
  const send = async (body: AnswerBody) => {
    if (lostQuestion) return;
    setDraft((d) => ({ ...d, sending: true, error: '' }));
    const r = await call('POST', itemApi(entry, entry.id!, '/answer'), body, undefined, { timeoutMs: SLOW_TIMEOUT_MS });
    if (r.ok) return fold(foldText(body));
    if (chat && (r.status === 404 || lockedBy(r.status, r.error))) {
      setChatEnd(r.status === 404 ? 'gone' : 'answered');
      return setDraft((d) => ({ ...d, sending: false }));
    }
    if (lockedBy(r.status, r.error)) setQuestionLocked(true);
    setDraft((d) => ({ ...d, sending: false, error: r.error }));
  };
  const dismiss = async () => {
    setDraft((d) => ({ ...d, sending: true, error: '' }));
    const r = await call('POST', itemApi(entry, entry.id!, '/remove'));
    if (r.ok) return fold(REMOVED_FOLD);
    if (r.status === 404 || lockedBy(r.status, r.error)) {
      setChatEnd(r.status === 404 ? 'gone' : 'answered');
      return setDraft((d) => ({ ...d, sending: false }));
    }
    setDraft((d) => ({ ...d, sending: false, error: r.error }));
  };
  const kind = entry.item?.kind;
  const crewNoteIds = (kind === 'crew_notes' ? crewNotes.item.notes : crew.notes).map((n) => n.id);
  // A chat question is dismissed by its own button, not the remove row a ship's item has.
  const removable = item && kind !== 'notice' && kind !== 'routine_proposal' && kind !== 'event_proposal' && kind !== 'campaign_draft' && kind !== 'risk_unaccepted' && !chat && !crewPlan.done && !tidiedAway;
  const mine = (a: KeyAct) => {
    if (a.kind === 'remove' && chat && question) {
      if (!notice && !questionLocked && !draft.sending && !relayReason(entry.station)) void dismiss();
    } else if (a.kind === 'remove' && removable && !acting.busy && !relayReason(entry.station)) {
      acting.clear();
      setRemoving(true);
    } else if (a.kind === 'pick' && question) {
      if (questionLocked || notice || draft.sending || lostQuestion) return;
      const qs = entry.item?.question?.questions ?? [];
      const q = qs.find((x) => !answeredQuestion(pickOf(draft, x)));
      const o = q?.options[a.n - 1];
      if (q && o) setDraft((d) => choose(d, q, o.label));
    } else if (a.kind === 'pick' && (kind === 'crew_member' || kind === 'mission')) {
      if (acting.busy || acting.locked || a.n > 2) return;
      acting.clear();
      setRemoving(false);
      setMember(a.n === 1 ? 'keep' : 'drop');
    } else if (a.kind === 'pick' && kind === 'review' && review.step !== 'discard' && !acting.busy && !acting.locked && EVENTS[a.n - 1]) {
      acting.clear();
      setRemoving(false);
      setReview((r) => ({ ...r, step: 'confirm', event: EVENTS[a.n - 1][0] }));
    }
  };
  // One stable handler per Peek that calls the latest render's, claimed at render so a key right after navigation finds it.
  const latest = useRef(mine);
  latest.current = mine;
  const slot = useRef((a: KeyAct) => latest.current(a)).current;
  peekKeys.current = slot;
  useEffect(() => () => void (peekKeys.current === slot && (peekKeys.current = null)), []);
  // Accept and Undo take their own button away, which would leave a keyboard or screen reader at the top of the page.
  const heading = useRef<HTMLHeadingElement>(null);
  useFocusWhenLost(crewPlan.done, heading);
  // A refusal that names a note or a saved change shows beside it.
  const noteShown = !removing && (crewNoteIds.includes(acting.note) || acting.saved !== undefined);
  const form = !item ? null : (
    <div class="peek-form">
      {question ? (
        <>
          {lostQuestion ? (
            <div class="lost-notes">
              <p class="lost-note">{LOST_QUESTION[ship.recover ?? 'none']}</p>
              {/* The ship's page has these in its head. */}
              {onBridge ? null : (
                <>
                  <div class="lost-acts">
                    <LostShipButtons ship={ship} />
                  </div>
                  <LostNotes ship={ship} />
                </>
              )}
            </div>
          ) : null}
          {entry.item?.context ? <ContextView src={entry.item.context} class="inbox-question-context" /> : null}
          <PeekQuestions pending={['item', shipKey(entry), entry.id!, 'answer']} questions={entry.item?.question?.questions ?? []} draft={draft} edit={(fn) => setDraft(fn)} onSend={send} locked={questionLocked || notice !== '' || lostQuestion} />
          {notice ? (
            <p class="line" role="alert">
              {notice}
            </p>
          ) : null}
          {chat && !notice && !questionLocked ? (
            <Actions class="peek-actions">
              <Button label="Dismiss" busyLabel="Dismissing" busy={draft.sending} onClick={() => void dismiss()} />
            </Actions>
          ) : null}
        </>
      ) : kind === 'review' ? (
        <ReviewBody
          entry={entry}
          ui={review}
          set={(p) => setReview((r) => ({ ...r, ...p }))}
          acting={acting}
          submit={() => acting.run('submit', { event: review.event, edited: review.edited }, (d) => submitFold(d, review.event))}
          discard={() => acting.run('discard', {}, discardFold)}
        />
      ) : kind === 'findings' ? (
        <FindingsBody entry={entry} acting={acting} state={findings} />
      ) : kind === 'routine_proposal' ? (
        <RoutineProposalBody entry={entry} acting={acting} />
      ) : kind === 'risk_unaccepted' ? (
        <RiskUnacceptedBody entry={entry} acting={acting} />
      ) : kind === 'campaign_draft' ? (
        <CampaignDraftBody entry={entry} acting={acting} fold={fold} />
      ) : kind === 'event_proposal' ? (
        <EventProposalBody entry={entry} acting={acting} />
      ) : kind === 'allow_rules' ? (
        <AllowRulesBody entry={entry} acting={acting} fleet={entry.fleet?.name || entry.fleet?.key || ''} />
      ) : kind === 'consolidation' ? (
        <ConsolidationBody entry={entry} acting={acting} decided={() => setRemoving(false)} />
      ) : tidiedAway ? (
        <p class="line" role="alert">
          Nothing to tidy.
        </p>
      ) : kind === 'crew_notes' && crewPlan.item.scopes ? (
        <CrewPlanBody entry={entry} state={crewPlan} />
      ) : kind === 'crew_notes' ? (
        <CrewNotesBody entry={entry} acting={acting} state={crewNotes} decided={() => setRemoving(false)} fold={fold} />
      ) : kind === 'crew_member' ? (
        <CrewMemberBody entry={entry} item={crew} step={member} setStep={setMember} acting={acting} decided={() => setRemoving(false)} />
      ) : kind === 'mission' ? (
        <MissionBody entry={entry} item={readMission(entry.item?.mission)} step={member} setStep={setMember} acting={acting} decided={() => setRemoving(false)} />
      ) : null}
      {removable ? (
        <RemoveRow
          entry={entry}
          confirm={removing}
          setConfirm={setRemoving}
          acting={{ ...acting, locked: false }}
          fold={kind === 'crew_member' ? (data: { file_removed?: boolean }) => crewRemoveFold(data, crew.member) : undefined}
        />
      ) : null}
      {kind === 'review' || kind === 'findings' || kind === 'routine_proposal' || kind === 'event_proposal' || kind === 'campaign_draft' || kind === 'risk_unaccepted' || kind === 'allow_rules' || kind === 'consolidation' || removing || (isCrewKind(kind) && !noteShown) ? <Failure message={acting.error} /> : null}
    </div>
  );
  return (
    <ReasonContext.Provider value={relayReason(entry.station)}>
    <section class="peek" role="region" aria-label="Peek">
      <div class="peek-head">
        <a
          class="back-link"
          href={back?.href ?? surfacePath(inboxSurface) + fleetSearch.value}
          onClick={(e) => {
            if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            (back?.go ?? toList)();
          }}
        >
          Back
        </a>
        <div class="peek-who">
          {crewPlan.done || tidiedAway ? (
            <h2 ref={heading} tabIndex={-1}>{tidiedAway ? 'Crew notes' : crewPlan.done === 'applied' ? 'Crew notes changed' : 'Crew notes restored'}</h2>
          ) : (
            <h2 ref={heading} tabIndex={-1}>
              {rowShip(entry)} <span class="inbox-verb">{rowVerb(entry)}</span>
              {rowVia(entry) ? <span class="muted"> via {rowVia(entry)}</span> : null}
            </h2>
          )}
          {titleLines(entry, entry.ships ? '' : (title ?? ''), shipTitle).map((t, i) => (
            <p key={i} class="peek-title"><InboxTitle entry={entry} text={t} /></p>
          ))}
          {entry.fleet?.name ? <p class="peek-fleet">{entry.fleet.name}</p> : null}
          {isCrewKind(kind) ? (
            <>
              {!entry.fleet && crew.fleet ? <p class="peek-fleet">{crew.fleet} (no longer configured)</p> : null}
              <p class="peek-fleet">{[crew.ship && `from ${crew.ship}`, crew.run_date].filter(Boolean).join(', ')}</p>
            </>
          ) : null}
        </div>
        {ship && !admiral && !onBridge ? (
          <Button
            label="Open bridge"
            class="peek-bridge"
            href={shipPath(ship) + bridgeSearch(fleetKey)}
            onClick={(e) => {
              if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
              e.preventDefault();
              go(shipPath(ship), bridgeSearch(fleetKey));
            }}
          />
        ) : null}
      </div>
      <div class="peek-body">
        {entry.type === 'lost' ? (
          <LostBody ships={entry.ships ?? []} />
        ) : entry.type === 'merge' || entry.type === 'rereview' ? (
          ship ? (
            entry.type === 'merge' ? <MergeBody ship={ship} fold={fold} /> : <ReReviewBody ship={ship} fold={fold} />
          ) : settled ? (
            <p class="line">This ship is gone.</p>
          ) : null
        ) : onBridge ? (
          // The bridge beside it already shows the conversation and its message box.
          form
        ) : ship && offlineStation(entry.station) ? (
          <>
            <p class="line">{offlineReason(entry.station!)}</p>
            {form}
          </>
        ) : ship ? (
          <ShipTurn key={entry.key} ship={ship} boat={boat} fleetKey={fleetKey} item={item} primary={primary}>
            {form}
          </ShipTurn>
        ) : kind === 'drafting_ended' ? (
          <DraftingEndedBody entry={entry}>{form}</DraftingEndedBody>
        ) : (
          <>
            {form}
            {settled && !admiral && !isChatSession(entry.session) ? <p class="line">This ship is gone.</p> : null}
          </>
        )}
      </div>
    </section>
    </ReasonContext.Provider>
  );
}
