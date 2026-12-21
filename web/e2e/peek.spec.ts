import { appendFileSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { join } from 'node:path';
import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { seedProvenScout } from './crew';
import { INBOX_HOLD_MS, probeableClaude, addGitHubSource, appendLines, launchShip, line, received, rowLink, seedFleets, seedInboxItem, seedReviewTarget, setReason, setState, withFakeGh, seedReviewRequest, gitCheckout, chatAnswerFile, chatAsks, chatReceived, chatSays, launchMooredShip, mooringEnv, prAnswer, readyOnTheServer, seedMergeMethod, shipAnswerFile } from './shell';

const peekOf = (page: Page) => page.getByRole('region', { name: 'Peek' });

const peekUrl = (session: string) => new RegExp(`/app/inbox/${encodeURIComponent(session)}(\\?|$)`);

test('Peek opens a stop on its last turn with the answer card and the message box, and answering folds the row and closes Peek', { tag: '@critical' }, async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const ship = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', cues: ['bracketedpaste'] });
  const filler = Array.from({ length: 30 }, (_, i) => line.assistant(`Checking part ${i + 1} of the plan`));
  await appendLines(admiral, ship, [
    line.user('An earlier request'),
    line.assistant('An earlier reply'),
    line.turnEnd(5_000),
    line.user('Pick a color for the banner'),
    ...filler,
    line.ask('toolu_q1', [{ question: 'Which color?', options: ['Red', 'Green', 'Blue'] }]),
  ]);
  setReason(admiral, ship, 'question');
  setState(admiral, ship, 'needs_you');
  await page.clock.install();
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');

  await rowLink(page, ship).tap();
  await expect(page).toHaveURL(peekUrl(ship.session));
  const peek = peekOf(page);
  await expect(peek).toBeVisible();
  await expect(rowLink(page, ship)).toHaveAttribute('aria-current', 'true');

  // Only the last turn, scrolled to the bottom, with the card and the message box.
  await expect(peek).toContainText('Checking part 30 of the plan');
  await expect(peek).not.toContainText('An earlier request');
  await expect(peek).not.toContainText('An earlier reply');
  await expect(peek.getByRole('button', { name: /load earlier/i })).toHaveCount(0);
  await expect(peek.getByRole('button', { name: 'Green', exact: true })).toBeInViewport();
  await expect(peek.getByText('Checking part 30 of the plan')).toBeInViewport();
  await expect(peek.getByRole('textbox', { name: 'Message' })).toBeVisible();
  await expect(peek.getByRole('link', { name: 'Open bridge' })).toBeVisible();

  await peek.getByRole('button', { name: 'Green', exact: true }).tap();
  await expect.poll(() => received(admiral, ship)).toBe('2');
  await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: ship.name })).toContainText('Back underway');
  await expect(peekOf(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/app\/inbox(\?|$)/);
  await page.clock.fastForward(INBOX_HOLD_MS);
  await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: ship.name })).toHaveCount(0);
});

const itemRow = (page: Page, title: string) => page.getByRole('main').getByRole('listitem').filter({ hasText: title });

async function visitorWithReview(admiral: Parameters<typeof seedReviewTarget>[0]) {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const visitor = await launchShip(admiral, { fleet: 'alpha', harness: 'codex' });
  setState(admiral, visitor, 'working');
  seedInboxItem(admiral, visitor.session, { id: 'r-diff', kind: 'review', title: 'Review the visitor diff', review: { ...seedReviewTarget(admiral), summary: 'Two small fixes' } });
  return visitor;
}

test('J and K move the selection and open that row’s Peek, Enter opens the bridge, and keys typed in the message box do nothing', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const visitor = await launchShip(admiral, { fleet: 'alpha', harness: 'codex' });
  setState(admiral, visitor, 'working');
  for (const id of ['q-one', 'q-two']) {
    seedInboxItem(admiral, visitor.session, { id, kind: 'question', title: `Question ${id}`, question: { questions: [{ id: 'p', text: `Text of ${id}`, options: [{ label: 'Yes' }, { label: 'No' }] }] } });
  }
  await page.goto(admiral.url + 'app/inbox?fleet=alpha');
  await expect(itemRow(page, 'Question q-one')).toBeVisible();
  await expect(itemRow(page, 'Question q-two')).toBeVisible();

  await page.keyboard.press('j');
  await expect(peekOf(page)).toBeVisible();
  const first = (await peekOf(page).getByRole('heading', { level: 2 }).locator('xpath=..').innerText()).includes('q-one') ? 'q-one' : 'q-two';
  const second = first === 'q-one' ? 'q-two' : 'q-one';
  await expect(page).toHaveURL(new RegExp(`/item/${first}`));
  await page.keyboard.press('j');
  await expect(page).toHaveURL(new RegExp(`/item/${second}`));
  await page.keyboard.press('k');
  await expect(page).toHaveURL(new RegExp(`/item/${first}`));

  await page.keyboard.press('1');
  await expect(peekOf(page).getByRole('radio', { name: 'Yes' })).toBeChecked();

  await peekOf(page).getByRole('textbox', { name: 'Note (optional)' }).focus();
  await page.keyboard.type('jek');
  await expect(peekOf(page).getByRole('textbox', { name: 'Note (optional)' })).toHaveValue('jek');
  await expect(page).toHaveURL(new RegExp(`/item/${first}`));
  await expect(peekOf(page).getByRole('button', { name: 'Remove', exact: true })).toHaveCount(0);

  await page.locator('body').click({ position: { x: 2, y: 2 } });
  await page.keyboard.press('e');
  await expect(peekOf(page).getByRole('button', { name: 'Remove', exact: true })).toBeVisible();
  await peekOf(page).getByRole('button', { name: 'Keep it' }).tap();

  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`/app/ships/${encodeURIComponent(visitor.session)}`));
});

