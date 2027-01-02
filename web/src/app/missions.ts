// What the Missions page reads and writes; the shapes are in docs/api.md.
import { fleetApi, type FleetAddress } from './fleetAddress';
import { ROLES, updateStateWords, type CrewMember, type UpdateStates } from './crew';

export const ENGINEER = 'engineer';

export interface MissionFields {
  name: string;
  'pick-me-when': string;
  'source-of-truth': string;
  'task-force': string[];
  builder: string;
  checker: string;
  'stop-rule': string;
  delivery: string;
  procedure: string;
}

export type FieldKey = keyof MissionFields;
export const FIELD_KEYS: FieldKey[] = ['name', 'pick-me-when', 'source-of-truth', 'task-force', 'builder', 'checker', 'stop-rule', 'delivery', 'procedure'];

export type Mission = MissionFields & {
  revision?: string;
  published?: boolean;
  shared?: CrewMember['shared'];
  shared_url?: string | null;
  sidecar_unreadable?: boolean;
  update?: string | null;
};

/** A mission that follows its upstream: shared, and not edited here. */
export const follows = (m: Mission) => !!m.shared && !m.shared.detached;

/** The words for a mission's update state, or null when it has none to show. The page-open check wins over the list's stored answer. */
export function missionWords(m: Mission, states: UpdateStates | null): string | null {
  if (!m.shared) return null;
  if (m.shared.detached) return 'Edited here';
  return updateStateWords(states?.[m.name] ?? m.update, `${m.shared.owner}/${m.shared.repo}`);
}

export interface BrokenMission {
  file: string;
  code: string;
  field: string | null;
  message: string;
  ignored: boolean;
  revision: string | null;
  text: string | null;
  fields: MissionFields | null;
}

export interface MissionData {
  harness: string;
  built_in_reason: string | null;
  missions: Mission[];
  built_in: Mission[];
  broken: BrokenMission[];
  warnings: { file?: string | null; code: string; message: string }[];
}

export const normalizeMissions = (d: Partial<MissionData>): MissionData => ({
  harness: d.harness ?? '',
  built_in_reason: d.built_in_reason ?? null,
  missions: d.missions ?? [],
  built_in: d.built_in ?? [],
  broken: d.broken ?? [],
  warnings: d.warnings ?? [],
});

export const missionsApi = (fleet: FleetAddress, harness: string, tail = '') => fleetApi(fleet, `/fleets/${encodeURIComponent(fleet.key)}/missions${tail}${harness ? `?harness=${encodeURIComponent(harness)}` : ''}`);

export const stemOf = (file: string) => file.replace(/\.md$/, '');

export const emptyMission = (): MissionFields => ({ name: '', 'pick-me-when': '', 'source-of-truth': '', 'task-force': [], builder: '', checker: '', 'stop-rule': '', delivery: '', procedure: '' });

/** The task force in the roles' order, with a builder or checker that is not aboard cleared. */
export function withForce(f: MissionFields, force: string[]): MissionFields {
  const aboard = ROLES.filter((r) => force.includes(r));
  const builder = aboard.includes(f.builder) ? f.builder : '';
  const checker = f.checker === ENGINEER || (aboard.includes(f.checker) && f.checker !== builder) ? f.checker : '';
  return { ...f, 'task-force': aboard, builder, checker };
}

/** A mission's fields as an answer gave them, else null; another station wrote them, so no type is trusted. */
export function readFields(raw: unknown): MissionFields | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  const str = (v: unknown) => (typeof v === 'string' ? v : '');
  const force = Array.isArray(o['task-force']) ? o['task-force'].map(str) : [];
  return { ...(Object.fromEntries(FIELD_KEYS.map((k) => [k, str(o[k])])) as unknown as MissionFields), 'task-force': force };
}

/** What the editor starts from: only the keys of a mission, and only choices its controls can show. */
export function editable(m: MissionFields): MissionFields {
  const f = Object.fromEntries(FIELD_KEYS.map((k) => [k, m[k]])) as unknown as MissionFields;
  return withForce(f, f['task-force']);
}
