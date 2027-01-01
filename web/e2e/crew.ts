import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Page } from '@playwright/test';
import { expect, type Admiral } from './fixtures';
import { seedFleets, seedInboxItem } from './shell';

const member = (name: string, role: string, pick: string, extra = '') => `---\nname: ${name}\nrole: ${role}\n${extra}pick-me-when: ${pick}\n---\n\nWork as ${name}.\n`;

function write(path: string, text: string) {
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, text);
}

/** Adds `count` more built-in members, mate01 and on, so the list outgrows the screen. Call after `seedCrew`, before `start`. */
export function seedManyBuiltIns(a: Admiral, count: number) {
  const crew = join(a.home, 'identity', 'zulu-claude', 'skills', 'commodore', 'crew');
  for (let i = 1; i <= count; i++) {
    const name = `mate${String(i).padStart(2, '0')}`;
    write(join(crew, `${name}.md`), member(name, 'implementer', `Pick for chore ${name}.`));
  }
}

/**
 * Westwind's crew: built-in scout and lookout under the claude dock's Commodore; fleet members ada (codex), bosun, cook and dory,
 * and a fleet lookout that customizes the built-in one; ada's skills are tdd and code-review, and the docks' skills are the ones listed in the body. Call before `start`. `claude` replaces zulu's claude dock, as `probeableClaude(a).dock`
 * does when the page makes judge calls (Add crew); then `proveJudge` once the server is up.
 */
export function seedCrew(a: Admiral, opts: { claude?: { executable: string; env: Record<string, string> } } = {}) {
  const userHome = join(a.home, 'userhome');
  seedFleets(a, { claude: opts.claude, userHome });
  const commodore = join(a.home, 'identity', 'zulu-claude', 'skills', 'commodore');
  write(join(commodore, 'SKILL.md'), '---\nname: commodore\ndescription: a fake skill\n---\n');
  write(join(commodore, 'crew', 'scout.md'), member('scout', 'scribe', 'Pick for the log.'));
  write(join(commodore, 'crew', 'lookout.md'), member('lookout', 'reviewer', 'Pick for a review.'));

  // Installed skills: tdd on both docks, code-review and claude-only on Claude Code, unslop and codex-only on Codex.
  const skill = (dir: string, name: string, description: string) => write(join(dir, name, 'SKILL.md'), `---\nname: ${name}\ndescription: ${description}\n---\n`);
  const claudeSkills = join(a.home, 'identity', 'zulu-claude', 'skills');
  skill(claudeSkills, 'tdd', 'Test first, then the code.');
  skill(claudeSkills, 'code-review', 'Review a diff before it merges.');
  skill(claudeSkills, 'claude-only', 'Only Claude Code has this.');
  skill(join(userHome, '.agents', 'skills'), 'tdd', 'Test first, then the code.');
  skill(join(userHome, '.agents', 'skills'), 'unslop', 'Strip AI patterns from prose.');
  skill(join(a.home, 'identity', 'zulu-codex', 'skills'), 'codex-only', 'Only Codex has this.');

  const crew = join(a.home, 'fleets', 'zulu', 'crew');
  write(join(crew, 'lookout.md'), member('lookout', 'reviewer', 'Pick for a sharper review.', 'harness: codex\n'));
  write(join(crew, 'ada.md'), member('ada', 'implementer', 'Pick for parser work.', 'harness: codex\nskills:\n  - tdd\n  - code-review\n'));
  write(join(crew, 'bosun.md'), member('bosun', 'implementer', 'Pick for rigging.'));
  write(join(crew, 'cook.md'), member('cook', 'scribe', 'Pick for the galley.'));
  write(join(crew, 'dory.md'), member('dory', 'implementer', 'Pick for small jobs.'));

  const mem = join(crew, 'memory');
  write(join(mem, 'scout', 'fleet.md'), '- 2026-11-10 (run-a): scout keeps the log short\n');
  write(join(mem, 'ada', 'fleet.md'), '- 2026-11-10 (run-a): ada reads the grammar first\n');
  write(join(mem, 'ada', 'repos', 'acme', 'api.md'), '- 2026-11-10 (run-b): ada runs make check\n- 2026-11-10 (run-b): ada keeps handlers thin\n');
  write(join(mem, 'bosun', 'fleet.md'), '- 2026-11-10 (run-a): bosun ties a bowline\n');
  write(join(mem, 'cook', 'fleet.md'), '- 2026-11-10 (run-a): cook salts early\n');
}

/** Replaces a zulu member's fleet-scope saved lines with `count` of them and returns them, newest last. Call after `seedCrew`. */
export function seedSavedLines(a: Admiral, member: string, count: number): { path: string; lines: string[] } {
  const path = join(a.home, 'fleets', 'zulu', 'crew', 'memory', member, 'fleet.md');
  const lines = Array.from({ length: count }, (_, i) => `2026-11-10 (run-a): ${member} saved fact ${i + 1}`);
  write(path, lines.map((l) => `- ${l}\n`).join(''));
  return { path, lines };
}

