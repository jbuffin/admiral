import type { Locator, Page } from '@playwright/test';
import { expect, homeSocks, machineNoun, test, type Admiral } from './fixtures';
import { installSkill, HOME, WORK, boatOf, boatReceived, boatSays, chip, expectSeededTurn, flotilla, interruptButton, launchCrew, LAUNCH_MODELS, installCommodoreFromTheForm, launchFreeform, launchFromAnOrder, longOrderFitsTheLaunchForm, LONG_ORDERS, launchShip, line, appendLines, messageBox, outcomeEvents, paneOption, probeableClaude, received, releaseBoat, rowLink, say, seedBoatTranscript, seedFleets, seedTurn, sendButton, sentBubble, setBoatState, setState, shipFormPending, shipOption, shipUIServerAnswers, shipUIServerCalls, shipViewUrl, stopDialog, stopShipButton, viewPanel, viewTab, watchPage, withFakeGh, AGENT_CUES, HOSTILE, seedInboxItem, setReason, chatAnswerFile, shipAnswerFile, chatAsks, chatCleared, chatReceived, chatSays, chatStarts, chatEnds, chatPrompts, chatTurnEnds, chatLaunches, chatLaunchReply, chatSession, launchAsAdmiralBot, listShips, mooringEnv, gitCheckout, dropFetchRedirect, holdReply, SPINNER_MIN_MS } from './shell';
import { STATION_B, test as twoStations } from './stations';
import { seedProvenScout } from './crew';
import { decryptPush, newSubscriber, pushStub, startFakePush, stubSeen } from './push';
import { spawnSync } from 'node:child_process';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const TABLE = ['| Ship | Status |', '|:-----|-------:|', '| Alpha | afloat |', '| Bravo | anchored |'].join('\n');
const WIDE_TABLE = ['| ' + Array.from({ length: 14 }, (_, i) => `column-number-${i}-with-a-long-heading`).join(' | ') + ' |', '|' + '---|'.repeat(14), '| ' + Array.from({ length: 14 }, (_, i) => `cell-${i}-with-long-unbroken-content`).join(' | ') + ' |'].join('\n');
const pageFits = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);

const surface = (page: Page, title: string) => page.getByRole('heading', { name: title, exact: true });
const nav = (page: Page, name: string) => page.getByRole('navigation').getByRole('link', { name, exact: true });
const group = (page: Page, title: string) => page.getByRole('main').getByRole('region', { name: new RegExp(`^${title}`) });
const row = (page: Page, ship: { name: string }) => page.getByRole('main').getByRole('listitem').filter({ hasText: ship.name });
const switcher = (page: Page, fleet: string) => page.getByRole('navigation').getByRole('button', { name: fleet, exact: true });

// What the page asserts about its own traffic, for every journey that opens it.
function expectCleanTraffic(watch: ReturnType<typeof watchPage>) {
  expect(watch.unversioned()).toEqual([]);
  expect(watch.foreign).toEqual([]);
  expect(watch.errors).toEqual([]);
}

test('the shell navigates its surfaces, lists the chosen fleet\'s ships live and scopes them to that fleet', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: { ...withFakeGh(admiral), ADMIRAL_VSCODE_TEST: 'installed' } });
  const watch = watchPage(page, admiral.url);

  // Ships that end are launched first: their cue file is read by any harness that starts while it is there.
  const moored = await launchShip(admiral, { fleet: 'zulu', harness: 'codex', exit: 3 });
  const sailed = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', exit: 0 });

  const login = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', order: 'ord-login' });
  setState(admiral, login, 'needs_you');
  await say(admiral, login, 'Which branch should I rebase onto?');
  const billing = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', order: 'ord-billing' });
  setState(admiral, billing, 'working');
  await say(admiral, billing, 'Reading billing/export.go');
  const visitor = await launchShip(admiral, { fleet: 'alpha', harness: 'codex' });
  setState(admiral, visitor, 'working');
  // After the last cue is cleared, so the idling crew boat cannot read an exit cue.
  await launchCrew(admiral, billing, 'mate');

  await page.goto(admiral.url + 'app/');
  await expect(page).toHaveURL(/\/app\/inbox(\?|$)/);
  await expect(surface(page, 'Inbox')).toBeVisible();
  await expect(page.getByRole('navigation').getByRole('link')).toHaveText(['Inbox', 'Ships', 'Orders', 'Chat', 'Campaigns', 'Routines', 'Crew', 'Missions', 'Preferences']);
  // The build's version sits at the foot of the side nav.
  await expect(page.getByRole('navigation').getByText('dev', { exact: true })).toBeVisible();

  // With no choice yet, the first fleet is active.
  const logo = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/logos/claude');
  await nav(page, 'Ships').click();
  await expect(surface(page, 'Ships')).toBeVisible();
  await expect(page.getByRole('main')).toContainText(WORK);
  expect((await logo).status()).toBe(200);

  // The fleet's ships, grouped Needs you, Underway, Anchored; a ship sailing off and another fleet's ship are not listed.
  const main = page.getByRole('main');
  await expect(main.locator('.ship-group').getByRole('heading', { level: 2 })).toHaveText([/^Needs you\s*1$/, /^Underway\s*1$/, /^Anchored\s*1$/]);
  await expect(group(page, 'Needs you').getByRole('listitem')).toHaveCount(1);
  await expect(group(page, 'Needs you')).toContainText(login.name);
  await expect(group(page, 'Underway')).toContainText(billing.name);
  await expect(group(page, 'Anchored')).toContainText(moored.name);
  await expect(main).not.toContainText(sailed.name);
  await expect(main).not.toContainText(visitor.name);

  // A row carries its harness logo, its order and its conversation tail; a ship with no conversation has no tail.
  await expect(row(page, login)).toContainText('ord-login');
  await expect(row(page, login)).toContainText('Fix the login redirect');
  await expect(row(page, login)).toContainText('Which branch should I rebase onto?');
  await expect(row(page, login).locator('img[src="/api/v1/logos/claude"]')).toBeVisible();
  await expect(row(page, billing)).toContainText('Reading billing/export.go');
  await expect(row(page, moored).locator('img[src="/api/v1/logos/codex"]')).toBeVisible();
  await expect(row(page, moored)).not.toContainText(/undefined|null|Reading|Which branch/);
  // A row names the repo its ship launched in.
  await expect(row(page, login).getByText('Repo proj')).toBeVisible();
  await expect(row(page, billing)).toContainText('1 crew');
  await expect(row(page, billing).locator('.ship-age')).toHaveText(/^(<1m|\d+m)$/);
  await expect(row(page, login)).not.toContainText('crew');
  expect((await row(page, login).boundingBox())!.height).toBeGreaterThanOrEqual(44);

  // Server-side changes reach the open page: a ship moves group when its status changes and its tail updates.
  setState(admiral, login, 'working');
  await expect(group(page, 'Underway')).toContainText(login.name);
  await expect(main.locator('.ship-group').getByRole('heading', { level: 2 })).toHaveText([/^Underway\s*2$/, /^Anchored\s*1$/]);
  await say(admiral, login, 'Rebasing onto main');
  await expect(row(page, login)).toContainText('Rebasing onto main');
  await expect(row(page, login)).not.toContainText('Which branch should I rebase onto?');

  // Opening a ship is a navigation in the page: Back returns to the list without a reload, and the keyboard opens a row too.
  await page.evaluate(() => ((window as unknown as { stayed: boolean }).stayed = true));
  await rowLink(page, login).tap();
  await expect(page).toHaveURL(shipViewUrl(admiral, login));
  await expect(page.getByRole('heading', { name: login.name, exact: true })).toBeVisible();
  await page.goBack();
  await expect(surface(page, 'Ships')).toBeVisible();
  await expect(page).toHaveURL(/\/app\/ships\?(.*&)?fleet=zulu/);
  await rowLink(page, login).focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(shipViewUrl(admiral, login));
  await page.goBack();
  expect(await page.evaluate(() => (window as unknown as { stayed?: boolean }).stayed)).toBe(true);

  await switcher(page, WORK).click();
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitemradio', { name: WORK })).toHaveAttribute('aria-checked', 'true');
  await menu.getByRole('menuitemradio', { name: HOME }).click();
  await expect(page).toHaveURL(/\/app\/ships\?(.*&)?fleet=alpha/);
  await expect(page.getByRole('main')).toContainText(HOME);
  await expect(page.getByRole('main')).not.toContainText(WORK);
  await expect(group(page, 'Underway')).toContainText(visitor.name);
  for (const other of [login, billing, moored]) await expect(row(page, other)).toHaveCount(0);

  // Links navigate in the page and keep the fleet; Back and Forward walk the history.
  await page.evaluate(() => ((window as unknown as { noReload: boolean }).noReload = true));
  await nav(page, 'Crew').click();
  await expect(surface(page, 'Crew')).toBeVisible();
  await expect(page).toHaveURL(/\/app\/crew\?(.*&)?fleet=alpha/);
  await page.goBack();
  await expect(surface(page, 'Ships')).toBeVisible();
  await page.goForward();
  await expect(surface(page, 'Crew')).toBeVisible();
  expect(await page.evaluate(() => (window as unknown as { noReload?: boolean }).noReload)).toBe(true);

  // A fresh load remembers the choice, and an unknown ?fleet= falls back to it.
  await page.goto(admiral.url + 'app/ships?fleet=nope');
  await expect(switcher(page, HOME)).toBeVisible();
  await expect(page).toHaveURL(/\/app\/ships\?(.*&)?fleet=alpha/);

  expect(watch.paths.some((p) => p.startsWith('/api/v1/config'))).toBe(true);
  expect(watch.paths).toContain('/ws/v1');
  expectCleanTraffic(watch);
});

test('a ship\'s view opens on its conversation, follows the transcript live, shows tables, and reading PR never joins the bridge', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: { ...withFakeGh(admiral), ADMIRAL_VSCODE_TEST: 'installed' } });
  const watch = watchPage(page, admiral.url);

  const login = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', order: 'ord-login' });
  setState(admiral, login, 'working');

  // The view opens on Conversation and shows its turn.
  await seedTurn(admiral, login);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, login).tap();
  await expect(page).toHaveURL(shipViewUrl(admiral, login));
  await expect(page.getByRole('heading', { name: login.name, exact: true })).toBeVisible();
  await expect(page.getByLabel(/^Running for (<1m|\d+m)$/)).toBeVisible();
  await expect(page.getByRole('tab')).toHaveText(['Conversation', 'Terminal', 'PR', 'Agents']);
  await expect(viewTab(page, 'Conversation')).toHaveAttribute('aria-selected', 'true');
  await expectSeededTurn(page);
  await expect(viewPanel(page)).toContainText('Working');

  // A line appended to the transcript shows without a reload.
  await appendLines(admiral, login, [line.assistant('Appended while the view was open')]);
  await expect(viewPanel(page)).toContainText('Appended while the view was open');

  // A table in a reply shows as a table, and a table wider than the column scrolls inside its own box.
  await appendLines(admiral, login, [line.assistant(`Fleet status\n\n${TABLE}\n\n${WIDE_TABLE}`)]);
  const tables = viewPanel(page).locator('table');
  await expect(tables).toHaveCount(2);
  await expect(tables.first().locator('th')).toHaveText(['Ship', 'Status']);
  await expect(tables.first().locator('td')).toHaveText(['Alpha', 'afloat', 'Bravo', 'anchored']);
  const box = tables.nth(1).locator('xpath=..');
  expect(await box.evaluate((e) => e.scrollWidth > e.clientWidth && ['auto', 'scroll'].includes(getComputedStyle(e).overflowX))).toBe(true);
  expect(await pageFits(page)).toBe(true);

  // PR is a placeholder here, and reading it never joins the bridge.
  await viewTab(page, 'PR').tap();
  await expect(viewTab(page, 'PR')).toHaveAttribute('aria-selected', 'true');
  await expect(viewPanel(page)).toContainText('No pull request yet. A PR shows here as soon as the ship or its crew opens one.');
  expect(watch.paths.filter((p) => /^\/ws\/(v1\/)?bridge\//.test(p))).toEqual([]);

  // On the Mac that runs Admiral, with VS Code there, the bridge links to the folder the ship works in. It is not clicked: that would hand off to the OS.
  const listed = ((await (await fetch(`${admiral.url}api/v1/ships`)).json()) as { ships: { session: string; dir: string; worktree?: string; open_dir?: string }[] }).ships.find((s) => s.session === login.session)!;
  expect(listed.open_dir).toBeTruthy();
  const workdir = listed.open_dir!;
  const open = page.getByRole('link', { name: 'Open in VS Code' });
  await expect(open).toHaveAttribute('href', `vscode://file${workdir.split('/').map(encodeURIComponent).join('/')}/`);
  await expect(open).not.toHaveAttribute('target', /.*/);
  await expect(page.getByText('Not available for remote users yet.')).toBeHidden();

  expectCleanTraffic(watch);
});

