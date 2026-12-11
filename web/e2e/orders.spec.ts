import type { Locator } from '@playwright/test';
import { type Admiral, test } from './fixtures';
import {
  assignedTabJourney,
  chainedGroupsJourney,
  detailPaneJourney,
  forYouJourney,
  makeCampaignJourney,
  pluginTabJourney,
  refreshJourney,
  reviewStackJourney,
  seedOrders,
  shipPillJourney,
  shipsLinkJourney,
  stackGroupJourney,
} from './orders';
import { withFakeGh } from './shell';

// One journey per test: chained into one, they ran close to the test's deadline.
const tap = (l: Locator) => l.tap();

/** Starts Admiral on the seeded Orders, with the git remote and the campaign answers only for the journeys that read them. */
async function start(admiral: Admiral, { remote = false, campaign = false } = {}) {
  seedOrders(admiral, { remote, campaign });
  await admiral.start({ env: withFakeGh(admiral) });
}

test('on the iPad, Orders opens from the sidebar with For you, its view tabs, rows and Refresh now', async ({ page, admiral }) => {
  await start(admiral);
  await forYouJourney(page, admiral, tap, false);
});

test('on the iPad, a row opens its detail pane, and the pane and the arrow open Launch', async ({ page, admiral }) => {
  await start(admiral);
  await detailPaneJourney(page, admiral, tap, false);
});

test('on the iPad, Assigned to me groups sub-issues under their parent, and the filters narrow it', async ({ page, admiral }) => {
  await start(admiral);
  await assignedTabJourney(page, admiral, tap, false);
});

test('on the iPad, a GitHub stack is one collapsed group of its layers', async ({ page, admiral }) => {
  await start(admiral, { remote: true });
  await stackGroupJourney(page, admiral, tap, false);
});

test('on the iPad, Refresh now searches again and shows a refusal', async ({ page, admiral }) => {
  await start(admiral);
  await refreshJourney(page, admiral, tap);
});

test("on the iPad, a plugin's tab lists its own orders", async ({ page, admiral }) => {
  await start(admiral);
  await pluginTabJourney(page, admiral, tap, false);
});

test('on the iPad, a ship on an order shows its pill in place of the arrow', async ({ page, admiral }) => {
  await start(admiral, { remote: true });
  await shipPillJourney(page, admiral, tap, false);
});

test('on the iPad, Ships links to the orders that need you', async ({ page, admiral }) => {
  await start(admiral, { remote: true });
  await shipsLinkJourney(page, admiral, tap);
});

test('on the iPad, a review ship launches on a GitHub stack', async ({ page, admiral }) => {
  await start(admiral, { remote: true });
  await reviewStackJourney(page, admiral, tap, false);
});

test('on the iPad, two selected issues become a campaign', async ({ page, admiral }) => {
  await start(admiral, { campaign: true });
  await makeCampaignJourney(page, admiral, tap);
});

test("on the iPad, chained PRs group under a row, and the viewer's own chain stacks on GitHub", async ({ page, admiral }) => {
  await start(admiral, { remote: true });
  await chainedGroupsJourney(page, admiral, tap);
});
