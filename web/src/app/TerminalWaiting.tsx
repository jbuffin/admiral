import type { Ship, TerminalWait } from './api';
import { Button } from './Button';
import { refIn } from './fleetAddress';
import { MarkdownView } from './MarkdownView';
import { bridgeSearch } from './peekLink';
import { go } from './router';
import { shipPath } from './shipAddress';

/** Opens the Terminal tab of a ship, or of its boat. */
export const openShipTerminal = (ship: Ship, crew?: string) =>
  go(shipPath(ship), bridgeSearch(refIn({ station: ship.station, fleet: ship.fleet }), 'terminal', crew));

/** A prompt only the terminal answers: what it asks, read-only, and the way there. */
export function TerminalWaiting({ wait, boat, openTerminal }: { wait: TerminalWait; boat?: string; openTerminal?: () => void }) {
  return (
    <div class="convo-card terminal-wait">
      <p class="convo-card-title">{`${boat ? `${boat}: ` : ''}${wait.uncertain ? 'Copilot may be waiting in its terminal' : 'Copilot is waiting for you in the terminal'}`}</p>
      {wait.permission ? <p class="approve-note">{wait.uncertain ? 'It may need your approval.' : 'It needs your approval.'}</p> : null}
      {wait.asks?.map((a, i) => (
        <pre key={i} class="approve-input">
          {a}
        </pre>
      ))}
      {wait.question ? <MarkdownView variant="restricted" src={wait.question} class="q-text" /> : null}
      {wait.choices?.length ? (
        <ul class="terminal-wait-choices">
          {wait.choices.map((c, i) => (
            <li key={i}>{c}</li>
          ))}
        </ul>
      ) : null}
      <p class="muted q-note">Read the prompt before pressing Enter.</p>
      {openTerminal ? <Button local label="Open terminal" onClick={openTerminal} /> : null}
    </div>
  );
}

export function CrewTerminalWaits({ ship, open }: { ship: Ship; open: (boat: string) => void }) {
  return <>{ship.crew?.map((b) => (b.terminal ? <TerminalWaiting key={b.name} wait={b.terminal} boat={b.name} openTerminal={() => open(b.name)} /> : null))}</>;
}

/** The ship's own wait and each boat's, as its rows show them. */
export function ShipTerminalWaits({ ship }: { ship: Ship }) {
  return (
    <>
      {ship.terminal ? <TerminalWaiting wait={ship.terminal} openTerminal={() => openShipTerminal(ship)} /> : null}
      <CrewTerminalWaits ship={ship} open={(boat) => openShipTerminal(ship, boat)} />
    </>
  );
}
