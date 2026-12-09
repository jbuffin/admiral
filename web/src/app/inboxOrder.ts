import { signal } from '@preact/signals';
import type { Entry } from './inbox';

const STORE = 'admiral.app.inbox.reviewOrder';
const ANSWER = new Set(['question', 'stop']);

export type ReviewOrder = 'newest' | 'oldest';

/** The stored value read defensively: anything but `oldest` means newest first. */
export const parseReviewOrder = (raw: string | null): ReviewOrder => (raw === 'oldest' ? 'oldest' : 'newest');

function load(): ReviewOrder {
  try {
    return parseReviewOrder(localStorage.getItem(STORE));
  } catch {
    return 'newest';
  }
}

// The order of the Inbox's To review group, kept on this device.
export const reviewOrder = signal<ReviewOrder>(load());

export function toggleReviewOrder() {
  const next: ReviewOrder = reviewOrder.value === 'newest' ? 'oldest' : 'newest';
  reviewOrder.value = next;
  try {
    localStorage.setItem(STORE, next);
  } catch {
    /* private window or blocked storage */
  }
}

// What an entry asks of you: an answer to a stop, a question or a merge; the rest is a review.
const needsAnswer = (e: Entry) => e.type !== 'item' || ANSWER.has(e.item!.kind);

/** What the order says about itself, for the page's line and the rails' titles. */
export const orderWords = () => `to review ${reviewOrder.value} first`;

/** The queue (oldest first) as the Inbox groups it: Needs an answer oldest first, To review in the chosen order. */
export function inboxOrder(entries: Entry[]) {
  const review = entries.filter((e) => !needsAnswer(e));
  return { answer: entries.filter(needsAnswer), review: reviewOrder.value === 'newest' ? review.reverse() : review };
}
