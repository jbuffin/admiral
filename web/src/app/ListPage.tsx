// The pieces of a fleet's list-and-detail page that Crew and Missions share.
import type { ComponentChildren } from 'preact';
import { useId } from 'preact/hooks';
import type { Dock } from './api';
import { Actions, Button, type ButtonProps } from './Button';

export function Field({ label, error, children }: { label: string; error?: string; children: (a: { id: string; 'aria-describedby'?: string; 'aria-invalid'?: boolean }) => ComponentChildren }) {
  const id = useId();
  const errId = `${id}-err`;
  return (
    <div class="field crew-field">
      <label for={id}>{label}</label>
      {children({ id, 'aria-describedby': error ? errId : undefined, 'aria-invalid': error ? true : undefined })}
      {error ? (
        <p id={errId} class="note error">
          {error}
        </p>
      ) : null}
    </div>
  );
}

export function DockPicker({ docks, value, onPick }: { docks: Dock[]; value: string; onPick: (harness: string) => void }) {
  return (
    <label class="crew-dock">
      <span>Dock</span>
      <select value={value} onChange={(e) => onPick((e.currentTarget as HTMLSelectElement).value)}>
        {docks.map((d) => (
          <option key={d.harness} value={d.harness}>
            {d.harness}
          </option>
        ))}
      </select>
    </label>
  );
}

export function BackLink({ href, label, onBack }: { href: string; label: string; onBack: () => void }) {
  return (
    <a class="back-link" href={href} onClick={(e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      onBack();
    }}>
      {label}
    </a>
  );
}

export function Warnings({ warnings }: { warnings: { file?: string | null; message: string }[] }) {
  if (warnings.length === 0) return null;
  return (
    <ul class="crew-warnings muted">
      {warnings.map((d, i) => (
        <li key={i}>
          {d.file ? `${d.file}: ` : ''}
          {d.message}
        </li>
      ))}
    </ul>
  );
}

/** A question asked in the page, with its answer button and Cancel. */
export function Confirm({ question, answer, onCancel }: { question: string; answer: ButtonProps; onCancel: () => void }) {
  return (
    <div class="crew-confirm">
      <p>{question}</p>
      <Actions class="crew-actions">
        <Button {...answer} />
        <Button label="Cancel" onClick={onCancel} />
      </Actions>
    </div>
  );
}
