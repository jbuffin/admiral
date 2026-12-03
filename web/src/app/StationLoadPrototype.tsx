// PROTOTYPE: how each station's load shows in launch orders. Stub data only; lives on a prototype/ branch, never merge.
// Three variants, switch with ?variant=A|B|C or the floating bar (← → keys).
import { useEffect, useState } from 'preact/hooks';
import './StationLoadPrototype.css';
import { PrototypeSwitcher, useVariant } from './PrototypeSwitcher';

type Pressure = 1 | 2 | 4;
interface Station {
  name: string;
  home?: boolean;
  state: 'ok' | 'unreachable' | 'old';
  version?: string;
  seen?: string;
  cpu?: number;
  ram?: number;
  pressure?: Pressure;
  ssd?: number;
  load?: [number, number, number];
  cores?: number;
  ships: number;
  /** Order of the engineer's last launches here: 1 is the most recent. */
  recent?: number;
  /** CPU % is still gathering its first two samples. */
  gathering?: boolean;
}

const STUB: Station[] = [
  { name: 'Mac Studio', home: true, state: 'ok', cpu: 34, ram: 58, pressure: 1, ssd: 71, load: [6.2, 5.8, 5.1], cores: 24, ships: 4 },
  { name: 'MacBook Pro', state: 'ok', cpu: 88, ram: 83, pressure: 2, ssd: 92, load: [14.3, 11.0, 9.2], cores: 12, ships: 2 },
  { name: 'Mac mini', state: 'old', version: '0.38', ships: 1 },
  { name: 'MacBook Air', state: 'unreachable', seen: '14 min ago', ships: 0 },
];

// D shows more stations, to see the cap and the order: home, recents, the rest, unreachable last.
const MANY: Station[] = [
  { name: 'iMac', state: 'unreachable', seen: '2 h ago', ships: 0 },
  { name: 'Mac Pro', state: 'ok', cpu: 12, ram: 41, pressure: 1, ssd: 38, load: [2.1, 2.4, 2.2], cores: 28, ships: 0 },
  { name: 'MacBook Pro', state: 'ok', cpu: 88, ram: 83, pressure: 2, ssd: 92, load: [14.3, 11.0, 9.2], cores: 12, ships: 2, recent: 1 },
  { name: 'MacBook Air', state: 'unreachable', seen: '14 min ago', ships: 0 },
  { name: 'Mac Studio', home: true, state: 'ok', cpu: 34, ram: 58, pressure: 1, ssd: 71, load: [6.2, 5.8, 5.1], cores: 24, ships: 4, recent: 2 },
  { name: 'Studio 2', state: 'ok', gathering: true, ram: 22, pressure: 1, ssd: 54, load: [0.8, 0.9, 1.0], cores: 24, ships: 0 },
  { name: 'Mac mini', state: 'ok', cpu: 97, ram: 91, pressure: 4, ssd: 66, load: [16.0, 15.2, 12.8], cores: 10, ships: 3, recent: 3 },
];
const rank = (s: Station) => (s.home ? 0 : s.state === 'unreachable' ? 3 : s.recent ? 1 : 2);
const ordered = (l: Station[]) => [...l].sort((a, b) => rank(a) - rank(b) || (a.recent ?? 99) - (b.recent ?? 99) || a.name.localeCompare(b.name));

// Proposed warning lines: CPU and SSD turn orange at 80 % and red at 95 %; RAM follows macOS memory pressure (Stats' colours); load turns orange past one runnable thread per core, red past 1.5.
type Tone = 'ok' | 'warn' | 'bad';
const pct = (n: number): Tone => (n >= 95 ? 'bad' : n >= 80 ? 'warn' : 'ok');
const press = (p: Pressure): Tone => (p === 4 ? 'bad' : p === 2 ? 'warn' : 'ok');
const loadTone = (s: Station): Tone => {
  const r = s.load![0] / s.cores!;
  return r >= 1.5 ? 'bad' : r >= 1 ? 'warn' : 'ok';
};
const worst = (s: Station): Tone => {
  if (s.state !== 'ok') return 'ok';
  const ts = [pct(s.cpu!), press(s.pressure!), pct(s.ssd!), loadTone(s)];
  return ts.includes('bad') ? 'bad' : ts.includes('warn') ? 'warn' : 'ok';
};
const loads = (s: Station) => s.load!.map((n) => n.toFixed(2)).join(' ');
const unavailable = (s: Station) => (s.state === 'unreachable' ? `Unreachable · seen ${s.seen}` : `Admiral ${s.version} · too old to report load`);

// The figures drift every 5 s, as the picker's poll would.
function useStations(start: Station[]) {
  const [list, setList] = useState(start);
  useEffect(() => {
    const t = setTimeout(() => setList((l) => l.map((s) => (s.gathering ? { ...s, gathering: false, cpu: 7 } : s))), 4000);
    return () => clearTimeout(t);
  }, []);
  useEffect(() => {
    const id = setInterval(() => {
      setList((l) =>
        l.map((s) => (s.state !== 'ok' || s.gathering ? s : { ...s, cpu: Math.max(1, Math.min(100, s.cpu! + Math.round((Math.random() - 0.5) * 12))), load: [Math.max(0, s.load![0] + (Math.random() - 0.5)), s.load![1], s.load![2]] as [number, number, number] })),
      );
    }, 5000);
    return () => clearInterval(id);
  }, []);
  return list;
}

