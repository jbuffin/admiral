import { useState } from 'preact/hooks';
import { call, type Ship } from './api';
import { Button } from './Button';
import { shipApi, shipKey } from './shipAddress';
import { relayReason } from './stations';

const COST: Record<string, string> = {
  windows: "Admiral can't see this ship's status while Copilot's sandbox is on.",
  darwin: "Admiral can't record this ship's permission answers while Copilot's sandbox is on. They catch up once it's off.",
};

const SESSION = <code>/sandbox disable session</code>;

/** What the sandbox costs this ship, how to turn it off and the button that does. */
export function SandboxWarning({ ship }: { ship: Ship }) {
  return ship.sandbox ? <Warning key={shipKey(ship)} ship={ship} sandbox={ship.sandbox} /> : null;
}

function Warning({ ship, sandbox }: { ship: Ship; sandbox: NonNullable<Ship['sandbox']> }) {
  const [error, setError] = useState('');
  const [sent, setSent] = useState(false);
  const { platform, cause } = sandbox;
  const turnOff = async () => {
    setError('');
    setSent(false);
    const res = await call('POST', shipApi(ship, '/sandbox-off'));
    if (res.ok) setSent(true);
    else setError(res.error);
  };
  return (
    <div class="note warning sandbox">
      <p>{COST[platform]}</p>
      {cause === 'saved' ? (
        <p>
          {SESSION} turns it off for this ship. <code>/sandbox disable</code> also turns it off for new sessions.
        </p>
      ) : cause === 'policy' ? (
        <p>
          Your organization requires Copilot's sandbox. If it allows bypass, {SESSION} turns it off for this ship, and each new ship starts sandboxed again. If it doesn't, only an
          administrator can change it.
        </p>
      ) : (
        <p>{SESSION} turns it off for this ship.</p>
      )}
      <p>Commands in this ship then run without the sandbox.</p>
      <Button label="Turn off sandbox for this ship" reason={relayReason(ship.station)} pending={['ship', shipKey(ship), 'sandbox-off']} onClick={turnOff} />
      {sent ? <p role="status">Sent. This warning clears after the ship's next command.</p> : null}
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
