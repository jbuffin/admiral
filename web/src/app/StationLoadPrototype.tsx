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
}

const STUB: Station[] = [
  { name: 'Mac Studio', home: true, state: 'ok', cpu: 34, ram: 58, pressure: 1, ssd: 71, load: [6.2, 5.8, 5.1], cores: 24, ships: 4 },
  { name: 'MacBook Pro', state: 'ok', cpu: 88, ram: 83, pressure: 2, ssd: 92, load: [14.3, 11.0, 9.2], cores: 12, ships: 2 },
  { name: 'Mac mini', state: 'old', version: '0.38', ships: 1 },
  { name: 'MacBook Air', state: 'unreachable', seen: '14 min ago', ships: 0 },
];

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
function useStations() {
  const [list, setList] = useState(STUB);
  useEffect(() => {
    const id = setInterval(() => {
      setList((l) =>
        l.map((s) => (s.state !== 'ok' ? s : { ...s, cpu: Math.max(1, Math.min(100, s.cpu! + Math.round((Math.random() - 0.5) * 12))), load: [Math.max(0, s.load![0] + (Math.random() - 0.5)), s.load![1], s.load![2]] as [number, number, number] })),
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

const VARIANTS = [
  { key: 'A', name: 'Rows with Stats minis', C: VariantA },
  { key: 'B', name: 'Select + chosen card', C: VariantB },
  { key: 'C', name: 'Chips + compare table', C: VariantC },
];

export function StationLoadPrototype() {
  const list = useStations();
  const [chosen, choose] = useState('Mac Studio');
  const [v] = useVariant(VARIANTS.map((x) => x.key));
  const V = VARIANTS.find((x) => x.key === v)!.C;
  return (
    <>
      <V list={list} chosen={chosen} choose={choose} />
      <PrototypeSwitcher variants={VARIANTS} />
    </>
  );
}
