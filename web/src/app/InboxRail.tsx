import type { Entry } from './inbox';
import { Row, type usePeekEntry } from './InboxPanel';
import { Peek } from './Peek';
import type { PeekTarget } from './shipAddress';
import type { ComponentChildren } from 'preact';

/** A rail of Inbox entries beside another surface; the open one shows in Peek in the list's place. */
export function InboxRail({
  title,
  action,
  entries,
  now,
  peek: { open, closing, gone, foldKey },
  back,
  rowHref,
  rowOpen,
  empty,
  onBridge,
}: {
  title: string;
  action?: ComponentChildren;
  entries: Entry[];
  now: number;
  peek: ReturnType<typeof usePeekEntry>;
  back: { href: string; go: () => void };
  rowHref?: (t: PeekTarget) => string | null;
  rowOpen?: (t: PeekTarget) => void;
  empty?: string;
  onBridge?: boolean;
}) {
  if (open && !closing) {
    return (
      <aside class="chat-rail chat-peek" aria-label="Inbox">
        <Peek key={open.key} entry={open} gone={gone} fold={(text) => foldKey(open.key, text)} back={back} onBridge={onBridge} />
      </aside>
    );
  }
  return (
    <aside class="chat-rail" aria-label="Inbox">
      <div class="group-bar rail-bar">
        <h2 class="rail-title">{title}</h2>
        {action}
      </div>
      {entries.length === 0 && empty ? (
        <p class="line">{empty}</p>
      ) : (
        <ul class="ship-list">
          {entries.map((e) => (
            <Row key={e.key} e={e} now={now} phone={false} selected={false} peekHref={rowHref} open={rowOpen} fold={(text) => foldKey(e.key, text)} />
          ))}
        </ul>
      )}
    </aside>
  );
}
