import { test } from './fixtures';
import { checkWorld } from './frame';
import { worlds } from './frameWorlds';

// Layout is invisible below a browser, so the guard measures the real page.
worlds({ phone: false }).forEach((w, i) => {
  test(`on the iPad, the page stays in the window and its section scrolls on its own: ${w.name}`, async ({ page, admiral }) => {
    await checkWorld(page, admiral, worlds({ phone: false })[i]);
  });
});