test('only a ship\'s Terminal tab joins the bridge, what is typed there reaches the pane, and leaving it closes the socket', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const watch = watchPage(page, admiral.url);

  const login = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', order: 'ord-login' });
  setState(admiral, login, 'working');
  await page.goto(admiral.url + `app/ships/${encodeURIComponent(login.session)}?fleet=zulu`);
  await expect(viewTab(page, 'Conversation')).toHaveAttribute('aria-selected', 'true');

  // Only the Terminal tab joins the bridge, and what is typed there reaches the pane. Leaving it closes the socket.
  const joined = page.waitForEvent('websocket', (ws) => /\/bridge\//.test(ws.url()));
  // The link drops input until the server's join answer has come.
  const accepted = new Promise<void>((resolve) => {
    page.on('websocket', (ws) => {
      if (/\/bridge\//.test(ws.url())) ws.on('framereceived', (f) => typeof f.payload === 'string' && /"type":\s*"join"/.test(f.payload) && resolve());
    });
  });
  await viewTab(page, 'Terminal').tap();
  const bridge = await joined;
  await accepted;
  expect(new URL(bridge.url()).pathname).toBe(`/ws/v1/bridge/${encodeURIComponent(login.session)}`);
  await expect(viewPanel(page).locator('.xterm')).toBeVisible();
  // Safari zooms the page when a focused input's font is under 16px.
  expect(await viewPanel(page).locator('.xterm-helper-textarea').evaluate((el) => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThanOrEqual(16);
  // The fix is the font size, not a page that cannot be zoomed.
  expect(await page.locator('meta[name=viewport]').getAttribute('content')).not.toMatch(/maximum-scale|user-scalable\s*=\s*(no|0)/);
  const recorded = join(admiral.home, 'rec', login.session);
  await expect.poll(() => existsSync(join(recorded, 'cues-done'))).toBe(true);
  await viewPanel(page).locator('.xterm').tap();
  await page.keyboard.type('typed-on-the-bridge');
  await expect.poll(() => readFileSync(join(recorded, 'stdin'), 'utf8')).toContain('typed-on-the-bridge');
  // A touch keyboard has no Esc, so the key bar sends it.
  await viewPanel(page).getByRole('button', { name: 'Send Esc' }).tap();
  await expect.poll(() => readFileSync(join(recorded, 'stdin'), 'utf8')).toContain('\x1b');
  await viewTab(page, 'Conversation').tap();
  await expect.poll(() => bridge.isClosed()).toBe(true);

  expectCleanTraffic(watch);
});

test('a Codex ship that exited with an error opens read only, and a ship that leaves the list says it is gone and offers Back', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const watch = watchPage(page, admiral.url);

  const moored = await launchShip(admiral, { fleet: 'zulu', harness: 'codex', exit: 3 });

  // A Codex ship has no conversation Admiral can read: a card says so and points to the terminal.
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, moored).tap();
  await expect(viewTab(page, 'Conversation')).toHaveAttribute('aria-selected', 'true');
  await expect(viewPanel(page)).toContainText(/Starting|No conversation/);
  await expect(viewPanel(page).getByRole('button', { name: 'Open terminal' })).toBeVisible();

  // An anchored ship exited with an error: its box is read only and says so.
  await expect(messageBox(page)).toBeDisabled();
  await expect(viewPanel(page)).toContainText('Exited with error, read only');
  await expect(interruptButton(page)).toHaveCount(0);
  // The box sits at the bottom of the panel however short the conversation is.
  const panelBox = (await viewPanel(page).boundingBox())!;
  const inputBox = (await messageBox(page).boundingBox())!;
  expect(panelBox.y + panelBox.height - (inputBox.y + inputBox.height)).toBeLessThan(40);

  // A ship that leaves the list while its view is open: the view says it is gone and offers Back.
  const stopped = await fetch(`${admiral.url}api/v1/ships/${encodeURIComponent(moored.session)}/stop`, { method: 'POST' });
  expect(stopped.status).toBe(200);
  await expect(page.getByRole('main')).toContainText(/gone|no longer/i);
  const back = page.getByRole('link', { name: 'Back' }).or(page.getByRole('button', { name: 'Back' }));
  await back.tap();
  await expect(surface(page, 'Ships')).toBeVisible();
  await expect(row(page, moored)).toHaveCount(0);

  expectCleanTraffic(watch);
});

test('talking to a ship: the box sends, the message shows dimmed until the conversation has it, Interrupt presses Esc, Return to port and Stop ship end the ship', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const watch = watchPage(page, admiral.url);
  await page.clock.install();

  const chat = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste', 'reply Aye, rebasing now'] });
  const releaseRecord = holdReply(admiral, chat);
  setState(admiral, chat, 'needs_you');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, chat).tap();
  await expect(messageBox(page)).toBeEnabled();
  // A draft survives a visit to another tab.
  await messageBox(page).fill('A draft to keep');
  // Leaving Terminal before the bridge joined, or letting its socket outlive the ship, logs a socket error.
  const joined = page.waitForEvent('websocket', (ws) => /\/bridge\//.test(ws.url()));
  await viewTab(page, 'Terminal').tap();
  const bridge = await joined;
  await bridge.waitForEvent('framereceived');
  const closed = bridge.waitForEvent('close');
  await viewTab(page, 'Conversation').tap();
  await closed;
  await expect(messageBox(page)).toHaveValue('A draft to keep');
  let release!: () => void;
  const gate = new Promise<void>((r) => (release = r));
  await page.route('**/api/v1/ships/*/messages', async (route) => {
    await gate;
    await route.continue();
  });
  setState(admiral, chat, 'working');
  await expect(interruptButton(page)).toBeEnabled();
  await messageBox(page).fill('Please rebase onto main');
  await sendButton(page).tap();
  // While the send is out the box keeps its text read-only, Send spins and Interrupt waits; no bubble yet.
  await expect(sendButton(page)).toHaveAttribute('aria-busy', 'true');
  await expect(messageBox(page)).toHaveValue('Please rebase onto main');
  await expect(messageBox(page)).not.toBeEditable();
  await expect(interruptButton(page)).toBeDisabled();
  await expect(sentBubble(page, 'Please rebase onto main')).toHaveCount(0);
  const accepted = page.waitForResponse((r) => r.url().includes('/messages') && r.status() === 200);
  release();
  await accepted;
  await expect(messageBox(page)).toHaveValue('');
  await expect(messageBox(page)).toBeEditable();
  await page.clock.fastForward(SPINNER_MIN_MS);
  await expect(sendButton(page)).not.toHaveAttribute('aria-busy', 'true');
  await expect(interruptButton(page)).toBeEnabled();
  // The bubble waits for the harness's record, which the fake holds back past the server's 200.
  await expect(sentBubble(page, 'Please rebase onto main')).toBeVisible();
  expect(recordedInTranscript(admiral, chat, 'Please rebase onto main')).toBe(false);
  releaseRecord();
  await expect.poll(() => recordedInTranscript(admiral, chat, 'Please rebase onto main')).toBe(true);
  await expect(sentBubble(page, 'Please rebase onto main')).toHaveCount(0);
  await expect(viewPanel(page).getByText('Please rebase onto main', { exact: true })).toHaveCount(1);
  await expect(viewPanel(page)).toContainText('Aye, rebasing now');
  expect(received(admiral, chat)).toContain('Please rebase onto main');
  await page.unroute('**/api/v1/ships/*/messages');

  // A hardware keyboard sends with Enter.
  await messageBox(page).fill('And run the tests');
  await messageBox(page).press('Enter');
  await expect(viewPanel(page).getByText('And run the tests', { exact: true })).toHaveCount(1);
  await expect(messageBox(page)).toHaveValue('');

  // The box is one line, with Send inside it, and grows with its text.
  const oneLine = (await messageBox(page).boundingBox())!;
  const send = (await sendButton(page).boundingBox())!;
  expect(send.x).toBeGreaterThan(oneLine.x + oneLine.width - send.width - 1);
  expect(send.y + send.height).toBeGreaterThan(oneLine.y);
  await messageBox(page).fill('First line\nSecond line\nThird line');
  await expect.poll(async () => (await messageBox(page).boundingBox())!.height).toBeGreaterThan(oneLine.height + 20);
  await messageBox(page).fill('');
  await expect.poll(async () => (await messageBox(page).boundingBox())!.height).toBe(oneLine.height);

  await expect(interruptButton(page)).toBeVisible();
  // Interrupt sits on the tabs' line, at its far right.
  const tabBox = (await viewTab(page, 'Conversation').boundingBox())!;
  const stop = (await interruptButton(page).boundingBox())!;
  expect(Math.abs(stop.y + stop.height / 2 - (tabBox.y + tabBox.height / 2))).toBeLessThan(4);
  expect(stop.x + stop.width).toBeGreaterThan(oneLine.x + oneLine.width - 8);
  expect(received(admiral, chat)).not.toContain('\x1b');
  await interruptButton(page).tap();
  await expect.poll(() => received(admiral, chat)).toContain('\x1b');

  const nativeDialogs: string[] = [];
  page.on('dialog', (d) => {
    nativeDialogs.push(d.message());
    void d.dismiss();
  });
  await stopShipButton(page).tap();
  await expect(stopDialog(page)).toBeVisible();
  expect((await stopDialog(page).boundingBox())!.width).toBeLessThanOrEqual(520);
  await stopDialog(page).getByRole('button', { name: 'Stop ship' }).tap();
  await expect(surface(page, 'Ships')).toBeVisible();
  await expect(row(page, chat)).toHaveCount(0);
  expect(nativeDialogs).toEqual([]);
  await expect.poll(() => outcomeEvents(admiral, chat)).toEqual(['launched', 'ended', 'stopped']);

  // Return to port waits for the turn to end, tells the ship to clean up, and stops it once that turn ends.
  const done = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  setState(admiral, done, 'working');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, done).tap();
  await page.getByRole('button', { name: 'Return to port', exact: true }).tap();
  await page.getByRole('dialog', { name: 'Return to port' }).getByRole('button', { name: 'Return to port' }).tap();
  await expect(page.getByRole('button', { name: 'Returning to port' })).toHaveAttribute('aria-busy', 'true');
  setReason(admiral, done, 'stop');
  setState(admiral, done, 'needs_you');
  await expect.poll(() => received(admiral, done)).toContain('Return to port: this run is over');
  await expect.poll(() => shipOption(admiral, done, 'returning')).toBe('sent');
  await expect(page.getByRole('button', { name: 'Returning to port' })).toBeVisible();
  setReason(admiral, done, 'stop');
  setState(admiral, done, 'needs_you');
  await expect.poll(() => outcomeEvents(admiral, done)).toEqual(['launched', 'ended', 'stopped']);

  expectCleanTraffic(watch);
});

