import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from './fixtures';
import { seedFleets, watchPage } from './shell';

test('a mission is written by hand, edited, and shown again as saved', async ({ page, admiral }) => {
  seedFleets(admiral, { userHome: join(admiral.home, 'userhome') });
  await admiral.start();
  const watch = watchPage(page, admiral.url);
  const main = page.getByRole('main');
  const file = join(admiral.home, 'fleets', 'zulu', 'missions', 'sweep.md');

  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Missions', exact: true }).tap();
  await main.getByRole('button', { name: /add mission|write it yourself/i }).tap();
  const form = page.getByRole('form', { name: /new mission/i });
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
  expect(watch.errors).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
});
