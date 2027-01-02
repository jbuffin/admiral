// Add mission: describe, draft with one judge call, then check the draft in the editor.
import { useRef } from 'preact/hooks';
import { call, relayBudget, SLOW_TIMEOUT_MS, type Result } from './api';
import { Button } from './Button';
import { readProblems } from './crew';
import { DescribeBox, DRAFTED } from './DescribeBox';
import { DESCRIBE_START, draftSteps, type Describing } from './describeDraft';
import type { FleetAddress } from './fleetAddress';
import { useDescribeDraft } from './hooks/describeDraft';
import { useFocusWhenLost } from './hooks/focus';
import { MissionEditor, type Draft, type Problem } from './MissionEditor';
import { missionsApi, readFields, type MissionFields } from './missions';
import { needsUpdateReason, stationName } from './stations';

type Drafted = { fields: MissionFields; problems: Problem[] };

const step = draftSteps((raw): Drafted | null => {
  const top = (raw && typeof raw === 'object' ? raw : {}) as { draft?: unknown; problems?: unknown };
  const fields = readFields(top.draft);
  return fields && { fields, problems: readProblems(top.problems) };
});

async function draftMission(fleet: FleetAddress, harness: string, description: string, signal: AbortSignal): Promise<Result<unknown>> {
  const r = await call<unknown>('POST', missionsApi(fleet, harness, '/draft'), { description }, undefined, relayBudget(fleet, { signal, timeoutMs: SLOW_TIMEOUT_MS }));
  // A station too old for the route answers that it has none.
  if (!r.ok && fleet.station && (r.status === 405 || (r.status === 404 && r.error === 'not found'))) return { ...r, error: needsUpdateReason(stationName(fleet.station)) };
  return r;
}

export function MissionDraft({ fleet, harness, described, onDescribe, save, onSaved, onWrite, onImport, onClose }: { fleet: FleetAddress; harness: string; described: string; onDescribe: (description: string) => void; save: (d: Draft) => Promise<Result<{ name: string }>>; onSaved: (name: string) => Promise<void>; onWrite: () => void; onImport?: () => void; onClose: () => void }) {
  const d = useDescribeDraft(step, { ...DESCRIBE_START, description: described } as Describing & Partial<Drafted>, (description, signal) => draftMission(fleet, harness, description, signal));
  const { s, send } = d;
  // The page keeps the description: a change of dock on a phone closes the panel.
  const typing: typeof send = (e) => {
    if (e.type === 'edit') onDescribe(e.description);
    send(e);
  };
  const section = useRef<HTMLElement>(null);
  // A draft with problems focuses the first of them instead.
  const clean = s.phase === 'draft' && !s.problems?.length;
  useFocusWhenLost(clean, () => section.current?.querySelector<HTMLElement>('form input'));
  return (
    <section ref={section} class="crew-add" aria-label="Add mission">
      <h2 class="crew-add-head">Add mission</h2>
      <p class="visually-hidden" role="status">
        {clean ? 'The draft is ready to check.' : ''}
      </p>
      {s.phase === 'draft' && s.fields ? (
        <>
          <p class="note">{DRAFTED}</p>
          <MissionEditor
            label="New mission"
            initial={{ fields: s.fields }}
            named
            refused={s.problems?.length ? { problems: s.problems, error: '' } : undefined}
            save={save}
            onSaved={(to) => {
              onDescribe('');
              return onSaved(to);
            }}
            cancelLabel="Discard"
            onCancel={() => send({ type: 'discard' })}
          />
        </>
      ) : (
        <DescribeBox d={{ ...d, send: typing }} label="Describe the mission">
          <Button local label="Write it yourself" onClick={onWrite} />
          {onImport ? <Button local label="Import" onClick={onImport} /> : null}
          <Button local label="Cancel" onClick={onClose} />
        </DescribeBox>
      )}
    </section>
  );
}
