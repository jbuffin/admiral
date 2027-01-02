import type { ComponentChildren } from 'preact';
import { useId } from 'preact/hooks';
import { Actions, Button } from './Button';
import { canDraft, DESCRIPTION_MAX, type DescribeEvent, type Describing } from './describeDraft';

export const DRAFTED = 'Drafted from your description. Check every field before you save; nothing is written until you do.';

const COUNT_FROM = 3500;

/** The description and its buttons; children are the other ways out, hidden while drafting. */
export function DescribeBox({ d, label, children }: { d: { s: Describing; send: (e: DescribeEvent) => void; draft: () => Promise<void>; stop: () => void }; label: string; children: ComponentChildren }) {
  const { s, send, draft, stop } = d;
  const textId = useId();
  const countId = `${textId}-count`;
  const length = [...s.description].length;
  const drafting = s.phase === 'drafting';
  return (
    <>
      <div class="field crew-field">
        <label for={textId}>{label}</label>
        <textarea id={textId} rows={6} value={s.description} readOnly={drafting} aria-describedby={length > COUNT_FROM ? countId : undefined} onInput={(e) => send({ type: 'edit', description: (e.currentTarget as HTMLTextAreaElement).value })} />
        {length > COUNT_FROM ? (
          <p id={countId} class={`note${length > DESCRIPTION_MAX ? ' error' : ''}`}>
            {length} / {DESCRIPTION_MAX}
            {length > DESCRIPTION_MAX ? ' The description is too long; shorten it to draft.' : ''}
          </p>
        ) : null}
      </div>
      {s.phase === 'nojudge' ? (
        <p class="alert" role="alert">
          Drafting needs a harness proven to run with no tools and no network. Run the harness checks in Settings.{s.reason ? ` ${s.reason}` : ''}
        </p>
      ) : null}
      {s.phase === 'failed' ? (
        <p class="alert" role="alert">
          {s.error}
        </p>
      ) : null}
      {drafting ? (
        <p class="line" role="status">
          Drafting… {s.seconds}s
        </p>
      ) : null}
      <Actions class="crew-actions">
        {drafting ? <Button key="stop" label="Stop" onClick={stop} /> : <Button key="draft" variant="primary" label={s.phase === 'failed' ? 'Try again' : 'Draft'} disabled={!canDraft(s.description)} onClick={draft} />}
        {drafting ? null : children}
      </Actions>
    </>
  );
}
