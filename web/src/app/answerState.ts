// How each permission answer went. It lives outside the card, which a tab switch unmounts, so that no prompt is answered twice.
import { effect, signal } from '@preact/signals';
import type { AnswerCard } from './answerCard';
import type { Ship } from './api';
import { shipAt, shipKey, type ShipAddress } from './shipAddress';
import { ships } from './shipsLink';

export type PermissionCard = Extract<AnswerCard, { kind: 'permission' }>;

export type AnswerState =
  | { at: 'sent' }
  | { at: 'noted'; note: string }
  | { at: 'refused' }
  // The answer may have landed, so it is offered again only once a later read still shows its call waiting.
  | { at: 'held'; error: string; approving: boolean }
  | { at: 'failed'; error: string };

export interface Answer {
  ship: ShipAddress;
  crew?: string;
  /** The prompt as it was answered: answering closes its handle and can drop its call. */
  card: PermissionCard;
  choice: 'allow' | 'deny';
  feedback: string;
  state: AnswerState;
}

const answers = signal<ReadonlyMap<string, Answer>>(new Map());
// The call each ship or boat last showed, which is the one a card that names no call is about.
const lastCall = new Map<string, string>();

const whoOf = (ship: ShipAddress, crew?: string) => `${shipKey(ship)}/${crew ?? ''}`;
const keyOf = (who: string, call: string) => JSON.stringify([who, call]);

function write(key: string, answer: Answer | undefined) {
  const next = new Map(answers.peek());
  if (answer) next.set(key, answer);
  else next.delete(key);
  answers.value = next;
}

/** The answer already given to the prompt this card shows, if any. */
export function answerTo(card: PermissionCard, ship: ShipAddress, crew?: string): Answer | undefined {
  const who = whoOf(ship, crew);
  const id = card.call?.id;
  if (id) lastCall.set(who, id);
  const found = answers.value.get(keyOf(who, id ?? lastCall.get(who) ?? ''));
  return found && (id || found.card.reason === card.reason) ? found : undefined;
}

/** Records an answer as sent. The returned function says how it went, and does nothing once the answer is forgotten or replaced. */
export function startAnswer(sent: Omit<Answer, 'state'>): (state: AnswerState) => void {
  const who = whoOf(sent.ship, sent.crew);
  const id = sent.card.call?.id ?? '';
  const key = keyOf(who, id);
  lastCall.set(who, id);
  let mine: Answer = { ...sent, state: { at: 'sent' } };
  write(key, mine);
  return (state) => {
    if (answers.peek().get(key) !== mine) return;
    mine = { ...mine, state };
    write(key, mine);
  };
}

export function setAnswerState(answer: Answer, state: AnswerState) {
  const key = keyOf(whoOf(answer.ship, answer.crew), answer.card.call?.id ?? '');
  if (answers.peek().get(key) === answer) write(key, { ...answer, state });
}

/** Whether the ship list says this prompt is over; a ship it does not hold says nothing. */
function over(list: readonly Ship[], { ship, crew, card }: Answer): boolean {
  const listed = shipAt(list, ship);
  if (!listed) return false;
  const target = crew ? listed.crew.find((c) => c.name === crew) : listed;
  // Another reason is another prompt, even while the ship still needs you.
  return !target || target.status !== 'needs_you' || (target.reason ?? '') !== card.reason;
}

effect(() => {
  const list = ships.value;
  for (const [key, answer] of answers.peek()) {
    if (!over(list, answer)) continue;
    lastCall.delete(whoOf(answer.ship, answer.crew));
    write(key, undefined);
  }
});