test('a ship with an open Inbox item says so on its view, answers its question in the bridge rail, and Go to Inbox lands on that item in Peek', async ({ page, admiral }) => {
  const visitor = await visitorWithReview(admiral);
  await page.clock.install();
  await page.goto(admiral.url + `app/ships/${encodeURIComponent(visitor.session)}?fleet=alpha`);
  await expect(page.getByText(/Waiting on the Inbox/)).toBeVisible();
  const rail = page.getByRole('complementary', { name: 'Inbox' });
  await expect(rail).toHaveCount(0);

  seedInboxItem(admiral, visitor.session, { id: 'q-rail', kind: 'question', title: 'Question for the rail', question: { questions: [{ id: 'p', text: 'Go on?', options: [{ label: 'Yes' }, { label: 'No' }] }] } });
  await expect(rail).toBeVisible();
  await expect(rail.getByRole('listitem')).toHaveCount(2);
  await expect(page.getByText(/Waiting on the Inbox/)).toHaveCount(0);
  await rail.getByRole('link', { name: /Question for the rail/ }).tap();
  await rail.getByRole('radio', { name: 'Yes' }).tap();
  await rail.getByRole('button', { name: 'Send answers' }).tap();
  await expect.poll(() => shipAnswerFile(admiral, visitor.session, 'q-rail')?.answers['p']?.choice).toBe('Yes');
  await expect(rail.getByRole('status')).toBeVisible();
  await page.clock.fastForward(INBOX_HOLD_MS);
  await expect(rail).toHaveCount(0);
  await expect(page.getByText(/Waiting on the Inbox/)).toBeVisible();
  await page.getByRole('link', { name: /Go to Inbox/ }).tap();
  await expect(page).toHaveURL(new RegExp(`/app/inbox/${encodeURIComponent(visitor.session)}/item/r-diff`));
  await expect(peekOf(page)).toContainText('Two small fixes');
});

test('the tab title counts what is new since the Inbox was viewed, and a seen stop stays listed after viewing clears the title', async ({ page, admiral }) => {
  const visitor = await visitorWithReview(admiral);
  const stop = await launchShip(admiral, { fleet: 'alpha', harness: 'codex' });
  setReason(admiral, stop, 'question');
  setState(admiral, stop, 'needs_you');
  const icon = page.locator('link[rel="icon"]');
  await page.goto(admiral.url + 'app/ships?fleet=alpha');
  await expect(page).toHaveTitle('(2) Admiral');
  await expect(icon).toHaveAttribute('href', /^data:image\/svg\+xml,/);

  await page.goto(admiral.url + `app/ships/${encodeURIComponent(stop.session)}?fleet=alpha`);
  await expect(page.getByRole('main')).toContainText(stop.name);
  // Leaving by a link keeps the page alive, so the view's leave handler runs and marks the stop seen.
  await page.getByRole('link', { name: /Inbox/ }).first().tap();
  await expect(page).toHaveTitle('Admiral');
  await expect(icon).toHaveAttribute('href', '/favicon.svg');
  await expect
    .poll(async () => ((await (await page.request.get(admiral.url + 'api/v1/ships')).json()) as { ships: { session: string; seen?: boolean }[] }).ships.find((s) => s.session === stop.session)?.seen)
    .toBe(true);
  // The row's name gains "seen" only once the page has the push that follows the seen mark.
  const rows = page.getByRole('main').getByRole('listitem');
  await expect(rows.filter({ hasText: stop.name }).getByRole('link', { name: /seen/i })).toBeVisible();
  await expect(rows.filter({ hasText: 'Review the visitor diff' }).getByRole('link', { name: /seen/i })).toHaveCount(0);
  await expect(rows.filter({ hasText: 'Review the visitor diff' })).toHaveCount(1);

  await page.getByRole('navigation').getByRole('link', { name: 'Ships', exact: true }).tap();
  await expect(page).toHaveURL(/\/app\/ships(\?|$)/);
  seedInboxItem(admiral, visitor.session, { id: 'q-late', kind: 'question', title: 'A later question', question: { questions: [{ id: 'p', text: 'Go on?', options: [{ label: 'Yes' }, { label: 'No' }] }] } });
  await expect(page).toHaveTitle('(1) Admiral');
  await expect(icon).toHaveAttribute('href', /^data:image\/svg\+xml,/);

  await page.getByRole('link', { name: /Inbox/ }).first().tap();
  await expect(page).toHaveTitle('Admiral');
  await expect(rows.filter({ hasText: stop.name })).toHaveCount(1);
  await rows.filter({ hasText: 'Review the visitor diff' }).getByRole('link').tap();
  await expect(peekOf(page)).toContainText('Two small fixes');
  await page.locator('body').click({ position: { x: 2, y: 2 } });
  await page.keyboard.press('e');
  await peekOf(page).getByRole('button', { name: 'Remove', exact: true }).tap();
  await expect(rows.filter({ hasText: 'Review the visitor diff' })).toHaveCount(0);
  await expect(page).toHaveTitle('Admiral');
});

