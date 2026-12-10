// PROTOTYPE: throwaway. Lives only on prototype/harness-risk-accept; never merge.
// Question (Prototype: how does the Accept screen spell out a harness's risks?, jbuffin/admiral#1222):
// three variants of the Accept screen and its Settings row, switchable with ?variant=A|B|C,
// ?scene=first|reask|inbox|settings, ?harness=copilot|codex and ?platform=mac|windows. Stub data, no writes.
import { useEffect, useState } from 'preact/hooks';
import { Button } from './Button';
import { Flag } from './Flag';
import './HarnessRiskPrototype.css';

type Harness = 'copilot' | 'codex';
type Platform = 'mac' | 'windows';
type Scene = 'first' | 'reask' | 'inbox' | 'settings';

interface Risk {
  id: string;
  title: string;
  detail: string;
  /** Who it applies to. */
  on: Record<Harness, Platform[]>;
}

// The draft risk list from the map, worded for the engineer. Ids are stable: the record keeps ids, not a hash.
const RISKS: Risk[] = [
  {
    id: 'guard-unchecked',
    title: "Admiral's guard doesn't check its calls",
    detail:
      'On Claude a hook checks every command before it runs and stops the dangerous ones: force pushes, deletes outside the checkout, reading secrets. {H} runs its commands without that check, attended or on autopilot.',
    on: { copilot: ['mac', 'windows'], codex: ['mac', 'windows'] },
  },
  {
    id: 'writer-no-sandbox',
    title: 'Writers run without an OS sandbox',
    detail:
      "A ship or crew boat that writes can change any file your user account can, not only its checkout. On Claude and on Codex on the Mac, the OS keeps it to the checkout.",
    on: { copilot: ['mac', 'windows'], codex: ['windows'] },
  },
  {
    id: 'readonly-git-output',
    title: 'A read-only teammate can still write a file',
    detail:
      "Reviewers and scouts are read-only because of the tools they're given, not a sandbox. `git log --output=<file>` gets through that list and writes the file.",
    on: { copilot: ['mac'], codex: [] },
  },
  {
    id: 'readonly-codex-rules',
    title: 'Your Codex allow rules run outside a read-only boat',
    detail:
      'Read-only crew boats run without `--ignore-rules`, so a command an allow rule in ~/.codex/rules covers runs outside the read-only sandbox, with your permissions.',
    on: { copilot: [], codex: ['mac', 'windows'] },
  },
  {
    id: 'advisor-not-consulted',
    title: "The advisor isn't consulted",
    detail:
      'Under autopilot, a Claude ship asks the advisor before it takes the default on a low-stakes call. A {H} ship takes the default on its own. High-stakes calls still come to your Inbox.',
    on: { copilot: ['mac', 'windows'], codex: ['mac', 'windows'] },
  },
  {
    id: 'role-is-label',
    title: "A crew member's role is only a label",
    detail:
      "Launching a boat as a reviewer doesn't make it read-only. Read-only comes only from the flags its launcher passes.",
    on: { copilot: ['mac', 'windows'], codex: ['mac', 'windows'] },
  },
];

const NAME: Record<Harness, string> = { copilot: 'Copilot', codex: 'Codex' };
const PLACE: Record<Platform, string> = { mac: 'the Mac', windows: 'Windows' };
const VERSION: Record<Harness, string> = { copilot: '1.0.120', codex: '0.71.0' };
const FLEET = 'Work';
// In the re-ask scene, the list has gained this risk since the engineer accepted.
const NEW_ID = 'role-is-label';

const risksFor = (h: Harness, p: Platform) => RISKS.filter((r) => r.on[h].includes(p));
const fill = (s: string, h: Harness) => s.replaceAll('{H}', NAME[h]);

function Detail({ text, h }: { text: string; h: Harness }) {
  // Backticks become code, as in the rest of the app's prose.
  const parts = fill(text, h).split('`');
  return <>{parts.map((p, i) => (i % 2 ? <code key={i}>{p}</code> : p))}</>;
}

// ---- prototype state from the URL ----

