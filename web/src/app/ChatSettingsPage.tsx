import { useEffect, useId, useRef, useState } from 'preact/hooks';
import { Button } from './Button';
import { cancelCommitment, deleteNote, getCommitments, getInstructions, getNotes, promoteNote, restartChat, saveFleet, saveInstructions, type ChatCommitment, type ChatNote, type Fleet } from './api';
import { checkErrors, checkKey } from './capabilities';
import { usePrimaryPaste } from './hooks/primaryPaste';
import { MissingCapability } from './MissingCapability';
import { Choice } from './Choice';
import { adoptFleets } from './fleets';
import { ships } from './shipsLink';
import { safeHref } from './campaign';
import { campaignList } from './campaignsLink';
import { CHAT_THRESHOLDS, INSTRUCTIONS_MAX, canSaveInstructions, chatErrorMessage, actionWords, cancelErrorMessage, commitmentMarks, chatSaveBody, effortLabel, harnessLabel, instructionsCount, memoryNotRead, modelLabel, noteAge, readsMemory, switchHarness, thresholdLabel, triggerWords, type ChatSettings } from './chatSettings';
import { fleetAddress, fleetRef, type FleetAddress } from './fleetAddress';

const settingsOf = (f: Fleet): ChatSettings => ({ harness: f.chat.harness, model: f.chat.model, effort: f.chat.effort, context_threshold: f.chat.context_threshold });

