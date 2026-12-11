import { readFileSync } from 'node:fs';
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