test('on a portrait iPad Peek replaces the list instead of squeezing beside it, and the PR link has its own space', async ({ page, admiral }) => {
  await page.setViewportSize({ width: 834, height: 1194 });
  await visitorWithReview(admiral);
  await page.goto(admiral.url + 'app/inbox?fleet=alpha');
  await itemRow(page, 'Review the visitor diff').getByRole('link').tap();
  const peek = peekOf(page);
  await expect(peek).toBeVisible();
  await expect(page.getByRole('heading', { name: 'To review' })).toHaveCount(0);
  expect((await peek.boundingBox())!.width).toBeGreaterThan(400);

  const link = await peek.getByRole('link', { name: /acme\/widgets#12/ }).boundingBox();
  const pending = await peek.getByText(/Pending review #123/).boundingBox();
  expect(link!.y + link!.height <= pending!.y || link!.x + link!.width < pending!.x).toBe(true);
  await peek.getByRole('link', { name: 'Back' }).tap();
  await expect(page.getByRole('heading', { name: 'To review' })).toBeVisible();
});

test("AdmiralBot's waiting question shows in the Inbox as AdmiralBot's, is answered from Peek, leaves the Inbox, and the fleet's chat shows the answer", async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, chat: true });
  await admiral.start({ env: withFakeGh(admiral) });
  // Opening the chat later must not start a session: a start removes the answered questions.
  await page.request.post(admiral.url + 'api/v1/chat/harbor/start');
  await expect
    .poll(async () => ((await (await page.request.get(admiral.url + 'api/v1/chat/harbor/session')).json()) as { running?: boolean }).running)
    .toBe(true);
  chatAsks(admiral, 'harbor', 'q1', 'Which panel?', ['Freeform', 'Work queue'], 'Freeform opens [the panel](https://github.com/acme/api/pull/7); Work queue waits.');
  chatAsks(admiral, 'lagoon', 'q2', 'Which branch?', ['main', 'next']);
  await page.goto(admiral.url + 'app/inbox?fleet=harbor');

  const row = page.getByRole('main').getByRole('listitem').filter({ hasText: 'Which panel?' });
  await expect(row).toContainText('AdmiralBot');
  await expect(row).toContainText('Harborlight');
  // Chat items are never ships: the Ships surface does not count or list them.
  await page.getByRole('navigation').getByRole('link', { name: 'Ships', exact: true }).tap();
  await expect(page.getByRole('main').getByText('AdmiralBot')).toHaveCount(0);
  await page.goBack();

  await row.getByRole('link').tap();
  const peek = peekOf(page);
  await expect(peek).toContainText('Which panel?');
  // A chat question has its own Dismiss, not the ship item's Remove from inbox.
  await expect(peek.getByRole('button', { name: 'Remove from inbox' })).toHaveCount(0);
  await expect(peek.getByRole('link', { name: 'the panel' })).toHaveAttribute('href', 'https://github.com/acme/api/pull/7');
  await expect(peek.getByRole('button', { name: 'Dismiss' })).toBeVisible();
  await peek.getByRole('radio', { name: 'Freeform' }).tap();
  await peek.getByRole('button', { name: 'Send answers' }).tap();

  // The answer reaches the harbor chat's question file, and not lagoon's.
  await expect.poll(() => chatAnswerFile(admiral, 'harbor', 'q1')?.answers['1']?.choice).toBe('Freeform');
  expect(chatAnswerFile(admiral, 'lagoon', 'q2')).toBeUndefined();
  // The idle chat gets the answer as its own turn, with the context it asked with.
  await expect.poll(() => chatReceived(admiral, 'harbor'), { intervals: [100] }).toContain('[Answer: q1]');
  expect(chatReceived(admiral, 'harbor')).toContain('Freeform opens');
  await expect(peekOf(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/app\/inbox(\?|$)/);
  await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: 'Which panel?' })).toHaveCount(0);

  await page.goto(admiral.url + 'app/chat?fleet=harbor');
  await expect(page.getByRole('main')).toContainText('You answered: Freeform');
});

