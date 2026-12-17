import type { CrewBoat, Ship } from './api';
import { accessView } from './crewAccess';

export interface AgentRow {
  key: string;
  kindLabel: string;
  name: string;
  type: string;
  start: string;
  end?: string;
  state: 'running' | 'finished';
  boat?: CrewBoat;
}

const KIND_LABEL: Record<string, string> = {
  subagent: 'Subagent',
  teammate: 'Agent-team teammate',
  shell: 'Background shell',
  monitor: 'Background monitor',
};

export const flagged = (b: Pick<CrewBoat, 'role' | 'access'>): boolean => accessView(b).flagged;

// A finished boat has no end time, so its last activity (else its launch) stands in for it.
const finishedAt = (r: AgentRow & { at: string }): number => Date.parse(r.at) || 0;

/** The Agents tab's rows: crew boats then stored entries, running first, then finished newest first. */
export function agentRows(ship: Pick<Ship, 'crew'> & Partial<Pick<Ship, 'agents'>>): AgentRow[] {
  const rows = [
    ...(ship.crew ?? []).map((b) => {
      const running = b.status !== 'anchored';
      return { boat: b, key: `boat:${b.name}`, kindLabel: 'Crew boat', name: b.name, type: '', start: b.launched ?? '', state: running ? ('running' as const) : ('finished' as const), at: b.last_activity ?? b.launched ?? '' };
    }),
    ...(ship.agents ?? []).map((a) => ({
      key: `agent:${a.id}`,
      kindLabel: KIND_LABEL[a.kind ?? 'subagent'] ?? KIND_LABEL.subagent,
      name: a.id,
      type: a.type,
      start: a.start,
      end: a.end,
      state: a.end ? ('finished' as const) : ('running' as const),
      at: a.end ?? a.start,
    })),
  ];
  const running = rows.filter((r) => r.state === 'running');
  const finished = rows.filter((r) => r.state === 'finished').sort((a, b) => finishedAt(b) - finishedAt(a));
  return [...running, ...finished].map(({ at: _at, ...r }) => r);
}

export const crewInOrder = (ship: Pick<Ship, 'crew'>): CrewBoat[] => agentRows({ crew: ship.crew }).flatMap((r) => r.boat ?? []);

export const runningAgents = (ship: Pick<Ship, 'crew'> & Partial<Pick<Ship, 'agents'>>): number => agentRows(ship).filter((r) => r.state === 'running').length;