test('a ship launched in a checkout names its folder as its repo, and a flotilla chip takes the conversation, drafts, messages, Interrupt and terminal of its boat', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const watch = watchPage(page, admiral.url);

  // A ship launched in a checkout names its folder as its repo, on its row and in the boarded ship's header.
  const repo = join(admiral.home, 'harbor-web');
  gitCheckout(repo);
  const dev = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', dir: repo, cues: ['bracketedpaste'] });
  setState(admiral, dev, 'working');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await expect(row(page, dev).getByText('Repo harbor-web')).toBeVisible();
  await rowLink(page, dev).tap();
  await expect(page.locator('.ship-view-head').getByText('Repo harbor-web')).toBeVisible();

  // The flotilla: a chip for the ship and one per boat, by role (Teammate when it has none). A picked boat takes the conversation,
  // the terminal, the message box and Interrupt; Stop ship stays the ship's.
  const lead = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste', ...AGENT_CUES] });
  await expect.poll(() => existsSync(join(admiral.home, 'rec', lead.session, 'cues-done'))).toBe(true);
  setState(admiral, lead, 'working');
  await say(admiral, lead, 'The ship is waiting on its crew');
  await launchCrew(admiral, lead, 'rev', 'reviewer', ['bracketedpaste', 'record', 'wait done', 'exit 0']);
  await launchCrew(admiral, lead, 'mate');
  await seedBoatTranscript(admiral, lead, 'rev', [line.user('Review the parser'), line.assistant('Boat found two parser bugs')]);
  setBoatState(admiral, lead, 'rev', 'working');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, lead).tap();
  await expect(chip(page, new RegExp(lead.name))).toBeChecked();
  await expect(chip(page, /reviewer/)).toBeVisible();
  await expect(chip(page, /Teammate/)).toBeVisible();
  await expect(flotilla(page).getByRole('radio')).toHaveCount(3);
  await expect(viewPanel(page)).toContainText('The ship is waiting on its crew');

  // The Agents tab lists the crew boats, the running and the finished subagents and the background shells, and no shell command.
  // Its tab counts what runs: two boats, the Plan subagent and the dev server.
  await expect(page.getByRole('tab', { name: /^Agents\s*4$/ })).toBeVisible();
  await viewTab(page, 'Agents').tap();
  const agents = viewPanel(page);
  await expect(agents.getByRole('row').filter({ hasText: 'reviewer' })).toHaveCount(1);
  await expect(agents.getByRole('row').filter({ hasText: 'Teammate' })).toHaveCount(1);
  // The roster's cells sit under their headers and the table stays inside its panel.
  const layout = await agents.evaluate((panel) => {
    const table = panel.querySelector('table')!;
    const state = table.querySelector('th:last-child')!.getBoundingClientRect().left;
    const edge = panel.getBoundingClientRect().right;
    const parts = [table, ...table.querySelectorAll('tbody tr, tbody td')];
    return {
      offState: [...table.querySelectorAll('tbody td:last-child')].map((td) => Math.round(Math.abs(td.getBoundingClientRect().left - state))),
      pastPanel: Math.round(Math.max(...parts.map((el) => el.getBoundingClientRect().right)) - edge),
    };
  });
  expect(layout.offState).toHaveLength(2);
  expect(Math.max(...layout.offState)).toBeLessThanOrEqual(2);
  expect(layout.pastPanel).toBeLessThanOrEqual(1);
  await expect(agents.getByRole('listitem').filter({ hasText: 'Plan' })).toContainText(/running/i);
  await expect(agents.getByRole('listitem').filter({ hasText: 'Explore' })).toContainText(/finished/i);
  await expect(agents.getByRole('listitem').filter({ hasText: 'bdevsrv1' })).toContainText('Background shell');
  await expect(agents.getByRole('listitem').filter({ hasText: 'bdevsrv1' })).toContainText(/running/i);
  await expect(agents.getByRole('listitem').filter({ hasText: 'bdone001' })).toContainText(/finished/i);
  await expect(agents).not.toContainText('sleep 99');
  await viewTab(page, 'Conversation').tap();
  await expect(viewPanel(page)).toContainText('The ship is waiting on its crew');

  await chip(page, /reviewer/).tap();
  await expect(chip(page, /reviewer/)).toBeChecked();
  await expect(viewPanel(page)).toContainText('Boat found two parser bugs');
  await expect(viewPanel(page)).not.toContainText('The ship is waiting on its crew');

  // A draft belongs to the chip it was typed under: the boat's stays with the boat and the ship's with the ship.
  await expect(messageBox(page)).toHaveValue('');
  await messageBox(page).fill('A draft for the boat');
  await chip(page, new RegExp(lead.name)).tap();
  await expect(messageBox(page)).toHaveValue('');
  await messageBox(page).fill('A draft for the ship');
  await chip(page, /reviewer/).tap();
  await expect(messageBox(page)).toHaveValue('A draft for the boat');
  await chip(page, new RegExp(lead.name)).tap();
  await expect(messageBox(page)).toHaveValue('A draft for the ship');
  await messageBox(page).fill('');
  await chip(page, /reviewer/).tap();
  await expect(messageBox(page)).toHaveValue('A draft for the boat');

  // The boat's subscription pushes a line appended to its transcript.
  boatSays(admiral, lead, 'rev', [line.assistant('Appended to the boat while the view was open')]);
  await expect(viewPanel(page)).toContainText('Appended to the boat while the view was open');

  // A message from the box reaches the boat's pane and not the ship's.
  await messageBox(page).fill('Check the lexer too');
  await sendButton(page).tap();
  await expect(sentBubble(page, 'Check the lexer too')).toBeVisible();
  await expect.poll(() => boatReceived(admiral, lead, 'rev')).toContain('Check the lexer too');
  expect(received(admiral, lead)).not.toContain('Check the lexer too');
  boatSays(admiral, lead, 'rev', [line.user('Check the lexer too')]);
  await expect(sentBubble(page, 'Check the lexer too')).toHaveCount(0);
  await expect(viewPanel(page).getByText('Check the lexer too', { exact: true })).toHaveCount(1);

  // Interrupt presses Esc in the boat's pane.
  await interruptButton(page).tap();
  await expect.poll(() => boatReceived(admiral, lead, 'rev')).toContain('\x1b');
  expect(received(admiral, lead)).not.toContain('\x1b');

  // Stop ship stays the ship's.
  await stopShipButton(page).tap();
  await expect(stopDialog(page)).toContainText(lead.name);
  await stopDialog(page).getByRole('button', { name: 'Cancel' }).tap();
  await expect(stopDialog(page)).toBeHidden();

  // The terminal is the boat's pane, over the versioned bridge path.
  const boatBridge = page.waitForEvent('websocket', (ws) => /\/bridge\//.test(ws.url()));
  await viewTab(page, 'Terminal').tap();
  expect(new URL((await boatBridge).url()).pathname).toBe(`/ws/v1/bridge/${encodeURIComponent(lead.session)}/crew/rev`);
  await viewTab(page, 'Conversation').tap();

  // A boat with no transcript says so and points to its terminal.
  await chip(page, /Teammate/).tap();
  await expect(chip(page, /Teammate/)).toBeChecked();
  await expect(viewPanel(page)).toContainText(/No conversation/);
  await expect(viewPanel(page)).not.toContainText('Boat found two parser bugs');
  await viewPanel(page).getByRole('button', { name: 'Open terminal' }).tap();
  await expect(viewTab(page, 'Terminal')).toHaveAttribute('aria-selected', 'true');
  await viewTab(page, 'Conversation').tap();

  // A boat that exits 0 anchors: its chip stays, reads as finished and not as an error, and its box is read only.
  await chip(page, /reviewer/).tap();
  releaseBoat(admiral, lead, 'rev');
  await expect.poll(async () => (await boatOf(admiral, lead, 'rev'))?.status).toBe('anchored');
  expect((await boatOf(admiral, lead, 'rev'))?.exit_code).toBe(0);
  await expect(chip(page, /reviewer/)).toBeVisible();
  await expect(chip(page, /reviewer/)).toContainText(/finished/i);
  await expect(chip(page, /reviewer/)).not.toContainText(/error/i);
  await expect(chip(page, /Teammate/)).not.toContainText(/finished|error/i);
  await expect(messageBox(page)).toBeDisabled();
  await expect(viewPanel(page)).not.toContainText('Exited with error');
  await expect(interruptButton(page)).toHaveCount(0);
  await expect(viewPanel(page)).toContainText('Boat found two parser bugs');

  expectCleanTraffic(watch);
});

// One journey per test: chained into one, they ran close to the test's deadline.
async function startLaunching(page: Page, admiral: Admiral) {
  seedFleets(admiral, { live: true, models: LAUNCH_MODELS });
  await admiral.start({ env: withFakeGh(admiral) });
  return watchPage(page, admiral.url);
}
const click = (l: Locator) => l.click();

test('a ship launches from an order on the Ships screen and shows in the list', async ({ page, admiral }) => {
  const watch = await startLaunching(page, admiral);
  await launchFromAnOrder(page, admiral, click, { phone: false });
  expectCleanTraffic(watch);
});

test('a ship launches from the header with a typed skill, a model, an effort and a resource', async ({ page, admiral }) => {
  const watch = await startLaunching(page, admiral);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await expect(switcher(page, WORK)).toBeVisible();
  await launchFreeform(page, admiral, click, { phone: false });
  expectCleanTraffic(watch);
});

for (const title of LONG_ORDERS) {
  test(`the long order ${title} and a long skill list keep the launch form within the screen`, async ({ page, admiral }) => {
    const watch = await startLaunching(page, admiral);
    await longOrderFitsTheLaunchForm(page, admiral, click, title);
    expectCleanTraffic(watch);
  });
}

test('the launch form offers to install Commodore and picks it with no reload', async ({ page, admiral }) => {
  const watch = await startLaunching(page, admiral);
  await installCommodoreFromTheForm(page, admiral, click, { phone: false });
  expectCleanTraffic(watch);
});

// Its own test: pairing a second station is slow enough to take a test's budget by itself.
twoStations('a ship launched from the header on another station is boarded and listed, and that fleet is run through the opened one', async ({ page, admiral, stations }) => {
  const watch = watchPage(page, admiral.url);
  const seeded = await fetch(`${stations.b.url}api/v1/fleets/zulu/standing-orders`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ checks: ['Chart the far reef.'], guidance: '' }) });
  expect(seeded.status).toBe(200);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  const form = page.getByRole('dialog', { name: 'Launch', exact: true });
  const cards = form.getByRole('group', { name: 'Station' }).locator('label');

  // Only the browser sees six stations: the paired one and four copies of it, one too old to report load.
  const copies = ['copy-1', 'copy-2', 'copy-3', 'copy-4'];
  const stationsList = (url: URL) => url.pathname === '/api/v1/stations';
  const copyLoad = (url: URL) => copies.some((id) => url.pathname === `/api/v1/stations/${id}/load`);
  await page.route(stationsList, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const response = await route.fetch();
    const view = await response.json();
    const more = copies.map((id, i) => ({ ...view.stations[0], id, name: `Copy ${i + 1}`, missing: i === 0 ? ['station-load'] : [] }));
    await route.fulfill({ response, json: { ...view, stations: [...view.stations, ...more] } });
  });
  await page.route(copyLoad, (route) => route.fulfill({ json: { cpuPercent: 12, ramPercent: 40, ssdPercent: 55, load: [1, 1, 1], cores: 8 } }));
  await page.getByRole('main').getByRole('button', { name: 'Launch', exact: true }).tap();
  await expect(cards).toHaveCount(6);
  // RAM, not CPU: a real station has no CPU figure until its second read, a poll later.
  await expect(cards.filter({ hasText: /RAM\s*\d+%/ })).toHaveCount(5);
  await expect(cards.filter({ hasText: 'update to show load' })).toHaveCount(1);
  const grid = form.locator('.station-grid');
  // Which cards lie wholly inside the list's box, by position in the list.
  const shown = () =>
    grid.evaluate((el) => {
      const { top, bottom } = el.getBoundingClientRect();
      return [...el.children].flatMap((card, i) => {
        const r = card.getBoundingClientRect();
        return r.top >= top - 0.5 && r.bottom <= bottom + 0.5 ? [i] : [];
      });
    });
  await expect.poll(shown).toEqual([0, 1, 2, 3]);
  // No part of a fifth card peeks in.
  await expect.poll(() => grid.evaluate((el) => el.children[4]!.getBoundingClientRect().top - el.getBoundingClientRect().bottom)).toBeGreaterThanOrEqual(0);
  await cards.last().scrollIntoViewIfNeeded();
  await expect.poll(shown).toContain(5);
  // Closed before the routes go, so no copy is left polling the real server.
  await form.getByRole('button', { name: 'Cancel' }).tap();
  await expect(form).toBeHidden();
  await page.unroute(stationsList);
  await page.unroute(copyLoad);

  await page.getByRole('navigation').getByRole('link', { name: 'Preferences', exact: true }).tap();
  await page.getByRole('navigation', { name: 'Preferences' }).getByRole('link', { name: 'Stations', exact: true }).tap();
  const row = page.getByRole('listitem', { name: STATION_B });
  await row.getByRole('button', { name: 'Make home station' }).tap();
  await expect(row.getByText('Home', { exact: true })).toBeVisible();
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Ships', exact: true }).tap();

  await page.getByRole('main').getByRole('button', { name: 'Launch', exact: true }).tap();
  // Each card's whole text: one that can't be chosen adds why, and fails here by saying it. CPU is blank until its second read.
  const figures = String.raw`\s*CPU\s*(\d+%)?\s*RAM\s*\d+%\s*SSD\s*\d+%$`;
  const noun = await machineNoun(admiral);
  const offered = [new RegExp(`^${STATION_B} home${figures}`), new RegExp(`^This ${noun}${figures}`)];
  await expect(cards).toHaveText(offered);
  for (const card of await cards.all()) expect(box(await card.boundingBox()).height).toBeGreaterThanOrEqual(44);
  const bCard = cards.filter({ hasText: STATION_B });
  await expect(bCard.getByRole('radio')).toBeChecked();
  await expect(form.getByLabel(`Fleet on ${STATION_B}`)).toHaveValue('zulu');
  await cards.filter({ hasText: new RegExp(`This ${noun}`) }).tap();
  // The e2e build fakes the load, and its default station name is Admiral.
  await expect(form.getByText('Admiral · load 1.00 1.00 1.00 · 8 cores · 0 ships', { exact: true })).toBeVisible();
  // Reopened: the home station again, not the last pick.
  await form.getByRole('button', { name: 'Cancel' }).tap();
  await page.getByRole('main').getByRole('button', { name: 'Launch', exact: true }).tap();
  await expect(bCard.getByRole('radio')).toBeChecked();
  await expect(form.getByLabel(`Fleet on ${STATION_B}`)).toHaveValue('zulu');
  await expect(form).toContainText('executable found');
  await expect(form).toContainText('Launching links the two fleets.');
  await form.getByLabel('Checkout').selectOption(join(stations.b.home, 'proj'));
  await form.getByRole('button', { name: 'Launch', exact: true }).tap();

  await expect(page).toHaveURL(new RegExp(`/app/stations/${stations.id}/ships/[^/?]+`));
  const session = new URL(page.url()).pathname.split('/').at(-1)!;
  await viewTab(page, 'Conversation').tap();
  await say(stations.b, { session, name: session }, 'Ahoy from the other station');
  await expect(viewPanel(page)).toContainText('Ahoy from the other station');

  // The ship crossed: B lists it with the fleet and station that launched it.
  const idA = (await (await fetch(`${admiral.url}api/version`)).json()).station.id as string;
  await expect
    .poll(async () => {
      const listed = (await (await fetch(`${stations.b.url}api/ships`)).json()) as { ships?: { session: string; launching_fleet?: string; launching_station?: string }[] };
      const ship = listed.ships?.find((sh) => sh.session === session);
      return ship && { fleet: ship.launching_fleet, station: ship.launching_station };
    })
    .toEqual({ fleet: 'zulu', station: idA });

  await page.getByRole('navigation').getByRole('link', { name: 'Ships', exact: true }).tap();
  await expect(page.getByRole('main').getByRole('listitem').getByTitle(`Runs on ${STATION_B}`)).toBeVisible();

  // B's fleet has the same name as this station's, so the chip tells them apart.
  await page.locator('button.switcher-trigger').tap();
  await page.getByRole('menu', { name: 'Switch fleet' }).getByRole('menuitemradio').filter({ hasText: STATION_B }).tap();
  await expect(page.locator('button.switcher-trigger')).toContainText(STATION_B);
  await expect(page.getByRole('main').getByRole('listitem').getByTitle(`Runs on ${STATION_B}`)).toBeVisible();

  const main = page.getByRole('main');
  const chatLink = page.getByRole('navigation').getByRole('link', { name: 'Chat', exact: true });
  await chatLink.tap();
  await expect(main.getByRole('heading', { name: `AdmiralBot · ${WORK} fleet` })).toBeVisible();
  // A message sent before the chat's first SessionStart is refused.
  const chatEvents = join(stations.b.home, 'rec', chatSession('zulu'), 'events-done');
  await expect.poll(() => existsSync(chatEvents) && readFileSync(chatEvents, 'utf8')).toContain('SessionStart');
  await main.getByRole('textbox', { name: 'Message AdmiralBot' }).fill('Hail the far fleet');
  await main.getByRole('button', { name: 'Send', exact: true }).tap();
  await expect.poll(() => chatReceived(stations.b, 'zulu')).toContain('Hail the far fleet');

  // Against the set width: mobile WebKit can widen innerWidth to fit whatever overflows.
  const fits = async (width: number) => {
    await expect.poll(() => main.evaluate((el) => Math.max(0, el.scrollWidth - el.clientWidth))).toBe(0);
    await expect.poll(() => page.evaluate((w) => Math.max(0, document.documentElement.scrollWidth - w), width)).toBe(0);
  };
  // The header's: the not-started note can offer the terminal too.
  const joined = page.waitForEvent('websocket', (ws) => /\/bridge$/.test(new URL(ws.url()).pathname));
  await main.locator('.chat-head').getByRole('button', { name: 'Open terminal', exact: true }).tap();
  expect(new URL((await joined).url()).pathname).toBe(`/ws/v1/stations/${stations.id}/chat/zulu/bridge`);
  await expect(main.locator('.xterm')).toBeVisible();
  // Keys typed before the join answer are dropped; the touch keys enable once it has come.
  await expect(main.getByRole('button', { name: 'Send Enter' })).toBeEnabled();
  await main.locator('.xterm').tap();
  await page.keyboard.type('far-terminal');
  await expect.poll(() => chatReceived(stations.b, 'zulu')).toContain('far-terminal');
  await fits(page.viewportSize()!.width);
  await main.getByRole('button', { name: 'Back to chat', exact: true }).tap();
  await expect(main.locator('.xterm')).toHaveCount(0);

  const there = `fleet=${encodeURIComponent(`${stations.id}:zulu`)}`;
  await page.goto(`${admiral.url}app/routines/standing-orders?${there}`);
  await expect(main.getByRole('textbox', { name: 'Check 1' })).toHaveValue('Chart the far reef.');
  // This station's fleet again: only its launch form offers a choice of station.
  await page.goto(admiral.url + 'app/ships?fleet=zulu');

  // Resized here because the phone project does not run this file.
  const phone = { width: 402, height: 874 };
  await page.setViewportSize(phone);
  await expect(page.locator('.phone-header')).toBeVisible();
  await page.getByRole('main').getByRole('button', { name: 'Launch', exact: true }).tap();
  await expect(cards).toHaveText(offered);
  for (const card of await cards.all()) expect(box(await card.boundingBox()).height).toBeGreaterThanOrEqual(44);
  await expect(bCard.getByRole('radio')).toBeChecked();
  await expect(form.getByLabel(`Fleet on ${STATION_B}`)).toHaveValue('zulu');
  await expect.poll(() => form.locator('.launch-body').evaluate((el) => Math.max(0, el.scrollWidth - el.clientWidth))).toBe(0);
  // Against the set width: mobile WebKit can widen innerWidth to fit whatever overflows.
  await expect.poll(() => page.evaluate((width) => Math.max(0, document.documentElement.scrollWidth - width), phone.width)).toBe(0);
  await form.getByRole('button', { name: 'Cancel' }).tap();

  await page.goto(`${admiral.url}app/chat?${there}`);
  await main.getByRole('button', { name: 'More actions', exact: true }).tap();
  await page.getByRole('menuitem', { name: 'Open terminal', exact: true }).tap();
  await expect(main.locator('.xterm')).toBeVisible();
  await fits(phone.width);
  expectCleanTraffic(watch);
});