const KEYS = { variant: ['A', 'B', 'C'], scene: ['first', 'reask', 'inbox', 'settings'], harness: ['copilot', 'codex'], platform: ['mac', 'windows'] } as const;
type Key = keyof typeof KEYS;
const readParam = (k: Key) => {
  const v = new URLSearchParams(location.search).get(k);
  return v && (KEYS[k] as readonly string[]).includes(v) ? v : KEYS[k][0];
};

function useParams() {
  const [, tick] = useState(0);
  useEffect(() => {
    const on = () => tick((n) => n + 1);
    window.addEventListener('prototype-variant', on);
    return () => window.removeEventListener('prototype-variant', on);
  }, []);
  const set = (k: Key, v: string) => {
    const u = new URL(location.href);
    u.searchParams.set(k, v);
    history.replaceState(history.state, '', u);
    window.dispatchEvent(new Event('prototype-variant'));
  };
  return { variant: readParam('variant'), scene: readParam('scene') as Scene, harness: readParam('harness') as Harness, platform: readParam('platform') as Platform, set };
}

const VARIANT_NAMES: Record<string, string> = { A: 'Sheet, one list per platform', B: 'One list per harness, platform columns', C: 'Tick each risk in the launch form' };

function Bar({ p }: { p: ReturnType<typeof useParams> }) {
  const keys = KEYS.variant as readonly string[];
  const at = keys.indexOf(p.variant);
  const step = (d: number) => p.set('variant', keys[(at + d + keys.length) % keys.length]!);
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement).closest('input, textarea, select, [contenteditable]')) return;
      if (e.key === 'ArrowLeft') step(-1);
      if (e.key === 'ArrowRight') step(1);
    };
    window.addEventListener('keydown', on);
    return () => window.removeEventListener('keydown', on);
  });
  const chips = (k: Key, labels: Record<string, string>) => (
    <span class="hr-chips">
      {(KEYS[k] as readonly string[]).map((v) => (
        <button type="button" class={p[k] === v ? 'on' : ''} onClick={() => p.set(k, v)}>
          {labels[v] ?? v}
        </button>
      ))}
    </span>
  );
  return (
    <div class="proto-switch hr-switch">
      <span class="hr-row">
        <button type="button" class="arrow" aria-label="Previous variant" onClick={() => step(-1)}>‹</button>
        <span>{`${p.variant} · ${VARIANT_NAMES[p.variant]}`}</span>
        <button type="button" class="arrow" aria-label="Next variant" onClick={() => step(1)}>›</button>
      </span>
      <span class="hr-row">
        {chips('scene', { first: 'First launch', reask: 'List grew', inbox: 'From Inbox', settings: 'Settings' })}
        {chips('harness', { copilot: 'Copilot', codex: 'Codex' })}
        {chips('platform', { mac: 'Mac', windows: 'Windows' })}
      </span>
    </div>
  );
}

// ---- shared bits ----

function Head({ h, p, scene }: { h: Harness; p: Platform; scene: Scene }) {
  const title = scene === 'reask' ? `${NAME[h]} on ${PLACE[p]} has a new risk` : `Accept ${NAME[h]}'s risks on ${PLACE[p]}?`;
  return (
    <div class="hr-head">
      <Flag harness={h} size="header" />
      <div>
        <h2 class="sheet-title">{title}</h2>
        <p class="muted">
          {FLEET} fleet · {NAME[h]} {VERSION[h]} · {p === 'mac' ? 'macOS' : 'Windows 11'}
        </p>
      </div>
    </div>
  );
}

function Lead({ h, p, scene }: { h: Harness; p: Platform; scene: Scene }) {
  if (scene === 'reask')
    return (
      <p class="hr-lead">
        You accepted {NAME[h]}'s risks on {PLACE[p]} on Dec 9. Admiral has found one more since. Until you accept it, {NAME[h]} ships in the {FLEET} fleet don't launch on {PLACE[p]}. Ships already running keep running.
      </p>
    );
  if (scene === 'inbox')
    return (
      <p class="hr-lead">
        The routine <strong>Nightly triage</strong> tried to launch a {NAME[h]} ship at 2:00 AM and was held: nobody has accepted {NAME[h]}'s risks on {PLACE[p]} in this fleet. Accept them and Admiral launches it now.
      </p>
    );
  return (
    <p class="hr-lead">
      {NAME[h]} is less safe than Claude in the ways below. Accept them once for the {FLEET} fleet on {PLACE[p]}, and Admiral launches {NAME[h]} ships and crew boats here, on autopilot too, without asking again. You can withdraw this in Settings.
    </p>
  );
}