test("a chat question that expires while its Peek is open stays open on a plain notice, with Send answers off and Back working, and Dismiss removes one without telling the chat", async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, chat: true });
  chatSays(admiral, 'harbor', [line.user('Hello harbor')]);
  await admiral.start({ env: withFakeGh(admiral) });
    const chat = await page.context().newPage();
  await chat.goto(admiral.url + 'app/chat?fleet=harbor');
  await expect(chat.getByRole('main')).toContainText('Hello harbor');
  await expect(chat.getByRole('main').getByRole('button', { name: 'Open terminal', exact: true })).toHaveCount(1);
  chatAsks(admiral, 'harbor', 'q1', 'Which panel?', ['Freeform', 'Work queue']);
  await expect(chat.getByRole('main')).toContainText('Which panel?');
  await page.goto(admiral.url + 'app/inbox?fleet=harbor');
  const row = page.getByRole('main').getByRole('listitem').filter({ hasText: 'Which panel?' });
  await expect(row).toContainText('AdmiralBot');
  await row.getByRole('link').tap();
  const peek = peekOf(page);
  await peek.getByRole('radio', { name: 'Freeform' }).tap();

  // Dismissing the question removes it; the Inbox push tells the open Peek.
  expect((await page.request.post(admiral.url + 'api/v1/inbox/_chat-harbor/q1/remove')).ok()).toBe(true);
  const send = peek.getByRole('button', { name: 'Send answers' });
  await expect(peek.getByRole('alert')).toHaveText('This question expired or was dismissed.');
  await expect(peek.getByRole('button', { name: 'Dismiss' })).toHaveCount(0);
  await expect(send).toBeDisabled();
  await expect(peek).not.toContainText('_chat');
  expect(chatAnswerFile(admiral, 'harbor', 'q1')).toBeUndefined();

  await peek.getByRole('link', { name: 'Back' }).tap();
  await expect(peekOf(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/app\/inbox(\?|$)/);

  // Dismiss from the Peek removes the question and sends the chat no turn.
  chatAsks(admiral, 'harbor', 'q3', 'Which branch?', ['main', 'next']);
  const second = page.getByRole('main').getByRole('listitem').filter({ hasText: 'Which branch?' });
  await second.getByRole('link').tap();
  await peekOf(page).getByRole('button', { name: 'Dismiss' }).tap();
  await expect(peekOf(page)).toHaveCount(0);
  await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: 'Which branch?' })).toHaveCount(0);
  await expect.poll(() => existsSync(join(admiral.home, 'chat', 'harbor', 'questions', 'q3.json'))).toBe(false);
  expect(chatReceived(admiral, 'harbor')).not.toContain('[Answer: q3]');
});

test("a chat question answered elsewhere while its Peek is open stays open on a plain notice and sends nothing", async ({ page, admiral }) => {
  seedFleets(admiral, { live: true, chat: true });
  await admiral.start({ env: withFakeGh(admiral) });
  chatAsks(admiral, 'harbor', 'q1', 'Which panel?', ['Freeform', 'Work queue']);
  await page.goto(admiral.url + 'app/inbox?fleet=harbor');
  const row = page.getByRole('main').getByRole('listitem').filter({ hasText: 'Which panel?' });
  await expect(row).toContainText('AdmiralBot');
  await row.getByRole('link').tap();
  const peek = peekOf(page);
  await peek.getByRole('radio', { name: 'Freeform' }).tap();

  // The chat's own card answers it first.
  const r = await page.request.post(admiral.url + 'api/chat/harbor/questions/q1/answer', { data: { answers: { '1': { choice: 'Work queue' } } } });
  expect(r.ok()).toBe(true);
  await expect(peek.getByRole('alert')).toHaveText('This question was already answered.');
  await expect(peek.getByRole('button', { name: 'Send answers' })).toBeDisabled();
  expect(chatAnswerFile(admiral, 'harbor', 'q1')?.answers['1']?.choice).toBe('Work queue');
});

