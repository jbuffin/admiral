import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page } from '@playwright/test';
import { expect, test, type Admiral } from './fixtures';
import { ANNEX, DEPOT, DEPOT_TITLE, OLD_DUST, T, campaignIdOf, closeAnnexChild, followBehindThePage, githubReady, issueUrl, launchBehindThePage, launchSliceBehindThePage, MAP, proposalJourney, seedChatCampaignFleet, seedCampaignFleet } from './campaign';
import { proveJudge } from './crew';
import { ghWrites, NEW_PARENT, seedCampaignCreate } from './orders';
import { seedInboxItem, skillPicker, watchPage, withFakeGh, SPINNER_MIN_MS } from './shell';

const centre = async (l: Locator) => {
  const b = (await l.boundingBox())!;
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
};
// Playwright has no touch drag, so the finger is dispatched as touch pointer events.
const finger = (on: Locator, type: 'pointerdown' | 'pointermove' | 'pointerup', at: { x: number; y: number }) =>
  on.dispatchEvent(type, { pointerType: 'touch', pointerId: 7, isPrimary: true, button: type === 'pointermove' ? -1 : 0, buttons: type === 'pointerup' ? 0 : 1, clientX: at.x, clientY: at.y });

// One journey per test: chained into one, they ran close to the test's deadline.
async function start(page: Page, admiral: Admiral, env: Record<string, string> = {}) {
  await admiral.start({ env: { ...withFakeGh(admiral), ...env } });
  await githubReady(admiral);
  return watchPage(page, admiral.url);
}

function expectCleanTraffic(watch: ReturnType<typeof watchPage>) {
  expect(watch.errors).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
  expect(watch.foreign).toEqual([]);
}

const press = (l: { click(): Promise<void> }) => l.click();

/** The parts of the shell the journeys read. */
function screen(page: Page) {
  const main = page.getByRole('main');
  return {
    nav: page.getByRole('navigation'),
    main,
    group: (title: string) => main.getByRole('region', { name: new RegExp(`^${title}`) }),
    row: (title: string) => main.getByRole('listitem').filter({ hasText: title }),
    form: page.getByRole('dialog', { name: 'Launch', exact: true }),
  };
}

const followedTitles = async (a: Admiral) => ((await (await fetch(`${a.url}api/v1/campaigns`)).json()) as { campaigns: { title: string }[] }).campaigns.map((c) => c.title);
const listedShips = async (a: Admiral) => ((await (await fetch(`${a.url}api/v1/ships`)).json()) as { ships: { session: string; name: string; url?: string; issues?: string[] }[] }).ships;

/** Follows the issue through the API and opens its campaign page, for the journeys that don't test following. */
async function openFollowed(page: Page, a: Admiral, issue: number) {
  const id = await followBehindThePage(a, issue);
  await page.goto(`${a.url}app/campaigns/${id}?fleet=zulu`);
  return id;
}

test('on the iPad, a person follows a campaign by searching for it', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  const watch = await start(page, admiral);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  const { nav, main } = screen(page);

  // The + opens the Add campaign modal where the person is, with the fleet's open parents listed first.
  await press(nav.getByRole('button', { name: 'Add campaign' }));
  const modal = page.getByRole('dialog', { name: 'Add campaign' });
  const search = modal.getByPlaceholder('Search, #n, owner/repo#n or a URL');
  await expect(search).toBeFocused();
  await expect(page).toHaveURL(/\/app\/ships/);
  await expect(modal.getByText('Open parent issues in this fleet')).toBeVisible();
  await expect(modal.getByRole('button', { name: new RegExp(T.map) })).toBeVisible();
  await expect(modal.getByRole('button', { name: new RegExp(T.annex) })).toBeVisible();

  // Typing groups parents before the rest, and says which issue is closed.
  await search.fill('moon');
  await expect(modal.getByText('Parent issues', { exact: true })).toBeVisible();
  await expect(modal.getByText('Other issues', { exact: true })).toBeVisible();
  await expect(modal.getByRole('button', { name: new RegExp(OLD_DUST) })).toContainText('closed');
  await expect(modal.getByRole('button', { name: `Start a new campaign: 'moon'` })).toBeEnabled();

  await press(modal.getByRole('button', { name: new RegExp(T.map) }));
  await expect.poll(() => followedTitles(admiral)).toContain(T.map);
  await expect(modal).toBeHidden();
  await expect(main.getByRole('heading', { name: T.map })).toBeVisible();
  // The title opens the campaign's own sheet; the repo#number in the header still opens the root issue on GitHub.
  await expect(main.getByRole('heading', { name: T.map }).getByRole('button')).toBeVisible();
  await expect(main.getByRole('link', { name: 'github.com/acme/widgets#20' })).toHaveAttribute('href', issueUrl(MAP));
  await expect(nav).toContainText(T.map);
  // Following launched nothing.
  expect(((await (await fetch(`${admiral.url}api/v1/ships`)).json()) as { ships: unknown[] }).ships).toHaveLength(0);
  expectCleanTraffic(watch);
});

