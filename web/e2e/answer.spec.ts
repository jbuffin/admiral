import { expect, test } from './fixtures';
import type { Page } from '@playwright/test';
import { spawnSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { askBoat, boatAskResolved, boatOf, boatReceived, boatSessionId, boatUIServerCalls, chip, launchCrew, launchShip, line, listShips, appendLines, permissionLog, received, releaseBoat, rowLink, seedCodexBoatTranscript, seedFleets, setBoatState, setReason, setState, shipUIServerCalls, typeInPane, viewPanel, viewTab, withFakeGh } from './shell';

const button = (page: Page, name: string) => viewPanel(page).getByRole('button', { name, exact: true });
const terminalCard = (page: Page) => viewPanel(page).getByText('Answer this in the terminal');
const hook = (event: string, extra: object) => `copilothook ${event} ${JSON.stringify({ cwd: '.', hook_event_name: event, ...extra })}`;

async function open(page: Page, admiral: { url: string }, ship: Parameters<typeof rowLink>[1]) {
  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await rowLink(page, ship).tap();
}

test('a permission card shows the tool and its oldest pending call, and Allow once answers it in place', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  await appendLines(admiral, ship, [line.toolUse('t1', 'Bash', { description: 'Tidy the build folder', command: 'rm -rf oldest-build' }), line.toolUse('t2', 'Bash', { description: 'Publish', command: 'git push newest' })]);
  setReason(admiral, ship, 'permission:Bash');
  setState(admiral, ship, 'needs_you');
  await open(page, admiral, ship);

  await expect(button(page, 'Allow once')).toBeVisible();
  await expect(button(page, 'Deny')).toBeVisible();
  await expect(viewPanel(page).getByText('Bash').first()).toBeVisible();
  await expect(viewPanel(page).locator('.approve-input')).toHaveText('rm -rf oldest-build');
  await expect(viewPanel(page).getByText('Tidy the build folder').last()).toBeVisible();
  await button(page, 'Allow once').tap();

  await expect.poll(() => received(admiral, ship)).toBe('1');
  await expect(button(page, 'Allow once')).toHaveCount(0);
  await expect(terminalCard(page)).toHaveCount(0);

  // A Codex ship has no conversation to read yet; its permission card still answers with Codex's keys.
  const codex = await launchShip(admiral, { fleet: 'zulu', harness: 'codex', cues: ['bracketedpaste'] });
  setReason(admiral, codex, 'permission:apply_patch');
  setState(admiral, codex, 'needs_you');
  await open(page, admiral, codex);
  await expect(button(page, 'Allow once')).toBeVisible();
  await expect(viewPanel(page).getByText('apply_patch').first()).toBeVisible();
  await button(page, 'Allow once').tap();
  await expect.poll(() => received(admiral, codex)).toBe('1');
  await expect(button(page, 'Allow once')).toHaveCount(0);
});