test('Peek opens an event proposal with the untrusted summary, Mute rule by sender adds a skip that shows on the Limits page and can be removed, and an A0 card shows in chat marked untrusted', async ({ page, admiral }) => {
  const claude = probeableClaude(admiral);
  seedFleets(admiral, { live: true, claude: claude.dock });
  addGitHubSource(admiral);
  // The work preset stops a stranger's event at a card (A0); this fleet lets it reach a proposal.
  const cfg = JSON.parse(readFileSync(join(admiral.home, 'config.json'), 'utf8'));
  cfg.fleets.zulu.limits = { ceilings: { t3: { level: 'A1' } } };
  admiral.writeConfig(cfg);
  const card = { routine: 'r-seeded', routine_name: 'Review watch', tier: 'T3', sender: 'mallory-the-stranger', link: 'https://github.com/acme/api/pull/7', metadata: false, mute_by: ['sender'] };
  const chatDir = join(admiral.home, 'chat', 'zulu');
  mkdirSync(chatDir, { recursive: true });
  const at = new Date().toISOString();
  writeFileSync(join(chatDir, 'conversation.jsonl'), JSON.stringify({ id: 'trig-card', kind: 'event_card', text: 'Mallory asks for a review of a lantern fix.', at, card, logged: at }) + '\n');
  // The reviewer's Check and reason are model text over outside text: they render as plain text, never as markup.
  const hostile = '<img src=x onerror="window.__pwned=1"> lantern-sentinel';
  const blocked = { ...card, routine_name: 'Release watch', verdict: 'block', check_id: '0bbdf84d', check: `Never launch on release workflow edits ${hostile}`, reviewer_reason: `the diff edits release.yml ${hostile}` };
  appendFileSync(join(chatDir, 'conversation.jsonl'), JSON.stringify({ id: 'trig-block', kind: 'event_card', text: 'Mallory asks for a release edit.', at, card: blocked, logged: at }) + '\n');
  const askedId = 'event-trig-ask';
  seedInboxItem(admiral, '_admiral', {
    id: askedId, kind: 'event_proposal', title: 'Run Ask watch?',
    event_proposal: { fleet: 'zulu', routine: 'r-ask', routine_name: 'Ask watch', trigger: 'trig-ask', tier: 'T3', expires_at: new Date(Date.now() + 3_600_000).toISOString() },
  });
  mkdirSync(join(admiral.home, 'inbox-events'), { recursive: true });
  writeFileSync(join(admiral.home, 'inbox-events', `${askedId}.json`), JSON.stringify({
    summary: 'Mallory asks for a release edit.', title: 'Release edit', sender: 'mallory-the-stranger', link: 'https://github.com/acme/api/pull/8', metadata: false, mute_by: ['sender'],
    verdict: 'ask', check_id: '0bbdf84d', check: 'Never launch on release workflow edits', reviewer_reason: 'touches the release path',
  }));
  seedProvenScout(admiral, 'zulu');
  await admiral.start({ env: withFakeGh(admiral) });
  // The routine is made through the When picker, which lists the source's event kinds once it has reported them.
  await page.goto(admiral.url + 'app/routines/new?fleet=zulu');
  const form = page.getByRole('main').getByRole('form', { name: 'Routine' });
  await form.getByLabel('Name').fill('Review watch');
  await form.getByRole('radio', { name: 'An event' }).tap();
  const when = form.getByLabel('When');
  await expect(when.locator('option', { hasText: 'Review requested of you' })).toHaveCount(1);
  await when.selectOption({ label: 'Review requested of you' });
  // a slip to a schedule and back keeps the event chosen
  await form.getByRole('radio', { name: 'A schedule' }).tap();
  await form.getByRole('radio', { name: 'An event' }).tap();
  await expect(when.locator('option:checked')).toHaveText('Review requested of you');
  await form.getByRole('radio', { name: 'Claude' }).tap();
  await form.getByLabel('Checkout').selectOption(join(admiral.home, 'proj'));
  await form.getByLabel('Text').fill('sweep the board');
  await form.getByRole('radio', { name: 'Ask first' }).tap();
  await form.getByRole('button', { name: 'Save', exact: true }).tap();
  await expect(page).toHaveURL(/\/app\/routines\/(?!new)[^/?]+/);
  const routine = new URL(page.url()).pathname.split('/').pop()!;
  const saved = async () => ((await (await page.request.get(admiral.url + `api/fleets/zulu/routines`)).json()) as { routines: { id: string; on?: { source: string; kind: string }; when?: string }[] }).routines.find((r) => r.id === routine);
  await expect.poll(saved).toMatchObject({ on: { source: 'gh', kind: 'review_requested' } });
  expect((await saved())!.when ?? '').toBe('');
  await page.reload();
  await expect(page.getByRole('main').getByRole('form', { name: 'Routine' }).getByLabel('When')).toHaveValue(/review_requested|Review requested of you/);
  await expect.poll(saved).toMatchObject({ on: { source: 'gh', kind: 'review_requested' } });

  // A real review request from a stranger (not in sender_allowlist, so T3). A refresh raises `refreshing` before it answers, so the flag falling means a whole search ran after it.
  const refreshed = async () => {
    await page.request.post(admiral.url + 'api/sources/gh/refresh', { data: {} });
    await expect.poll(async () => ((await (await page.request.get(admiral.url + 'api/sources')).json()) as { key: string; refreshing: boolean }[]).find((s) => s.key === 'gh')?.refreshing).toBe(false);
  };
  seedReviewRequest(admiral, { sender: 'mallory-the-stranger' });
  claude.judge('lookout');
  await refreshed(); // the first search that answers only takes the baseline
  await refreshed();
  await expect.poll(async () => {
    const runs = (await (await page.request.get(admiral.url + `api/fleets/zulu/routines/${routine}/runs`)).json()) as { runs: { outcome: string }[] | null };
    return (runs.runs ?? []).map((r) => r.outcome);
  }).toContain('proposed');
  await page.goto(admiral.url + `app/routines/${routine}?fleet=zulu`);
  const recent = page.getByRole('region', { name: 'Recent runs' });
  await expect(recent).toContainText('T3');
  await expect(recent).toContainText('mallory-the-stranger');
  await expect(recent).toContainText(/\$0\.0001/);
  await expect(recent).not.toContainText('lantern');
  await expect(recent).toContainText('Proposed');
  await recent.getByRole('link', { name: 'Open the proposal' }).tap();
  const peek = peekOf(page);
  await expect(peek).toBeVisible();
  await expect(peek).toContainText('Untrusted');
  await expect(peek).toContainText('Mallory asks for a review of a lantern fix.');
  await expect(peek).toContainText('Tier T3');
  await peek.getByRole('button', { name: 'Mute rule' }).tap();
  await peek.getByRole('button', { name: /Mute this sender/ }).tap();
  await expect(peek).toContainText('Muted this sender');

  await page.goto(admiral.url + 'app/preferences/zulu/limits');
  const skip = page.getByRole('main').locator('.row-field').filter({ hasText: 'Review watch' });
  await expect(skip.locator('input')).toHaveValue('mallory-the-stranger');
  await expect(skip).not.toContainText(routine);
  const skipped = async () => {
    const body = (await (await page.request.get(admiral.url + 'api/config')).json()) as { fleets: { key: string; limits?: { skip?: { senders?: { value: string; routine?: string }[] } } }[] };
    return body.fleets.find((f) => f.key === 'zulu')?.limits?.skip?.senders ?? [];
  };
  await expect.poll(skipped).toEqual([{ value: 'mallory-the-stranger', routine }]);
  await skip.getByRole('button', { name: /Remove/ }).tap();
  await expect(skip).toHaveCount(0);
  await page.getByRole('button', { name: 'Save', exact: true }).tap();
  await expect.poll(skipped).toEqual([]);

  await page.goto(admiral.url + 'app/chat?fleet=zulu');
  await expect(page.getByRole('main').getByText('Untrusted').first()).toBeVisible();
  await expect(page.getByRole('main')).toContainText('Tier T3');
  await expect(page.getByRole('main')).toContainText('Mallory asks for a review of a lantern fix.');

  // A blocked event's A0 card names the Check, its id and the reviewer's reason, as text.
  const blockCard = page.getByRole('main').locator('.chat-card').filter({ hasText: 'Release watch' });
  await expect(blockCard).toContainText('Blocked by Check 0bbdf84d');
  await expect(blockCard).toContainText('Never launch on release workflow edits');
  await expect(blockCard).toContainText('the diff edits release.yml');
  await expect(blockCard).toContainText('lantern-sentinel');
  await expect(blockCard.locator('img')).toHaveCount(0);
  expect(await page.evaluate(() => (window as unknown as { __pwned?: number }).__pwned)).toBeUndefined();

  // An asked event's proposal shows why it wasn't launched.
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');
  await page.getByRole('main').getByRole('listitem').filter({ hasText: 'Ask watch' }).getByRole('link').tap();
  const asked = peekOf(page);
  await expect(asked).toContainText('Asked about Check 0bbdf84d');
  await expect(asked).toContainText('Never launch on release workflow edits');
  await expect(asked).toContainText('touches the release path');
});

