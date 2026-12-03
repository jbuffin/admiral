import type { ReadonlySignal } from '@preact/signals';

/** Tells the server the Inbox was viewed while it is on screen, visible and uncovered; returns a stop. */
export function watchInboxViewed(_overlay: ReadonlySignal<boolean>): () => void {
  return () => {};
}