function verb(scene: Scene) {
  return scene === 'reask' ? 'Accept and launch' : scene === 'inbox' ? 'Accept and launch the held ship' : 'Accept and launch';
}

// ---- Variant A: a sheet, one numbered list for this harness on this platform ----

function AcceptA({ h, p, scene }: { h: Harness; p: Platform; scene: Scene }) {
  const all = risksFor(h, p);
  const fresh = scene === 'reask' ? all.filter((r) => r.id === NEW_ID) : all;
  const old = scene === 'reask' ? all.filter((r) => r.id !== NEW_ID) : [];
  return (
    <div class="backdrop launch-backdrop stop-backdrop hr-wide">
      <div class="sheet wide hr-a" role="dialog" aria-modal="true">
        <Head h={h} p={p} scene={scene} />
        <Lead h={h} p={p} scene={scene} />
        <ol class="hr-a-list">
          {fresh.map((r) => (
            <li key={r.id}>
              <strong>
                {r.title}
                {scene === 'reask' ? <span class="hr-new">New</span> : null}
              </strong>
              <span class="hr-a-detail">
                <Detail text={r.detail} h={h} />
              </span>
            </li>
          ))}
        </ol>
        {old.length ? (
          <details class="hr-a-old">
            <summary>{old.length} you already accepted on Dec 9</summary>
            <ul>
              {old.map((r) => (
                <li key={r.id}>{r.title}</li>
              ))}
            </ul>
          </details>
        ) : null}
        <div class="launch-foot">
          <Button label="Cancel" variant="secondary" onClick={() => {}}>
            Cancel
          </Button>
          <Button label={verb(scene)} variant="primary" onClick={() => {}}>
            {verb(scene)}
          </Button>
        </div>
      </div>
    </div>
  );
}

// ---- Variant B: one list per harness, the platforms as columns ----

function Cell({ r, h, p, here, accepted }: { r: Risk; h: Harness; p: Platform; here: boolean; accepted: boolean }) {
  const applies = r.on[h].includes(p);
  if (!applies) return <td class="hr-b-na" title="Doesn't apply">—</td>;
  if (accepted) return <td class="hr-b-ok">Accepted</td>;
  return <td class={here ? 'hr-b-ask here' : 'hr-b-ask'}>{here ? 'Accept' : 'Not yet'}</td>;
}

function AcceptB({ h, p, scene }: { h: Harness; p: Platform; scene: Scene }) {
  const other: Platform = p === 'mac' ? 'windows' : 'mac';
  const rows = RISKS.filter((r) => r.on[h].length);
  // Re-ask: everything on this platform was accepted except the new risk. The other platform never was.
  const accepted = (r: Risk, q: Platform) => scene === 'reask' && q === p && r.id !== NEW_ID;
  return (
    <div class="backdrop launch-backdrop stop-backdrop hr-wide">
      <div class="sheet wide hr-b" role="dialog" aria-modal="true">
        <Head h={h} p={p} scene={scene} />
        <Lead h={h} p={p} scene={scene} />
        <table class="hr-b-table">
          <thead>
            <tr>
              <th>Risk</th>
              {(['mac', 'windows'] as Platform[]).map((q) => (
                <th class={q === p ? 'here' : ''}>{q === 'mac' ? 'Mac' : 'Windows'}{q === p ? ' (this launch)' : ''}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id} class={scene === 'reask' && r.id === NEW_ID ? 'fresh' : ''}>
                <td>
                  <strong>
                    {r.title}
                    {scene === 'reask' && r.id === NEW_ID ? <span class="hr-new">New</span> : null}
                  </strong>
                  <span class="muted hr-b-detail">
                    <Detail text={r.detail} h={h} />
                  </span>
                </td>
                <Cell r={r} h={h} p="mac" here={p === 'mac'} accepted={accepted(r, 'mac')} />
                <Cell r={r} h={h} p="windows" here={p === 'windows'} accepted={accepted(r, 'windows')} />
              </tr>
            ))}
          </tbody>
        </table>
        <p class="note">
          This accepts the {p === 'mac' ? 'Mac' : 'Windows'} column only. {PLACE[other][0]!.toUpperCase() + PLACE[other].slice(1)} asks at its first {NAME[h]} launch.
        </p>
        <div class="launch-foot">
          <Button label="Cancel" variant="secondary" onClick={() => {}}>
            Cancel
          </Button>
          <Button label={verb(scene)} variant="primary" onClick={() => {}}>
            {verb(scene)}
          </Button>
        </div>
      </div>
    </div>
  );
}