test('an event launch\'s card in chat: Undo asks first and removes the clone, and Promote starts a normal ship from a restricted ship\'s work, both still so after a reload', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  seedProvenScout(admiral, 'zulu');
  await admiral.start();
  // The launch records need a routine to belong to; its schedule does not come round during a run.
  const made = await page.request.post(admiral.url + 'api/v1/fleets/zulu/routines', {
    data: { name: 'Review watch', when: '0 8 1 1 *', before_acting: 'ask_first', do: { launch: { harness: 'claude', dir: join(admiral.home, 'proj'), text: 'sweep the board' } } },
  });
  expect(made.ok(), await made.text()).toBe(true);
  const { routines } = (await (await page.request.get(admiral.url + 'api/v1/fleets/zulu/routines')).json()) as { routines: { id: string }[] };
  const routine = routines[0].id;
  const chatDir = join(admiral.home, 'chat', 'zulu');
  mkdirSync(chatDir, { recursive: true });

  // An event launch posts a launch card: Stop, Undo and Mute rule; Undo asks first, removes the clone, and stays undone after a reload.
  const sail =await launchShip(admiral, { fleet: 'zulu', harness: 'claude' });
  const clone = join(admiral.home, 'checkouts', sail.session);
  mkdirSync(clone, { recursive: true });
  writeFileSync(join(clone, 'work.txt'), 'local work');
  const now = new Date().toISOString();
  const launchRecord = { id: 'trig-launch', at: now, routine, outcome: 'launched', tier: 'T1', ship: sail.session, restricted: 'draft_fix', worker_launched: true };
  appendFileSync(join(admiral.home, 'routines', 'zulu', 'triggers.jsonl'), JSON.stringify(launchRecord) + '\n');
  const launchCard = { routine, routine_name: 'Review watch', tier: 'T1', sender: 'alice', link: 'https://github.com/acme/api/pull/7', metadata: false, mute_by: ['sender'], ship: sail.session, level: 'A3', restricted: 'draft_fix' };
  appendFileSync(join(chatDir, 'conversation.jsonl'), JSON.stringify({ id: 'trig-launch', kind: 'launch_card', text: 'Alice asks for a review.', at: now, card: launchCard, logged: now }) + '\n');
  // Undo and Promote exclude each other, so a second Draft fix card carries the Promote flow. proj has no commit and Promote needs a base, so it gets one first.
  const proj = join(admiral.home, 'proj');
  const git = (cwd: string, ...args: string[]) => {
    const r = spawnSync('git', ['-c', 'core.hooksPath=/dev/null', '-c', 'commit.gpgsign=false', ...args], {
      cwd,
      encoding: 'utf8',
      env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1', GIT_AUTHOR_NAME: 'Test', GIT_AUTHOR_EMAIL: 'test@example.com', GIT_COMMITTER_NAME: 'Test', GIT_COMMITTER_EMAIL: 'test@example.com' },
    });
    expect(r.status, r.stderr).toBe(0);
    return r.stdout.trim();
  };
  writeFileSync(join(proj, 'base.txt'), 'base\n');
  git(proj, 'add', 'base.txt');
  git(proj, 'commit', '-q', '-m', 'base');
  const second = await launchShip(admiral, { fleet: 'zulu', harness: 'claude' });
  const secondClone = join(admiral.home, 'checkouts', second.session);
  // The fake harness makes this directory as it starts, which would collide with the clone below.
  await expect.poll(() => existsSync(secondClone)).toBe(true);
  rmSync(secondClone,{ recursive: true, force: true });
  git(admiral.home, 'clone', '-q', '--shared', proj, secondClone);
  git(secondClone, 'checkout', '-q', '-b', `admiral/${second.session}`);
  writeFileSync(join(secondClone, 'fix.txt'), 'the fix\n');
  git(secondClone, 'add', 'fix.txt');
  git(secondClone, 'commit', '-q', '-m', 'fix');
  appendFileSync(join(admiral.home, 'routines', 'zulu', 'triggers.jsonl'), JSON.stringify({ ...launchRecord, id: 'trig-promote', ship: second.session }) + '\n');
  appendFileSync(join(chatDir, 'conversation.jsonl'), JSON.stringify({ id: 'trig-promote', kind: 'launch_card', text: 'Bob asks for a fix.', at: now, card: { ...launchCard, sender: 'bob', ship: second.session }, logged: now }) + '\n');
  // The chat log keeps its tail in memory once read, so a seeded line shows after a restart.
  await admiral.restart();
  await expect
    .poll(async () => ((await (await page.request.get(admiral.url + 'api/chat/zulu/session')).json()) as { messages: { kind: string }[] }).messages.map((m) => m.kind))
    .toContain('launch_card');
  await page.goto(admiral.url + 'app/chat?fleet=zulu');
  const shipCard = page.getByRole('main').locator('.chat-card').filter({ hasText: sail.session });
  await expect(shipCard).toContainText('Restricted · Draft fix');
  await expect(shipCard.getByRole('button', { name: 'Stop', exact: true })).toBeVisible();
  await expect(shipCard.getByRole('button', { name: 'Undo', exact: true })).toBeVisible();
  await expect(shipCard.getByRole('button', { name: 'Mute rule' })).toBeVisible();
  await expect(shipCard.getByRole('button', { name: 'Promote', exact: true })).toHaveCount(1);
  await shipCard.getByRole('button', { name: 'Undo', exact: true }).tap();
  await shipCard.getByRole('button', { name: 'Confirm undo', exact: true }).tap();
  await expect(shipCard).toContainText(/undone/i);
  await expect(shipCard.getByRole('button', { name: 'Stop', exact: true })).toHaveCount(0);
  await expect(shipCard.getByRole('button', { name: 'Undo', exact: true })).toHaveCount(0);
  await expect(shipCard.getByRole('button', { name: 'Promote', exact: true })).toHaveCount(0);
  await page.reload();
  const again = page.getByRole('main').locator('.chat-card').filter({ hasText: sail.session });
  await expect(again).toContainText(/undone/i);
  await expect(again.getByRole('button', { name: 'Undo', exact: true })).toHaveCount(0);

  // Promote asks first, starts a normal ship from the restricted ship's work, and the card keeps saying so after a reload.
  const promoteCard = () => page.getByRole('main').locator('.chat-card').filter({ hasText: second.session });
  const promotedShip = async () => {
    const runs = (await (await page.request.get(admiral.url + `api/fleets/zulu/routines/${routine}/runs`)).json()) as { runs: { id: string; promoted_ship?: string }[] | null };
    return (runs.runs ?? []).find((r) => r.id === 'trig-promote')?.promoted_ship ?? '';
  };
  expect(await promotedShip()).toBe('');
  await expect(promoteCard().getByRole('button', { name: 'Promote', exact: true })).toBeVisible();
  await promoteCard().getByRole('button', { name: 'Promote', exact: true }).tap();
  await expect(promoteCard()).toContainText('That ship can push and open PRs.');
  await promoteCard().getByRole('button', { name: 'Confirm promote', exact: true }).tap();
  await expect.poll(promotedShip).not.toBe('');
  const heir = await promotedShip();
  expect(heir).not.toBe(second.session);
  await expect(promoteCard()).toContainText(`Promoted to ${heir}`);
  await expect(promoteCard().getByRole('link', { name: heir })).toBeVisible();
  await expect(promoteCard().getByRole('button', { name: 'Promote', exact: true })).toHaveCount(0);
  await expect(promoteCard().getByRole('button', { name: 'Undo', exact: true })).toHaveCount(0);
  await page.reload();
  await expect(promoteCard()).toContainText(`Promoted to ${heir}`);
  await expect(promoteCard().getByRole('button', { name: 'Promote', exact: true })).toHaveCount(0);
  await expect(promoteCard().getByRole('button', { name: 'Undo', exact: true })).toHaveCount(0);
  expect(existsSync(join(admiral.home, 'checkouts', heir, 'fix.txt'))).toBe(true);
  expect(existsSync(join(admiral.home, 'checkouts', heir, '.admiral', 'untrusted'))).toBe(false);
});