twoStations("Stop ship on another station's ship ends it on that station", async ({ page, admiral, stations }) => {
  const watch = watchPage(page, admiral.url);
  const ship = await launchShip(stations.b, { fleet: 'zulu', harness: 'claude' });
  await page.goto(`${admiral.url}app/stations/${stations.id}/ships/${ship.session}?fleet=zulu`);
  await stopShipButton(page).tap();
  await stopDialog(page).getByRole('button', { name: 'Stop ship' }).tap();
  await expect(surface(page, 'Ships')).toBeVisible();
  await expect.poll(() => outcomeEvents(stations.b, ship)).toEqual(['launched', 'ended', 'stopped']);
  await expect(row(page, ship)).toHaveCount(0);
  expectCleanTraffic(watch);
});

twoStations("the Stations view updates another station's Admiral, which restarts with its ship still running, then removes the station and its ship", async ({ page, admiral, stations }) => {
  const { b } = stations;
  const keg = b.fakeKeg('0.9.1', '99.0.0');
  await withReleases(async (releases) => {
    await stations.restartB(keg.binary, { ...keg.env, ADMIRAL_UPDATE_TEST_URL: releases, ADMIRAL_UPDATE_FIRST_CHECK: '200ms' });
    const ship = await launchShip(b, { fleet: 'zulu', harness: 'claude', order: 'ord-billing' });
    setState(b, ship, 'working');
    await updateChecked(b);
    expect(tmuxHas(b, ship.session)).toBe(true);
    await page.goto(`${admiral.url}app/preferences/admiral/stations`);
    const station = page.getByRole('listitem', { name: STATION_B, exact: true });
    await station.getByRole('button', { name: 'Update', exact: true }).tap();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText('99.0.0');
    await dialog.getByRole('button', { name: /^Update/ }).tap();

    // The fake brew waits on its gate, so the row shows the running upgrade for as long as the test wants.
    await expect(station).toContainText(`Updating ${STATION_B} with Homebrew…`);
    expect(await runningVersion(b)).toBe('0.9.1');
    await keg.release();

    await expect(station).toContainText('Updated to 99.0.0');
    expect(await runningVersion(b)).toBe('99.0.0');
    expect(tmuxHas(b, ship.session)).toBe(true);

    const nav = page.getByRole('navigation', { name: 'Main' });
    const switcher = page.locator('button.switcher-trigger');
    const fleets = page.getByRole('menu', { name: 'Switch fleet' }).getByRole('menuitemradio');
    const far = fleets.filter({ hasText: STATION_B });
    const near = fleets.filter({ hasText: WORK, hasNotText: STATION_B });
    await nav.getByRole('link', { name: 'Ships' }).tap();
    await switcher.tap();
    await far.tap();
    await expect(row(page, ship)).toBeVisible();
    const farShips = page.url();
    await switcher.tap();
    await near.tap();
    await nav.getByRole('link', { name: 'Preferences' }).tap();
    await page.getByRole('main').getByRole('link', { name: 'Stations' }).tap();
    await station.getByRole('button', { name: 'Remove', exact: true }).tap();
    await expect(dialog).toContainText('1 ship stops showing here');
    await dialog.getByRole('button').filter({ hasNotText: 'Cancel' }).tap();
    await expect(station).toHaveCount(0);
    await nav.getByRole('link', { name: 'Ships' }).tap();
    await switcher.tap();
    await expect(near).toBeVisible();
    await expect(far).toHaveCount(0);
    await page.goto(farShips);
    // The other station's fleet is gone, so its address falls back to this station's.
    await expect(page).toHaveURL(/\/app\/ships\?fleet=zulu$/);
    await expect(row(page, ship)).toHaveCount(0);
  });
});

// The user line the fake harness appends to the transcript after its reply delay: the record the sent bubble waits for.
function recordedInTranscript(a: Admiral, ship: { session: string }, text: string): boolean {
  // The fake writes argv only once its pane has started, after the launch call returned.
  const argv = join(a.home, 'rec', ship.session, 'argv');
  if (!existsSync(argv)) return false;
  const args = readFileSync(argv, 'utf8').split('\0');
  const id = args[args.indexOf('--session-id') + 1];
  const file = join(a.home, 'identity', 'zulu-claude', 'projects', 'zz', `${id}.jsonl`);
  return existsSync(file) && readFileSync(file, 'utf8').includes(text);
}

function box(b: { width: number; height: number } | null) {
  if (!b) throw new Error('the element has no box');
  return b;
}

test('a Copilot ship shows its conversation in the Conversation tab, shows a line it records live, answers its question card in place, and answers a review form raised while it was away from the card', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, copilotEnv: { FAKE_UI_SERVER: 'protocol' } });
  await admiral.start({ env: withFakeGh(admiral) });
  const hook = (event: string, extra: object) => `copilothook ${event} ${JSON.stringify({ sessionId: 'x', cwd: '.', hook_event_name: event, ...extra })}`;
  const notification = hook('notification', { notification_type: 'elicitation_dialog', title: 'Input needed', message: 'Information requested' });
  const hooks = [hook('preToolUse', { toolName: 'ask_user', toolCallId: 'fake-ask-call', toolArgs: {} }), notification].join('\n');
  const review = {
    toolCallId: 'fake-form-call',
    message: 'Post this review?',
    requestedSchema: {
      type: 'object',
      properties: {
        action: { type: 'string', title: 'Action', oneOf: [{ const: 'comment', title: 'Comment' }, { const: 'request_changes', title: 'Request changes' }, { const: 'approve', title: 'Approve' }], default: 'comment' },
        edits: { type: 'string', title: 'Edits' },
      },
      required: ['action'],
    },
  };
  const formHooks = [hook('preToolUse', { toolName: 'ask_user', toolCallId: 'fake-form-call', toolArgs: {} }), notification].join('\n');
  const pilot = await launchShip(admiral, { fleet: 'zulu', harness: 'copilot', cue: `copilotbox\nevents Copilot reads events.jsonl\nwait more\nevents Appended while the view was open\nask Which color?|Red|Green|Blue\n${hooks}\nwait green\nform ${JSON.stringify(review)}\n${formHooks}\nwait answered\ncompleted fake-ask-call fake-form-call\n${hook('postToolUse', { toolName: 'ask_user', toolCallId: 'fake-form-call', toolArgs: {} })}\nwait echo\nprompted Please rebase onto main\n` });
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, pilot).tap();
  await expect(viewTab(page, 'Conversation')).toHaveAttribute('aria-selected', 'true');
  await expect(viewPanel(page)).toContainText('Question 1');
  await expect(viewPanel(page)).toContainText('Copilot reads events.jsonl');
  await expect(viewPanel(page)).not.toContainText('No conversation for this harness');

  writeFileSync(join(admiral.home, 'rec', pilot.session, 'more'), '');
  await expect(viewPanel(page)).toContainText('Appended while the view was open');

  const choice = (name: string) => viewPanel(page).getByRole('button', { name, exact: true });
  await expect(choice('Blue')).toBeVisible();
  await choice('Green').tap();
  await expect.poll(() => received(admiral, pilot)).toBe('\x1b[B\r');
  await expect(choice('Green')).toHaveCount(0);

  // A review form the ship raises while the page is away from it: no push can reach Admiral, so the card on return can only come from the server's snapshot.
  await page.goto('about:blank');
  await expect.poll(() => shipUIServerCalls(admiral, pilot)).toContain('disconnect');
  writeFileSync(join(admiral.home, 'rec', pilot.session, 'green'), '');
  await expect.poll(() => shipFormPending(admiral, pilot)).toBe(true);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, pilot).tap();
  const card = viewPanel(page).locator('.q-card');
  const action = card.getByRole('radiogroup', { name: 'Action' });
  await expect(action).toBeVisible();
  await expect(card.getByRole('button', { name: 'Send', exact: true })).toBeDisabled();
  await action.getByRole('radio', { name: 'Approve' }).tap();
  await card.getByLabel('Edits').fill('Tighten the intro');
  const answered = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/answer'));
  await card.getByRole('button', { name: 'Send', exact: true }).tap();
  expect((await answered).ok()).toBe(true);
  await expect(action).toHaveCount(0);
  const accepted = [{ requestId: 'fake-form-req', result: { action: 'accept', content: { action: 'approve', edits: 'Tighten the intro' } } }];
  expect(shipUIServerAnswers(admiral, pilot)).toEqual(accepted);
  expect(received(admiral, pilot)).toBe('\x1b[B\r');

  // Copilot moves on from the question; Admiral holds a message while the ship is still on one.
  writeFileSync(join(admiral.home, 'rec', pilot.session, 'answered'), '');
  await expect.poll(() => paneOption(admiral, pilot, 'state')).toBe('working');

  // The sent bubble stands until the conversation shows the echo, then the message shows once.
  await messageBox(page).fill('Please rebase onto main');
  await sendButton(page).tap();
  await expect(sentBubble(page, 'Please rebase onto main')).toBeVisible();
  await expect.poll(() => received(admiral, pilot)).toContain('Please rebase onto main');
  writeFileSync(join(admiral.home, 'rec', pilot.session, 'echo'), '');
  await expect(sentBubble(page, 'Please rebase onto main')).toHaveCount(0);
  await expect(viewPanel(page).getByText('Please rebase onto main')).toHaveCount(1);
  expect(shipUIServerAnswers(admiral, pilot)).toEqual(accepted);
  expect(received(admiral, pilot)).toBe('\x1b[B\rPlease rebase onto main\r');
});

