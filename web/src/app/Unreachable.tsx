import { Button } from './Button';
import { retryShips } from './shipsLink';
import { nounCap, platformNoun } from './platform';

export function Unreachable() {
  return (
    <div class="unreachable" role="alert">
      <div class="unreachable-card">
        <h1>Can't reach your {platformNoun()}</h1>
        <ul>
          <li>Tailscale on here?</li>
          <li>{nounCap()} awake?</li>
          <li>Admiral running?</li>
        </ul>
        <Button variant="primary" label="Retry" onClick={retryShips} />
      </div>
    </div>
  );
}