test('an allow rule proposed after a hand-allowed prompt is added from Peek, lands in allow-rules.json, and the next ship in that checkout launches with it', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  await admiral.start({ env: withFakeGh(admiral) });
  const repo = join(admiral.home, 'journey-repo');
  gitCheckout(repo);
  const ask = '{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"gh pr view 7"},"permission_suggestions":[{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"gh pr view:*"}],"behavior":"allow","destination":"localSettings"}]}';
  const ran = '{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"gh pr view 7"},"tool_response":{"stdout":"ok"}}';
  // The turn finishing is not a round's end: the harness exits, as a ship that has sailed off does.
  await launchShip(admiral, { fleet: 'zulu', harness: 'claude', dir: repo, cue: ['hook working', `event PermissionRequest ${ask}`, `event PostToolUse ${ran}`, 'exit 0'].join('\n') + '\n' });

  await page.goto(admiral.url + 'app/inbox?fleet=zulu');
  const row = itemRow(page, 'proposes 1 allow rule for Westwind');
  await expect(row).toHaveCount(1);
  await expect(row).toContainText('Admiral');
  await row.getByRole('link').tap();
  const peek = peekOf(page);
  await expect(peek).toBeVisible();
  await expect(peek).toContainText('Bash(gh pr view:*)');
  await expect(peek.getByRole('button', { name: 'Send' })).toBeDisabled();
  await peek.getByRole('button', { name: 'Add' }).tap();
  await peek.getByRole('button', { name: 'Send' }).tap();
  await expect(itemRow(page, 'Allow rules sent: 1 added, 0 skipped')).toBeVisible();
  await expect(itemRow(page, 'proposes 1 allow rule')).toHaveCount(0);

  const rulesFile = join(admiral.home, 'allow-rules.json');
  await expect.poll(() => existsSync(rulesFile) && readFileSync(rulesFile, 'utf8').includes('Bash(gh pr view:*)')).toBe(true);

  // The fake never asks, so what "isn't prompted again" can show is the rule the next launch hands Claude.
  const next = await launchShip(admiral, { fleet: 'zulu', harness: 'claude', dir: repo, cues: ['bracketedpaste'] });
  const argvFile = join(admiral.home, 'rec', next.session, 'argv');
  // The fake writes argv with a redirect, so the file can exist empty for a moment.
  await expect.poll(() => existsSync(argvFile) && readFileSync(argvFile, 'utf8').includes('--settings')).toBe(true);
  const argv = readFileSync(argvFile, 'utf8').split('\0');
  const at = argv.indexOf('--settings');
  expect(at).toBeGreaterThanOrEqual(0);
  const settings = JSON.parse(readFileSync(argv[at + 1]!, 'utf8')) as { permissions?: { allow?: string[] } };
  expect(settings.permissions?.allow).toContain('Bash(gh pr view:*)');
});

