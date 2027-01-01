import { useState } from 'preact/hooks';
import { Actions, Button } from './Button';
import { call, type Ship } from './api';
import { askedAgainLine, reReviewPlace, respondedPRs } from './moored';
import { Failure } from './PeekItem';
import { Sheet } from './Sheet';
import { prNumber } from './prTab';
import { shipApi } from './shipAddress';
import { relayReason } from './stations';
import { riskStation, useRiskGate } from './RiskSheet';

const who = (author: string | undefined) => (author ? `@${author}` : 'The author');

/** What a Re-review shows and sends for a ship, from `reReviewPlace`; `prUrl` picks the PR the line names. */
export function reReviewOf(ship: Ship, prUrl?: string) {
  const responded = respondedPRs(ship);
  const place = reReviewPlace(ship);
  const stack = place?.place === 'stack';
  const pr = responded.find((p) => p.url === prUrl) ?? responded[0];
  const label = stack ? 'Re-review stack' : 'Re-review';
  const what = stack ? 'the whole stack' : `#${pr ? prNumber(pr.url) : ''}`;
  return { url: place?.url ?? '', label, line: `${who(pr?.author)} has responded since your review. Commodore reviews ${what} again.` };
}

/** One POST of Re-review; `onDone` runs on success, and an error stays for the caller to show. */
function useReReview(ship: Ship, url: string, onDone: () => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const gate = useRiskGate();
  const send = async () => {
    setBusy(true);
    setError('');
    const r = await gate.guard(() => call('POST', shipApi(ship, '/rereview'), { url }), { station: riskStation(ship) });
    // On success the buttons stay off until the ships push moves the ship out of Moored.
    if (r?.ok) return onDone();
    if (r) setError(r.error);
    setBusy(false);
  };
  return { busy, error, send, sheet: gate.sheet };
}

const Command = ({ name, url }: { name: string; url: string }) => (
  <>
    <p class="sheet-sub">Wakes {name} under the same name with:</p>
    <p class="sheet-sub">
      <code class="rr-cmd">/commodore {url}</code>
    </p>
    <p class="sheet-sub">It also asks for a review of what changed and a new report.</p>
  </>
);

/** The confirm sheet behind the PR tab's Re-review buttons; `sendUrl` is the URL the order row picked when no PR of the ship is responded. */
export function ReReviewSheet({ ship, prUrl, sendUrl, onClose }: { ship: Ship; prUrl?: string; sendUrl?: string; onClose: () => void }) {
  const of = reReviewOf(ship, prUrl);
  const url = sendUrl ?? of.url;
  const { label } = of;
  const line = sendUrl && respondedPRs(ship).length === 0 ? askedAgainLine(sendUrl) : of.line;
  const rr = useReReview(ship, url, onClose);
  return (
    <>
    <Sheet label={label} kind="launch-backdrop stop-backdrop" onClose={() => !rr.busy && onClose()}>
      <p class="line">{line}</p>
      <Command name={ship.name} url={url} />
      {rr.error ? (
        <p class="launch-error" role="alert">
          {rr.error}
        </p>
      ) : null}
      <Actions class="launch-foot">
        <Button local label="Cancel" onClick={onClose} />
        <Button label={label} variant="primary" busy={rr.busy} reason={relayReason(ship.station) ?? ship.commodore_reason} onClick={() => void rr.send()} />
      </Actions>
    </Sheet>
    {rr.sheet}
    </>
  );
}

/** The Inbox entry's Peek body: Peek is the confirmation, so one tap wakes the ship. */
export function ReReviewBody({ ship, fold }: { ship: Ship; fold: (text: string) => void }) {
  const { url, label, line } = reReviewOf(ship);
  const rr = useReReview(ship, url, () => fold('Re-reviewing'));
  return (
    <div class="peek-form">
      <p class="line">{line}</p>
      <Command name={ship.name} url={url} />
      <div class="peek-merge">
        <Button label={label} variant="primary" busy={rr.busy} reason={ship.commodore_reason} onClick={() => void rr.send()} />
      </div>
      <Failure message={rr.error} />
      {rr.sheet}
    </div>
  );
}
