import { useState } from 'preact/hooks';
import { Button } from './Button';
import { byScope, type ConsolidationChange, noteEditProblems, NOTE_MAX, readConsolidation, scopeKey } from './crewItems';
import type { Entry } from './inbox';
import { MarkdownView } from './MarkdownView';
import { SavedFact, scopeName } from './PeekCrew';
import { type Acting, itemKey } from './PeekItem';

// Saved lines and proposed crew notes are untrusted: they reach the page only through MarkdownView's approval variant.

type Decision = { decision: 'keep' | 'drop' } | { decision: 'edit'; note: string };
const KEEP: Decision = { decision: 'keep' };
const TYPE: Record<ConsolidationChange['type'], string> = { merge: 'Merge', remove: 'Remove', reword: 'Reword' };

const without = <T,>(m: Record<string, T>, id: string) => {
  const next = { ...m };
  delete next[id];
  return next;
};

export function ConsolidationBody({ entry, acting, decided }: { entry: Entry; acting: Acting; decided: () => void }) {
  const { judged, processing, changes } = readConsolidation(entry.item?.consolidation);
  // Keyed by change id, so a decision outlives the rewrite that adds the judge's changes.
  const [made, setMade] = useState<Record<string, Decision>>({});
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const off = acting.busy || acting.locked;
  const checking = processing.length > 0;
  const editing = changes.some((c) => drafts[c.id] !== undefined);
  const held = checking || editing || off;
  const decision = (id: string) => made[id] ?? KEEP;

  const pick = (id: string, d: Decision) => {
    acting.clear();
    decided();
    setDrafts((m) => without(m, id));
    setMade((m) => ({ ...m, [id]: d }));
  };

  const send = () => {
    if (held) return;
    const counts = { keep: 0, edit: 0, drop: 0 };
    for (const c of changes) counts[decision(c.id).decision]++;
    const text = `Crew note changes sent: ${counts.keep} kept, ${counts.edit} edited, ${counts.drop} dropped`;
    return acting.run('consolidation', { changes: Object.fromEntries(changes.map((c) => [c.id, decision(c.id)])) }, () => text);
  };

  const card = (c: ConsolidationChange) => {
    const n = changes.indexOf(c) + 1;
    const d = decision(c.id);
    const draft = drafts[c.id];
    const problem = draft === undefined ? undefined : noteEditProblems({ note: draft, scope: 'fleet' }).note;
    return (
      <section key={c.id} class="inbox-finding" aria-label={`Change card ${n}`}>
        <div class="inbox-finding-head">
          <span class="inbox-kind">{TYPE[c.type]}</span> · <span class="inbox-source">{c.source === 'text' ? 'Found by text match' : 'Proposed by the judge'}</span>
        </div>
        {c.lines.map((line, i) => (
          <SavedFact key={i} line={line} />
        ))}
        {c.type === 'remove' ? (
          <span class="inbox-hint">Keep deletes the lines shown.</span>
        ) : (
          <div class="inbox-proposal">
            <span class="inbox-eyebrow">{d.decision === 'edit' ? 'New crew note · edited' : 'New crew note'}</span>
            {draft === undefined ? (
              <MarkdownView src={d.decision === 'edit' ? d.note : c.note} variant="approval" class="inbox-why" />
            ) : (
              <>
                <textarea class="inbox-note" aria-label={`Edit crew note ${n}`} rows={3} value={draft} readOnly={off} onInput={(e) => setDrafts((m) => ({ ...m, [c.id]: (e.target as HTMLTextAreaElement).value }))} />
                {problem && <span class="inbox-hint">{problem}</span>}
                <div class="inbox-send-row">
                  <Button label="Save" variant="primary" disabled={off || !!problem} onClick={() => pick(c.id, { decision: 'edit', note: draft.trim() })} />
                  <Button local label="Cancel" onClick={() => setDrafts((m) => without(m, c.id))} />
                </div>
                <span class="inbox-hint">At most {NOTE_MAX} characters, on one line.</span>
              </>
            )}
          </div>
        )}
        <div class="inbox-send-row" role="group" aria-label={`Decision for change ${n}`}>
          <Button local label="Keep" pressed={d.decision === 'keep'} disabled={off} onClick={() => pick(c.id, KEEP)} />
          {c.type !== 'remove' && (
            <Button
              label="Edit"
              pressed={d.decision === 'edit'}
              disabled={off}
              onClick={() => {
                acting.clear();
                decided();
                setDrafts((m) => ({ ...m, [c.id]: d.decision === 'edit' ? d.note : c.note }));
              }}
            />
          )}
          <Button local label="Drop" pressed={d.decision === 'drop'} disabled={off} onClick={() => pick(c.id, { decision: 'drop' })} />
        </div>
      </section>
    );
  };

  const scopes = [...new Map(changes.map((c) => [scopeKey(c), c])).values()].sort(byScope);
  // `judged` is false when any scope got no reply, so a judge change can still be listed.
  const unjudged = changes.some((c) => c.source === 'judge') ? "The judge didn't check every scope, so some may hold only exact text matches." : 'No judge ran, so only exact text matches are proposed.';
  return (
    <>
      {checking && <p class="inbox-hint" role="status">{`The judge is still checking ${processing.length} ${processing.length === 1 ? 'scope' : 'scopes'}. You can send when it finishes.`}</p>}
      {!checking && !judged && <p class="inbox-hint">{unjudged}</p>}
      {!checking && changes.length === 0 && <p class="line">Nothing needs consolidating. Send clears this item.</p>}
      {scopes.map((s) => (
        <section key={scopeKey(s)} class="crew-group-body" aria-label={scopeName(s)}>
          <span class="inbox-eyebrow">{scopeName(s)}</span>
          {changes.filter((c) => scopeKey(c) === scopeKey(s)).map(card)}
        </section>
      ))}
      <div class="inbox-send-row">
        <Button label="Send" variant="primary" pending={itemKey(entry, 'consolidation')} disabled={held} onClick={send} />
        {editing && <span class="inbox-hint">Save or Cancel the open edit first.</span>}
      </div>
    </>
  );
}