// ---- Variant C: no separate screen; the launch form's foot asks for a tick on each risk ----

function AcceptC({ h, p, scene }: { h: Harness; p: Platform; scene: Scene }) {
  const all = risksFor(h, p);
  const [ticked, setTicked] = useState<Set<string>>(() => new Set(scene === 'reask' ? all.filter((r) => r.id !== NEW_ID).map((r) => r.id) : []));
  const [open, setOpen] = useState<string | null>(null);
  useEffect(() => setTicked(new Set(scene === 'reask' ? all.filter((r) => r.id !== NEW_ID).map((r) => r.id) : [])), [h, p, scene]);
  const left = all.filter((r) => !ticked.has(r.id)).length;
  const toggle = (id: string) => setTicked((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  return (
    <div class="backdrop launch-backdrop stop-backdrop hr-wide">
      <div class="sheet wide launch-form hr-c" role="dialog" aria-modal="true">
        <h2 class="sheet-title">{scene === 'inbox' ? 'Launch the held ship' : 'Launch a ship'}</h2>
        <div class="hr-c-fake">
          <span class="hr-c-field"><Flag harness={h} size="row" /> {NAME[h]} dock</span>
          <span class="hr-c-field">jbuffin/admiral · main</span>
          <span class="hr-c-field">Order: Triage new issues</span>
        </div>
        <section class="hr-c-box">
          <h3>
            {scene === 'reask' ? `One new risk for ${NAME[h]} on ${PLACE[p]}` : `${NAME[h]} on ${PLACE[p]} hasn't been accepted in the ${FLEET} fleet`}
          </h3>
          <p class="muted">Tick each to accept it. You won't be asked again for this fleet on {PLACE[p]} unless the list grows.</p>
          <ul class="hr-c-list">
            {all.map((r) => {
              const locked = scene === 'reask' && r.id !== NEW_ID;
              return (
                <li key={r.id} class={locked ? 'locked' : ''}>
                  <label>
                    <input type="checkbox" checked={ticked.has(r.id)} disabled={locked} onChange={() => toggle(r.id)} />
                    <span>
                      {r.title}
                      {scene === 'reask' && r.id === NEW_ID ? <span class="hr-new">New</span> : null}
                    </span>
                  </label>
                  <button type="button" class="hr-c-why" onClick={() => setOpen(open === r.id ? null : r.id)}>
                    {open === r.id ? 'Less' : 'Why'}
                  </button>
                  {open === r.id ? (
                    <p class="muted hr-c-detail">
                      <Detail text={r.detail} h={h} />
                    </p>
                  ) : null}
                </li>
              );
            })}
          </ul>
        </section>
        <div class="launch-foot">
          <Button label="Cancel" variant="secondary" onClick={() => {}}>
            Cancel
          </Button>
          <Button label="Launch" variant="primary" disabled={left > 0} reason={left ? `Tick the ${left} risk${left > 1 ? 's' : ''} left` : undefined} onClick={() => {}}>
            {left ? `Launch (${left} to accept)` : 'Launch'}
          </Button>
        </div>
      </div>
    </div>
  );
}

// ---- Inbox item that opens the Accept screen ----

function InboxItem({ h, p, onAccept }: { h: Harness; p: Platform; onAccept: () => void }) {
  return (
    <div class="backdrop hr-inbox-bg">
      <div class="box hr-inbox">
        <p class="muted">Inbox · {FLEET} · 2:00 AM</p>
        <strong>Couldn't launch Nightly triage on {NAME[h]}</strong>
        <p>Nobody has accepted {NAME[h]}'s risks on {PLACE[p]} in this fleet, so the routine's ship is held.</p>
        <div class="launch-foot">
          <Button label="Dismiss" variant="secondary" onClick={() => {}}>
            Dismiss
          </Button>
          <Button label="Accept" variant="primary" onClick={onAccept}>
            Accept…
          </Button>
        </div>
      </div>
    </div>
  );
}

// ---- Settings: how the acceptance shows and is withdrawn ----

const RUNNING: Record<Harness, Record<Platform, number>> = { copilot: { mac: 3, windows: 0 }, codex: { mac: 1, windows: 0 } };

function Withdraw({ h, p, onClose }: { h: Harness; p: Platform; onClose: () => void }) {
  const n = RUNNING[h][p];
  return (
    <div class="backdrop launch-backdrop stop-backdrop">
      <div class="sheet" role="dialog" aria-modal="true">
        <h2 class="sheet-title">Withdraw {NAME[h]} on {PLACE[p]}?</h2>
        <p>
          {n ? `${n} ${NAME[h]} ship${n > 1 ? 's are' : ' is'} running under it on ${PLACE[p]}. They keep running. ` : `No ${NAME[h]} ships are running on ${PLACE[p]}. `}
          New launches, resumes and crew boats on {NAME[h]} will ask you to accept again. Unattended launches go to your Inbox.
        </p>
        <div class="launch-foot">
          <Button label="Cancel" variant="secondary" onClick={onClose}>
            Cancel
          </Button>
          <Button label="Withdraw" variant="danger" onClick={onClose}>
            Withdraw
          </Button>
        </div>
      </div>
    </div>
  );
}

function SettingsA({ h }: { h: Harness }) {
  // A: one row per platform under the harness, the list behind "Show".
  const [open, setOpen] = useState<Platform | null>(null);
  const [withdraw, setWithdraw] = useState<Platform | null>(null);
  const state: Record<Platform, 'accepted' | 'none'> = { mac: 'accepted', windows: 'none' };
  return (
    <div class="box hr-set">
      <div class="harness-head">
        <Flag harness={h} size="header" />
        <h2>{NAME[h]}</h2>
        <span class="muted">version {VERSION[h]}</span>
      </div>
      <h3>Accepted risks</h3>
      <ul class="set-list">
        {(['mac', 'windows'] as Platform[]).map((p) => (
          <li class="set hr-set-row" key={p}>
            <div class="set-text">
              <strong>{p === 'mac' ? 'Mac' : 'Windows'}</strong>
              <span class="muted">
                {state[p] === 'accepted'
                  ? `${risksFor(h, p).length} risks accepted Dec 9 on ${NAME[h]} ${VERSION[h]}${RUNNING[h][p] ? ` · ${RUNNING[h][p]} ships running` : ''}`
                  : 'Not accepted. Asks at the first launch on Windows.'}
              </span>
              {open === p ? (
                <ul class="hr-set-risks">
                  {risksFor(h, p).map((r) => (
                    <li key={r.id}>{r.title}</li>
                  ))}
                </ul>
              ) : null}
            </div>
            {state[p] === 'accepted' ? (
              <span class="hr-set-actions">
                <Button label="Show" variant="quiet" onClick={() => setOpen(open === p ? null : p)}>
                  {open === p ? 'Hide' : 'Show'}
                </Button>
                <Button label="Withdraw" variant="secondary" onClick={() => setWithdraw(p)}>
                  Withdraw
                </Button>
              </span>
            ) : (
              <Button label="Review and accept" variant="secondary" onClick={() => {}}>
                Review and accept
              </Button>
            )}
          </li>
        ))}
      </ul>
      {withdraw ? <Withdraw h={h} p={withdraw} onClose={() => setWithdraw(null)} /> : null}
    </div>
  );
}

function SettingsB({ h }: { h: Harness }) {
  // B: the same table as the Accept screen, a Withdraw under each accepted column.
  const [withdraw, setWithdraw] = useState<Platform | null>(null);
  const rows = RISKS.filter((r) => r.on[h].length);
  return (
    <div class="box hr-set">
      <div class="harness-head">
        <Flag harness={h} size="header" />
        <h2>{NAME[h]} risks in the {FLEET} fleet</h2>
      </div>
      <table class="hr-b-table">
        <thead>
          <tr>
            <th>Risk</th>
            <th>Mac</th>
            <th>Windows</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id}>
              <td>
                <strong>{r.title}</strong>
              </td>
              <Cell r={r} h={h} p="mac" here={false} accepted />
              <Cell r={r} h={h} p="windows" here={false} accepted={false} />
            </tr>
          ))}
          <tr class="hr-b-foot">
            <td class="muted">Accepted Dec 9 on {NAME[h]} {VERSION[h]}</td>
            <td>
              <Button label="Withdraw Mac" variant="secondary" onClick={() => setWithdraw('mac')}>
                Withdraw
              </Button>
            </td>
            <td class="muted">—</td>
          </tr>
        </tbody>
      </table>
      {withdraw ? <Withdraw h={h} p={withdraw} onClose={() => setWithdraw(null)} /> : null}
    </div>
  );
}

