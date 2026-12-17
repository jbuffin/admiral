/** Answering another station's Copilot ship from the opened one, the way a local ship is answered. */
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';

import { expect, type Admiral } from './fixtures';
import { launchShip, received, rowLink, viewPanel, viewTab } from './shell';
import { test, type Stations } from './stations';

test.use({ copilotEnvB: {} });

const hook = (event: string, extra: object) => `copilothook ${event} ${JSON.stringify({ sessionId: 'x', cwd: '.', hook_event_name: event, ...extra })}`;

// Copilot fires postToolUse once the answered call has run; the fake waits for the test to say the key landed.
const movesOn = (toolName: string) => `wait answered\n${hook('postToolUse', { toolName, toolCallId: 'fake-call', toolArgs: {} })}\n`;

const approval = {
  reason: 'notification:permission_prompt',
  cue: `record\nevents Copilot waits on station B\npermission human_response rm -rf build\n${hook('notification', { notification_type: 'permission_prompt', title: 'Permission needed', message: 'Copilot wants to run a command' })}\n${movesOn('bash')}`,
  button: 'Allow once',
  key: '1',
};

const question = {
  reason: 'question',
  cue: `record\nevents Copilot waits on station B\nask Which color?|Red|Green|Blue\n${hook('preToolUse', { toolName: 'ask_user', toolCallId: 'fake-ask-call', toolArgs: {} })}\n${hook('notification', { notification_type: 'elicitation_dialog', title: 'Input needed', message: 'Information requested' })}\n${movesOn('ask_user')}`,
  button: 'Green',
  key: '\x1b[B\r',
};

const shipOn = async (b: Admiral, session: string) =>
  ((await (await fetch(`${b.url}api/v1/ships`)).json()) as { ships: { session: string; status: string; reason?: string }[] }).ships.find((s) => s.session === session);

/** Launches the ship on station B and returns it once B itself says it is asking. */
async function asking({ b }: Stations, ask: typeof approval) {
  const ship = await launchShip(b, { fleet: 'zulu', harness: 'copilot', cue: ask.cue });
  await expect.poll(() => shipOn(b, ship.session)).toMatchObject({ status: 'needs_you', reason: ask.reason });
  return ship;
}

/** Taps the answer in `where`, then checks the key reached B's pane, B's ship moved on and the card left. */
async function answer(page: Page, where: ReturnType<typeof viewPanel>, { b, id }: Stations, ship: Awaited<ReturnType<typeof asking>>, ask: typeof approval) {
  const button = where.getByRole('button', { name: ask.button, exact: true });
  await test.step('the answer card is on the opened station', () => expect(button).toBeVisible());
  const posted = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/answer'));
  await test.step('tapping answers through the relay', async () => {
    await button.tap();
    const res = await posted;
    expect(new URL(res.url()).pathname).toBe(`/api/v1/stations/${id}/ships/${ship.session}/answer`);
    expect(res.status(), await res.text()).toBe(200);
  });
  await test.step('the key reaches the pane on station B', () => expect.poll(() => received(b, ship)).toBe(ask.key));
  writeFileSync(join(b.home, 'rec', ship.session, 'answered'), '');
  await test.step('the ship moves on and the card leaves', async () => {
    await expect.poll(async () => (await shipOn(b, ship.session))?.status).not.toBe('needs_you');
    await expect(button).toHaveCount(0);
  });
}

for (const [what, ask] of [['approval', approval], ['question', question]] as const) {
  test(`another station's Copilot ${what} is answered on the ship view's card`, async ({ page, admiral, stations }) => {
    const ship = await asking(stations, ask);
    // B's fleet as the fleet switcher opens it: a ship B launched is listed there.
    await page.goto(`${admiral.url}app/ships?fleet=${encodeURIComponent(`${stations.id}:zulu`)}`);
    await rowLink(page, ship).tap();
    await expect(page).toHaveURL(new RegExp(`/app/stations/${stations.id}/ships/${ship.session}`));
    await expect(viewTab(page, 'Conversation')).toHaveAttribute('aria-selected', 'true');
    await answer(page, viewPanel(page), stations, ship, ask);
  });

  test(`another station's Copilot ${what} is answered in Peek from the Inbox`, async ({ page, admiral, stations }) => {
    const ship = await asking(stations, ask);
    await page.goto(admiral.url + 'app/inbox');
    await rowLink(page, ship).tap();
    const peek = page.getByRole('region', { name: 'Peek' });
    await expect(peek).toBeVisible();
    await answer(page, peek, stations, ship, ask);
  });
}
