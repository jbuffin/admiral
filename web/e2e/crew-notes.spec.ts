import { readFileSync, writeFileSync } from 'node:fs';
import { crewNote, seedCrew, seedSavedLines } from './crew';
import { expect, test } from './fixtures';
import { INBOX_HOLD_MS, seedInboxItem, withFakeGh } from './shell';

test('a crew notes item with a full scope is answered by removing a saved line in Peek', { tag: '@critical' }, async ({ page, admiral }) => {
  seedCrew(admiral);
  const saved = seedSavedLines(admiral, 'bosun', 30);
  const sources = [
    { run: 'r1', ship: 'Dory', run_date: '2026-11-12' },
    { run: 'r2', ship: 'Nemo', run_date: '2026-11-13' },
  ];
  seedInboxItem(admiral, '_admiral', {
    id: 'cn-room',
    kind: 'crew_notes',
    title: 'Crew notes for Westwind',
    crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', opened: new Date().toISOString(), notes: [crewNote('n1', 'bosun', { note: 'bosun coils the lines', sources })], over_cap: [{ member: 'bosun', scope: 'fleet' }] },
  });
  await admiral.start({ env: withFakeGh(admiral) });
  await page.clock.install();
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');

  const row = page.getByRole('main').getByRole('listitem').filter({ hasText: 'Crew notes for Westwind' });
  await row.getByRole('link').tap();
  const peek = page.getByRole('region', { name: 'Peek' });
  await expect(peek.getByText('Dory · 2026-11-12', { exact: true })).toBeVisible();
  await expect(peek.getByText('Nemo · 2026-11-13', { exact: true })).toBeVisible();

  const room = peek.getByRole('region', { name: 'Make room for bosun · Fleet' });
  await expect(room.getByText('bosun · Fleet: 1 over 30', { exact: true })).toBeVisible();
  const send = peek.getByRole('button', { name: 'Send', exact: true });
  await expect(send).toBeDisabled();
  await room.getByRole('group', { name: saved.lines[0], exact: true }).getByRole('button', { name: 'Remove', exact: true }).tap();
  await expect(send).toBeEnabled();
  await send.tap();

  // The folded row shows the result text, never the item's title.
  const folded = page.getByRole('main').getByRole('listitem').filter({ hasText: 'Crew notes sent: 1 kept, 0 edited, 0 dropped' });
  await expect(folded).toBeVisible();
  const after = readFileSync(saved.path, 'utf8').split('\n').filter(Boolean);
  expect(after).toEqual([...saved.lines.slice(1), '2026-11-12 (Dory): bosun coils the lines'].map((l) => `- ${l}`));
  await page.clock.fastForward(INBOX_HOLD_MS);
  await expect(folded).toHaveCount(0);
});

for (const [size, viewport] of [['iPad landscape', { width: 1194, height: 834 }], ['phone', { width: 402, height: 874 }]] as const) {
  test.describe(size, () => {
    test.use({ viewport });

    test(`a saved line with a long unbroken word wraps beside its buttons in Peek at ${size} width`, async ({ page, admiral }) => {
      seedCrew(admiral);
      const saved = seedSavedLines(admiral, 'bosun', 30);
      const long = `2026-11-10 (run-a): ${'halyard'.repeat(10)}`;
      writeFileSync(saved.path, [long, ...saved.lines.slice(1)].map((l) => `- ${l}\n`).join(''));
      seedInboxItem(admiral, '_admiral', {
        id: 'cn-long',
        kind: 'crew_notes',
        title: 'Crew notes for Westwind',
        crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', opened: new Date().toISOString(), notes: [crewNote('n1', 'bosun')], over_cap: [{ member: 'bosun', scope: 'fleet' }] },
      });
      await admiral.start({ env: withFakeGh(admiral) });
      await page.goto(admiral.url + 'app/inbox?fleet=zulu');
      await page.getByRole('main').getByRole('listitem').filter({ hasText: 'Crew notes for Westwind' }).getByRole('link').tap();

      const peek = page.getByRole('region', { name: 'Peek' });
      const line = peek.getByRole('group', { name: long, exact: true });
      await expect(line).toBeVisible();
      // The box around the text stops short of the button either way, so measure the text itself.
      const textRight = await line.locator('.md').evaluate((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return range.getBoundingClientRect().right;
      });
      const remove = await line.getByRole('button', { name: 'Remove', exact: true }).boundingBox();
      expect.soft(textRight).toBeLessThanOrEqual(remove!.x);
      const sideways = await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('.peek-body, .peek-form')].map((e) => Math.max(0, e.scrollWidth - e.clientWidth)));
      expect.soft(Math.max(...sideways)).toBe(0);
    });

    test(`a note dismissed with its X stays gone after a reload, and the last one closes the item, at ${size} width`, async ({ page, admiral }) => {
      seedCrew(admiral);
      seedInboxItem(admiral, '_admiral', {
        id: 'cn-dismiss',
        kind: 'crew_notes',
        title: 'Crew notes for Westwind',
        crew_notes: { fleet: 'zulu', ship: 'Dory', run_date: '2026-11-12', opened: new Date().toISOString(), notes: [crewNote('n1', 'bosun'), crewNote('n2', 'bosun', { scope: 'repo', repo: 'acme/web' })] },
      });
      await admiral.start({ env: withFakeGh(admiral) });
      await page.goto(admiral.url + 'app/inbox?fleet=zulu');
      const open = () => page.getByRole('main').getByRole('listitem').filter({ hasText: 'Crew notes for Westwind' }).getByRole('link').tap();
      await open();
      const peek = page.getByRole('region', { name: 'Peek' });
      const card = (fact: string) => peek.getByRole('region', { name: /^Note card/ }).filter({ hasText: fact });

      // Each card sits inside its scope heading's indented block, and nothing scrolls sideways.
      const heading = await peek.getByRole('button', { name: 'bosun · Repo acme/web', exact: true }).boundingBox();
      const nested = await card('Fact n2').boundingBox();
      expect(nested!.x).toBeGreaterThan(heading!.x);
      const sideways = await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('.peek-body, .peek-form')].map((e) => Math.max(0, e.scrollWidth - e.clientWidth)));
      expect.soft(Math.max(...sideways)).toBe(0);

      await card('Fact n1').getByRole('button', { name: /^Dismiss note/ }).tap();
      await expect(card('Fact n1')).toHaveCount(0);
      await page.goto(admiral.url + 'app/inbox?fleet=zulu');
      await open();
      await expect(card('Fact n2')).toBeVisible();
      await expect(card('Fact n1')).toHaveCount(0);

      await card('Fact n2').getByRole('button', { name: /^Dismiss note/ }).tap();
      await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: 'Crew notes dismissed' })).toBeVisible();
    });
  });
}
