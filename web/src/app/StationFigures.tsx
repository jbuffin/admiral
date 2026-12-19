import type { StationLoad } from './api';

/** `no-load` is a station whose Admiral gives none; `failed` is one that did not answer. */
export type Figures = { state: 'ok'; load: StationLoad } | { state: 'no-load' } | { state: 'failed' };

type Tone = 'warn' | 'err' | undefined;

const toneAt = (percent: number): Tone => (percent >= 95 ? 'err' : percent >= 80 ? 'warn' : undefined);
// macOS's memory pressure levels: a full RAM alone is not a problem. A station that reports none (Linux) counts memory
// still available, so its used share is the signal.
const pressureTone = (level: number | undefined): Tone => (level === 4 ? 'err' : level === 2 ? 'warn' : undefined);

function Figure({ name, percent, tone, reading }: { name: string; percent: number | undefined; tone?: Tone; reading?: boolean }) {
  return (
    <div class="sl-mini" role="group" aria-label={name}>
      <span class="sl-mini-label">{name}</span>
      {percent !== undefined ? (
        <span class="sl-mini-value" data-tone={tone}>
          {Math.round(percent)}%
        </span>
      ) : reading ? (
        <span class="spinner" role="status" aria-label={`Reading ${name}`} />
      ) : (
        <span class="sl-mini-value">—</span>
      )}
    </div>
  );
}

export function StationFigures({ figures }: { figures: Figures }) {
  const load: StationLoad = figures.state === 'ok' ? figures.load : {};
  const { cpuPercent: cpu, ramPercent: ram, ssdPercent: ssd } = load;
  // From the shown value, so 79.6 reads 80% and warns.
  const tone = (percent: number | undefined) => (percent === undefined ? undefined : toneAt(Math.round(percent)));
  return (
    <div class="sl-minis">
      <Figure name="CPU" percent={cpu} tone={tone(cpu)} reading={figures.state === 'ok'} />
      <Figure name="RAM" percent={ram} tone={load.memoryPressure === undefined ? tone(ram) : pressureTone(load.memoryPressure)} />
      <Figure name="SSD" percent={ssd} tone={tone(ssd)} />
      {figures.state === 'no-load' ? <span class="note">update to show load</span> : null}
    </div>
  );
}
