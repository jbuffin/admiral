import { readConsolidation, type ConsolidationChange } from './crewItems';
import type { Entry } from './inbox';
import { MarkdownView } from './MarkdownView';
import { SavedFact, scopeName, UpdateToAccept } from './PeekCrew';

// Saved lines and proposed crew notes are untrusted: they reach the page only through MarkdownView's approval variant.

const TYPE: Record<ConsolidationChange['type'], string> = { merge: 'Merge', remove: 'Remove', reword: 'Reword' };

/** A consolidation item comes only from a station running an older Admiral, and can be answered only there. */
export function OldConsolidationBody({ entry }: { entry: Entry }) {
  return (
    <>
      <UpdateToAccept station={entry.station} />
      {readConsolidation(entry.item?.consolidation).map((c, i) => (
        <section key={c.id} class="inbox-finding" aria-label={`Change card ${i + 1}`}>
          <span class="inbox-kind">{TYPE[c.type]}</span>
          <span class="inbox-eyebrow">{scopeName(c)}</span>
          {c.lines.map((line, k) => (
            <SavedFact key={k} line={line} />
          ))}
          {c.type !== 'remove' && <MarkdownView src={c.note} variant="approval" class="inbox-why" />}
        </section>
      ))}
    </>
  );
}
