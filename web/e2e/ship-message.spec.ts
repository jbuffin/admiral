import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from './fixtures';
import { LIVE_ENV, seedFleets } from './shell';

const BIN = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'bin', 'admiral');

test("a ship message's name link is a full touch target", async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, chat: true });
  await admiral.start({ env: LIVE_ENV });
  // The launched ship runs this cue, so the message really comes from a ship.
  writeFileSync(join(admiral.home, 'chat-cue-harbor'), `sh env ADMIRAL_PORT=${new URL(admiral.url).port} '${BIN}' message admiralbot 'Which column do we drop?'\n`);
  const res = await page.request.post(admiral.url + 'api/v1/ships', {
    data: { fleet: 'harbor', harness: 'claude', dir: join(admiral.home, 'proj'), skill: { kind: 'none' }, text: 'Send AdmiralBot a message.' },
  });
  expect(res.status(), await res.text()).toBe(201);
  const launched = (await res.json()) as { session: string; name: string; ship?: { session: string; name: string } };
  const ship = launched.ship ?? launched;
  const rec = join(admiral.home, 'rec', ship.session);
  await expect.poll(() => existsSync(join(rec, 'sh-done'))).toBe(true);
  expect(readFileSync(join(rec, 'sh-status'), 'utf8').trim()).toBe('0');

  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  const name = page.locator('.ship-message').getByRole('link', { name: `Open ship ${ship.name}` });
  await name.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  expect((await name.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  // The box alone is not enough: the message text under the head must not take the taps.
  const missed = await name.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return [-21, -14, 0, 14, 21].filter((dy) => !el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2 + dy)));
  });
  expect(missed).toEqual([]);
});
