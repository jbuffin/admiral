import { spawnSync } from 'node:child_process';
import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { type Locator, type Page, expect } from '@playwright/test';
import type { Admiral } from './fixtures';
import { ORDERS, gitCheckout, installSkill, seedFleets } from './shell';

export const issueUrl = (n: number) => `https://github.com/acme/widgets/issues/${n}`;

type Tree = Record<string, unknown>;

interface NodeOpts {
  kids?: Tree[];
  labels?: string[];
  assignees?: string[];
  /** Open blockers, by issue number. */
  blockedBy?: number[];
  closed?: boolean;
}

const page1 = { hasNextPage: false, endCursor: null };

/** An issue as the GraphQL tree read answers it. */
export function issueNode(n: number, title: string, o: NodeOpts = {}): Tree {
  const kids = o.kids ?? [];
  return {
    __typename: 'Issue',
    number: n,
    title,
    url: issueUrl(n),
    state: o.closed ? 'CLOSED' : 'OPEN',
    body: '',
    repository: { nameWithOwner: 'acme/widgets' },
    labels: { nodes: (o.labels ?? []).map((name) => ({ name })), pageInfo: page1 },
    assignees: { nodes: (o.assignees ?? []).map((login) => ({ login })) },
    blockedBy: { nodes: (o.blockedBy ?? []).map((b) => ({ url: issueUrl(b), title: `Issue ${b}`, state: 'OPEN' })), pageInfo: page1 },
    subIssues: { totalCount: kids.length, nodes: kids, pageInfo: page1 },
  };
}

/** The canned `gh` answers of one test: tree reads by issue (needle `number=NN`, two digits so needles don't overlap) and an empty "Part of" search. */
export function fakeGhTrees(a: Admiral) {
  const dir = join(a.home, 'fakegh');
  const search = join(dir, 'search');
  mkdirSync(search, { recursive: true });
  writeFileSync(join(dir, 'token'), 'fake-token-default-1\n');
  writeFileSync(join(search, 'partof.match'), 'Part of');
  writeFileSync(join(search, 'partof.json'), JSON.stringify({ data: { s0: { nodes: [], pageInfo: page1 }, s1: { nodes: [], pageInfo: page1 } } }));
  return {
    /** The canned issue searches: the parent query (needle `has:sub-issue`) and the plain one (`is:issue (`, which the parent query lacks), the parent key sorting first so the plain needle can't catch it. */
    search(parents: Tree[], plain: Tree[]) {
      const key = (name: string, needle: string, nodes: Tree[]) => {
        writeFileSync(join(search, `${name}.match`), needle);
        writeFileSync(join(search, `${name}.json`), JSON.stringify({ data: { search: { nodes } } }));
      };
      key('search1parents', 'has:sub-issue', parents);
      key('search2plain', 'is:issue (', plain);
    },
    tree(node: Tree) {
      const n = node.number as number;
      writeFileSync(join(search, `tree${n}.match`), `number=${n}`);
      writeFileSync(join(search, `tree${n}.json`), JSON.stringify({ data: { repository: { issueOrPullRequest: node } } }));
    },
    /** A canned tree for the issue and a read of each of its children. */
    campaign(root: Tree) {
      this.tree(root);
      for (const k of (root.subIssues as { nodes: Tree[] }).nodes) this.tree(k);
    },
  };
}

/** An issue as the GraphQL search answers it; `sub` makes it a parent with that many sub-issues, `done` of them closed. */
export function searchNode(n: number, title: string, o: { sub?: [done: number, total: number]; closed?: boolean } = {}): Tree {
  return {
    number: n,
    title,
    url: issueUrl(n),
    state: o.closed ? 'CLOSED' : 'OPEN',
    repository: { nameWithOwner: 'acme/widgets' },
    subIssuesSummary: { total: o.sub?.[1] ?? 0, completed: o.sub?.[0] ?? 0 },
  };
}