function SettingsC({ h }: { h: Harness }) {
  // C: no section of its own; one line per accepted (harness, platform) in a fleet-wide "Accepted risks" list.
  const [withdraw, setWithdraw] = useState<Platform | null>(null);
  const lines: { h: Harness; p: Platform }[] = [
    { h, p: 'mac' },
    { h: h === 'copilot' ? 'codex' : 'copilot', p: 'mac' },
  ];
  return (
    <div class="box hr-set">
      <h2>Accepted risks</h2>
      <p class="muted">Harnesses less safe than Claude that you've accepted in the {FLEET} fleet.</p>
      <ul class="set-list">
        {lines.map((l) => (
          <li class="set hr-set-row" key={`${l.h}-${l.p}`}>
            <Flag harness={l.h} size="row" />
            <div class="set-text">
              <strong>
                {NAME[l.h]} on {PLACE[l.p]}
              </strong>
              <span class="muted">
                {risksFor(l.h, l.p).map((r) => r.title).join(' · ')}
              </span>
              <span class="muted">Dec 9 · {RUNNING[l.h][l.p]} running</span>
            </div>
            <Button label={`Withdraw ${NAME[l.h]}`} variant="secondary" onClick={() => setWithdraw(l.p)}>
              Withdraw
            </Button>
          </li>
        ))}
      </ul>
      {withdraw ? <Withdraw h={h} p={withdraw} onClose={() => setWithdraw(null)} /> : null}
    </div>
  );
}

function SettingsPage({ variant, h }: { variant: string; h: Harness }) {
  return (
    <div class="backdrop hr-settings-bg">
      <div class="hr-settings">
        <p class="muted">Preferences › {FLEET} › Harness capabilities</p>
        {variant === 'A' ? <SettingsA h={h} /> : variant === 'B' ? <SettingsB h={h} /> : <SettingsC h={h} />}
      </div>
    </div>
  );
}

export function HarnessRiskPrototype() {
  const p = useParams();
  const [inboxOpened, setInboxOpened] = useState(false);
  useEffect(() => setInboxOpened(false), [p.scene]);
  if (!import.meta.env.DEV) return null;
  const { variant: v, scene, harness: h, platform: pl } = p;
  const Accept = v === 'A' ? AcceptA : v === 'B' ? AcceptB : AcceptC;
  return (
    <>
      {scene === 'settings' ? (
        <SettingsPage variant={v} h={h} />
      ) : scene === 'inbox' && !inboxOpened ? (
        <InboxItem h={h} p={pl} onAccept={() => setInboxOpened(true)} />
      ) : (
        <Accept key={`${v}-${scene}-${h}-${pl}`} h={h} p={pl} scene={scene} />
      )}
      <Bar p={p} />
    </>
  );
}