/** Adds `count` fleet missions to zulu, sail01 and on, so the Missions list outgrows the screen. Call before `start`. */
export function seedManyMissions(a: Admiral, count: number) {
  for (let i = 1; i <= count; i++) {
    const name = `sail${String(i).padStart(2, '0')}`;
    write(join(a.home, 'fleets', 'zulu', 'missions', `${name}.md`), `---\nname: ${name}\npick-me-when: Pick for watch ${name}.\nsource-of-truth: The log.\ntask-force:\n  - implementer\nbuilder: implementer\nchecker: engineer\nstop-rule: Done.\ndelivery: A pull request.\n---\n\nDo it.\n`);
  }
}

export const crewNote = (id: string, member: string, extra: Record<string, unknown> = {}) => ({ id, member, role: 'implementer', scope: 'fleet', note: `Fact ${id}`, replaces: null, ...extra });

/**
 * An ad hoc member a run scaffolded under zulu's crew, and the crew_member item that asks to keep it; returns the file's path.
 * Call after `seedCrew`, before `start`.
 */
export function seedAdHocMember(a: Admiral, member: string, opts: { id: string; run: string; notes: unknown[]; lines?: number }): string {
  const path = join(a.home, 'fleets', 'zulu', 'crew', 'ad-hoc', `${member}.md`);
  const definition = `---\nname: ${member}\nrole: implementer\nad-hoc: true\nad-hoc-run: ${opts.run}\npick-me-when: Pick for the deck.\n---\n\nWork as ${member}; swab first.\n${Array.from({ length: opts.lines ?? 0 }, (_, i) => `\nRule ${i + 1} of the deck.\n`).join('')}`;
  write(path, definition);
  seedInboxItem(a, '_admiral', {
    id: opts.id,
    kind: 'crew_member',
    title: `Keep ad hoc member ${member}?`,
    crew_member: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', member, role: 'implementer', ad_hoc_run: opts.run, definition, notes: opts.notes },
  });
  return path;
}

/** Runs zulu's claude checks, as Check again does, so the fleet has a harness proven for judge calls; call after `start`. */
export async function proveJudge(page: Page, server: string) {
  const res = await page.request.post(server + 'api/v1/harness-capabilities/check', { data: { fleet: 'zulu', harness: 'claude' } });
  expect(res.ok()).toBe(true);
  await expectClaudeJudge(page, server);
}

/** The version the live fake claude (e2e/fakeharness/claude) prints for `--version` when nothing sets FAKE_VERSION. */
const LIVE_FAKE_CLAUDE_VERSION = '2.1.300 (fake)';

/**
 * Stores passes for the judge's four checks on zulu's live claude dock, as a finished Check again would, so a test that only
 * needs judge calls skips the full check: it runs every probe, the restricted sandbox runs among them, and takes about ten
 * seconds on an idle Mac. Call before `start`, so the server's own writes to the store never race this one.
 */
export function seedProvenJudge(a: Admiral) {
  seedClaudePasses(a, 'zulu', ['judge.no_tools', 'judge.no_network', 'judge.json_schema', 'judge.call_cap']);
}

/** Stores the passes a scout or autopilot launch needs on the fleet's live claude dock: both guards, and a judge for its advisor. Call before `start`. */
export function seedProvenScout(a: Admiral, fleet: string) {
  seedClaudePasses(a, fleet, ['scout.guard_hook', 'autopilot.guard_hook', 'judge.no_tools', 'judge.no_network', 'judge.json_schema', 'judge.call_cap']);
}

function seedClaudePasses(a: Admiral, fleet: string, ids: string[]) {
  const at = new Date().toISOString();
  const passes = Object.fromEntries(ids.map((id) => [id, { passed: true, at }]));
  const record = { version: LIVE_FAKE_CLAUDE_VERSION, detected_at: at, versions: { [LIVE_FAKE_CLAUDE_VERSION]: passes }, probed_version: LIVE_FAKE_CLAUDE_VERSION, probed_at: at };
  write(join(a.home, 'capabilities.json'), JSON.stringify({ fleets: { [fleet]: { claude: record } } }));
}

/** zulu's judge harness is claude. */
export async function expectClaudeJudge(page: Page, server: string) {
  const caps = await page.request.get(server + 'api/v1/harness-capabilities');
  const body = (await caps.json()) as { fleets: { key: string; judge: { harness: string | null } }[] };
  expect(body.fleets.find((f) => f.key === 'zulu')!.judge.harness).toBe('claude');
}
