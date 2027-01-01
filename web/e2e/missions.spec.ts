import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { seedProvenJudge } from './crew';
import { expect, test, type Admiral } from './fixtures';
import { probeableClaude, seedFleets, watchPage } from './shell';

// The two files a draft is written from, in the Commodore of zulu's claude dock.
function seedCommodore(a: Admiral) {
  const dir = join(a.home, 'identity', 'zulu-claude', 'skills', 'commodore');
  for (const sub of ['missions', 'references']) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(join(dir, 'SKILL.md'), '---\nname: commodore\n---\n');
  writeFileSync(join(dir, 'references', 'mission-files.md'), '# Mission files\n');
  const fields = ['name: pr-feedback', 'pick-me-when: Pick for review comments.', 'source-of-truth: The pull request.', 'task-force: [implementer, reviewer]', 'builder: implementer', 'checker: reviewer', 'stop-rule: Every comment is answered.', 'delivery: A push.'];
  writeFileSync(join(dir, 'missions', 'pr-feedback.md'), `---\n${fields.join('\n')}\n---\nAnswer each comment.\n`);
}

test('a mission is drafted from a description, edited, and shown again as saved', async ({ page, admiral }) => {
  seedFleets(admiral, { userHome: join(admiral.home, 'userhome'), claude: probeableClaude(admiral).dock });
  seedProvenJudge(admiral);
  seedCommodore(admiral);
  await admiral.start();
  const watch = watchPage(page, admiral.url);
  const main = page.getByRole('main');
  const file = join(admiral.home, 'fleets', 'zulu', 'missions', 'sweep.md');

  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Missions', exact: true }).tap();
  await main.getByRole('button', { name: 'Add mission', exact: true }).tap();
  await main.getByLabel(/describe the mission/i).fill('Sweep the deck.');
  await main.getByRole('button', { name: 'Draft', exact: true }).tap();
  const form = page.getByRole('form', { name: /new mission/i });
  await expect(form.getByLabel(/pick me when/i)).toHaveValue('Pick for a drafted sweep.');
  await expect(main).toContainText(/check every field/i);
  await form.getByLabel(/^name/i).fill('sweep');
  await form.getByLabel(/pick me when/i).fill('Pick for the deck.');
  await form.getByLabel(/source of truth/i).fill('The issue and its comments.');
  await form.getByRole('checkbox', { name: 'implementer', exact: true }).check();
  await form.getByRole('checkbox', { name: 'reviewer', exact: true }).check();
  await form.getByLabel(/^builder/i).selectOption('implementer');
  await form.getByLabel(/^checker/i).selectOption('reviewer');
  await form.getByLabel(/stop rule/i).fill('Every box is ticked.');
  await form.getByLabel(/delivery/i).fill('One pull request.');
  await form.getByLabel(/procedure/i).fill('Swab **first**.');
  await form.getByRole('button', { name: 'Save', exact: true }).tap();

  await expect(page).toHaveURL(/\/app\/missions\/sweep(\?|$)/);
  await expect(main.locator('strong', { hasText: 'first' })).toBeVisible();

  await main.getByRole('button', { name: 'Edit', exact: true }).tap();
  const edit = page.getByRole('form', { name: /edit sweep/i });
  await edit.getByLabel(/stop rule/i).fill('The deck is dry.');
  await edit.getByRole('button', { name: 'Save', exact: true }).tap();
  await expect(edit).toBeHidden();
  expect(readFileSync(file, 'utf8')).toContain('The deck is dry.');

  await page.reload();
  await expect(main).toContainText('The deck is dry.');
  await expect(main).toContainText('Pick for the deck.');

  // A refused Save, tapped at the foot of the form, shows its reason where it can be read.
  await main.getByRole('button', { name: 'Edit', exact: true }).tap();
  await edit.getByLabel(/pick me when/i).fill('');
  await edit.getByRole('button', { name: 'Save', exact: true }).tap();
  await expect(edit.getByLabel(/pick me when/i)).toBeFocused();
  await expect(edit.getByText('is required', { exact: true })).toBeInViewport({ ratio: 1 });

  await edit.getByLabel(/pick me when/i).fill('Pick for the deck.');
  writeFileSync(file, readFileSync(file, 'utf8').replace('The deck is dry.', 'The deck shines.'));
  await edit.getByRole('button', { name: 'Save', exact: true }).tap();
  const staleAlert = edit.getByRole('alert');
  await expect(staleAlert).toBeFocused();
  await expect(staleAlert).toBeInViewport({ ratio: 1 });
  await edit.getByRole('button', { name: 'Cancel', exact: true }).tap();

  // Many broken files leave the editor its room.
  for (let i = 1; i <= 7; i++) writeFileSync(join(admiral.home, 'fleets', 'zulu', 'missions', `broken-${i}.md`), `---\nname: broken-${i}\n---\nDo it.\n`);
  await page.reload();
  await main.getByRole('listitem').filter({ hasText: 'broken-7.md' }).getByRole('button', { name: 'Edit', exact: true }).tap();
  const fixing = page.getByRole('form', { name: /edit broken-7/i });
  await expect(fixing.getByLabel(/pick me when/i)).toBeInViewport({ ratio: 1 });
  expect((await main.locator('.crew-pane').boundingBox())!.height).toBeGreaterThan(page.viewportSize()!.height / 3);
  expect(watch.errors).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
});
