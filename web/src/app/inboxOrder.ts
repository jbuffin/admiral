import { signal } from '@preact/signals';
import type { Entry } from './inbox';

const ANSWER = new Set(['question', 'stop']);

export type ReviewOrder = 'newest' | 'oldest';

/** The stored value read defensively: anything but `oldest` means newest first. */
export const parseOrder = (raw: string | null): ReviewOrder => (raw === 'oldest' ? 'oldest' : 'newest');

/** One list's order, kept on this device. */
function stored(key: string) {
  let first: ReviewOrder = 'newest';
  try {
    first = parseOrder(localStorage.getItem(key));
  } catch {
    /* blocked storage reads as newest first */
  }
  const order = signal<ReviewOrder>(first);
  const toggle = () => {
    const next: ReviewOrder = order.value === 'newest' ? 'oldest' : 'newest';
    order.value = next;
    try {
      localStorage.setItem(key, next);
    } catch {
      /* private window or blocked storage */
    }
  };
  return { order, toggle };
}

const answer = stored('admiral.app.inbox.answerOrder');
const review = stored('admiral.app.inbox.reviewOrder');
const chat = stored('admiral.app.chat.inboxOrder');

export const answerOrder = answer.order;
export const toggleAnswerOrder = answer.toggle;
export const reviewOrder = review.order;
export const toggleReviewOrder = review.toggle;
export const chatOrder = chat.order;
export const toggleChatOrder = chat.toggle;

// What an entry asks of you: an answer to a stop, a question or a merge; the rest, a standing_by ship included, is a review.
const needsAnswer = (e: Entry) => (e.type === 'item' ? ANSWER.has(e.item!.kind) : e.type !== 'standing_by');

/** What the page's orders say about themselves, for the ship rail's title. */
export const orderWords = () => `Needs an answer ${answerOrder.value} first, to review ${reviewOrder.value} first`;

/** The queue (oldest first) as the Inbox groups it, each group in its order; the page's orders unless given. */
export function inboxOrder(entries: Entry[], orders = { answer: answerOrder.value, review: reviewOrder.value }) {
  const arrange = (list: Entry[], o: ReviewOrder) => (o === 'newest' ? list.reverse() : list);
  return {
    answer: arrange(entries.filter(needsAnswer), orders.answer),
    review: arrange(
      entries.filter((e) => !needsAnswer(e)),
      orders.review,
    ),
  };
}
