import type { Page } from '@playwright/test';
import { expect, test, type Admiral } from './fixtures';
import { addGitHubSource, mooringEnv, seedFleets, watchPage } from './shell';
import { fixSheetFitsThePhone, mergeFromThePRTab } from './moored';

async function startMooring(page: Page, admiral: Admiral) {
  seedFleets(admiral, { live: true });
  addGitHubSource(admiral);
  await admiral.start({ env: { ...mooringEnv(admiral), ADMIRAL_WAKE_DEBOUNCE: '1h' } });
  return watchPage(page, admiral.url);
}

function expectClean(watch: ReturnType<typeof watchPage>) {
  expect(watch.unversioned()).toEqual([]);
  expect(watch.foreign).toEqual([]);
  expect(watch.errors).toEqual([]);
}

test('on the phone, the PR tab of a ready moored ship shows the PR, Merge and Don\'t follow reviews, merges only after the tap, and the ship sails off', { tag: '@critical' }, async ({ page, admiral }) => {
  const watch = await startMooring(page, admiral);
  await mergeFromThePRTab(page, admiral, { phone: true });
  expectClean(watch);
});

test('on the phone, the Fix PR sheet of a moored ship whose PR conflicts fits the screen', { tag: '@critical' }, async ({ page, admiral }) => {
  const watch = await startMooring(page, admiral);
  await fixSheetFitsThePhone(page, admiral);
  expectClean(watch);
});