export const MAP = 20;
/** Found by the typed search "moon", never by the empty one: a leaf and a closed leaf. */
export const DUST = 'Moonbase dust sweep';
export const OLD_DUST = 'Moonbase old dust';
/** Followed by typing its reference, which no canned search lists. */
export const DEPOT = 40;
export const DEPOT_TITLE = 'Moonbase depot';
export const ANNEX = 30;
/** The annex's children, all `ready-for-agent`: Ready, Without you and Commodore. */
export const ANNEX_KIDS: [number, string][] = [
  [31, 'Annex doors'],
  [32, 'Annex lights'],
  [33, 'Annex vents'],
  [34, 'Annex pumps'],
];
/** The annex's canned tree; `closed` is the child GitHub now shows closed. */
const annexTree = (closed?: number) => issueNode(ANNEX, T.annex, { kids: ANNEX_KIDS.map(([n, title]) => issueNode(n, title, { labels: ['ready-for-agent'], closed: n === closed })) });

/** GitHub closes an annex child: the next read of the campaign shows it done. */
export const closeAnnexChild = (a: Admiral, n: number) => fakeGhTrees(a).campaign(annexTree(n));

export const T = {
  map: 'Moonbase map',
  grill: 'Grill the landing',
  survey: 'Survey the craters',
  rover: 'Prototype the rover',
  airlock: 'Plan the airlock',
  habitat: 'Assign the habitat',
  site: 'Sign off the site',
  annex: 'Moonbase annex',
  hangar: 'Paint the hangar',
};

/**
 * Westwind with a built-in GitHub source (no views) and the Orders test source, a checkout of acme/widgets, and canned
 * trees: the map (ready with you 21 and 23, ready without you 22, blocked 24, claimed with no ship 25, done 26) and an
 * annex of four plain ready children that an order offers to follow.
 */
export function seedCampaignFleet(a: Admiral) {
  seedFleets(a, { live: true });
  // The server has no Commodore; a slice runs it, so the claude dock's identity gets a fake one.
  const commodore = join(a.home, 'identity', 'zulu-claude', 'skills', 'commodore');
  mkdirSync(commodore, { recursive: true });
  writeFileSync(join(commodore, 'SKILL.md'), '---\nname: commodore\ndescription: a fake skill\n---\n');
  // What the labels' default skill runs, and one more for a launch to pick instead.
  installSkill(a, 'zulu', 'claude', 'wayfinder', 'Chart a map of tickets.');
  installSkill(a, 'zulu', 'claude', 'tdd', 'Test first, then the code.');
  const file = join(a.home, 'config.json');
  const config = JSON.parse(readFileSync(file, 'utf8'));
  config.fleets.zulu.owners = ['acme'];
  config.sources.github = { plugin: 'github', name: 'GitHub', fleet: 'zulu', settings: { views: [] } };
  a.writeConfig(config);

  const widgets = join(a.home, 'widgets');
  gitCheckout(widgets, 'https://github.com/acme/widgets.git');

  const gh = fakeGhTrees(a);
  gh.campaign(
    issueNode(MAP, T.map, {
      kids: [
        issueNode(21, T.grill, { labels: ['wayfinder:grilling'] }),
        issueNode(22, T.survey, { labels: ['wayfinder:research'] }),
        issueNode(23, T.rover, { labels: ['wayfinder:prototype'] }),
        issueNode(24, T.airlock, { labels: ['wayfinder:grilling'], blockedBy: [25] }),
        issueNode(25, T.habitat, { labels: ['wayfinder:task'], assignees: ['someone-else'] }),
        issueNode(26, T.site, { closed: true }),
      ],
    }),
  );
  gh.campaign(annexTree());
  gh.campaign(issueNode(DEPOT, DEPOT_TITLE, { kids: [issueNode(43, 'Stock the depot', { labels: ['ready-for-agent'] })] }));
  const parents = [searchNode(MAP, T.map, { sub: [1, 6] }), searchNode(ANNEX, T.annex, { sub: [0, 4] })];
  gh.search(parents, [...parents, searchNode(41, DUST), searchNode(42, OLD_DUST, { closed: true })]);

  // Orders the Ships screen offers Follow on: one with sub-issues, one without.
  a.flags('orders').orders({
    orders: [
      ...ORDERS,
      { id: 'ord-annex', title: T.annex, text: 'Follow it.', url: issueUrl(ANNEX), sub_issues: ANNEX_KIDS.length },
      { id: 'ord-hangar', title: T.hangar, text: 'Paint it.', url: issueUrl(99) },
    ],
  });
}

