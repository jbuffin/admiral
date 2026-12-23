import { useState } from 'preact/hooks';
import type { Ship } from './api';
import { Button } from './Button';
import { LostNotes, LostShipButtons, resumeEach, resumingEach } from './lostActions';
import { otherStation, shipKey } from './shipAddress';

/** The lost ships of one station, each with its own actions, and Resume all. */
export function LostBody({ ships }: { ships: Ship[] }) {
  const [error, setError] = useState('');
  const all = ['lost', (ships[0] && otherStation(ships[0])) ?? '', 'resume-all'] as const;
  const running = resumingEach(ships);
  return (
    <div class="lost-body">
      <ul class="lost-list">
        {ships.map((s) => (
          <li key={shipKey(s)} class="lost-row">
            <span class="ship-name">{s.name}</span>
            <div class="lost-acts">
              <LostShipButtons ship={s} held={running} />
            </div>
            <LostNotes ship={s} />
          </li>
        ))}
      </ul>
      {ships.some((s) => s.recover === 'resume') ? (
        <Button
          label="Resume all"
          variant="primary"
          pending={all}
          onClick={async () => {
            setError('');
            setError(await resumeEach(ships));
          }}
        />
      ) : null}
      {error ? (
        <p class="launch-error" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