test('a ready-to-merge entry opened in Peek and left stays gone after a reload, while a question stays until it is answered', async ({ page, admiral }) => {
  seedFleets(admiral, { live: true });
  addGitHubSource(admiral);
  await admiral.start({ env: mooringEnv(admiral) });
  seedMergeMethod(admiral, 'squash');
  prAnswer(admiral, 7, { state: 'OPEN', review: 'APPROVED', checks: 'SUCCESS', mergeable: 'MERGEABLE' });
  const ship = await launchMooredShip(admiral, 7);
  await readyOnTheServer(admiral, ship, 'squash');
  const visitor = await launchShip(admiral, { fleet: 'alpha', harness: 'codex' });
  setState(admiral, visitor, 'working');
  seedInboxItem(admiral, visitor.session, { id: 'q-port', kind: 'question', title: 'Which port?', question: { questions: [{ id: 'port', text: 'Which port?', options: [{ label: '8080' }, { label: '9090' }] }] } });

  await page.clock.install();
  await page.goto(admiral.url + 'app/inbox?fleet=zulu');
  const readyRow = itemRow(page, ship.name).filter({ hasText: 'is ready to merge' });
  const questionRow = itemRow(page, 'Which port?');
  await expect(questionRow).toBeVisible();
  await readyRow.getByRole('link').tap();
  const peek = peekOf(page);
  await expect(peek.getByRole('button', { name: 'Merge' })).toBeVisible();

  // Leaving in the page is what marks it; a navigation by URL would unload before the request.
  await peek.getByRole('link', { name: 'Back' }).or(peek.getByRole('button', { name: 'Back' })).tap();
  await expect(readyRow).toHaveCount(0);
  await expect(questionRow).toBeVisible();
  await expect
    .poll(async () => {
      const body = (await (await page.request.get(admiral.url + 'api/v1/ships')).json()) as { ships: { session: string; ready_seen?: boolean }[] };
      return body.ships.find((s) => s.session === ship.session)?.ready_seen;
    })
    .toBe(true);

  await page.reload();
  // The ship's own row proves the ships list has arrived before the Inbox is checked for it.
  await page.getByRole('navigation').getByRole('link', { name: 'Ships', exact: true }).tap();
  await expect(page.getByRole('main').getByText(ship.name).first()).toBeVisible();
  await page.getByRole('navigation').getByRole('link', { name: /^Inbox/ }).tap();
  await expect(questionRow).toBeVisible();
  await expect(readyRow).toHaveCount(0);

  await questionRow.getByRole('link').tap();
  await peek.getByRole('radio', { name: '8080' }).tap();
  await peek.getByRole('button', { name: 'Send answers' }).tap();
  await expect.poll(() => shipAnswerFile(admiral, visitor.session, 'q-port')?.answers['port']?.choice).toBe('8080');
  await expect(peek).toHaveCount(0);
  await page.clock.fastForward(INBOX_HOLD_MS);
  await expect(questionRow).toHaveCount(0);
});