/** Waits until the GitHub source has read its (empty) views, so a follow's tree read has a token and a route. */
export async function githubReady(a: Admiral) {
  await expect
    .poll(async () => {
      const body = (await (await fetch(`${a.url}api/v1/sources`)).json()) as { key: string; state: string }[] | { sources: { key: string; state: string }[] };
      const list = Array.isArray(body) ? body : body.sources;
      return list.find((s) => s.key === 'github')?.state;
    })
    .toBe('ok');
}

export const campaignIdOf = (page: Page) => new URL(page.url()).pathname.replace(/\/$/, '').split('/').pop()!;

/** Follows the issue through the API and answers the campaign's id. */
export async function followBehindThePage(a: Admiral, issue: number): Promise<string> {
  const res = await fetch(`${a.url}api/v1/campaigns`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ reference: `acme/widgets#${issue}` }) });
  expect(res.status, await res.clone().text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

/** Launches a child of the campaign through the API, as a second window would, and answers the ship's name. */
export async function launchBehindThePage(a: Admiral, campaign: string, child: number): Promise<string> {
  const res = await fetch(`${a.url}api/v1/campaigns/${campaign}/launch`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ child_url: issueUrl(child), harness: 'claude', dir: join(a.home, 'widgets') }),
  });
  expect(res.status).toBe(201);
  return ((await res.json()) as { ship: { name: string } }).ship.name;
}

/** Launches a slice of the campaign's children through the API, as a second window would, and answers the ship's name. */
export async function launchSliceBehindThePage(a: Admiral, campaign: string, children: number[]): Promise<string> {
  const res = await fetch(`${a.url}api/v1/campaigns/${campaign}/launch`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ issues: children.map(issueUrl), harness: 'claude', dir: join(a.home, 'widgets') }),
  });
  expect(res.status).toBe(201);
  return ((await res.json()) as { ship: { name: string } }).ship.name;
}

/**
 * Harborlight (chat on) with a GitHub source, a checkout of acme/widgets and a map whose only open child is ready with
 * you: the one a campaign commitment proposes.
 */
export function seedChatCampaignFleet(a: Admiral) {
  seedFleets(a, { live: true, chat: true });
  const commodore = join(a.home, 'identity', 'harbor-claude', 'skills', 'commodore');
  mkdirSync(commodore, { recursive: true });
  writeFileSync(join(commodore, 'SKILL.md'), '---\nname: commodore\ndescription: a fake skill\n---\n');
  const file = join(a.home, 'config.json');
  const config = JSON.parse(readFileSync(file, 'utf8'));
  config.fleets.harbor.owners = ['acme'];
  // Both fleets search the home, so the campaign's repo would route to the first of them.
  for (const k of Object.keys(config.fleets)) if (k !== 'harbor') config.fleets[k].search_roots = [];
  config.sources.github = { plugin: 'github', name: 'GitHub', fleet: 'harbor', settings: { views: [] } };
  a.writeConfig(config);
  const widgets = join(a.home, 'widgets');
  gitCheckout(widgets, 'https://github.com/acme/widgets.git');
  fakeGhTrees(a).campaign(issueNode(MAP, T.map, { kids: [issueNode(21, T.grill, { labels: ['wayfinder:grilling'] })] }));
}