test('on the iPad, a person follows a campaign by its reference, and the sidebar opens the earlier one again', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  const watch = await start(page, admiral);
  const id = await followBehindThePage(admiral, MAP);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  const { nav, main } = screen(page);
  const modal = page.getByRole('dialog', { name: 'Add campaign' });

  // A reference no search lists is looked up and gets its own row; it follows too, and the map's page opens again from the sidebar.
  await press(nav.getByRole('button', { name: 'Add campaign' }));
  await modal.getByPlaceholder('Search, #n, owner/repo#n or a URL').fill(`acme/widgets#${DEPOT}`);
  await press(modal.getByRole('button', { name: new RegExp(DEPOT_TITLE) }));
  await expect.poll(() => followedTitles(admiral)).toContain(DEPOT_TITLE);
  await expect(main.getByRole('heading', { name: DEPOT_TITLE })).toBeVisible();
  await press(nav.getByRole('link', { name: new RegExp(T.map) }));
  await expect(main.getByRole('heading', { name: T.map })).toBeVisible();
  expect(campaignIdOf(page)).toBe(id);
  expectCleanTraffic(watch);
});

test('on the iPad, a person sees each child\'s status, launches a ready child with a picked skill, is refused a second launch and finds the ship naming its issue', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  const watch = await start(page, admiral);
  const id = await openFollowed(page, admiral, MAP);
  const { nav, main, group, row, form } = screen(page);

  // Ready with you and without you, blocked with its blocker, claimed with no ship, and done; each in sub-issue order.
  await expect(group('Ready, with you').getByRole('listitem')).toHaveText([new RegExp(T.grill), new RegExp(T.rover)]);
  await expect(group('Ready, without you').getByRole('listitem')).toHaveText([new RegExp(T.survey)]);
  await expect(group('Blocked')).toContainText(T.airlock);
  await expect(group('Blocked')).toContainText('Issue 25');
  await expect(group('Claimed, no ship')).toContainText(T.habitat);
  await expect(group('Claimed, no ship').getByRole('button', { name: /Start anyway/ })).toBeVisible();
  await group('Done').getByRole('button').click();
  await expect(group('Done')).toContainText(T.site);
  // The page says when it last read the tree.
  await expect(main).toContainText(/Last read/);

  // Launch a ready child through the launch form: its checkout is preselected, and the server's choices are not the form's.
  await press(row(T.grill).getByRole('button').first());
  const sheet = page.getByRole('dialog', { name: new RegExp(T.grill) });
  await expect(sheet).toContainText('With you');
  // The sheet and the launch form both show the issue's GitHub labels, so the person sees why it starts the way it does.
  await expect(sheet.getByRole('list', { name: 'GitHub labels' })).toHaveText('wayfinder:grilling');
  const dirs = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/v1/launch-orders/dirs');
  await press(sheet.getByRole('button', { name: /^Launch/ }));
  expect(JSON.stringify((await dirs).postDataJSON())).toContain(`"source":"campaign"`);
  expect(JSON.stringify((await dirs).postDataJSON())).toContain(`${id}/${issueUrl(21)}`);
  await expect(form.getByLabel('Checkout')).toHaveValue(join(admiral.home, 'widgets'));
  await expect(form.getByRole('list', { name: 'GitHub labels' })).toHaveText('wayfinder:grilling');
  // The picker starts at the child's skill from its labels; the read-only line keeps the mode and no longer says the skill.
  const picker = skillPicker(page, form, press);
  await expect(picker.box).toHaveValue(/wayfinder/);
  await expect(form.locator('.note', { hasText: 'With you' })).toBeVisible();
  await expect(form.locator('.note', { hasText: '·' })).toHaveCount(0);
  await expect(form.getByRole('checkbox', { name: /autopilot/i })).toHaveCount(0);
  // The engineer finds another skill by typing and picks it; the form stays open and nothing is saved.
  await picker.pick('tdd');
  await expect(form).toBeVisible();
  const sent = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === `/api/v1/campaigns/${id}/launch`);
  // Held, the launch spins in place and keeps its name, Cancel is unavailable, and a second tap and an Enter send nothing.
  let launchPosts = 0;
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/v1/campaigns/*/launch', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    launchPosts++;
    await held;
    await route.continue();
  });
  const go = form.getByRole('button', { name: 'Launch', exact: true });
  await press(go);
  await expect(go).toHaveAttribute('aria-busy', 'true');
  // Focus moves to the busy Launch, so the dialog box draws no focus ring.
  await expect(go).toBeFocused();
  await expect(form.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled();
  await go.click({ force: true });
  // A select takes no implicit submit, so Enter in the form is what requestSubmit does.
  await form.locator('form').evaluate((f: HTMLFormElement) => f.requestSubmit());
  // Escape and a backdrop tap don't close the dialog while the launch is out.
  await page.keyboard.press('Escape');
  await page.locator('.launch-backdrop').click({ position: { x: 2, y: 2 } });
  await expect(form).toBeVisible();
  release();
  const body = (await sent).postDataJSON() as Record<string, unknown>;
  expect(body).toMatchObject({ child_url: issueUrl(21), harness: 'claude', dir: join(admiral.home, 'widgets'), skill: { kind: 'skill', name: 'tdd' } });
  for (const f of ['text', 'autopilot', 'resources']) expect(body).not.toHaveProperty(f);
  await expect(form).toBeHidden();
  expect(launchPosts).toBe(1);
  // The ship runs the picked skill on the ticket, not the labels' wayfinder.
  await expect.poll(async () => (await listedShips(admiral)).length).toBe(1);
  const started = await listedShips(admiral);
  const argv = join(admiral.home, 'rec', started[0]!.session, 'argv');
  await expect.poll(() => existsSync(argv)).toBe(true);
  expect(readFileSync(argv, 'utf8')).toContain('/tdd');
  expect(readFileSync(argv, 'utf8')).toContain(issueUrl(21));
  expect(readFileSync(argv, 'utf8')).not.toContain('wayfinder');
  // The child is underway in its Ready group, with its ship's name and how long the ship has been going.
  await expect(group('Ready, with you').getByRole('listitem').filter({ hasText: T.grill })).toContainText(/Underway · .+ · (<1m|\d+m)/);
  // Its number opens the issue on GitHub; the row itself still opens its sheet.
  await expect(row(T.grill).getByRole('link', { name: 'Open issue #21 on GitHub' })).toHaveAttribute('href', issueUrl(21));
  // The pick was for that launch only: the child's skill is still the labels' and it is not marked overridden.
  await press(row(T.grill).getByRole('button').first());
  const grill = page.getByRole('dialog', { name: new RegExp(T.grill) });
  await expect(grill).toContainText('/wayfinder');
  await expect(grill).not.toContainText('overridden');
  await expect(grill).not.toContainText('/tdd');
  // The child has a ship now, so the dialog's primary action is Open bridge, with Launch another ship beside it.
  await expect(grill.getByRole('button', { name: 'Launch another ship' })).toBeVisible();
  await press(grill.getByRole('link', { name: 'Open bridge' }));
  await expect(page).toHaveURL(new RegExp(`/app/ships/${(await listedShips(admiral))[0]!.session}`));
  await page.goBack();
  await expect(group('Ready, with you').getByRole('listitem').filter({ hasText: T.grill })).toBeVisible();

  // A second launch of a child someone else started meanwhile is refused with the server's message, which names the ship.
  await press(row(T.rover).getByRole('button').first());
  await press(page.getByRole('dialog', { name: new RegExp(T.rover) }).getByRole('button', { name: /^Launch/ }));
  await expect(form).toBeVisible();
  const holder = await launchBehindThePage(admiral, id, 23);
  await press(form.getByRole('button', { name: 'Launch', exact: true }));
  await expect(form.getByRole('alert')).toContainText(holder);
  await expect(form).toBeVisible();
  await press(form.getByRole('button', { name: 'Cancel', exact: true }));

  // The campaign's own issue launches like a child: tap its title, then Launch.
  await press(main.getByRole('heading', { name: T.map }).getByRole('button'));
  const rootSheet = page.getByRole('dialog', { name: T.map });
  await press(rootSheet.getByRole('button', { name: /^Launch/ }));
  await press(form.getByRole('button', { name: 'Launch', exact: true }));
  await expect(form).toBeHidden();
  await expect.poll(async () => (await listedShips(admiral)).some((s) => s.url === issueUrl(MAP))).toBe(true);

  // The child's ship names its issue on the Ships page and in its header, each a link to the issue.
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  const issueLink = main.getByRole('link', { name: `#21 ${T.grill}` });
  await expect(issueLink).toHaveAttribute('href', issueUrl(21));
  await expect(issueLink).toHaveAttribute('target', '_blank');
  const grillShip = (await listedShips(admiral)).find((s) => s.url === issueUrl(21))!;
  await press(main.getByRole('link', { name: grillShip.name, exact: true }));
  await expect(main.getByRole('heading', { name: grillShip.name })).toBeVisible();
  await expect(main.getByRole('link', { name: `#21 ${T.grill}` })).toHaveAttribute('href', issueUrl(21));
  expectCleanTraffic(watch);
});

test('on the iPad, a person changes a child\'s mode and the work repo, unfollows the campaign, finds it under Ended and follows it again', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  await page.clock.install();
  const watch = await start(page, admiral);
  const id = await openFollowed(page, admiral, MAP);
  const { nav, main, group, row } = screen(page);

  // A child's mode is changed with the chips in its sheet: a tap applies at once, the sheet stays open and says what the labels say; Use labels sends it back.
  const survey = () => page.getByRole('dialog', { name: new RegExp(T.survey) });
  const mode = () => survey().getByRole('radiogroup', { name: 'Mode' });
  await press(row(T.survey).getByRole('button').first());
  await expect(survey()).toContainText(/Without you · \/wayfinder/);
  await expect(survey()).not.toContainText('overridden');
  await expect(survey().getByText('Change mode or skill')).toHaveCount(0);
  await expect(survey().getByRole('button', { name: /^(Save|Reset)$/ })).toHaveCount(0);
  await expect(survey().getByLabel(/Starts on|Skill name|Arguments/)).toHaveCount(0);
  await expect(mode().getByRole('radio', { name: 'Without you', exact: true })).toHaveAttribute('aria-checked', 'true');
  await expect(survey().getByText('Labels say')).toHaveCount(0);
  const applied = page.waitForRequest((r) => r.method() === 'PUT' && new URL(r.url()).pathname === `/api/v1/campaigns/${id}/override`);
  await press(mode().getByRole('radio', { name: 'With you', exact: true }));
  expect(((await applied).postDataJSON() as Record<string, unknown>)).toEqual({ child_url: issueUrl(22), mode: 'with-you' });
  await expect(survey()).toBeVisible();
  await expect(mode().getByRole('radio', { name: 'With you', exact: true })).toHaveAttribute('aria-checked', 'true');
  await expect(survey()).toContainText('Labels say Without you.');
  await expect(survey()).toContainText(/With you · \/wayfinder/);
  await page.keyboard.press('Escape');
  await expect(group('Ready, with you').getByRole('listitem').filter({ hasText: T.survey })).toBeVisible();
  await expect(group('Ready, without you')).toHaveCount(0);
  await press(row(T.survey).getByRole('button').first());
  await press(survey().getByRole('button', { name: 'Use labels' }));
  await expect(survey().getByText('Labels say')).toHaveCount(0);
  await expect(mode().getByRole('radio', { name: 'Without you', exact: true })).toHaveAttribute('aria-checked', 'true');
  await page.keyboard.press('Escape');
  await expect(group('Ready, without you').getByRole('listitem').filter({ hasText: T.survey })).toBeVisible();

  // The work repo: a good value shows in the pill, a bad one is refused with the server's message.
  await press(main.getByRole('button', { name: 'Set work repo' }));
  const repo = main.getByRole('textbox', { name: 'Work repo' });
  const refused = page.waitForResponse((r) => r.request().method() === 'PUT' && new URL(r.url()).pathname === `/api/v1/campaigns/${id}/work-repo`);
  await repo.fill('not a repo');
  await repo.press('Enter');
  const message = ((await (await refused).json()) as { error: string }).error;
  await expect(main.getByRole('alert')).toContainText(message);
  // The refused save's spinner holds Save work repo for its minimum time, and an Enter inside it is dropped.
  await page.clock.fastForward(SPINNER_MIN_MS);
  await expect(main.getByRole('button', { name: 'Save work repo', exact: true })).not.toHaveAttribute('aria-busy', 'true');
  await repo.fill('github.com/acme/widgets');
  await repo.press('Enter');
  await expect(main.getByRole('button', { name: 'github.com/acme/widgets' })).toBeVisible();

  // Unfollow: it leaves the sidebar and is listed under Ended, read-only for launching.
  await press(main.getByRole('button', { name: 'Unfollow' }));
  await expect(nav.getByText(T.map)).toHaveCount(0);
  await press(nav.getByRole('button', { name: /^Ended/ }));
  await press(main.getByText(T.map));
  await expect(main).toContainText('Ended');
  // Launching is closed to an ended campaign; its mode and work repo are not.
  await press(row(T.survey).getByRole('button').first());
  await expect(survey()).toBeVisible();
  await expect(survey().getByRole('button', { name: /Start anyway|^Launch/ })).toHaveCount(0);
  await expect(survey().getByRole('radiogroup', { name: 'Mode' }).getByRole('radio', { name: 'With you', exact: true })).toBeEnabled();
  await press(survey().getByRole('button', { name: 'Close' }));
  await expect(main.getByRole('button', { name: 'github.com/acme/widgets' })).toBeVisible();
  // Follow again brings it back to the sidebar, followed once more.
  await press(main.getByRole('button', { name: 'Follow again' }));
  await expect(nav.getByText(T.map)).toBeVisible();
  await expect(main.getByRole('button', { name: 'Unfollow' })).toBeVisible();
  await expect(main.getByRole('button', { name: 'Follow again' })).toHaveCount(0);
  expectCleanTraffic(watch);
});

test('on the iPad, a person starts a new campaign from free text, edits the drafted title and creates it', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  seedCampaignCreate(admiral, { children: false });
  const watch = await start(page, admiral);
  await proveJudge(page, admiral.url);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  const { nav, main } = screen(page);
  const modal = page.getByRole('dialog', { name: 'Add campaign' });
  const search = modal.getByPlaceholder('Search, #n, owner/repo#n or a URL');

  // Start a new campaign takes free text: the judge drafts a title and description, the engineer edits the title and creates; the parent is filed with no sub-issues and its campaign opens.
  await press(nav.getByRole('button', { name: 'Add campaign' }));
  await search.fill('Pool: sensor and retry work');
  await press(modal.getByRole('button', { name: /^Start a new campaign: / }));
  await expect(modal.getByRole('textbox', { name: 'What is this campaign for?' })).toHaveValue('Pool: sensor and retry work');
  await press(modal.getByRole('button', { name: 'Back' }));
  await expect(search).toHaveValue('Pool: sensor and retry work');
  await press(modal.getByRole('button', { name: /^Start a new campaign: / }));
  await press(modal.getByRole('button', { name: 'Draft', exact: true }));
  const repoSelect = modal.getByRole('combobox', { name: /Repo for the parent issue/ });
  const draftedTitle = modal.getByRole('textbox', { name: 'Title' });
  await expect(draftedTitle).not.toHaveValue('');
  await expect(modal.getByText('Drafted', { exact: true })).toHaveCount(2);
  // The fleet has two projects; the file's only fake REST answers are for acme/widgets.
  await repoSelect.selectOption((await repoSelect.locator('option', { hasText: /acme\/widgets$/ }).getAttribute('value')) as string);
  await draftedTitle.fill(NEW_PARENT.title);
  await expect(modal.getByText('Drafted', { exact: true })).toHaveCount(1);
  const writesBefore = ghWrites(admiral).length;
  await press(modal.getByRole('button', { name: 'Create campaign', exact: true }));
  await expect(modal).toBeHidden();
  await expect(main.getByRole('heading', { name: NEW_PARENT.title })).toBeVisible();
  await expect(page).toHaveURL(/\/app\/campaigns\/[0-9a-f]+/);
  await expect.poll(() => followedTitles(admiral)).toContain(NEW_PARENT.title);
  // One issue was filed on the chosen repo, with the engineer's title and no sub-issue link.
  await expect.poll(() => ghWrites(admiral).slice(writesBefore)).toEqual([
    { method: 'POST', endpoint: 'repos/acme/widgets/issues', host: 'github.com', stdin: { title: NEW_PARENT.title, body: expect.any(String) } },
  ]);
  expectCleanTraffic(watch);
});

test('on the iPad, Follow as campaign on an order opens its campaign, and the order then offers Open campaign', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  const watch = await start(page, admiral);
  const { main } = screen(page);

  // An order's detail opens its issue; Follow as campaign (only with sub-issues) opens the campaign, and the detail then offers Open campaign.
  await page.goto(admiral.url + 'app/orders?fleet=zulu');
  await press(page.getByRole('tab', { name: /^Orders: Orders/ }));
  const pane = page.getByRole('complementary', { name: 'Selected order' });
  const detail = (title: string) => press(main.getByRole('button', { name: `Open ${title}`, exact: true }));
  const ships = async () => (await listedShips(admiral)).length;
  const before = await ships();

  await detail(T.annex);
  await expect(pane.getByRole('heading', { name: T.annex })).toBeVisible();
  const issueOnGitHub = pane.getByRole('link', { name: 'Open on GitHub', exact: true });
  await expect(issueOnGitHub).toHaveAttribute('href', issueUrl(ANNEX));
  await expect(issueOnGitHub).toHaveAttribute('target', '_blank');
  await expect(issueOnGitHub).toHaveAttribute('rel', /noopener/);
  await expect(issueOnGitHub).toHaveAttribute('rel', /noreferrer/);

  // One without sub-issues offers no campaign action.
  await detail(T.hangar);
  await expect(pane.getByRole('heading', { name: T.hangar })).toBeVisible();
  await expect(pane.getByRole('button', { name: 'Follow as campaign' })).toHaveCount(0);
  await expect(pane.getByRole('link', { name: 'Open campaign' })).toHaveCount(0);

  // Following launches nothing.
  await detail(T.annex);
  await press(pane.getByRole('button', { name: 'Follow as campaign', exact: true }));
  await expect(page).toHaveURL(/\/app\/campaigns\/[0-9a-f]+/);
  await expect(main.getByRole('heading', { name: T.annex })).toBeVisible();
  expect(await ships()).toBe(before);

  // Back on Orders, the followed order offers Open campaign in place of Follow.
  const annexCampaign = campaignIdOf(page);
  await page.goto(admiral.url + 'app/orders?fleet=zulu');
  await press(page.getByRole('tab', { name: /^Orders: Orders/ }));
  await detail(T.annex);
  await expect(pane.getByRole('button', { name: 'Follow as campaign' })).toHaveCount(0);
  await press(pane.getByRole('link', { name: 'Open campaign', exact: true }));
  await expect(page).toHaveURL(new RegExp(`/app/campaigns/${annexCampaign}`));
  await expect(main.getByRole('heading', { name: T.annex })).toBeVisible();
  expectCleanTraffic(watch);
});

test('on the iPad, a person launches a slice of a campaign\'s children, is refused a second one, and a closed child is done when its ship sails off', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  const watch = await start(page, admiral, { ADMIRAL_SAIL_OFF_DELAY: '200ms' });
  const annexId = await openFollowed(page, admiral, ANNEX);
  const { group, row, form: sliceForm } = screen(page);

  // A slice: children that can join carry a checkbox named by their title; checking one opens nothing.
  const pick = (title: string) => row(title).getByRole('checkbox', { name: title });
  const ready = group('Ready, without you');
  await expect(ready.getByRole('checkbox')).toHaveCount(4);
  await press(pick('Annex doors'));
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(ready.getByRole('button', { name: /^Launch slice/ })).toHaveCount(0);
  await press(pick('Annex lights'));
  await press(ready.getByRole('button', { name: 'Launch slice (2)' }));

  // Someone else launches the same two meanwhile: the form shows the refusal naming that ship.
  await expect(sliceForm).toContainText('Without you · Commodore');
  await expect(sliceForm.getByLabel('Skill')).toHaveCount(0);
  await expect(sliceForm.getByRole('checkbox', { name: /autopilot/i })).toHaveCount(0);
  const holder2 = await launchSliceBehindThePage(admiral, annexId, [32, 31]);
  await press(sliceForm.getByRole('button', { name: 'Launch', exact: true }));
  await expect(sliceForm.getByRole('alert')).toContainText(holder2);
  await press(sliceForm.getByRole('button', { name: 'Cancel', exact: true }));
  // Both rows now show that ship and drop out of the selection: no checkbox, no bar.
  await expect(row('Annex doors')).toContainText(holder2);
  await expect(row('Annex lights')).toContainText(holder2);
  await expect(pick('Annex doors')).toHaveCount(0);
  await expect(pick('Annex lights')).toHaveCount(0);
  await expect(ready.getByRole('button', { name: /^Launch slice/ })).toHaveCount(0);

  // A pair of the two left launches from the page: one request with both URLs, the dirs call names the slice's order, one ship.
  await press(pick('Annex vents'));
  await press(pick('Annex pumps'));
  // The next harness started waits for `go`, then exits clean: its ship sails off after the sail-off delay.
  writeFileSync(join(admiral.home, 'cue'), 'wait go\nexit 0\n');
  const sliceDirs = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/v1/launch-orders/dirs');
  await press(ready.getByRole('button', { name: 'Launch slice (2)' }));
  const order = ((await sliceDirs).postDataJSON() as { source: string; order_id: string });
  expect(order).toMatchObject({ source: 'campaign', order_id: `${annexId}/${issueUrl(33)},34` });
  await expect(sliceForm.getByLabel('Checkout')).toHaveValue(join(admiral.home, 'widgets'));
  const sliceSent = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === `/api/v1/campaigns/${annexId}/launch`);
  await press(sliceForm.getByRole('button', { name: 'Launch', exact: true }));
  const sliceBody = (await sliceSent).postDataJSON() as Record<string, unknown>;
  expect(sliceBody).toMatchObject({ issues: [issueUrl(33), issueUrl(34)], harness: 'claude' });
  expect(sliceBody).not.toHaveProperty('child_url');
  await expect(sliceForm).toBeHidden();
  const sliceShips = async () => (await listedShips(admiral)).filter((s) => s.issues?.includes(issueUrl(33)));
  await expect.poll(async () => (await sliceShips()).length).toBe(1);
  const mine = await sliceShips();
  expect(mine[0].issues).toEqual([issueUrl(33), issueUrl(34)]);
  await expect(row('Annex vents')).toContainText(mine[0].name);
  await expect(row('Annex pumps')).toContainText(mine[0].name);
  await expect(ready.getByRole('checkbox')).toHaveCount(0);

  // GitHub closes one child and the ship sails off: the closed child is done, the other is Ready again with its checkbox.
  closeAnnexChild(admiral, 34);
  const rec = join(admiral.home, 'rec', mine[0].session);
  await expect.poll(() => existsSync(join(rec, 'env'))).toBe(true);
  writeFileSync(join(rec, 'go'), '');
  await group('Done').getByRole('button').click();
  await expect(group('Done').getByRole('listitem').filter({ hasText: 'Annex pumps' })).toContainText('closed');
  await expect(ready.getByRole('listitem').filter({ hasText: 'Annex vents' })).toContainText('Start');
  await expect(row('Annex vents')).not.toContainText(mine[0].name);
  await expect(pick('Annex vents')).toBeVisible();
  expect((await sliceShips()).length).toBe(0);
  expectCleanTraffic(watch);
});

test('on the iPad, a chat-on fleet works a campaign: Admiral asks in the chat whether to start the ready With-you child, Yes launches it, the card links its ship, and its campaign page turns Auto-merge on', async ({ page, admiral }) => {
  seedChatCampaignFleet(admiral);
  await admiral.start({ env: withFakeGh(admiral) });
  const watch = watchPage(page, admiral.url);
  await proposalJourney(page, admiral, (l) => l.tap());
  expect(watch.errors).toEqual([]);
});

test('on the iPad, a campaign draft in the Inbox opens the confirm step with the draft, Create files the edited parent, opens its campaign and the chat shows the card; Dismiss removes a second draft and the chat shows it thrown away', async ({ page, admiral }) => {
  seedChatCampaignFleet(admiral);
  seedCampaignCreate(admiral, { children: false });
  const draft = (id: string, title: string) => seedInboxItem(admiral, '_admiral', { id, kind: 'campaign_draft', title: 'AdmiralBot drafted a campaign', campaign_draft: { fleet: 'harbor', repo: 'acme/widgets', title, body: 'Load the map in under a second.', via: 'admiralbot' } });
  draft('draft-map', 'Speed up the fleet map');
  draft('draft-docs', 'Rewrite the docs index');
  await admiral.start({ env: withFakeGh(admiral) });
  await githubReady(admiral);
  const watch = watchPage(page, admiral.url);
  await page.goto(admiral.url + 'app/inbox?fleet=harbor');
  const main = page.getByRole('main');
  const row = (title: string) => main.getByRole('link').filter({ hasText: title });

  await expect(row('Speed up the fleet map')).toBeVisible();
  await row('Speed up the fleet map').tap();
  await expect(page).toHaveURL(/\/app\/inbox\/_admiral\/item\/draft-map/);
  const peek = page.getByRole('region', { name: 'Peek' });
  const title = peek.getByRole('textbox', { name: 'Title' });
  await expect(title).toHaveValue('Speed up the fleet map');
  await expect(peek.getByRole('textbox', { name: 'Description' })).toHaveValue('Load the map in under a second.');
  await expect(peek.getByRole('combobox', { name: 'Repo for the parent issue' })).toHaveValue('github.com/acme/widgets');

  await title.fill(NEW_PARENT.title);
  const writesBefore = ghWrites(admiral).length;
  await peek.getByRole('button', { name: 'Create campaign' }).tap();
  await expect(page).toHaveURL(/\/app\/campaigns\/[0-9a-f]+/);
  await expect(main.getByRole('heading', { name: NEW_PARENT.title })).toBeVisible();
  await expect.poll(() => ghWrites(admiral).slice(writesBefore)).toEqual([
    { method: 'POST', endpoint: 'repos/acme/widgets/issues', host: 'github.com', stdin: { title: NEW_PARENT.title, body: 'Load the map in under a second.' } },
  ]);
  await expect.poll(async () => ((await (await fetch(`${admiral.url}api/v1/campaigns`)).json()) as { campaigns: { title: string }[] }).campaigns.map((c) => c.title)).toContain(NEW_PARENT.title);

  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  const created = main.locator('.chat-card').filter({ hasText: NEW_PARENT.title });
  await expect(created.getByRole('link')).toHaveAttribute('href', `https://github.com/acme/widgets/issues/${NEW_PARENT.number}`);

  await page.goto(admiral.url + 'app/inbox?fleet=harbor');
  await expect(row('Rewrite the docs index')).toBeVisible();
  await expect(row('Speed up the fleet map')).toHaveCount(0);
  await row('Rewrite the docs index').tap();
  await page.getByRole('region', { name: 'Peek' }).getByRole('button', { name: 'Dismiss' }).tap();
  await expect(row('Rewrite the docs index')).toHaveCount(0);

  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  await expect(main.locator('.chat-card').filter({ hasText: 'Rewrite the docs index' })).toContainText(/thrown away/i);
  expect(watch.errors).toEqual([]);
});

// Its own journey: the follow journey above leaves too little of the test deadline for a hold, two drags and a reload.
test('on the iPad, a person drags campaign cards into a new order by touch and by mouse, finds it kept after a reload, and a tap still opens a campaign', async ({ page, admiral }) => {
  seedCampaignFleet(admiral);
  await admiral.start({ env: withFakeGh(admiral) });
  await githubReady(admiral);
  for (const n of [MAP, DEPOT, ANNEX]) {
    const res = await fetch(`${admiral.url}api/v1/campaigns`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ reference: `acme/widgets#${n}` }) });
    expect(res.ok).toBe(true);
  }
  const watch = watchPage(page, admiral.url);
  await page.goto(admiral.url + 'app/campaigns?fleet=zulu');
  const nav = page.getByRole('navigation');
  const main = page.getByRole('main');
  const cards = main.getByRole('listitem').getByRole('link');
  const card = (title: string) => cards.filter({ hasText: title });
  const inOrder = (...titles: string[]) => titles.map((t) => new RegExp(t));
  await expect(cards).toHaveText(inOrder(T.map, DEPOT_TITLE, T.annex));
  const reorders: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'PUT' && new URL(r.url()).pathname === '/api/v1/campaigns/order') reorders.push(r.url());
  });
  const saved = () => page.waitForResponse((r) => r.request().method() === 'PUT' && new URL(r.url()).pathname === '/api/v1/campaigns/order' && r.ok());
  const lifted = page.locator('[data-lifted]');

  // Press and hold lifts the card; it follows the finger to the top and the drop saves.
  const grabbed = card(T.annex);
  const from = await centre(grabbed);
  const top = (await card(T.map).boundingBox())!;
  const to = { x: from.x, y: top.y + 4 };
  await finger(grabbed, 'pointerdown', from);
  await expect(lifted).toContainText(T.annex);
  for (let i = 1; i <= 8; i++) await finger(grabbed, 'pointermove', { x: from.x, y: from.y + ((to.y - from.y) * i) / 8 });
  const touchSaved = saved();
  await finger(grabbed, 'pointerup', to);
  await touchSaved;
  await expect(cards).toHaveText(inOrder(T.annex, T.map, DEPOT_TITLE));
  await expect(lifted).toHaveCount(0);
  expect(reorders).toHaveLength(1);

  // A mouse picks the card up by moving it, with no hold, and its release opens nothing.
  const mouseFrom = await centre(card(T.map));
  const last = (await card(DEPOT_TITLE).boundingBox())!;
  await page.mouse.move(mouseFrom.x, mouseFrom.y);
  await page.mouse.down();
  await page.mouse.move(mouseFrom.x, last.y + last.height - 4, { steps: 8 });
  await expect(lifted).toContainText(T.map);
  const mouseSaved = saved();
  await page.mouse.up();
  await mouseSaved;
  const dragged = inOrder(T.annex, DEPOT_TITLE, T.map);
  await expect(cards).toHaveText(dragged);
  await expect(page).toHaveURL(/\/app\/campaigns\?fleet=zulu$/);
  expect(reorders).toHaveLength(2);

  await page.reload();
  await expect(cards).toHaveText(dragged);
  await expect(nav.getByRole('link').filter({ hasText: new RegExp([T.annex, DEPOT_TITLE, T.map].join('|')) })).toHaveText(dragged);

  await card(DEPOT_TITLE).tap();
  await expect(page).toHaveURL(/\/app\/campaigns\/[0-9a-f]+/);
  await expect(main.getByRole('heading', { name: DEPOT_TITLE })).toBeVisible();
  expect(reorders).toHaveLength(2);

  expect(watch.errors).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
  expect(watch.foreign).toEqual([]);
});
