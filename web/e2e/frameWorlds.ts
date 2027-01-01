import type { Page } from '@playwright/test';
import type { World } from './frame';
import { T, fakeGhTrees, githubReady, issueNode, seedCampaignFleet } from './campaign';
import { crewNote, seedAdHocMember, seedCrew, seedManyBuiltIns, seedManyMissions } from './crew';
import { seedModule } from './modulePage';
import { seedOrders } from './orders';
import { appendLines, chatSays, launchShip, line, rowLink, seedFleets, seedInboxItem, viewPanel, withFakeGh, type LaunchedShip } from './shell';

const main = (page: Page) => page.getByRole('main');
const pad = (i: number) => String(i).padStart(2, '0');
const many = <T>(n: number, make: (i: number) => T) => Array.from({ length: n }, (_, i) => make(i + 1));
const post = async (url: string, body: unknown) => {
  const res = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  if (res.status >= 300) throw new Error(`${url}: ${res.status} ${await res.text()}`);
  return res.json() as Promise<{ id: string }>;
};

/** Every full-page layout of the new shell with content long enough to outgrow a window, grouped by what one Admiral must seed. */
export function worlds(opts: { phone: boolean }): World[] {
  const ships: LaunchedShip[] = [];
  let campaign = '';
  const sailing: World = {
    name: 'ships, inbox, ship view and chat',
    seed: async (a) => {
      seedFleets(a, { live: true, chat: true });
      chatSays(a, 'harbor', many(60, (i) => line.assistant(`Chat line ${i}: the harbor is calm.`)));
      await a.start({ env: withFakeGh(a) });
      for (let i = 0; i < 6; i++) ships.push(await launchShip(a, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] }));
      await appendLines(a, ships[0], many(60, (i) => line.assistant(`Step ${i}: still working through the build.`)));
      for (const i of many(25, (n) => pad(n))) {
        seedInboxItem(a, ships[0].session, { id: `q${i}`, kind: 'question', title: `Question q${i}`, question: { questions: [{ id: 'p', text: `Text of q${i}`, options: [{ label: 'Yes' }, { label: 'No' }] }] } });
      }
    },
    visits: [
      // Names are drawn at random and the list sorts by them, so no launched ship is known to be the bottom row.
      { name: 'Ships', url: () => 'app/ships?fleet=zulu', ready: (p) => rowLink(p, ships[5]), last: (p) => main(p).getByRole('listitem'), shortHeight: 360 },
      { name: 'Inbox', url: () => 'app/inbox?fleet=zulu', ready: (p) => main(p).getByText('Question q25'), last: (p) => main(p).locator('.inbox-row').last(), longAtDefault: true },
      { name: 'Ship view', url: () => `app/ships/${encodeURIComponent(ships[0].session)}?fleet=zulu`, ready: (p) => viewPanel(p).getByText('Step 60:'), longAtDefault: true },
      { name: 'Chat', url: () => 'app/chat?fleet=harbor', ready: (p) => main(p).getByText('Chat line 60:'), longAtDefault: true },
    ],
  };

  const orders: World = {
    name: 'orders',
    seed: async (a) => {
      seedOrders(a);
      await a.start({ env: withFakeGh(a) });
    },
    visits: [{ name: 'Orders', url: () => 'app/orders?fleet=zulu', ready: (p) => main(p).getByText('Review the cache layer'), last: (p) => main(p).locator(':scope > *').last() }],
  };

  const campaigns: World = {
    name: 'campaigns and the side nav',
    seed: async (a) => {
      seedCampaignFleet(a);
      const voyages = many(14, (i) => 100 + i);
      for (const n of voyages) fakeGhTrees(a).campaign(issueNode(n, `Voyage ${n}`, { kids: [issueNode(n + 100, `Chart ${n}`, { labels: ['ready-for-agent'] })] }));
      await a.start({ env: withFakeGh(a) });
      await githubReady(a);
      for (const n of voyages) await post(`${a.url}api/v1/campaigns`, { reference: `acme/widgets#${n}` });
      campaign = (await post(`${a.url}api/v1/campaigns`, { reference: 'acme/widgets#20' })).id;
      await post(`${a.url}api/v1/campaigns`, { reference: 'acme/widgets#30' });
    },
    visits: [
      { name: 'Campaigns', url: () => 'app/campaigns?fleet=zulu', ready: (p) => main(p).getByText(T.annex), shortHeight: 300 },
      { name: 'Campaign page', url: () => `app/campaigns/${campaign}?fleet=zulu`, ready: (p) => main(p).getByText(T.survey), last: (p) => main(p).locator('.camp-group') },
      // Each followed campaign in the nav carries a visually-hidden label; enough of them push the nav past the window.
      ...(opts.phone ? [] : [{ name: 'Side nav', url: () => 'app/ships?fleet=zulu', ready: (p: Page) => p.getByRole('navigation', { name: 'Main' }).getByText(T.annex), last: (p: Page) => p.getByRole('navigation', { name: 'Main' }).locator('.side-foot'), shortHeight: 500 }]),
    ],
  };

  const crew: World = {
    name: 'crew and the inbox peek',
    seed: async (a) => {
      seedCrew(a);
      seedManyBuiltIns(a, 20);
      seedManyMissions(a, 30);
      seedAdHocMember(a, 'deckhand', { id: 'crew-m1', run: 'run-c', notes: [crewNote('n1', 'deckhand')], lines: 60 });
      await a.start();
    },
    visits: [
      { name: 'Crew', url: () => 'app/crew?fleet=zulu', ready: (p) => main(p).getByRole('link', { name: /\bmate20\b/ }), last: (p) => main(p).locator('.crew-list > *'), longAtDefault: true },
      { name: 'Missions', url: () => 'app/missions?fleet=zulu', ready: (p) => main(p).getByRole('link', { name: /\bsail30\b/ }), last: (p) => main(p).locator('.crew-list > *'), longAtDefault: true },
      {
        name: 'Inbox peek',
        url: () => 'app/inbox?fleet=zulu',
        open: async (p) => {
          await main(p).getByRole('listitem').filter({ hasText: 'Keep ad hoc member deckhand?' }).getByRole('link').tap();
        },
        ready: (p) => p.getByRole('region', { name: 'Peek' }).getByText('Rule 60 of the deck'),
        // The decision controls follow the member's file.
        last: (p) => p.getByRole('region', { name: 'Peek' }).locator('.peek-form > *'),
      },
    ],
  };

  const routines: World = {
    name: 'routines, standing orders and preferences',
    seed: async (a) => {
      seedFleets(a);
      await a.start();
      for (const i of many(12, (n) => n)) await post(`${a.url}api/v1/fleets/zulu/routines`, { name: `Routine ${pad(i)}`, when: '0 8 * * *', before_acting: 'act', do: { digest: {} } });
    },
    visits: [
      { name: 'Routines', url: () => 'app/routines?fleet=zulu', ready: (p) => main(p).getByText('Routine 12'), longAtDefault: true },
      { name: 'Standing orders', url: () => 'app/routines/standing-orders?fleet=zulu', ready: (p) => main(p).getByRole('region', { name: 'Checks' }).getByRole('button', { name: 'Add', exact: true }) },
      { name: 'Preferences', url: () => 'app/preferences/zulu/fleet', ready: (p) => main(p).getByRole('heading').first(), last: (p) => main(p).locator('.prefs-page > *').last() },
    ],
  };

  const module: World = {
    name: 'module page',
    seed: async (a) => {
      const mod = seedModule(a);
      const rows = many(30, (i) => ({ id: `r${pad(i)}`, title: `Deploy row ${pad(i)}`, subtitle: '', chips: [], reason: '' }));
      mod.page({ waiting: 0, groups: [{ id: 'all', title: 'All', rows }] });
      await a.start();
    },
    visits: [{ name: 'Module page', url: () => 'app/deploys?fleet=zulu', ready: (p) => main(p).getByText('Deploy row 30'), longAtDefault: true }],
  };

  return [sailing, orders, campaigns, crew, routines, module];
}
