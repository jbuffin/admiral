import { useState } from 'preact/hooks';
import { call } from './api';
import { Button } from './Button';
import { useWatch } from './hooks/watch';
import { saveFailure } from './standingOrders';

type Caps = { max_ships: number; campaign_max_ships: number };
type Draft = Record<keyof Caps, string>;

const ROWS: { key: keyof Caps; label: string; hint: string; max?: number }[] = [
  { key: 'max_ships', label: 'Autopilot ships at once', hint: 'Counts every ship underway or needing you, and holds back only autopilot launches.' },
  { key: 'campaign_max_ships', label: 'Ships per campaign', hint: 'The most of one campaign’s ships running at once, 1 to 100. A campaign can set its own.', max: 100 },
];

const draftOf = (c: Caps): Draft => ({ max_ships: String(c.max_ships), campaign_max_ships: String(c.campaign_max_ships) });

/** The station's two ship caps, which every fleet shares. */
export function ShipsPage() {
  const [draft, setDraft] = useState<Draft | null>(null);
  const [error, setError] = useState<string | null>(null);

  useWatch(() => {
    let live = true;
    void call<Caps>('GET', '/ships-settings').then((r) => {
      if (!live) return;
      if (r.ok) setDraft(draftOf(r.data));
      else setError(saveFailure(r));
    });
    return () => {
      live = false;
    };
  });

  const save = async () => {
    if (!draft) return;
    setError(null);
    const r = await call<Caps>('PUT', '/ships-settings', { max_ships: Number(draft.max_ships), campaign_max_ships: Number(draft.campaign_max_ships) });
    if (r.ok) setDraft(draftOf(r.data));
    else setError(saveFailure(r));
  };

  return (
    <>
      <p class="line">How many ships run at once on this station.</p>
      {error ? (
        <p class="note error" role="alert">
          {error}
        </p>
      ) : null}
      {draft ? (
        <div class="box">
          {ROWS.map((row) => (
            <div class="set" key={row.key}>
              <div class="t">
                <label for={row.key}>{row.label}</label>
                <span>{row.hint}</span>
              </div>
              <div class="control">
                <input id={row.key} type="number" inputMode="numeric" min={1} max={row.max} value={draft[row.key]} onInput={(e) => setDraft({ ...draft, [row.key]: (e.target as HTMLInputElement).value })} />
              </div>
            </div>
          ))}
          <div class="set actions">
            <Button label="Save" variant="primary" onClick={save} />
          </div>
        </div>
      ) : null}
    </>
  );
}