test('Hand to Commodore asks a Claude ship for an issue and relaunches it as Commodore under the same name, and says why a second hand, or a Codex ship with no conversation yet, cannot', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const commodoreSkill = join(admiral.home, 'identity', 'zulu-claude', 'skills', 'commodore');
  mkdirSync(commodoreSkill, { recursive: true });
  writeFileSync(join(commodoreSkill, 'SKILL.md'), '---\nname: commodore\ndescription: a fake skill\n---\n');
  const design = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  const restoreRedirect = dropFetchRedirect(join(admiral.home, 'proj'));
  setState(admiral, design, 'working');
  await say(admiral, design, 'The design is settled');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, design).tap();
  await page.getByRole('button', { name: 'Hand to Commodore', exact: true }).tap();
  const handSheet = page.getByRole('dialog', { name: 'Hand to Commodore' });
  await expect(handSheet.getByRole('radio', { name: /GitHub issue/ })).toBeChecked();
  await handSheet.getByRole('radio', { name: 'Other' }).tap();
  await expect(handSheet.getByRole('button', { name: 'Hand to Commodore' })).toBeDisabled();
  await handSheet.getByRole('radio', { name: /GitHub issue/ }).tap();
  await handSheet.getByRole('button', { name: 'Hand to Commodore' }).tap();
  await expect(page.getByRole('button', { name: 'Handing to Commodore' })).toHaveAttribute('aria-busy', 'true');
  setReason(admiral, design, 'stop');
  setState(admiral, design, 'needs_you');
  let ref = '';
  await expect.poll(() => (ref = new RegExp(`\\S*/ships/${design.session}/ref`).exec(received(admiral, design))?.[0] ?? '')).not.toBe('');
  writeFileSync(ref, 'https://github.com/acme/api/issues/7\n');
  await expect.poll(() => shipOption(admiral, design, 'handing')).toBe('sent');
  setReason(admiral, design, 'stop');
  setState(admiral, design, 'needs_you');
  await expect.poll(() => outcomeEvents(admiral, design, ['stopped', 'handed'])).toEqual(['stopped', 'handed']);
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, design).tap();
  await expect(page.locator('.ship-view-head').getByText(design.name)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Return to port', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: /Hand(ing)? to Commodore/ })).toHaveCount(0);

  // A second hand started from elsewhere while the sheet is open is the route's 409, shown in the sheet, which stays open.
  restoreRedirect();
  const raced = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  setState(admiral, raced, 'working');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, raced).tap();
  await page.getByRole('button', { name: 'Hand to Commodore', exact: true }).tap();
  expect((await page.request.post(admiral.url + `api/ships/${raced.session}/commodore`, { data: { kind: 'issue' } })).status()).toBe(202);
  await handSheet.getByRole('button', { name: 'Hand to Commodore' }).tap();
  await expect(handSheet.getByRole('alert')).toContainText('already being handed');
  await expect(handSheet).toBeVisible();

  installSkill(admiral, 'zulu', 'codex', 'commodore', 'a fake skill');
  const other = await launchShip(admiral, { fleet: 'zulu', harness: 'codex', cues: ['bracketedpaste'] });
  setState(admiral, other, 'working');
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, other).tap();
  await expect(page.getByRole('button', { name: 'Hand to Commodore', exact: true })).toBeEnabled();
  await page.getByRole('button', { name: 'Hand to Commodore', exact: true }).tap();
  await handSheet.getByRole('button', { name: 'Hand to Commodore' }).tap();
  await expect(handSheet.getByRole('alert')).toContainText('no conversation to resume yet');
  await expect(handSheet).toBeVisible();
});

const cachedPaths = (page: Page) =>
  page.evaluate(async () => {
    const paths: string[] = [];
    for (const name of await caches.keys()) {
      for (const r of await (await caches.open(name)).keys()) paths.push(new URL(r.url).pathname);
    }
    return paths;
  });
const controlled = (page: Page) => page.evaluate(() => navigator.serviceWorker.controller !== null);