test('the answer card follows the pane: one answer per tap, a refusal clears it, a prompt Admiral cannot answer goes to the terminal', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  // A long conversation with an answered question: the view scrolls, never the page, even with a card under it.
  const chatter = (from: number) => Array.from({ length: 30 }, (_, i) => line.assistant(`Step ${from + i}: still working through the build.`));
  await appendLines(admiral, ship, [
    ...chatter(1),
    line.ask('toolu_s1', [{ question: 'Which color?', options: ['Red', 'Green'] }]),
    line.askResult('toolu_s1', { 'Which color?': 'Green' }),
    ...chatter(31),
  ]);
  setReason(admiral, ship, 'permission:Bash');
  setState(admiral, ship, 'needs_you');
  await open(page, admiral, ship);
  await expect(viewPanel(page).locator('.q-option.chosen')).toHaveText(/Green/);
  await expect(viewPanel(page).getByText('Step 60:')).toBeVisible();
  await expect(button(page, 'Allow once')).toBeVisible();
  const doc = await page.evaluate(() => ({ height: document.scrollingElement!.scrollHeight, view: document.scrollingElement!.clientHeight }));
  expect(doc.height).toBeLessThanOrEqual(doc.view);

  let refuse = false;
  await page.route('**/api/v1/ships/*/answer', (route) =>
    refuse ? route.fulfill({ status: 409, contentType: 'application/json', body: '{"error":"the pane is not on that card"}' }) : route.fulfill({ status: 200, contentType: 'application/json', body: '{"answered":true}' }),
  );
  // Both taps land in one task, before any request is out; the count is read in the page, where a second request would show.
  await page.evaluate(() => {
    const w = window as unknown as { answers: number };
    w.answers = 0;
    const real = window.fetch;
    window.fetch = (...args) => {
      if (String(args[0] instanceof Request ? args[0].url : args[0]).endsWith('/answer')) w.answers++;
      return real(...args);
    };
  });
  await button(page, 'Allow once').evaluate((el: HTMLElement) => {
    el.click();
    el.click();
  });
  await expect(button(page, 'Allow once')).toHaveAttribute('aria-busy', 'true');
  await expect(button(page, 'Deny')).toBeDisabled();
  expect(await page.evaluate(() => (window as unknown as { answers: number }).answers)).toBe(1);

  // The reason moves on without the ship leaving needs you: the permission card is replaced, never kept.
  // A finished turn waits for a message in the box, so it sends nobody to the terminal.
  setReason(admiral, ship, 'stop');
  await expect(button(page, 'Allow once')).toHaveCount(0);
  await expect(terminalCard(page)).toHaveCount(0);

  setReason(admiral, ship, 'permission:Edit');
  await expect(button(page, 'Allow once')).toBeVisible();
  refuse = true;
  await button(page, 'Allow once').tap();
  await expect(button(page, 'Allow once')).toHaveCount(0);
  await expect(button(page, 'Deny')).toHaveCount(0);
  expect(received(admiral, ship)).toBe('');

  // A refused card does not hide the next prompt, even one with the same reason.
  setReason(admiral, ship, 'bell');
  await expect(terminalCard(page)).toBeVisible();
  setReason(admiral, ship, 'permission:Edit');
  await expect(button(page, 'Allow once')).toBeEnabled();
  await expect(button(page, 'Deny')).toBeEnabled();

  // A prompt Admiral cannot answer (a multi-select of nine) shows the terminal card; only Open terminal leaves the Conversation tab.
  await appendLines(admiral, ship, [line.ask('toolu_m1', [{ question: 'Which colors?', options: ['Red', 'Green', 'Blue', 'Cyan', 'Pink', 'Gold', 'Gray', 'Teal', 'Plum'], multiSelect: true }])]);
  setReason(admiral, ship, 'question');
  await expect(terminalCard(page)).toBeVisible();
  await expect(button(page, 'Cyan')).toHaveCount(0);
  await expect(viewTab(page, 'Conversation')).toHaveAttribute('aria-selected', 'true');
  await button(page, 'Open terminal').tap();
  await expect(viewTab(page, 'Terminal')).toHaveAttribute('aria-selected', 'true');
  expect(received(admiral, ship)).toBe('');
});

test('a ship that needs you only for its crew has no card, and the asking boat\'s chip owns it', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  setState(admiral, ship, 'working');
  await launchCrew(admiral, ship, 'mate', 'reviewer', ['bracketedpaste']);
  setReason(admiral, ship, 'permission:Bash', 'mate');
  setBoatState(admiral, ship, 'mate', 'needs_you');
  await open(page, admiral, ship);

  await expect(chip(page, /reviewer/)).toBeVisible();
  await expect(button(page, 'Allow once')).toHaveCount(0);
  await expect(terminalCard(page)).toHaveCount(0);

  await chip(page, /reviewer/).tap();
  await expect(button(page, 'Allow once')).toBeVisible();
  await button(page, 'Allow once').tap();
  await expect.poll(() => boatReceived(admiral, ship, 'mate')).toBe('1');
  await expect(button(page, 'Allow once')).toHaveCount(0);
  expect(received(admiral, ship)).toBe('');
});

test('a Codex crew boat\'s question reaches an answer card for that boat, through its own app-server', async ({ page, admiral }) => {
  // The launch wrapper waits a fixed time for the fake app-server's socket; a cold python3 start must not spend it.
  const python = spawnSync('python3', ['-c', 'import os, socket'], { encoding: 'utf8' });
  expect(python.status, python.stderr).toBe(0);
  seedFleets(admiral, { live: true, codexEnv: { FAKE_APP_SERVER: 'protocol' } });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  setState(admiral, ship, 'working');
  await launchCrew(admiral, ship, 'scout', 'reviewer', ['bracketedpaste'], { harness: 'codex' });

  await seedCodexBoatTranscript(admiral, ship, 'scout');
  askBoat(admiral, ship, 'scout', [{ id: 'harbor', header: 'Harbor', question: 'Which harbor?', isSecret: false, options: [{ label: 'Lisbon', description: '' }, { label: 'Bergen', description: '' }] }]);
  await expect.poll(async () => (await boatOf(admiral, ship, 'scout'))?.status).toBe('needs_you');
  await open(page, admiral, ship);

  await expect(chip(page, /reviewer/)).toBeVisible();
  await expect(button(page, 'Lisbon')).toHaveCount(0);
  await expect(terminalCard(page)).toHaveCount(0);

  await chip(page, /reviewer/).tap();
  await expect(button(page, 'Bergen')).toBeVisible();
  await button(page, 'Lisbon').tap();
  await expect.poll(() => boatReceived(admiral, ship, 'scout')).toBe('1');
  await expect.poll(() => boatAskResolved(admiral, ship, 'scout')).toBe(true);
  await expect(button(page, 'Lisbon')).toHaveCount(0);
  await expect.poll(async () => (await boatOf(admiral, ship, 'scout'))?.status).toBe('underway');
  expect(received(admiral, ship)).toBe('');
});