function Mini({ label, value, tone }: { label: string; value: string; tone: Tone }) {
  return (
    <span class="sl-mini">
      <span class="sl-mini-l">{label}</span>
      <span class={`sl-mini-v sl-${tone}`}>{value}</span>
    </span>
  );
}

function Minis({ s }: { s: Station }) {
  return (
    <span class="sl-minis">
      <Mini label="CPU" value={`${s.cpu}%`} tone={pct(s.cpu!)} />
      <Mini label="RAM" value={`${s.ram}%`} tone={press(s.pressure!)} />
      <Mini label="SSD" value={`${s.ssd}%`} tone={pct(s.ssd!)} />
    </span>
  );
}

const Home = () => <span class="sl-home">home</span>;

/** A: every station is a row with Stats' mini widgets; the chosen row opens to its load averages. */
function VariantA({ list, chosen, choose }: Props) {
  return (
    <fieldset class="sl-a">
      <legend>Station</legend>
      <div class="sl-a-box">
      {list.map((s) => {
        const on = chosen === s.name;
        const off = s.state === 'unreachable';
        return (
          <label key={s.name} class={`sl-a-row${on ? ' on' : ''}${off ? ' off' : ''}`}>
            <input type="radio" name="station" checked={on} disabled={off} onChange={() => choose(s.name)} />
            <span class="sl-a-id">
              <span class="sl-a-name">
                {s.name} {s.home ? <Home /> : null}
              </span>
              <span class="meta">{s.state === 'ok' ? `${s.ships} ships` : unavailable(s)}</span>
              {on && s.state === 'ok' ? <span class={`meta sl-load sl-${loadTone(s)}`}>{`Load ${loads(s)} · ${s.cores} cores`}</span> : null}
            </span>
            {s.state === 'ok' ? <Minis s={s} /> : null}
          </label>
        );
      })}
      </div>
    </fieldset>
  );
}

function Bar({ label, value, tone, sub }: { label: string; value: number; tone: Tone; sub?: string }) {
  return (
    <div class="sl-bar">
      <span class="sl-bar-l">{label}</span>
      <span class="sl-bar-track">
        <span class={`sl-bar-fill sl-bg-${tone}`} style={{ width: `${value}%` }} />
      </span>
      <span class={`sl-bar-v sl-${tone}`}>{`${value}%`}</span>
      {sub ? <span class="sl-bar-sub meta">{sub}</span> : null}
    </div>
  );
}

/** B: a plain select like Checkout; only the chosen station's load shows, as bars in a card under it. */
function VariantB({ list, chosen, choose }: Props) {
  const s = list.find((x) => x.name === chosen)!;
  return (
    <div class="sl-b">
      <label class="field">
        <span>Station</span>
        <select value={chosen} onChange={(e) => choose((e.target as HTMLSelectElement).value)}>
          {list.map((x) => (
            <option key={x.name} value={x.name} disabled={x.state === 'unreachable'}>
              {`${x.name}${x.home ? ' (home)' : ''}${x.state === 'ok' ? ` · CPU ${x.cpu}% · RAM ${x.ram}%` : x.state === 'old' ? ' · no load' : ' · unreachable'}`}
            </option>
          ))}
        </select>
      </label>
      {s.state === 'ok' ? (
        <div class="sl-b-card">
          <Bar label="CPU" value={s.cpu!} tone={pct(s.cpu!)} />
          <Bar label="RAM" value={s.ram!} tone={press(s.pressure!)} sub={s.pressure === 1 ? 'pressure normal' : s.pressure === 2 ? 'pressure warning' : 'pressure critical'} />
          <Bar label="SSD" value={s.ssd!} tone={pct(s.ssd!)} />
          <div class="sl-b-load">
            <span class="sl-bar-l">Load</span>
            <span class={`sl-${loadTone(s)}`}>{loads(s)}</span>
            <span class="meta">{`1, 5, 15 min · ${s.cores} cores · ${s.ships} ships`}</span>
          </div>
        </div>
      ) : (
        <p class="note warn">{s.state === 'old' ? `${unavailable(s)}. Launching there still works.` : unavailable(s)}</p>
      )}
    </div>
  );
}

const DOT: Record<Tone, string> = { ok: 'normal', warn: 'busy', bad: 'strained' };