/** AdmiralBot's commitment to work on the campaign, as it records one: Admiral reads it on its next tick. */
export function workOnCampaign(a: Admiral, fleet: string, campaign: string) {
  const line = { v: 1, ts: new Date().toISOString(), event: 'added', id: 'cw1', kind: 'commitment', text: `work on acme/widgets#${MAP}`, via: 'admiralbot', trigger: { kind: 'campaign', subject: campaign }, action: 'work', harness: 'claude' };
  mkdirSync(join(a.home, 'chat', fleet), { recursive: true });
  appendFileSync(join(a.home, 'chat', fleet, 'ledger.jsonl'), JSON.stringify(line) + '\n');
}

/** The journey on any screen: Admiral asks in the chat whether to start the ready With-you child, Yes launches it, and the card's ship link opens the ship; the campaign's page then turns Auto-merge on, and it stays on. */
export async function proposalJourney(page: Page, a: Admiral, tap: (l: Locator) => Promise<void>) {
  await githubReady(a);
  const campaign = await followBehindThePage(a, MAP);
  workOnCampaign(a, 'harbor', campaign);
  // A hand-written ledger line wakes nothing, and the follow's reread may land before it. Canceling a throwaway commitment through the API writes the ledger and wakes the runner.
  appendFileSync(join(a.home, 'chat', 'harbor', 'ledger.jsonl'), JSON.stringify({ v: 1, ts: new Date().toISOString(), event: 'added', id: 'cw0', kind: 'commitment', text: 'a throwaway', via: 'admiralbot', trigger: { kind: 'none' }, action: 'remind' }) + '\n');
  const woke = await fetch(`${a.url}api/v1/chat/harbor/commitments/cw0`, { method: 'DELETE' });
  expect(woke.status, await woke.clone().text()).toBeLessThan(300);

  await page.goto(a.url + 'app/chat?fleet=harbor');
  const main = page.getByRole('main');
  // The question is Admiral's, one child at a time, and nothing launches before the answer.
  await expect(main.getByText('Admiral asks')).toBeVisible();
  await expect(main).toContainText(T.grill);
  expect(((await (await fetch(`${a.url}api/v1/ships`)).json()) as { ships: unknown[] }).ships).toHaveLength(0);

  await tap(main.getByText('Yes, start it with you', { exact: true }));
  await tap(main.getByRole('button', { name: 'Send answers' }));
  const card = main.locator('.chat-card').filter({ hasText: 'AdmiralBot launched a ship' });
  await expect(card).toContainText('acme/widgets#21');
  const link = card.getByRole('link', { name: /ship/i });
  await expect(link).toHaveAttribute('href', /\/app\/ships\/[^/]+$/);
  await tap(link);
  await expect(page).toHaveURL(/\/app\/ships\/[^/]+$/);
  await expect(page.getByRole('main')).toContainText(T.grill);

  await page.goto(`${a.url}app/campaigns/${campaign}`);
  const autoMerge = main.getByRole('switch', { name: 'Auto-merge' });
  const autoMergeOn = main.getByRole('switch', { name: 'Auto-merge', checked: true });
  await expect(autoMerge).not.toBeChecked();
  await tap(autoMerge);
  // Either answer ends the wait, so one look then fails a refusal at once, with its message.
  await expect(autoMergeOn.or(main.getByRole('alert'))).toBeVisible();
  expect(await main.getByRole('alert').allTextContents()).toEqual([]);
  await expect(autoMerge).toBeChecked();
  await expect
    .poll(async () => ((await (await fetch(`${a.url}api/v1/campaigns/${campaign}`)).json()) as { commitment?: { auto_merge?: boolean } }).commitment?.auto_merge)
    .toBe(true);
  await page.reload();
  await expect(autoMerge).toBeChecked();
}
