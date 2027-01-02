import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { seedProvenJudge } from './crew';
import { expect, test, type Admiral } from './fixtures';
import { ghWrites } from './orders';
import { addGitHubSource, probeableClaude, seedFleets, watchPage } from './shell';
import { answerer, turnOnSharing } from './sharing';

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

const REPO = 'octocat/admiral-crew';
const SHARED_FILE = `repos/${REPO}/contents/missions/sweep.md`;
const OLD_SHA = 'd'.repeat(40);
const NEW_SHA = 'b'.repeat(40);
const SHARED_MISSION = '---\nname: sweep\npick-me-when: Pick for the deck.\nsource-of-truth: The issue.\ntask-force: [implementer, reviewer]\nbuilder: implementer\nchecker: reviewer\nstop-rule: CI is green.\ndelivery: A pull request.\n---\n\nSwab the deck.\n';

// One engineer shares a mission from one fleet to another: publish it, import it there, see the update when the published
// file changes, read the change, and apply it. Only the fake gh and the fake gitleaks stand in for GitHub and the scanner.
test('a mission is published, imported in another fleet, and updated', async ({ page, admiral }) => {
  seedFleets(admiral);
  addGitHubSource(admiral);
  addGitHubSource(admiral, 'alpha');
  mkdirSync(join(admiral.home, 'fleets', 'zulu', 'missions'), { recursive: true });
  writeFileSync(join(admiral.home, 'fleets', 'zulu', 'missions', 'sweep.md'), SHARED_MISSION);
  const gh = admiral.fakeGh();
  gh.viewer('octocat');
  const answer = answerer(join(gh.dir, 'rest'));
  const repo = { full_name: REPO, visibility: 'public', private: false, archived: false, permissions: { push: true }, default_branch: 'main' };
  const commit = { commit: { sha: 'c'.repeat(40) }, content: { sha: 'f'.repeat(40) } };
  const contents = (sha: string, text: string) => ({ name: 'sweep.md', sha, size: Buffer.byteLength(text), encoding: 'base64', content: Buffer.from(text).toString('base64') });
  // What the share repo holds at one commit.
  const upstream = (head: string, blob: string, tag: string, text: string) => {
    answer('g-commit', `repos/${REPO}/commits/main`, { sha: head });
    answer('h-file', `${SHARED_FILE}?ref=${head}`, contents(blob, text));
    answer('i-tags', `repos/${REPO}/tags?per_page=100`, [{ name: tag, commit: { sha: head } }]);
    answer('e-listing', `repos/${REPO}/contents/missions`, [{ name: 'sweep.md', path: 'missions/sweep.md', type: 'file', sha: blob }]);
  };
  answer('a-user', 'user', { login: 'octocat' });
  answer('b-create', 'user/repos', repo, 200, 'POST');
  answer('c-readme', `repos/${REPO}/contents/README.md`, commit, 200, 'PUT');
  answer('d-repo', `repos/${REPO}`, repo);
  answer('e-listing', `repos/${REPO}/contents/missions`, {}, 404);
  answer('f-put', SHARED_FILE, commit, 200, 'PUT');
  answer('j-absent', SHARED_FILE, {}, 404);

  await admiral.start({ env: { ...gh.env, ...admiral.fakeGitleaks(gh.env.PATH).env } });
  const watch = watchPage(page, admiral.url);
  const main = page.getByRole('main');
  const copy = join(admiral.home, 'fleets', 'alpha', 'missions', 'sweep.md');

  await turnOnSharing(page, admiral.url);
  await page.goto(admiral.url + 'app/missions/sweep?fleet=zulu');
  await main.getByRole('button', { name: 'Share' }).click();
  await page.getByRole('button', { name: 'Create public repo' }).click();
  const published = (await page.getByLabel('File to publish').textContent()) ?? '';
  expect(published).toContain('Swab the deck.');
  upstream(OLD_SHA, 'e'.repeat(40), 'v1', published);
  await page.getByRole('button', { name: 'Publish', exact: true }).click();
  await expect(page.getByRole('link', { name: /commit/i })).toBeVisible();
  expect(ghWrites(admiral).some((w) => w.endpoint === 'user/repos')).toBe(true);

  await turnOnSharing(page, admiral.url, 'alpha');
  await page.goto(admiral.url + 'app/missions?fleet=alpha');
  await main.getByRole('button', { name: 'Add mission', exact: true }).click();
  await main.getByRole('button', { name: 'Import' }).click();
  await page.getByLabel(/ref or url/i).fill(`${REPO}/missions/sweep`);
  await page.getByRole('button', { name: 'Preview' }).click();
  await page.getByRole('region', { name: 'Import' }).getByRole('button', { name: 'Import' }).click();
  await expect.poll(() => existsSync(copy)).toBe(true);
  expect(readFileSync(copy, 'utf8')).toBe(published);

  const newer = published.replace('Swab the deck.', 'Swab the deck twice.');
  upstream(NEW_SHA, '9'.repeat(40), 'v2', newer);
  await page.goto(admiral.url + 'app/missions/sweep?fleet=alpha');
  await expect(main.locator('.crew-head').getByText('Update available')).toBeVisible();

  // Update reads the change first; nothing is written until Apply.
  await main.getByRole('button', { name: 'Update', exact: true }).click();
  await expect(main).toContainText(NEW_SHA.slice(0, 7));
  await expect(main).toContainText('Swab the deck twice.');
  expect(readFileSync(copy, 'utf8')).toBe(published);

  await main.getByRole('button', { name: 'Apply' }).click();
  await expect.poll(() => readFileSync(copy, 'utf8')).toBe(newer);
  await expect(main.locator('.crew-head').getByText('Update available')).toHaveCount(0);

  expect(watch.errors).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
  expect(watch.foreign).toEqual([]);
});
