import type { Source } from './api';
import type { FleetAddress } from './fleetAddress';
import { sourcesForFleet } from './launchForm';
export type SurfaceId = 'inbox' | 'ships' | 'orders' | 'chat' | 'campaigns' | 'routines' | 'crew' | 'missions' | 'preferences';

export interface Surface {
  id: SurfaceId;
  title: string;
  /** Names the active fleet. The inbox spans every fleet; Preferences is global. */
  scoped: boolean;
  line: string;
}

// In nav order.
export const SURFACES: Surface[] = [
  { id: 'inbox', title: 'Inbox', scoped: false, line: 'Whatever needs you, from every fleet, will land here.' },
  { id: 'ships', title: 'Ships', scoped: true, line: 'The ships sailing from this fleet will appear here.' },
  { id: 'orders', title: 'Orders', scoped: true, line: 'The orders this fleet\'s sources list will appear here.' },
  { id: 'chat', title: 'Chat', scoped: true, line: "This fleet's AdmiralBot will live here." },
  { id: 'campaigns', title: 'Campaigns', scoped: true, line: 'Campaigns for this fleet will be planned and followed here.' },
  { id: 'routines', title: 'Routines', scoped: true, line: 'The routines this fleet runs on a schedule will live here.' },
  { id: 'crew', title: 'Crew', scoped: true, line: 'The crew members of this fleet will live here.' },
  { id: 'missions', title: 'Missions', scoped: true, line: "This fleet's missions will live here." },
  { id: 'preferences', title: 'Preferences', scoped: false, line: 'Settings for each fleet.' },
];

export const PHONE_TABS: SurfaceId[] = ['inbox', 'chat', 'ships', 'orders'];
export const MORE: SurfaceId[] = ['campaigns', 'routines', 'crew', 'missions', 'preferences'];
export const isModule = (s: Source): boolean => !!s.page || !!s.capabilities?.includes('page');

export type NavItem = { kind: 'surface'; id: SurfaceId } | { kind: 'module'; key: string; name: string; icon_url: string; station?: string; waiting: number };

// A source named like a built-in surface gets no entry, so the surface keeps its path.
export function modulesOf(sources: Source[], fleet: FleetAddress | null): Extract<NavItem, { kind: 'module' }>[] {
  const taken = new Set<string>(SURFACES.map((s) => s.id));
  return sourcesForFleet(sources, fleet)
    .filter((s) => isModule(s) && !taken.has(s.key))
    .map((s) => ({ kind: 'module', key: s.key, name: s.name, icon_url: s.icon_url ?? '', station: s.station, waiting: s.page?.waiting ?? 0 }));
}

// Modules sit just before Preferences.
function withModules(ids: SurfaceId[], sources: Source[], fleet: FleetAddress | null): NavItem[] {
  const mods = modulesOf(sources, fleet);
  const at = ids.indexOf('preferences');
  const items: NavItem[] = ids.map((id) => ({ kind: 'surface', id }));
  items.splice(at < 0 ? items.length : at, 0, ...mods);
  return items;
}

export const navItems = (sources: Source[], fleet: FleetAddress | null) => withModules(SURFACES.map((s) => s.id), sources, fleet);
export const moreItems = (sources: Source[], fleet: FleetAddress | null) => withModules(MORE, sources, fleet);

export const surfaceById = (id: SurfaceId) => SURFACES.find((s) => s.id === id)!;

/** The empty state's line: a scoped surface with no fleet asks for one, else the surface's own line. */
export function emptyLine(surface: Surface, loaded: boolean, hasFleet: boolean): string {
  return surface.scoped && loaded && !hasFleet ? `Set up a fleet and its ${surface.title.toLowerCase()} will appear here.` : surface.line;
}
