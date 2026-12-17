import { attentionCount } from './attention';

/** The Inbox's count, the same one the tab's dot shows, in the Orders badge's style. */
export function InboxBadge() {
  const n = attentionCount.value ?? 0;
  return n > 0 ? <span class="nav-count needs">{n}</span> : null;
}