// The engineer's instructions and the notes AdmiralBot saved. Each acts at once and never rides on the settings Save.
function Knows({ fleet, harness }: { fleet: FleetAddress; harness: string }) {
  const [saved, setSaved] = useState('');
  const [text, setText] = useState('');
  const [notes, setNotes] = useState<ChatNote[]>([]);
  const [commitments, setCommitments] = useState<ChatCommitment[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  // Shown beside the list: the page's error line is out of view when the list is scrolled.
  const [cancelError, setCancelError] = useState('');

  // What the textarea and the saved text were at the last render, so a refresh can tell a clean textarea from a draft.
  const shown = useRef({ saved, text });
  shown.current = { saved, text };

  const load = async () => {
    const [i, n, c] = await Promise.all([getInstructions(fleet), getNotes(fleet), getCommitments(fleet)]);
    if (i.ok) {
      if (shown.current.text.trim() === shown.current.saved.trim()) setText(i.data.text);
      setSaved(i.data.text);
    }
    if (n.ok) setNotes(n.data);
    if (c.ok) setCommitments(c.data);
    setError(!i.ok ? i.error : !n.ok ? n.error : !c.ok ? c.error : '');
  };
  useEffect(() => {
    void load();
  }, [fleet.key, fleet.station]);

  const act = async (run: () => Promise<{ ok: true } | { ok: false; error: string }>) => {
    setBusy(true);
    setError('');
    setCancelError('');
    const r = await run();
    if (r.ok) await load();
    else {
      // A commitment can close before Cancel lands, so reload to drop it, then keep the failure on the line.
      await load();
      setError(r.error);
    }
    setBusy(false);
  };
  const cancel = async (id: string) => {
    setBusy(true);
    setError('');
    setCancelError('');
    const r = await cancelCommitment(fleet, id);
    // A commitment can close before Cancel lands, so reload either way to drop it.
    await load();
    if (!r.ok) setCancelError(cancelErrorMessage(r.status, r.error));
    setBusy(false);
  };
  const field = useRef<HTMLTextAreaElement>(null);
  usePrimaryPaste(field, true, setText);
  const count = instructionsCount(text);
  const dirty = text.trim() !== saved.trim();
  const now = Date.now();
  return (
    <>
      <h2 class="section-title">What AdmiralBot knows</h2>
      {error ? (
        <p class="note error" role="alert">
          {error}
        </p>
      ) : null}
      <div class="box">
        <div class="set">
          <div class="t">
            <label for="chat-instructions">Instructions</label>
            <span>Plain words AdmiralBot follows every time. Only you can change them.</span>
            <textarea ref={field} id="chat-instructions" rows={6} value={text} disabled={busy} onInput={(e) => setText(e.currentTarget.value)} />
            <span class={count > INSTRUCTIONS_MAX ? 'note error' : undefined}>
              {count} / {INSTRUCTIONS_MAX}
            </span>
          </div>
        </div>
        <div class="set actions">
          <Button label="Save instructions" variant="primary" disabled={busy || !canSaveInstructions(saved, text)} pending={['fleet', fleetRef(fleet), 'save-instructions']} onClick={() => act(() => saveInstructions(fleet, text))} />
        </div>
        <div class="set">
          <div class="t">
            <span class="label">Notes</span>
            <span>{dirty ? 'Save your instructions first; a note moves into the saved text.' : 'What AdmiralBot saved when you asked it to remember something.'}</span>
          </div>
        </div>
        {notes.length === 0 ? (
          <div class="set">
            <div class="t">
              <span>Nothing yet. When you ask AdmiralBot to remember something, it shows here.</span>
            </div>
          </div>
        ) : (
          <ul class="set-list" aria-label="Notes">
            {notes.map((n) => (
              <li key={n.id} class="set note-row">
                <div class="t">
                  <span class="label set-text">{n.text}</span>
                  <span>{noteAge(n.ts, now)}</span>
                </div>
                <div class="note-actions">
                  <Button label="Move to instructions" disabled={busy || dirty} pending={['note', n.id, 'promote']} onClick={() => act(() => promoteNote(fleet, n.id))} />
                  <Button label="Delete" disabled={busy} pending={['note', n.id, 'delete']} onClick={() => act(() => deleteNote(fleet, n.id))} />
                </div>
              </li>
            ))}
          </ul>
        )}
        <div class="set">
          <div class="t">
            <span class="label">Commitments</span>
            <span>What you asked AdmiralBot to do later. Cancel one and it never runs.</span>
          </div>
        </div>
        {cancelError ? (
          <p class="note error" role="alert">
            {cancelError}
          </p>
        ) : null}
        {commitments.length === 0 ? (
          <div class="set">
            <div class="t">
              <span>AdmiralBot has no open commitments.</span>
            </div>
          </div>
        ) : (
          <ul class="set-list" aria-label="Commitments">
            {commitments.map((c) => {
              const t = triggerWords(c.trigger, ships.value, campaignList.value.find((x) => !x.station && x.id === c.trigger.subject));
              const href = t.href ? safeHref(t.href) : null;
              const marks = commitmentMarks(c);
              return (
                <li key={c.id} class="set note-row">
                  <div class="t">
                    <span class="label set-text">{c.text}</span>
                    <span>
                      {href ? (
                        <a href={href} target="_blank" rel="noopener noreferrer">
                          {t.text}
                        </a>
                      ) : (
                        t.text
                      )}
                      {' · '}
                      {actionWords(c.action)}
                      {' · '}
                      {noteAge(c.ts, now)}
                      {marks.map((m) => ` · ${m}`).join('')}
                    </span>
                  </div>
                  <div class="note-actions">
                    <Button label="Cancel" disabled={busy} pending={['commitment', c.id, 'cancel']} onClick={() => cancel(c.id)} />
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </div>
      {readsMemory(harness) ? null : <p class="note">{memoryNotRead(harness)}</p>}
    </>
  );
}

// Restarting acts at once and never rides on the settings Save.
function Restart({ fleet }: { fleet: FleetAddress }) {
  const [result, setResult] = useState({ done: '', error: '' });
  const restart = async () => {
    setResult({ done: '', error: '' });
    const r = await restartChat(fleet);
    if (r.ok) setResult({ done: r.data.deferred ? 'AdmiralBot restarts once its reports are done.' : 'AdmiralBot is restarting.', error: '' });
    else setResult({ done: '', error: r.error });
  };
  return (
    <div class="box">
      <div class="set">
        <div class="t">
          <span class="label">Restart</span>
          <span>Ends the running chat session and starts a new one. Your chat history stays.</span>
        </div>
        <Button label="Restart AdmiralBot" pending={['fleet', fleetRef(fleet), 'restart-chat']} onClick={restart} />
      </div>
      {result.done ? (
        <p class="note" role="status">
          {result.done}
        </p>
      ) : null}
      {result.error ? (
        <p class="note error" role="alert">
          {result.error}
        </p>
      ) : null}
    </div>
  );
}

export function ChatSettingsPage({ fleet }: { fleet: Fleet }) {
  const [shown, setShown] = useState(() => settingsOf(fleet));
  const [edited, setEdited] = useState(shown);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const modelId = useId();
  const body = chatSaveBody(shown, edited);
  const set = (patch: Partial<ChatSettings>) => setEdited({ ...edited, ...patch });

  const save = async () => {
    const at = fleetAddress(fleet);
    if (!body) return;
    setBusy(true);
    setError('');
    const r = await saveFleet(at, body);
    if (r.ok) {
      adoptFleets(at, r.data);
      const f = r.data.find((x) => x.key === fleet.key);
      if (f) {
        const next = settingsOf(f);
        setShown(next);
        setEdited(next);
      }
    } else {
      setError(chatErrorMessage(r.error, fleet.key));
    }
    setBusy(false);
  };

  const options = fleet.chat.harness_options;
  const chosen = options.find((o) => o.harness === edited.harness);
  const models = chosen?.models ?? fleet.chat.models;
  const efforts = chosen?.efforts ?? fleet.chat.efforts;
  const closed = options.filter((o) => !o.offered);
  return (
    <>
      <p class="line">Your chief of staff for the {fleet.name} fleet. It only sees this fleet's ships, orders, campaigns and logins.</p>
      {!fleet.chat.on && fleet.chat.off_reason ? <p class="note warning">{fleet.chat.off_reason}</p> : null}
      {error ? (
        <p class="note error" role="alert">
          {error}
        </p>
      ) : null}
      <div class="box">
        {options.length > 0 ? (
          <>
            <Choice
              id="chat-harness"
              legend="Harness"
              values={options.map((o) => o.harness)}
              unavailable={closed.map((o) => o.harness)}
              value={edited.harness}
              label={harnessLabel}
              disabled={busy}
              notes={(v) => {
                const o = closed.find((x) => x.harness === v);
                if (!o) return null;
                const error = checkErrors.value[checkKey(fleetAddress(fleet), o.harness)];
                return (
                  <div key={v}>
                    <MissingCapability id={`chat-harness-note-${v}`} fleet={fleetAddress(fleet)} harness={o.harness} reason={o.reason} />
                    {error ? (
                      <p class="note error" role="alert">
                        {error}
                      </p>
                    ) : null}
                  </div>
                );
              }}
              onPick={(v) => {
                const o = options.find((x) => x.harness === v);
                if (o) setEdited(switchHarness(edited, o));
              }}
              flag
            />
          </>
        ) : null}
        <div class="set">
          <div class="t">
            <label for={modelId}>Model</label>
          </div>
          <select id={modelId} value={edited.model} disabled={busy} onChange={(e) => set({ model: (e.currentTarget as HTMLSelectElement).value })}>
            {models.includes(edited.model) ? null : <option value={edited.model}>{`${modelLabel(edited.model)} (no longer offered)`}</option>}
            {models.map((m) => (
              <option key={m} value={m}>
                {modelLabel(m)}
              </option>
            ))}
          </select>
        </div>
        <Choice legend="Effort" values={efforts} value={edited.effort} label={effortLabel} disabled={busy} onPick={(v) => set({ effort: v })} />
        {readsMemory(edited.harness) ? (
          <Choice
            legend="Refresh context at"
            help="How large AdmiralBot's context can grow before a refresh. Your chat history stays."
            values={CHAT_THRESHOLDS}
            value={edited.context_threshold}
            label={thresholdLabel}
            disabled={busy}
            onPick={(v) => set({ context_threshold: v })}
          />
        ) : null}
        <div class="set actions">
          <Button label="Save" variant="primary" disabled={!body} pending={['fleet', fleetRef(fleetAddress(fleet)), 'save-chat']} onClick={save} />
        </div>
      </div>
      <Restart fleet={fleetAddress(fleet)} />
      <Knows fleet={fleetAddress(fleet)} harness={edited.harness} />
    </>
  );
}