test.describe('installed app', () => {
  test.use({ serviceWorkers: 'allow' });

  test('the shell is installable and a worker controls /app/, and with the server down the cached shell says it cannot reach the Mac and Retry returns once it answers', { tag: '@critical' }, async ({ page, admiral }) => {
    await admiral.start();
    await page.goto(admiral.url + 'app/');
    await expect(surface(page, 'Inbox')).toBeVisible();

    const res = await page.request.get(admiral.url + (await page.locator('link[rel="manifest"]').getAttribute('href'))!.replace(/^\//, ''));
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toContain('json');
    const manifest = await res.json();
    expect(manifest).toMatchObject({ name: 'Admiral', display: 'standalone', scope: '/', start_url: '/app/' });
    const sized = (size: string, purpose?: string) =>
      manifest.icons.find((i: { sizes: string; purpose?: string }) => i.sizes === size && (i.purpose ?? 'any').split(' ').includes(purpose ?? 'any'));
    for (const icon of [sized('192x192'), sized('512x512'), sized('512x512', 'maskable')]) {
      expect(icon).toBeTruthy();
      const png = await page.request.get(admiral.url + icon.src.replace(/^\//, ''));
      expect(png.status()).toBe(200);
      expect(png.headers()['content-type']).toBe('image/png');
    }

    const touch = await page.request.get(admiral.url + (await page.locator('link[rel="apple-touch-icon"]').getAttribute('href'))!.replace(/^\//, ''));
    expect(touch.headers()['content-type']).toBe('image/png');
    await expect(page.locator('meta[name="theme-color"][media="(prefers-color-scheme: light)"]')).toHaveAttribute('content', /^#F4F5F7$/i);
    await expect(page.locator('meta[name="theme-color"][media="(prefers-color-scheme: dark)"]')).toHaveAttribute('content', /^#0B1118$/i);

    // The worker caches the shell when it installs, and never an API or socket response.
    const scope = await page.evaluate(async () => (await navigator.serviceWorker.ready).scope);
    expect(new URL(scope).pathname).toBe('/app/');
    await expect.poll(() => cachedPaths(page)).toContain('/app/');
    const paths = await cachedPaths(page);
    expect(paths.some((p) => p.startsWith('/assets/'))).toBe(true);
    expect(paths.filter((p) => p.startsWith('/api/') || p.startsWith('/ws/'))).toEqual([]);
    expect(paths).not.toContain('/');
    await page.reload();
    await expect.poll(() => controlled(page)).toBe(true);

    const noun = await machineNoun(admiral);
    const unreachable = new RegExp(`Can't reach your ${noun}`);
    await admiral.stopServer();
    await page.reload();
    await expect(page.getByRole('heading', { name: unreachable })).toBeVisible();
    for (const check of ['Tailscale on here?', new RegExp(`${noun[0].toUpperCase()}${noun.slice(1)} awake\\?`), 'Admiral running?']) await expect(page.getByText(check)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible();
    // The shell stays mounted under the screen, so a blip keeps what the person typed.
    await expect(surface(page, 'Inbox')).toBeAttached();

    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.getByRole('heading', { name: unreachable })).toBeVisible();

    await admiral.resumeServer();
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(surface(page, 'Inbox')).toBeVisible();
    await expect(page.getByRole('heading', { name: unreachable })).toBeHidden();
  });

  test('turning notifications on makes this Mac a push device: a watched stop only toasts, an unwatched one pushes a message that decrypts to the ship, and turning it off drops it', async ({ page, context, admiral }) => {
    seedFleets(admiral, { live: true });
    const fake = await startFakePush(admiral.home);
    try {
      const sub = newSubscriber();
      await admiral.start({ env: { ...withFakeGh(admiral), ADMIRAL_PUSH_TEST_ROOTS: fake.rootsFile } });
      await context.addInitScript(pushStub, { endpoint: `${fake.url}/sub/mac`, p256dh: sub.p256dh, auth: sub.authB64 });
      const devices = async () => ((await (await fetch(`${admiral.url}api/v1/devices`)).json()) as { devices: { name: string; thisMac?: boolean; notifications: boolean }[] }).devices;
      const noun = await machineNoun(admiral);
      const macRow = () => page.getByRole('list', { name: 'Devices' }).getByRole('listitem').filter({ hasText: new RegExp(`This ${noun}`) });

      const socketClosed = new Promise<void>((done) => page.on('websocket', (ws) => ws.on('close', () => done())));

      // On: the tap asks permission, subscribes with the Mac's key, and the Mac's own browser becomes the This Mac device.
      await page.goto(admiral.url + 'app/preferences/admiral/notifications');
      const toggle = page.getByRole('switch', { name: 'Notifications on this device' });
      await expect(toggle).not.toBeChecked();
      await toggle.tap();
      await expect(toggle).toBeChecked();
      await expect(macRow()).toContainText('push on');
      const seen = await page.evaluate(stubSeen);
      expect(seen.asked).toBe(true);
      expect(seen.key).toBe(((await (await fetch(`${admiral.url}api/v1/push/key`)).json()) as { key: string }).key);
      expect((await devices()).find((d) => d.thisMac)?.notifications).toBe(true);

      // Watched: the window shows the toast and the Mac sends no push.
      await nav(page, 'Inbox').tap();
      await expect(page.getByRole('main')).toContainText('Whatever needs you, from every fleet, will land here.');
      await nav(page, 'Ships').tap();
      await nav(page, 'Inbox').tap();
      const rec = (ship: { session: string }, file: string) => join(admiral.home, 'rec', ship.session, file);
      const permission = 'event PermissionRequest {"hook_event_name":"PermissionRequest","tool_name":"Bash"}';
      const first = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cue: `wait go\n${permission}\n` });
      await expect.poll(() => existsSync(rec(first, 'recorded'))).toBe(true);
      writeFileSync(rec(first, 'go'), '');
      await expect(page.getByRole('status').getByRole('button', { name: new RegExp(first.name) })).toBeVisible();

      // Unwatched: the page goes away, and the next stop pushes once, encrypted to the subscription, naming the ship.
      // Pushes go out one at a time in the order decided, so a push for the first, watched stop would arrive ahead of this one.
      await page.goto('about:blank');
      await socketClosed;
      const second = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cue: `wait go\n${permission}\n` });
      await expect.poll(() => existsSync(rec(second, 'recorded'))).toBe(true);
      writeFileSync(rec(second, 'go'), '');
      await expect.poll(() => fake.requests.length).toBe(1);
      const push = fake.requests[0];
      expect(push.method).toBe('POST');
      expect(push.path).toBe('/sub/mac');
      expect(push.headers['content-encoding']).toBe('aes128gcm');
      expect(JSON.parse(decryptPush(sub, push.body))).toMatchObject({ name: second.name, session: second.session });

      // Off: the subscription is dropped on the Mac and the row says so.
      await page.goto(admiral.url + 'app/preferences/admiral/notifications');
      await expect(toggle).toBeChecked();
      await toggle.tap();
      await expect(toggle).not.toBeChecked();
      await expect(macRow()).toContainText('push off');
      expect((await page.evaluate(stubSeen)).subscribed).toBe(false);
      expect((await devices()).find((d) => d.thisMac)?.notifications).toBe(false);
    } finally {
      await fake.close();
    }
  });
});

// The fleets: harbor (Harborlight) and lagoon (Lagoonside) have their own AdmiralBot; alpha (Homeport) has no Claude Code dock.
// An idle chat gets a flush turn before New chat, and the fake Claude Code never ends one, so a journey that taps New chat bounds it.
async function startChats(page: Page, admiral: Admiral, env: Record<string, string> = {}) {
  seedFleets(admiral, { live: true, chat: true });
  await admiral.start({ env: { ...withFakeGh(admiral), ADMIRAL_CHAT_WATCH_EVERY: '50ms', ...env } });
  return { watch: watchPage(page, admiral.url), main: page.getByRole('main') };
}

// Opens a fleet's chat once it has started: Admiral reads the seeded history only after the fake Claude Code's SessionStart,
// and before that it refuses a message, and a launch made as AdmiralBot takes the chat's cue.
async function openStartedChat(page: Page, admiral: Admiral) {
  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  await expect(page.getByRole('main')).toContainText(STARTED);
}
const STARTED = 'Is the harbor open';

// A ship waiting on the engineer, whose question the Inbox rail beside the chat holds.
async function launchAsking(admiral: Admiral) {
  const login = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', order: 'ord-login' });
  seedInboxItem(admiral, login.session, {
    id: 'q-port',
    kind: 'question',
    title: 'Which port should the login use?',
    question: { questions: [{ id: 'p', text: 'Which port should the login use?', options: [{ label: '80' }, { label: '8080' }] }] },
  });
  return login;
}

test("the Chat surface shows the fleet's AdmiralBot history beside the Inbox rail, sends to it, and answers its question in place", { tag: '@critical' }, async ({ page, admiral }) => {
  chatSays(admiral, 'harbor', [line.user('Where are the ships'), line.assistant('Two are **afloat**.'), line.assistant(HOSTILE), line.assistant(`AdmiralBot status\n\n${TABLE}`)]);
  chatSays(admiral, 'lagoon', [line.user('Is the lagoon calm'), line.assistant('Glass flat.')]);
  const { watch, main } = await startChats(page, admiral);
  const login = await launchAsking(admiral);

  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  await expect(page.getByRole('heading', { name: 'AdmiralBot · Harborlight fleet' })).toBeVisible();
  // Opening the chat starts it; the history arrives from its transcript, oldest first, AdmiralBot's text as markdown and never as HTML.
  await expect(main).toContainText('Where are the ships');
  await expect(main.locator('strong', { hasText: 'afloat' })).toBeVisible();
  await expect(main).toContainText(HOSTILE);
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  await expect(main.locator('table th')).toHaveText(['Ship', 'Status']);
  expect(await pageFits(page)).toBe(true);
  await expect(main).not.toContainText('Is the lagoon calm');
  // A running chat has Open terminal beside New chat, and no not-started note.
  await expect(main.getByRole('button', { name: 'Open terminal', exact: true })).toHaveCount(1);
  await expect(main).not.toContainText('Open the terminal to finish starting the chat');

  // The Inbox rail sits beside the conversation with the ships' items from every fleet.
  await expect(main.getByRole('heading', { name: /^Inbox · All fleets/ })).toBeVisible();
  await expect(main.getByRole('listitem').filter({ hasText: login.name })).toContainText('Which port should the login use?');

  // The composer sends to this fleet's chat only.
  const box = main.getByRole('textbox', { name: 'Message AdmiralBot' });
  await expect(box).toHaveAttribute('placeholder', 'Ask AdmiralBot');
  await box.fill('How many are underway?');
  await main.getByRole('button', { name: 'Send', exact: true }).tap();
  await expect.poll(() => chatReceived(admiral, 'harbor')).toContain('How many are underway?');
  expect(chatReceived(admiral, 'lagoon')).not.toContain('How many are underway?');
  // Claude Code records the sent line in its transcript, and it joins the thread live.
  chatSays(admiral, 'harbor', [line.user('How many are underway?')]);
  await expect(main).toContainText('How many are underway?');

  // A question AdmiralBot asked is a card in the conversation, answered in place.
  chatAsks(admiral, 'harbor', 'q1', 'Which panel?', ['Freeform', 'Work queue']);
  await expect(main).toContainText('Which panel?');
  await main.getByText('Freeform', { exact: true }).tap();
  await main.getByRole('button', { name: 'Send answers' }).tap();
  await expect(main).toContainText('You answered: Freeform');
  await expect.poll(() => chatAnswerFile(admiral, 'harbor', 'q1')?.answers['1']?.choice).toBe('Freeform');

  expectCleanTraffic(watch);
});

test("a New chat keeps the history on the Chat surface and the open question, still answerable, and each fleet's chat shows only its own", { tag: '@critical' }, async ({ page, admiral }) => {
  chatSays(admiral, 'harbor', [line.user('Where are the ships')]);
  chatSays(admiral, 'lagoon', [line.user('Is the lagoon calm'), line.assistant('Glass flat.')]);
  const { watch, main } = await startChats(page, admiral, { ADMIRAL_CHAT_FLUSH_WAIT: '500ms' });
  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  await expect(main).toContainText('Where are the ships');

  // A question still open when the chat starts anew stays, with its controls.
  chatAsks(admiral, 'harbor', 'q2', 'Which branch?', ['main', 'next']);
  await expect(main).toContainText('Which branch?');

  // New chat adds a marker; the earlier messages stay above it, and what comes after lands below.
  await main.getByRole('button', { name: 'New chat', exact: true }).tap();
  await expect(main.getByText(/^New chat · /)).toHaveCount(1);
  await expect(main).toContainText('Where are the ships');
  await expect(main).toContainText('Which branch?');
  await expect(main.getByRole('button', { name: 'Send answers' })).toHaveCount(1);
  chatCleared(admiral, 'harbor');
  chatSays(admiral, 'harbor', [line.user('After the reset')], true);
  await expect(main).toContainText('After the reset');
  const order = await main.innerText();
  expect(order.indexOf('Where are the ships')).toBeLessThan(order.search(/New chat · /));
  expect(order.search(/New chat · /)).toBeLessThan(order.indexOf('After the reset'));
  await page.reload();
  await expect(main.getByText(/^New chat · /)).toHaveCount(1);
  await expect(main).toContainText('Where are the ships');

  // Another fleet's chat shows its own messages and none of Harborlight's.
  await switcher(page, 'Harborlight').click();
  await page.getByRole('menu').getByRole('menuitemradio', { name: 'Lagoonside' }).click();
  await expect(page.getByRole('heading', { name: 'AdmiralBot · Lagoonside fleet' })).toBeVisible();
  await expect(main).toContainText('Is the lagoon calm');
  await expect(main).toContainText('Glass flat.');
  await expect(main).not.toContainText('Where are the ships');
  await expect(main).not.toContainText('After the reset');
  await expect(main.getByText(/^New chat · /)).toHaveCount(0);

  // A fleet with no Claude Code dock has its chat off: the reason and a link to its settings, no composer.
  await switcher(page, 'Lagoonside').click();
  await page.getByRole('menu').getByRole('menuitemradio', { name: HOME }).click();
  await expect(main).toContainText(/no Claude Code dock/i);
  await expect(main.getByRole('textbox', { name: 'Message AdmiralBot' })).toHaveCount(0);
  // Leaving before the page's loads land makes WebKit log each one as an error.
  const loads = ['instructions', 'notes', 'commitments'].map((part) => page.waitForResponse((r) => new URL(r.url()).pathname === `/api/v1/chat/alpha/${part}`));
  await main.getByRole('link', { name: 'AdmiralBot settings' }).tap();
  await expect(page).toHaveURL(/\/app\/preferences\/alpha\/admiralbot/);
  await Promise.all(loads);
  expectCleanTraffic(watch);
});

test("a ship's question reaches the Chat surface as a rail row that opens in Peek and as a need card answered in place, and a reply in words under an open card reaches AdmiralBot", { tag: '@critical' }, async ({ page, admiral }) => {
  chatSays(admiral, 'harbor', [line.user(STARTED)]);
  const { watch, main } = await startChats(page, admiral);
  const login = await launchAsking(admiral);

  // A rail row opens the item in Peek beside the chat, without leaving it.
  await openStartedChat(page, admiral);
  await main.getByRole('listitem').filter({ hasText: login.name }).getByRole('link').tap();
  await expect(page).toHaveURL(new RegExp(`/app/chat/harbor/item/${encodeURIComponent(login.session)}/q-port`));
  await expect(page.getByRole('region', { name: 'Peek' })).toContainText('Which port should the login use?');
  await expect(page.getByRole('heading', { name: 'AdmiralBot · Harborlight fleet' })).toBeVisible();

  // A ship's question is a need card in its own fleet's chat; a tap on a choice and Send answers writes the answer and the card collapses.
  seedInboxItem(admiral, login.session, {
    id: 'q-need',
    kind: 'question',
    title: 'Which database should the login use?',
    question: { questions: [{ id: 'db', text: 'Which database should the login use?', options: [{ label: 'Postgres' }, { label: 'SQLite' }] }] },
  });
  await page.goto(admiral.url + 'app/chat?fleet=zulu');
  const need = main.locator('.chat-card', { hasText: 'Which database should the login use?' });
  await expect(need).toContainText(login.name);
  await need.getByText('SQLite', { exact: true }).tap();
  await need.getByRole('button', { name: 'Send answers' }).tap();
  await expect(need).toContainText('Answered in the chat');
  await expect(need.getByRole('button', { name: 'Send answers' })).toHaveCount(0);
  await expect.poll(() => shipAnswerFile(admiral, login.session, 'q-need')?.answers['db']?.choice).toBe('SQLite');
  // The collapsed card survives a reload, and the other fleet's chat has no card for it.
  await page.reload();
  await expect(main.locator('.chat-card', { hasText: 'Which database should the login use?' })).toContainText('Answered in the chat');
  seedInboxItem(admiral, '_admiral', { id: 'camp-words', kind: 'campaign_draft', title: 'AdmiralBot drafted a campaign', campaign_draft: { fleet: 'harbor', repo: 'acme/widgets', title: 'Speed up the harbor map', body: 'Load the map in under a second.', via: 'admiralbot' } });
  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  const words = main.locator('.chat-card', { hasText: 'AdmiralBot drafted a campaign' });
  await expect(words).toBeVisible();
  await expect(main.locator('.chat-card', { hasText: 'Which database should the login use?' })).toHaveCount(0);

  // A reply in words under an open card reaches AdmiralBot behind a header naming the card, and the thread shows only the engineer's words.
  await words.getByRole('textbox', { name: 'Reply to AdmiralBot' }).fill('Hold this one until the port is chosen');
  await words.getByRole('button', { name: 'Send reply' }).tap();
  await expect.poll(() => chatReceived(admiral, 'harbor')).toContain('Hold this one until the port is chosen');
  expect(chatReceived(admiral, 'harbor')).toContain('[Need card: ');
  expect(chatReceived(admiral, 'harbor')).toContain('camp-words');
  // Claude Code records the pasted turn, header and all; the thread shows only the engineer's words.
  const pasted = chatReceived(admiral, 'harbor').match(/\[Need card: [^\n]*\]\n\nHold this one until the port is chosen/)?.[0];
  expect(pasted).toBeTruthy();
  chatSays(admiral, 'harbor', [line.user(pasted!)]);
  await expect(main.locator('.msg.user', { hasText: 'Hold this one until the port is chosen' })).toBeVisible();
  await expect(main).not.toContainText('[Need card: ');
  expectCleanTraffic(watch);
});

test('a ship AdmiralBot launched shows its launch line in the Chat surface and is a link in its reply', { tag: '@critical' }, async ({ page, admiral }) => {
  chatSays(admiral, 'harbor', [line.user(STARTED)]);
  const { watch, main } = await startChats(page, admiral);

  // A ship AdmiralBot launched is a link in its reply, and tapping it opens the ship's screen in this page.
  await openStartedChat(page, admiral);
  const launchText = 'Read the harbor log and report the three newest errors.';
  const launched = await launchAsAdmiralBot(admiral, 'harbor', launchText, 'to look at the harbor log');
  // The launch line says what was sent and why; its launch text opens by touch.
  await expect(main).toContainText('Sent a quick ship to look at the harbor log');
  await expect(main.getByText(launchText, { exact: true })).toHaveCount(0);
  await main.getByRole('button', { name: /launch text/i }).tap();
  await expect(main.getByText(launchText, { exact: true })).toBeVisible();
  chatSays(admiral, 'harbor', [line.assistant(`I launched **${launched.name}** to look at the harbor log.`)]);
  await expect(main).toContainText(`I launched ${launched.name} to look at the harbor log.`);
  const shipLink = main.locator('.msg.assistant').getByRole('link', { name: launched.name, exact: true });
  await expect(shipLink).toHaveCount(1);
  await expect(shipLink).not.toHaveAttribute('target', /.+/);
  await shipLink.tap();
  await expect(page).toHaveURL(new RegExp(`/app/ships/${encodeURIComponent(launched.session)}`));
  await expect(page.getByRole('heading', { name: launched.name, exact: true })).toBeVisible();
  expect(page.context().pages()).toHaveLength(1);
  expectCleanTraffic(watch);
});

test("a scout AdmiralBot sends for the engineer's request shows its launch line, sails off with findings, and gets AdmiralBot's reply to its report turn threaded under its ship card, the turn behind a closed disclosure", async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, chat: true, mcpChat: 'harbor' });
  seedProvenScout(admiral, 'harbor');
  chatSays(admiral, 'harbor', [line.user(STARTED)]);
  await admiral.start({ env: mooringEnv(admiral, '1ms') });
  const watch = watchPage(page, admiral.url);
  await openStartedChat(page, admiral);
  const main = page.getByRole('main');
  const request = 'Read the harbor log and tell me the newest error';
  const box = main.getByRole('textbox', { name: 'Message AdmiralBot' });
  await box.fill(request);
  await main.getByRole('button', { name: 'Send', exact: true }).tap();
  await expect.poll(() => chatReceived(admiral, 'harbor')).toContain(request);
  chatSays(admiral, 'harbor', [line.user(request)]);
  await expect(main).toContainText(request);
  chatPrompts(admiral, 'harbor');
  // The fake AdmiralBot answers the request with launch_ship over MCP, as its model would.
  chatLaunches(admiral, 'harbor', { harness: 'claude', scout: true, dir: join(admiral.home, 'proj'), text: 'Read the harbor log and report the newest error.', reason: 'to look at the harbor log' });
  await expect.poll(() => chatLaunchReply(admiral, 'harbor'), { message: 'launch_ship answered' }).not.toBe('');
  expect(JSON.parse(chatLaunchReply(admiral, 'harbor')).isError).toBe(false);
  await expect(main).toContainText('Sent a scout to look at the harbor log');
  // The scout keeps findings while it waits, then sails off.
  const rec = join(admiral.home, 'rec');
  await expect.poll(() => readdirSync(rec).filter((d) => d !== chatSession('harbor') && existsSync(join(rec, d, 'recorded'))).length).toBe(1);
  const session = readdirSync(rec).find((d) => d !== chatSession('harbor') && existsSync(join(rec, d, 'recorded')))!;
  const findings = /^ADMIRAL_FINDINGS=(.*)$/m.exec(readFileSync(join(rec, session, 'env'), 'utf8'))?.[1];
  expect(findings, 'the scout env names a findings path').toBeTruthy();
  writeFileSync(findings!, 'The newest error is a tide gauge timeout.');
  writeFileSync(join(rec, session, 'go'), '');
  await expect(main.getByText('Sailed off', { exact: true })).toHaveCount(1);
  await expect.poll(() => /\[Report: [^\]]+\][^\r]*\r/.test(chatReceived(admiral, 'harbor'))).toBe(true);
  const turn = chatReceived(admiral, 'harbor').split('\r').find((x) => x.includes('[Report: ')) ?? '';
  chatSays(admiral, 'harbor', [line.user(turn.trim()), line.assistant('The newest error is a **tide gauge** timeout.')]);
  const thread = main.locator('[data-thread]');
  await expect(thread).toHaveCount(1);
  await expect(thread.getByText('Sailed off', { exact: true })).toBeVisible();
  await expect(thread.locator('.msg.assistant')).toContainText('The newest error is a tide gauge timeout.');
  const sent = thread.getByRole('button', { name: 'Report sent to AdmiralBot' });
  await expect(sent).toHaveAttribute('aria-expanded', 'false');
  await expect(thread.locator('.msg.user')).toHaveCount(0);
  await expect(thread).not.toContainText('Scouts you launched have reported back');
  await sent.tap();
  await expect(thread).toContainText('Scouts you launched have reported back');
  await expect(thread).toContainText('findings: kept');
  expect(await pageFits(page)).toBe(true);

  expect(watch.errors).toEqual([]);
  expect(watch.foreign).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
});

// The chat in the middle of the engineer's turn, with AdmiralBot free to send ships for that prompt.
async function openChatMidTurn(page: Page, admiral: Admiral, prompt: string) {
  seedFleets(admiral, { live: true, chat: true, turnChat: 'harbor' });
  chatSays(admiral, 'harbor', [line.user(prompt)]);
  seedProvenScout(admiral, 'harbor');
  // No moor follows these exits. A longer grace outlasts the sail-off's own event and leaves the card to the 5 s tick.
  await admiral.start({ env: mooringEnv(admiral, '1ms') });
  const watch = watchPage(page, admiral.url);
  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  const main = page.getByRole('main');
  await expect(main).toContainText(prompt);
  chatPrompts(admiral, 'harbor');
  return { watch, main };
}