test('a Copilot crew boat\'s question reaches an answer card for that boat, and it runs behind its own ui-server', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, copilotEnv: { FAKE_UI_SERVER: 'protocol' } });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  setState(admiral, ship, 'working');
  const askUser = { toolName: 'ask_user', toolCallId: 'fake-ask-call', toolArgs: {} };
  await launchCrew(admiral, ship, 'scout', 'reviewer', [
    'record',
    'ask Which harbor?|Lisbon|Bergen',
    hook('preToolUse', askUser),
    hook('notification', { notification_type: 'elicitation_dialog', title: 'Input needed', message: 'Information requested' }),
    'wait done',
    hook('postToolUse', askUser),
  ], { harness: 'copilot' });
  await expect.poll(async () => (await boatOf(admiral, ship, 'scout'))?.status).toBe('needs_you');
  await open(page, admiral, ship);

  await expect(chip(page, /reviewer/)).toBeVisible();
  await expect(button(page, 'Lisbon')).toHaveCount(0);
  await expect(terminalCard(page)).toHaveCount(0);

  await chip(page, /reviewer/).tap();
  await expect(button(page, 'Lisbon')).toBeVisible();
  await button(page, 'Bergen').tap();
  await expect.poll(() => boatReceived(admiral, ship, 'scout')).toBe('\x1b[B\r');
  releaseBoat(admiral, ship, 'scout');
  await expect.poll(async () => (await boatOf(admiral, ship, 'scout'))?.status).toBe('underway');
  await expect(button(page, 'Lisbon')).toHaveCount(0);
  expect(received(admiral, ship)).toBe('');

  // The boat's observer attached to the boat's own server, for the boat's own session.
  const sid = boatSessionId(admiral, ship, 'scout');
  await expect.poll(() => boatUIServerCalls(admiral, ship, 'scout')).toEqual(expect.arrayContaining(['connect', `session.resume ${sid}`]));
});

test('a Copilot permission is denied with a reason through the ship\'s ui-server, and no key reaches the pane', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, copilotEnv: { FAKE_UI_SERVER: 'protocol' } });
  await admiral.start({ env: withFakeGh(admiral) });
  const bash = { toolName: 'bash', toolCallId: 'fake-perm-call', toolArgs: {} };
  const ship = await launchShip(admiral, {
    fleet: 'zulu',
    harness: 'copilot',
    cue: [
      'record',
      'events Harbor work is under way.',
      'wait attached',
      'pending_permission rm -rf build',
      hook('notification', { notification_type: 'permission_prompt', title: 'Permission needed', message: 'Copilot wants to run a command' }),
      'wait answered',
      hook('postToolUse', bash),
      '',
    ].join('\n'),
  });
  await open(page, admiral, ship);
  // Admiral has asked for what was already pending before the prompt exists, so only a pushed event can bring it.
  await expect.poll(() => shipUIServerCalls(admiral, ship)).toContain('session.permissions.pendingRequests');
  writeFileSync(join(admiral.home, 'rec', ship.session, 'attached'), '');

  const reason = viewPanel(page).getByRole('textbox', { name: 'Reason for denying (optional)' });
  await expect(reason).toBeVisible();
  await expect(viewPanel(page).locator('.approve-input')).toHaveText('rm -rf build');
  await expect(viewPanel(page).locator('.card-actions').getByRole('button')).toHaveText(['Allow once', 'Deny']);

  const posted = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/answer'));
  await reason.fill('Keep the build folder; list it instead.');
  await button(page, 'Deny').tap();
  const res = await posted;
  expect(res.status(), await res.text()).toBe(200);
  expect(await res.json()).toMatchObject({ answered: true, sent: 'server' });

  const answers = shipUIServerCalls(admiral, ship).filter((l) => l.startsWith('{')).map((l) => JSON.parse(l));
  expect(answers).toEqual([
    { method: 'session.permissions.handlePendingPermissionRequest', requestId: 'fake-perm-request', result: { kind: 'reject', feedback: 'Keep the build folder; list it instead.' } },
  ]);
  expect(permissionLog(admiral, ship).filter((e) => e.ev === 'card')).toEqual([expect.objectContaining({ answer: 'deny', sent: 'server', id: 'fake-perm-request' })]);
  await expect(button(page, 'Deny')).toHaveCount(0);
  await expect(reason).toHaveCount(0);

  // The pane is released only after the answer's response, so Admiral's own state write can't land over the hook's.
  writeFileSync(join(admiral.home, 'rec', ship.session, 'answered'), '');
  await expect.poll(async () => (await listShips(admiral)).find((s) => s.session === ship.session)?.status).toBe('underway');
  // Keys arrive in order, so the marker alone means Admiral sent none before it.
  typeInPane(admiral, ship, 'end-of-input');
  await expect.poll(() => received(admiral, ship)).toBe('end-of-input');
});
