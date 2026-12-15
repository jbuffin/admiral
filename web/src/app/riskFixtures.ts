import type { RiskAcceptanceEntry } from './api';

export const COPILOT_RISKS = [
  { id: 'guard-unchecked', title: 'The permission guard is not checked', wording: 'Admiral could not confirm the **guard hook** runs.' },
  { id: 'writer-no-sandbox', title: 'A writer ship has no sandbox', wording: 'It can write anywhere your user can.' },
  { id: 'readonly-git-output', title: 'A read-only ship can still change git state', wording: 'Git output is not filtered.' },
  { id: 'advisor-not-consulted', title: 'The advisor is not consulted', wording: 'Reviews skip the advisor.' },
  { id: 'role-is-label', title: 'A role is only a label', wording: 'Nothing enforces a ship role.' },
];
export const ALL_IDS = COPILOT_RISKS.map((r) => r.id);

export const riskEntry = (over: Partial<RiskAcceptanceEntry> = {}): RiskAcceptanceEntry => ({
  fleet: 'zulu',
  harness: 'copilot',
  platform: 'darwin',
  risks: COPILOT_RISKS,
  record: null,
  counts: false,
  new: [],
  version: '1.0.126',
  ...over,
});

/** A 409 as POST /api/ships and every resume route answer it. */
export const refused = (over: Record<string, unknown> = {}) =>
  new Response(JSON.stringify({ error: "Nobody has accepted Copilot's risks on this Mac in this fleet.", cause: 'risk_unaccepted', fleet: 'zulu', harness: 'copilot', platform: 'darwin', ...over }), { status: 409 });

export const jsonOf = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

/** The merge token the server puts in the page. */
export function putMergeToken(token = 'fake-merge-token') {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = token;
  document.head.append(meta);
  return () => meta.remove();
}