// A report turn is typed within moments of its cue, and the default backoff can wait a second past it.
const SOON = { intervals: [100] };
const reportTurns = (a: Admiral) => chatReceived(a, 'harbor').split('\r').filter((x) => x.includes('[Report: '));
const launchReadingScout = (a: Admiral, what: string) =>
  launchAsAdmiralBot(a, 'harbor', `Read the ${what} and report the newest error.`, `to read the ${what}`, true, true);

test("scouts launched together report in one turn naming each", async ({ page, admiral }) => {
  const { watch, main } = await openChatMidTurn(page, admiral, 'Look into the harbor log with two scouts');
  const first = await launchReadingScout(admiral, 'harbor log');
  const second = await launchReadingScout(admiral, 'tide table');
  // Each scout gets a card as it ends; neither report turn reaches the chat while the engineer's turn is open.
  await expect(main.getByText(/^(Sailed off|Failed)$/)).toHaveCount(2);
  expect(chatReceived(admiral, 'harbor')).not.toContain('[Report: ');
  chatTurnEnds(admiral, 'harbor');
  await expect.poll(() => reportTurns(admiral).length, SOON).toBe(1);
  expect(reportTurns(admiral)[0]).toContain(`ship: ${first.session}`);
  expect(reportTurns(admiral)[0]).toContain(`ship: ${second.session}`);

  expect(watch.errors).toEqual([]);
  expect(watch.foreign).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
});

test("a quick ship sent beside a scout from the same prompt reports in its own turn", async ({ page, admiral }) => {
  const { watch, main } = await openChatMidTurn(page, admiral, 'Look into the harbor log with a scout and a quick ship');
  const scout = await launchReadingScout(admiral, 'harbor log');
  const quick = await launchAsAdmiralBot(admiral, 'harbor', 'Fix the harbor log typo.', 'to fix the typo', true);
  await expect(main.getByText(/^(Sailed off|Failed)$/)).toHaveCount(2);
  expect(chatReceived(admiral, 'harbor')).not.toContain('[Report: ');
  chatTurnEnds(admiral, 'harbor');
  await expect.poll(() => reportTurns(admiral).length, SOON).toBe(1);
  chatPrompts(admiral, 'harbor');
  chatTurnEnds(admiral, 'harbor', 'report-start');
  chatTurnEnds(admiral, 'harbor', 'report-end');
  await expect.poll(() => reportTurns(admiral).length, SOON).toBe(2);
  const scouted = reportTurns(admiral).filter((x) => x.includes(`ship: ${scout.session}`));
  expect(scouted).toHaveLength(1);
  expect(scouted[0]).not.toContain(`ship: ${quick.session}`);
  const own = reportTurns(admiral).filter((x) => x.includes(`ship: ${quick.session}`));
  expect(own).toHaveLength(1);
  expect(own[0]).not.toContain(`ship: ${scout.session}`);

  expect(watch.errors).toEqual([]);
  expect(watch.foreign).toEqual([]);
  expect(watch.unversioned()).toEqual([]);
});

test("AdmiralBot's own waiting question is in the chat's rail, opens in Peek beside the chat, and answering there marks the card answered", async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, chat: true });
  await admiral.start({ env: withFakeGh(admiral) });
  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  const main = page.getByRole('main');
  // Opening the chat starts it: ask once the start is over.
  await expect
    .poll(async () => ((await (await page.request.get(admiral.url + 'api/v1/chat/harbor/session')).json()) as { running?: boolean }).running)
    .toBe(true);
  chatAsks(admiral, 'harbor', 'q1', 'Which panel?', ['Freeform', 'Work queue']);
  const rail = main.getByRole('listitem').filter({ hasText: 'AdmiralBot' }).filter({ hasText: 'Which panel?' });
  await expect(rail).toHaveCount(1);
  await rail.getByRole('link').tap();
  await expect(page).toHaveURL(new RegExp(`/app/chat/harbor/item/${encodeURIComponent('_chat-harbor')}/q1`));
  const peek = page.getByRole('region', { name: 'Peek' });
  await peek.getByRole('radio', { name: 'Work queue' }).tap();
  await peek.getByRole('button', { name: 'Send answers' }).tap();
  await expect.poll(() => chatAnswerFile(admiral, 'harbor', 'q1')?.answers['1']?.choice).toBe('Work queue');
  await expect(peek).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'AdmiralBot · Harborlight fleet' })).toBeVisible();
  await expect(main).toContainText('You answered: Work queue');
  await expect(rail).toHaveCount(0);
});

const NOT_STARTED = 'Open the terminal to finish starting the chat';

test("a chat held before its first SessionStart shows the not-started note with Open terminal, answers the dialog in the terminal view that survives a reload, and sends once it starts", async ({ page, admiral }) => {
  seedFleets(admiral, { chat: true, holdChat: 'lagoon' });
  chatSays(admiral, 'harbor', [line.user('Where are the ships'), line.assistant('Two are **afloat**.')]);
  await admiral.start();
  const main = page.getByRole('main');
  const open = main.getByRole('button', { name: 'Open terminal', exact: true }).first();
  const rail = main.getByRole('heading', { name: /^Inbox · All fleets/ });
  // A terminal path for another fleet shows the shown fleet's conversation and says so in the address.
  await page.goto(admiral.url + 'app/chat/harbor/terminal?fleet=lagoon');
  await expect(page).toHaveURL(/\/app\/chat\?fleet=lagoon$/);
  await expect(main).toContainText(NOT_STARTED);
  await expect(main.getByRole('button', { name: 'Send', exact: true })).toBeDisabled();

  // The button beside the note opens it as the header's does.
  const joined = page.waitForEvent('websocket', (ws) => /\/bridge\//.test(ws.url()));
  await main.locator('.msg-note').getByRole('button', { name: 'Open terminal', exact: true }).tap();
  const bridge = await joined;
  expect(new URL(bridge.url()).pathname).toBe(`/ws/v1/bridge/${encodeURIComponent(chatSession('lagoon'))}`);
  await expect(page).toHaveURL(/\/app\/chat\/lagoon\/terminal/);
  await expect(main.locator('.xterm')).toBeVisible();
  await expect(main.getByRole('button', { name: 'Back to chat', exact: true })).toBeVisible();
  await expect(main.getByRole('textbox', { name: 'Message AdmiralBot' })).toHaveCount(0);
  await expect(rail).toBeVisible();

  // What is typed there, and the touch keys, reach the held session: the fake records its stdin.
  const recorded = join(admiral.home, 'rec', chatSession('lagoon'));
  await expect.poll(() => existsSync(join(recorded, 'recording'))).toBe(true);
  // Keys typed before the join answer are dropped; the touch keys enable once it has come.
  await expect(main.getByRole('button', { name: 'Send Enter' })).toBeEnabled();
  await main.locator('.xterm').tap();
  await page.keyboard.type('trust-this-folder');
  await expect.poll(() => chatReceived(admiral, 'lagoon')).toContain('trust-this-folder');
  await main.getByRole('button', { name: 'Send Enter' }).tap();
  await expect.poll(() => chatReceived(admiral, 'lagoon')).toContain('\r');

  // Reload on the terminal path reopens the terminal; Back to chat returns to the conversation.
  await page.reload();
  await expect(main.locator('.xterm')).toBeVisible();
  await main.getByRole('button', { name: 'Back to chat', exact: true }).tap();
  await expect(page).not.toHaveURL(/\/terminal/);
  await expect(main.locator('.xterm')).toHaveCount(0);
  await expect(main).toContainText(NOT_STARTED);

  // Another fleet's chat shows its conversation, not the terminal.
  await open.tap();
  await expect(main.locator('.xterm')).toBeVisible();
  await switcher(page, 'Lagoonside').click();
  await page.getByRole('menu').getByRole('menuitemradio', { name: 'Harborlight' }).click();
  await expect(page.getByRole('heading', { name: 'AdmiralBot · Harborlight fleet' })).toBeVisible();
  await expect(main).toContainText('Where are the ships');
  await expect(main.locator('.xterm')).toHaveCount(0);
  await expect(page).not.toHaveURL(/\/terminal/);

  // The first SessionStart clears the note by itself, and the chat sends.
  await switcher(page, 'Harborlight').click();
  await page.getByRole('menu').getByRole('menuitemradio', { name: 'Lagoonside' }).click();
  await expect(main).toContainText(NOT_STARTED);
  chatStarts(admiral, 'lagoon');
  await expect(main).not.toContainText(NOT_STARTED);
  const box = main.getByRole('textbox', { name: 'Message AdmiralBot' });
  await box.fill('Now that it started');
  await main.getByRole('button', { name: 'Send', exact: true }).tap();
  await expect.poll(() => chatReceived(admiral, 'lagoon')).toContain('Now that it started');
});

test('a chat terminal whose session ends returns to the conversation', async ({ page, admiral }) => {
  seedFleets(admiral, { chat: true });
  await admiral.start();
  const main = page.getByRole('main');
  await page.goto(admiral.url + 'app/chat?fleet=lagoon');
  await main.getByRole('button', { name: 'Open terminal', exact: true }).first().tap();
  await expect(main.locator('.xterm')).toBeVisible();
  chatEnds(admiral, 'lagoon');
  await expect(page).not.toHaveURL(/\/terminal/);
  await expect(main.locator('.xterm')).toHaveCount(0);
  await expect(main.getByRole('textbox', { name: 'Message AdmiralBot' })).toBeVisible();
});

// GitHub's release list: one release, with a file for every platform these journeys run on.
const releaseList = JSON.stringify([
  {
    tag_name: 'v99.0.0',
    html_url: 'https://github.com/jbuffin/admiral/releases/tag/v99.0.0',
    assets: ['darwin-arm64', 'linux-amd64', 'linux-arm64'].map((p) => ({ name: `admiral-99.0.0-${p}.tar.gz` })),
  },
]);

test('the side nav shows an update badge when the update check finds a newer release, and its dialog gives the upgrade commands and the release page', async ({ page, admiral }) => {
  const asked: string[] = [];
  const releases: Server = createServer((req, res) => {
    asked.push(`${req.method} ${req.url}`);
    res.setHeader('Content-Type', 'application/json');
    res.end(releaseList);
  });
  await new Promise<void>((done) => releases.listen(0, '127.0.0.1', done));
  try {
    seedFleets(admiral, { live: true });
    await admiral.start({
      env: {
        ...withFakeGh(admiral),
        ADMIRAL_UPDATE_TEST_URL: `http://127.0.0.1:${(releases.address() as AddressInfo).port}`,
        ADMIRAL_UPDATE_TEST_VERSION: '0.9.1',
        ADMIRAL_UPDATE_FIRST_CHECK: '200ms',
      },
    });
    await updateChecked(admiral);
    await page.goto(admiral.url + 'app/');
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav.getByText('dev', { exact: true })).toBeVisible();
    await nav.getByRole('button', { name: /update available/i }).tap();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText('99.0.0');
    await expect(dialog).toContainText(await restartCommand(admiral));
    await expect(dialog.getByRole('link', { name: /release/i })).toHaveAttribute('href', 'https://github.com/jbuffin/admiral/releases/tag/v99.0.0');
    expect(asked[0]).toMatch(/^GET \/repos\/jbuffin\/admiral\/releases(\?|$)/);
  } finally {
    await new Promise((done) => releases.close(done));
  }
});

test('the update badges sit on their own row above the version, which keeps the theme toggle on its line at every width that shows the side nav', async ({ page, admiral }) => {
  await withReleases(async (releases) => {
    // No dock has Commodore, so its badge shows beside the update badge: the widest the badge row gets.
    seedFleets(admiral, { live: true });
    await admiral.start({ env: { ...withFakeGh(admiral), ADMIRAL_UPDATE_TEST_URL: releases, ADMIRAL_UPDATE_TEST_VERSION: '0.9.1', ADMIRAL_UPDATE_FIRST_CHECK: '200ms' } });
    await updateChecked(admiral);
    await page.goto(admiral.url + 'app/');
    const nav = page.getByRole('navigation', { name: 'Main' });
    const update = nav.getByRole('button', { name: 'Update available', exact: true });
    const commodore = nav.getByRole('button', { name: 'Commodore not installed', exact: true });
    const version = nav.getByText('dev', { exact: true });
    const toggle = nav.getByRole('button', { name: /^Switch to (light|dark) mode$/ });
    await expect(update).toBeVisible();
    await expect(commodore).toBeVisible();

    // The phone shell has no side nav, so the narrowest width here is the one just above it.
    for (const viewport of [{ width: 1440, height: 900 }, { width: 1194, height: 834 }, { width: 641, height: 900 }]) {
      await page.setViewportSize(viewport);
      await expect(version).toBeVisible();
      const [v, t, u, c, n] = await Promise.all([version, toggle, update, commodore, nav].map((l) => l.boundingBox()));
      const middle = (b: typeof v) => b!.y + b!.height / 2;
      // One line: the toggle is centered on the version and to its right, inside the nav.
      expect(Math.abs(middle(t) - middle(v)), `${viewport.width}px`).toBeLessThan(4);
      expect(t!.x, `${viewport.width}px`).toBeGreaterThan(v!.x + v!.width);
      expect(t!.x + t!.width, `${viewport.width}px`).toBeLessThanOrEqual(n!.x + n!.width + 1);
      // Both badges are above that line.
      expect(u!.y + u!.height, `${viewport.width}px`).toBeLessThanOrEqual(v!.y);
      expect(c!.y + c!.height, `${viewport.width}px`).toBeLessThanOrEqual(v!.y);
      // The toggle's hit target, which reaches above its row, leaves the badges' lower edges to the badges.
      for (const b of [u!, c!]) {
        const hit = await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.textContent ?? '', [b.x + b.width / 2, b.y + b.height - 1]);
        expect(hit, `${viewport.width}px`).toMatch(/^(Update available|Commodore not installed)$/);
      }
    }
  });
});

