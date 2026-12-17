import type { CrewBoat } from './api';
import { flagged } from './agents';
import { ACCESS, LaunchDetail, accessOf, boatState } from './crewAccess';
import { Flag } from './Flag';
import { chipLabel } from './flotilla';
import { harnessName } from './harnessName';

/** Above a picked boat's conversation: who it is and what it may write. */
export function AccessStrip({ boat }: { boat: CrewBoat }) {
  const access = accessOf(boat);
  const warn = flagged(boat);
  const state = boatState(boat);
  return (
    <div class={`access-strip${warn ? ' flagged' : access.startsWith('readonly') ? ' readonly' : ''}`}>
      <Flag harness={boat.harness} size="header" />
      <div class="access-text">
        <p>
          <strong>{chipLabel(boat)}</strong>
          {` on ${harnessName(boat.harness)} · `}
          <span class={`crew-dot ${state.tone}`} />
          {state.words}
        </p>
        <p class="access-line">{warn ? `Can write: launched without read-only flags, though its role is ${boat.role}.` : ACCESS[access].line}</p>
        {boat.launch_args?.length ? (
          <details key={boat.name}>
            <summary>Launched with</summary>
            <LaunchDetail boat={boat} />
          </details>
        ) : null}
      </div>
    </div>
  );
}
