import type { StationLoad } from './api';

/** `no-load` is a station whose Admiral gives none; `failed` is one that did not answer. */
export type Figures = { state: 'ok'; load: StationLoad } | { state: 'no-load' } | { state: 'failed' };

export function StationFigures(_props: { figures: Figures }) {
  return null;
}