test('the Commodore badge offers the newer release, and Update on the dock clears it', async ({ page, admiral }) => {
  const contents = '/repos/jbuffin/skills/contents/';
  const marketplace: Server = createServer((req, res) => {
    res.setHeader('Content-Type', 'application/json');
    if (req.url === `${contents}.claude-plugin/marketplace.json`) return res.end(JSON.stringify({ plugins: [{ name: 'jasonbuffin', source: './skills' }] }));
    if (req.url === `${contents}skills/.claude-plugin/plugin.json`) return res.end(JSON.stringify({ version: '3.8.1' }));
    res.statusCode = 404;
    return res.end('{}');
  });
  await new Promise<void>((done) => marketplace.listen(0, '127.0.0.1', done));
  try {
    // One dock only: a second fake dock would have no Commodore, which outranks an update on the badge.
    const fake = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'e2e', 'fakeharness', 'claude');
    const userHome = join(admiral.home, 'user-home');
    const identity = join(admiral.home, 'identity', 'zulu-claude');
    mkdirSync(userHome, { recursive: true });
    mkdirSync(join(admiral.home, 'logos'), { recursive: true });
    writeFileSync(join(admiral.home, 'logos', 'claude.svg'), '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>');
    const env = { CLAUDE_CONFIG_DIR: identity, HOME: userHome, FAKE_RECORD_DIR: join(admiral.home, 'rec'), FAKE_CUE: join(admiral.home, 'cue'), FAKE_MARKETPLACE_VERSION: '3.8.1' };
    admiral.writeConfig({ version: 1, fleets: { zulu: { name: WORK, search_roots: [admiral.home], claude: { executable: fake, env } } } });
    // The dock starts with 3.8.0, installed before 3.8.1 was published. Only these variables, so no real config home is in reach.
    for (const args of [['plugin', 'marketplace', 'add', 'jbuffin/skills'], ['plugin', 'install', 'jasonbuffin@jbuffinskills']]) {
      const seeded = spawnSync(fake, args, { env: { ...env, PATH: process.env.PATH, FAKE_RECORD_DIR: join(admiral.home, 'seed-rec'), FAKE_MARKETPLACE_VERSION: '3.8.0' }, encoding: 'utf8' });
      expect(seeded.status, seeded.stderr).toBe(0);
    }
    await admiral.start({ env: { HOME: userHome, ADMIRAL_COMMODORE_TEST_URL: `http://127.0.0.1:${(marketplace.address() as AddressInfo).port}`, ADMIRAL_COMMODORE_FIRST_CHECK: '200ms' } });
    // The badge reads once as the page loads, so the check has to have landed first.
    await expect
      .poll(async () => ((await (await fetch(`${admiral.url}api/commodore/status`)).json()) as { docks: { latest?: string }[] }).docks[0])
      .toMatchObject({ installed: '3.8.0', latest: '3.8.1' });

    await page.goto(admiral.url + 'app/');
    const badge = page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'Commodore update', exact: true });
    await badge.tap();
    const dialog = page.getByRole('dialog', { name: 'Set up Commodore' });
    await expect(dialog.getByText('Update available: 3.8.0 → 3.8.1', { exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Update', exact: true }).tap();
    await expect(dialog.getByText('Up to date', { exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Close', exact: true }).tap();
    await expect(badge).toHaveCount(0);
  } finally {
    await new Promise((done) => marketplace.close(done));
  }
});

// A releases server that always names 99.0.0 as the newest, for the update-button journeys below.
async function withReleases(body: (url: string) => Promise<void>) {
  const releases: Server = createServer((_req, res) => {
    res.setHeader('Content-Type', 'application/json');
    res.end(releaseList);
  });
  await new Promise<void>((done) => releases.listen(0, '127.0.0.1', done));
  try {
    await body(`http://127.0.0.1:${(releases.address() as AddressInfo).port}`);
  } finally {
    await new Promise((done) => releases.close(done));
  }
}

const tmuxHas = (a: Admiral, session: string) => homeSocks(a.home).some((s) => spawnSync('tmux', ['-S', s, 'has-session', '-t', session]).status === 0);
// Until the server's first check lands, the page asks again only every few seconds, so a journey opens it afterward.
const updateChecked = (a: Admiral) => expect.poll(async () => ((await (await fetch(`${a.url}api/v1/update`)).json()) as { checked_at?: string }).checked_at).toBeTruthy();
// The restart step the server offers for the platform it runs on: launchctl on a Mac, systemd on Linux.
const restartCommand = async (a: Admiral) => {
  const { upgrade_commands } = (await (await fetch(`${a.url}api/v1/update`)).json()) as { upgrade_commands: { label: string; command: string }[] };
  const step = upgrade_commands.find((c) => c.label === 'Restart the service');
  if (!step) throw new Error(`the update API offers no restart step: ${JSON.stringify(upgrade_commands)}`);
  return step.command;
};
const runningVersion = async (a: Admiral) => ((await (await fetch(`${a.url}api/v1/update`)).json()) as { current_version: string }).current_version;

test('on a Homebrew install the update dialog upgrades Admiral and restarts it onto the new version while its ships keep running', async ({ page, admiral }) => {
  const keg = admiral.fakeKeg('0.9.1', '99.0.0');
  await withReleases(async (releases) => {
    seedFleets(admiral, { live: true });
    await admiral.start({
      binary: keg.binary,
      env: { ...withFakeGh(admiral), ...keg.env, ADMIRAL_UPDATE_TEST_URL: releases, ADMIRAL_UPDATE_FIRST_CHECK: '200ms' },
    });
    const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', order: 'ord-billing' });
    setState(admiral, ship, 'working');
    await updateChecked(admiral);
    await page.goto(admiral.url + 'app/ships');
    await expect(row(page, ship)).toBeVisible();
    expect(tmuxHas(admiral, ship.session)).toBe(true);
    await page.evaluate(() => ((window as unknown as { beforeRestart: boolean }).beforeRestart = true));

    const nav = page.getByRole('navigation', { name: 'Main' });
    await nav.getByRole('button', { name: /update available/i }).tap();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('button', { name: 'Restart Admiral' })).toHaveCount(0);
    await dialog.getByRole('button', { name: 'Update', exact: true }).tap();

    // The fake brew waits on its gate, so the dialog shows the running upgrade for as long as the test wants.
    await expect(dialog.getByText(/upgrading/i)).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Update', exact: true })).toBeDisabled();
    expect(keg.target()).toContain('/Cellar/admiral/0.9.1/');
    await keg.release();

    await expect(dialog.getByRole('button', { name: 'Restart Admiral' })).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Update', exact: true })).toHaveCount(0);
    expect(keg.target()).toContain('/Cellar/admiral/99.0.0/');
    expect(await runningVersion(admiral)).toBe('0.9.1');

    const reloaded = page.waitForEvent('load');
    await dialog.getByRole('button', { name: 'Restart Admiral' }).tap();
    // The page reloads itself onto the new Admiral: its own marker is gone and the badge no longer offers an update.
    // Asking the page before its load event can meet the navigation, which fails the call.
    await reloaded;
    expect(await page.evaluate(() => (window as unknown as { beforeRestart?: boolean }).beforeRestart)).toBeUndefined();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(row(page, ship)).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: /update available/i })).toHaveCount(0);
    expect(await runningVersion(admiral)).toBe('99.0.0');
    // The ship's tmux session lives on the socket the old Admiral left it on.
    expect(tmuxHas(admiral, ship.session)).toBe(true);
  });
});

test('a failed Homebrew upgrade shows why in the dialog and leaves Update to try again', async ({ page, admiral }) => {
  const keg = admiral.fakeKeg('0.9.1', '99.0.0');
  await withReleases(async (releases) => {
    seedFleets(admiral, { live: true });
    await admiral.start({ binary: keg.binary, env: { ...withFakeGh(admiral), ...keg.env, ADMIRAL_UPDATE_TEST_URL: releases, ADMIRAL_UPDATE_FIRST_CHECK: '200ms' } });
    keg.failWith('Error: Cannot download admiral-99.0.0\nError: disk is full\n');
    await updateChecked(admiral);
    await page.goto(admiral.url + 'app/');
    await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: /update available/i }).tap();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('button', { name: 'Update', exact: true }).tap();
    await keg.release();
    await expect(dialog).toContainText('The upgrade failed');
    await expect(dialog).toContainText('Error: disk is full');
    await expect(dialog.getByRole('button', { name: 'Update', exact: true })).toBeEnabled();
    await expect(dialog.getByRole('button', { name: 'Restart Admiral' })).toHaveCount(0);
    expect(keg.target()).toContain('/Cellar/admiral/0.9.1/');
    expect(await runningVersion(admiral)).toBe('0.9.1');
  });
});

test('off Homebrew the update dialog keeps today\'s notice and Admiral refuses to run an upgrade', async ({ page, admiral }) => {
  await withReleases(async (releases) => {
    seedFleets(admiral, { live: true });
    // Admiral runs from this build, not the keg, so the working fake brew leaves the install method as the only reason to refuse.
    const keg = admiral.fakeKeg();
    await admiral.start({
      env: { ...withFakeGh(admiral), ...keg.env, ADMIRAL_UPDATE_TEST_URL: releases, ADMIRAL_UPDATE_TEST_VERSION: '0.9.1', ADMIRAL_UPDATE_FIRST_CHECK: '200ms' },
    });
    await updateChecked(admiral);
    await page.goto(admiral.url + 'app/');
    await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: /update available/i }).tap();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText('99.0.0');
    await expect(dialog).toContainText('restart it the way you started it');
    await expect(dialog.getByRole('button', { name: 'Update', exact: true })).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Restart Admiral' })).toHaveCount(0);

    // Even a request with the page's own shell token is refused, and says why.
    const token = await page.locator('meta[name="admiral-merge-token"]').getAttribute('content');
    const refused = await fetch(`${admiral.url}api/v1/update/upgrade`, { method: 'POST', headers: { 'X-Admiral-Merge-Token': token ?? '', Origin: new URL(admiral.url).origin } });
    expect(refused.status).toBeGreaterThanOrEqual(400);
    expect(refused.status).toBeLessThan(500);
    expect(await refused.json()).toMatchObject({ kind: 'not_homebrew', error: expect.stringContaining('not a Homebrew install') });
  });
});

/** Kills the test Admiral's own tmux servers while it is down, as a reboot would, and starts it again. */
async function loseShips(a: Admiral) {
  await a.stopServer();
  for (const sock of homeSocks(a.home)) spawnSync('tmux', ['-S', sock, 'kill-server']);
  await a.resumeServer();
}

/** Writes a Claude ship's transcript where its harness keeps it, which is what lets a lost ship resume. */
async function keepConversation(a: Admiral, ship: { session: string }) {
  const rec = join(a.home, 'rec', ship.session);
  await expect.poll(() => existsSync(join(rec, 'recorded'))).toBe(true);
  const argv = readFileSync(join(rec, 'argv'), 'utf8').split('\0');
  const cwd = readFileSync(join(rec, 'cwd'), 'utf8').trim();
  const dir = join(a.home, 'identity', 'zulu-claude', 'projects', cwd.replace(/[^a-zA-Z0-9]/g, '-'));
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, `${argv[argv.indexOf('--session-id') + 1]}.jsonl`), '{}\n');
}

test('ships lost with their tmux server show as Lost with an Inbox entry, Resume all brings one back underway and Dismiss removes the other', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const kept = await launchShip(admiral, { fleet: 'zulu', harness: 'claude' });
  const gone = await launchShip(admiral, { fleet: 'zulu', harness: 'claude' });
  await keepConversation(admiral, kept);
  await expect.poll(() => existsSync(join(admiral.home, 'rec', gone.session, 'recorded'))).toBe(true);
  await loseShips(admiral);
  await expect
    .poll(async () => {
      const ships = (await listShips(admiral)) as { session: string; status: string; recover?: string }[];
      return [kept, gone].map((s) => ships.find((x) => x.session === s.session)).map((s) => `${s?.status} ${s?.recover}`);
    })
    .toEqual(['lost resume', 'lost fresh']);
  const watch = watchPage(page, admiral.url);

  await page.goto(`${admiral.url}app/ships?fleet=zulu`);
  await expect(group(page, 'Lost')).toContainText(kept.name);
  await expect(group(page, 'Lost')).toContainText(gone.name);

  const peek = page.getByRole('region', { name: 'Peek' });
  // Two lost ships count once toward the attention count, which the link's name carries.
  await nav(page, 'Inbox 1').tap();
  await page.getByRole('main').getByRole('link', { name: '2 ships were lost' }).tap();
  await peek.getByRole('button', { name: 'Resume all' }).tap();
  await page.getByRole('main').getByRole('link', { name: '1 ship was lost' }).tap();
  await peek.getByRole('button', { name: 'Dismiss' }).tap();
  await page.getByRole('dialog').getByRole('button', { name: 'Dismiss' }).tap();
  await expect(page.getByRole('main').getByRole('link', { name: /(was|were) lost/ })).toHaveCount(0);

  await nav(page, 'Ships').tap();
  await expect(group(page, 'Underway')).toContainText(kept.name);
  await expect(page.getByRole('main')).not.toContainText(gone.name);
  expectCleanTraffic(watch);
});