/** C: stations as chips with one status dot (the worst of the four); "Compare" opens all stations side by side. */
function VariantC({ list, chosen, choose }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <fieldset class="sl-c">
      <legend>
        Station
        <button type="button" class="sl-c-cmp" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? 'Hide load' : 'Compare load'}
        </button>
      </legend>
      <div class="sl-c-chips">
        {list.map((s) => {
          const on = chosen === s.name;
          const off = s.state === 'unreachable';
          return (
            <label key={s.name} class={`dock sl-c-chip${on ? ' on' : ''}${off ? ' off' : ''}`} title={s.state === 'ok' ? DOT[worst(s)] : unavailable(s)}>
              <input type="radio" name="station" checked={on} disabled={off} onChange={() => choose(s.name)} />
              <span class={`sl-dot sl-bg-${s.state === 'ok' ? worst(s) : 'none'}`} />
              {s.name}
              {s.home ? <Home /> : null}
            </label>
          );
        })}
      </div>
      {open ? (
        <div class="sl-c-table-wrap">
          <table class="sl-c-table">
            <thead>
              <tr>
                <th />
                {list.map((s) => (
                  <th key={s.name} class={chosen === s.name ? 'on' : ''}>{s.name}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {(['CPU', 'RAM', 'SSD', 'Load', 'Ships'] as const).map((row) => (
                <tr key={row}>
                  <th>{row}</th>
                  {list.map((s) => (
                    <td key={s.name} class={chosen === s.name ? 'on' : ''}>
                      {s.state !== 'ok' ? (row === 'CPU' ? <span class="meta">{s.state === 'old' ? `v${s.version}` : 'offline'}</span> : '—')
                        : row === 'CPU' ? <span class={`sl-${pct(s.cpu!)}`}>{s.cpu}%</span>
                        : row === 'RAM' ? <span class={`sl-${press(s.pressure!)}`}>{s.ram}%</span>
                        : row === 'SSD' ? <span class={`sl-${pct(s.ssd!)}`}>{s.ssd}%</span>
                        : row === 'Load' ? <span class={`sl-${loadTone(s)}`} title={`${s.cores} cores`}>{loads(s)}</span>
                        : s.ships}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        (() => {
          const s = list.find((x) => x.name === chosen)!;
          return s.state === 'ok' ? <p class="note">{`${s.name}: CPU ${s.cpu}% · RAM ${s.ram}% · SSD ${s.ssd}% · load ${s.load![0].toFixed(2)}`}</p> : <p class="note warn">{unavailable(s)}</p>;
        })()
      )}
    </fieldset>
  );
}

interface Props {
  list: Station[];
  chosen: string;
  choose: (n: string) => void;
}

// D: calm figures stay plain; only a figure past its line turns amber or red.
const plain = (t: Tone) => (t === 'ok' ? 'plain' : t);

function DFig({ label, value, tone, busy }: { label: string; value?: number; tone: Tone; busy?: boolean }) {
  return (
    <span class="sl-mini">
      <span class="sl-mini-l">{label}</span>
      {busy ? (
        <span class="sl-mini-v sl-plain sl-gather">
          <span class="spinner" aria-label="Gathering" />%
        </span>
      ) : (
        <span class={`sl-mini-v sl-${plain(tone)}`}>{`${value}%`}</span>
      )}
    </span>
  );
}

/** D: A's figures inside C's chips, as a grid of cards that stops growing at four rows and scrolls. */
function VariantD({ list, chosen, choose }: Props) {
  const s = list.find((x) => x.name === chosen)!;
  return (
    <fieldset class="sl-d">
      <legend>Station</legend>
      <div class="sl-d-grid">
        {ordered(list).map((x) => {
          const on = chosen === x.name;
          const off = x.state === 'unreachable';
          return (
            <label key={x.name} class={`dock sl-d-card${on ? ' on' : ''}${off ? ' off' : ''}`}>
              <input type="radio" name="station" checked={on} disabled={off} onChange={() => choose(x.name)} />
              <span class="sl-d-name">
                {x.name}
                {x.home ? <Home /> : null}
              </span>
              {x.state === 'ok' ? (
                <span class="sl-minis">
                  <DFig label="CPU" value={x.cpu} tone={x.gathering ? 'ok' : pct(x.cpu!)} busy={x.gathering} />
                  <DFig label="RAM" value={x.ram} tone={press(x.pressure!)} />
                  <DFig label="SSD" value={x.ssd} tone={pct(x.ssd!)} />
                </span>
              ) : (
                <span class="meta sl-d-why">{x.state === 'unreachable' ? `Unreachable · ${x.seen}` : 'Too old to report load'}</span>
              )}
            </label>
          );
        })}
      </div>
      {s.state === 'ok' ? <p class={`note sl-d-detail sl-${plain(loadTone(s))}`}>{`${s.name} · load ${loads(s)} · ${s.cores} cores · ${s.ships} ships`}</p> : null}
    </fieldset>
  );
}

const VARIANTS = [
  { key: 'A', name: 'Rows with Stats minis', C: VariantA },
  { key: 'B', name: 'Select + chosen card', C: VariantB },
  { key: 'C', name: 'Chips + compare table', C: VariantC },
  { key: 'D', name: 'Cards: A in C, capped', C: VariantD },
];

export function StationLoadPrototype() {
  const [v] = useVariant(VARIANTS.map((x) => x.key));
  const list = useStations(v === 'D' ? MANY : STUB);
  const [chosen, choose] = useState('Mac Studio');
  const V = VARIANTS.find((x) => x.key === v)!.C;
  return (
    <>
      <V list={list} chosen={chosen} choose={choose} />
      <PrototypeSwitcher variants={VARIANTS} />
    </>
  );
}
