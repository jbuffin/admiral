import { existsSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';
import { crewNote, seedCrew, seedProvenJudge, seedSavedLines } from './crew';
import { expect, test, type Admiral } from './fixtures';
import { gitCheckout, launchShip, probeableClaude, seedInboxItem, withFakeGh } from './shell';

// The judge is a real call to zulu's claude dock, so the dock has to be the live fake, and a ship reads its cues from it too.
function seedPlanner(a: Admiral) {
  const { dock } = probeableClaude(a);
  seedCrew(a, { claude: { ...dock, env: { ...dock.env, FAKE_RECORD_DIR: join(a.home, 'rec'), FAKE_CUE: join(a.home, 'cue') } } });
  seedProvenJudge(a);
}

// An item seeded with no scopes gets them at startup, where the server plans it at once.
function seedNotes(a: Admiral, id: string, notes: unknown[]) {
  seedInboxItem(a, '_admiral', {
    id,
    kind: 'crew_notes',
    title: 'Crew notes for Westwind',
    crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', opened: new Date().toISOString(), notes },
  });
}

async function openPlanned(page: Page, a: Admiral, members = 1) {
  await expect
    .poll(async () => {
      const { items } = (await (await page.request.get(a.url + 'api/inbox')).json()) as { items: { kind: string; crew_notes?: { scopes?: { state: string }[] } }[] };
      return items.find((i) => i.kind === 'crew_notes')?.crew_notes?.scopes?.map((s) => s.state);
    })
    .toEqual(Array(members).fill('ready'));
  await page.goto(a.url + 'app/inbox?fleet=zulu');
  await page.getByRole('main').getByRole('listitem').filter({ hasText: 'Crew notes for Westwind' }).getByRole('link').tap();
  return page.getByRole('region', { name: 'Peek' });
}

test('a full scope takes new crew notes with one tap on Accept, and Undo puts the file back', { tag: '@critical' }, async ({ page, admiral }) => {
  seedPlanner(admiral);
  const saved = seedSavedLines(admiral, 'bosun', 30);
  const before = readFileSync(saved.path, 'utf8');
  seedNotes(admiral, 'cn-room', [crewNote('n1', 'bosun', { note: 'bosun coils the lines' })]);
  await admiral.start({ env: withFakeGh(admiral) });
  const peek = await openPlanned(page, admiral);

  await peek.getByRole('button', { name: 'Accept all changes', exact: true }).tap();

  await expect(peek.getByRole('button', { name: 'Undo', exact: true })).toBeVisible();
  const after = readFileSync(saved.path, 'utf8').split('\n').filter(Boolean);
  expect(after.length).toBeLessThanOrEqual(30);
  expect(after.filter((l) => l.endsWith('bosun coils the lines'))).toHaveLength(1);

  await peek.getByRole('button', { name: 'Undo', exact: true }).tap();
  await expect.poll(() => readFileSync(saved.path, 'utf8')).toBe(before);
});

test('a note that arrives while the page is open is in the plan before it is accepted', async ({ page, admiral }) => {
  seedPlanner(admiral);
  gitCheckout(join(admiral.home, 'proj'), 'https://github.com/acme/api.git');
  seedNotes(admiral, 'cn-arrive', [crewNote('n1', 'bosun', { note: 'bosun coils the lines' }), crewNote('n2', 'cook', { note: 'cook salts the stew' })]);
  // The planner waits for notes to settle before it plans again; the journey needs only that it does.
  await admiral.start({ env: { ...withFakeGh(admiral), ADMIRAL_CREW_PLAN_QUIET: '100ms' } });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cue: 'wait go\nexit 0\n' });
  const rec = join(admiral.home, 'rec', ship.session);
  const env = () => (existsSync(join(rec, 'env')) ? readFileSync(join(rec, 'env'), 'utf8') : '');
  await expect.poll(env).toMatch(/^ADMIRAL_REPORT=.+$/m);
  const report = /^ADMIRAL_REPORT=(.*)$/m.exec(env())![1];
  const peek = await openPlanned(page, admiral, 2);
  await expect(peek.getByText(/\b2 notes proposed/)).toBeVisible();
  await peek.getByRole('button', { name: /^bosun · Fleet/ }).tap();
  const bosun = peek.getByRole('region', { name: 'bosun · Fleet' });
  await bosun.getByRole('button', { name: 'Leave out', exact: true }).tap();

  // Holds the judge, so bosun stays being worked out until the file goes.
  const hold = join(admiral.home, 'rec', 'crew-check.hold');
  writeFileSync(hold, '');
  const note = { member: 'bosun', role: 'implementer', scope: 'fleet', repo: null, note: 'bosun stows the fenders', replaces: null, 'ad-hoc': false };
  writeFileSync(report, JSON.stringify({ version: 2, result: 'done', why: 'ok', notes: [note] }));
  writeFileSync(join(rec, 'go'), '');

  await peek.getByRole('button', { name: "Accept what's ready", exact: true }).tap();
  await peek.getByRole('link', { name: 'Open them' }).tap();
  // A link that loaded the app again would offer "Leave out".
  await peek.getByRole('button', { name: /^bosun · Fleet/ }).tap();
  await expect(bosun.getByRole('button', { name: 'Put back', exact: true })).toBeVisible();

  rmSync(hold);
  await peek.getByRole('button', { name: 'Accept all changes', exact: true }).tap();
  await expect(peek.getByRole('button', { name: 'Undo', exact: true })).toBeVisible();
  const lines = readFileSync(join(admiral.home, 'fleets', 'zulu', 'crew', 'memory', 'bosun', 'fleet.md'), 'utf8');
  expect(lines).toContain('bosun stows the fenders');
  expect(lines).not.toContain('bosun coils the lines');
});

for (const [size, viewport] of [['iPad landscape', { width: 1194, height: 834 }], ['phone', { width: 402, height: 874 }]] as const) {
  test.describe(size, () => {
    test.use({ viewport });

    test(`a long unbroken word in a crew note wraps in the merge plan, and Accept is big enough to tap, at ${size} width`, async ({ page, admiral }) => {
      seedPlanner(admiral);
      const long = 'halyard'.repeat(20);
      seedNotes(admiral, 'cn-long', [crewNote('n1', 'bosun', { note: long })]);
      await admiral.start({ env: withFakeGh(admiral) });
      const peek = await openPlanned(page, admiral);

      const accept = peek.getByRole('button', { name: 'Accept all changes', exact: true });
      await expect(accept).toBeVisible();
      expect.soft((await accept.boundingBox())!.height).toBeGreaterThanOrEqual(44);

      await peek.getByRole('button', { name: /^bosun · Fleet/ }).tap();
      const text = peek.getByRole('region', { name: 'bosun · Fleet' }).getByText(long).first();
      await expect(text).toBeVisible();
      // The box around the text can stop at the edge while the text runs past it, so measure the text itself.
      const textRight = await text.evaluate((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return range.getBoundingClientRect().right;
      });
      const edge = await peek.boundingBox();
      expect.soft(textRight).toBeLessThanOrEqual(edge!.x + edge!.width);
      const sideways = await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('.peek-body, .peek-form')].map((e) => Math.max(0, e.scrollWidth - e.clientWidth)));
      expect.soft(Math.max(...sideways)).toBe(0);
    });
  });
}
