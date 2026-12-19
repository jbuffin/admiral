// Accepting another station's risks from this one, so a ship can launch there.
import { rmSync } from 'node:fs';
import { join } from 'node:path';

import { expect } from './fixtures';
import { STATION_B, test, type Stations } from './stations';

// The Linux lists hold fewer risks than the Mac's, so this pins the Mac's list on a Linux runner.
test.use({ copilotEnvB: {}, riskPlatformB: 'darwin' });

const copilotCounts = async (b: Stations['b']) => {
  const listed = (await (await fetch(`${b.url}api/risk-acceptance?fleet=zulu`)).json()) as { entries?: { fleet: string; harness: string; counts: boolean }[] };
  return listed.entries?.find((e) => e.fleet === 'zulu' && e.harness === 'copilot')?.counts;
};

test("a Copilot ship launched on another station's fleet asks for its risks here, and accepting launches it there", async ({ page, admiral, stations }) => {
  // The fixture accepts every fleet's risks on each config write and start, so this takes station B's back.
  rmSync(join(stations.b.home, 'risk-acceptance.json'), { force: true });
  await expect.poll(() => copilotCounts(stations.b)).toBe(false);

  await page.goto(admiral.url + 'app/ships?fleet=zulu');
  await page.getByRole('main').getByRole('button', { name: 'Launch', exact: true }).tap();
  const form = page.getByRole('dialog', { name: 'Launch', exact: true });
  await form.getByRole('group', { name: 'Station' }).locator('label').filter({ hasText: STATION_B }).tap();
  await expect(form.getByLabel(`Fleet on ${STATION_B}`)).toHaveValue('zulu');
  await form.getByRole('group', { name: 'Dock' }).locator('label').filter({ hasText: 'Copilot' }).tap();
  await form.getByLabel('Checkout').selectOption(join(stations.b.home, 'proj'));
  await form.getByRole('button', { name: 'Launch', exact: true }).tap();

  const sheet = page.getByRole('dialog', { name: /Accept Copilot's risks on (the Mac|Linux)\?/ });
  await sheet.getByRole('button', { name: 'Accept and launch', exact: true }).tap();

  await expect(page).toHaveURL(new RegExp(`/app/stations/${stations.id}/ships/[^/?]+`));
  await expect.poll(() => copilotCounts(stations.b)).toBe(true);
});
