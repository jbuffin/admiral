import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Entry } from './inbox';
import { Row } from './InboxPanel';
import { go } from './router';

afterEach(() => vi.unstubAllGlobals());

const notice = (id: string, over: Partial<Entry> = {}) =>
  ({ key: `item:_admiral/${id}`, type: 'item', session: '_admiral', id, folded: null, since: 0, item: { id, kind: 'notice', title: 'Heads up about the fleet', notice: { body: 'Plain words here' } }, ...over }) as unknown as Entry;

const row = (e: Entry, fold = vi.fn()) => render(<ul><Row e={e} now={0} phone={false} selected={false} fold={fold} /></ul>);

test('a notice opens in place to its body, and Dismiss sends one remove and folds the row', async () => {
  const sent: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string) => (sent.push(path), new Response('{}'))));
  const fold = vi.fn();
  row(notice('n-heads-up'), fold);
  expect(screen.queryByText('Plain words here')).toBeNull();
  fireEvent.click(screen.getByRole('button', { expanded: false }));
  expect(screen.getByText('Plain words here')).toBeTruthy();
  expect(sent).toEqual([]);

  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(fold).toHaveBeenCalledTimes(1));
  expect(sent).toEqual(['/api/v1/inbox/_admiral/n-heads-up/remove']);
});

test('a notice the server will not remove shows why and stays', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'disk is full' }), { status: 500 })));
  const fold = vi.fn();
  row(notice('n-refused'), fold);
  fireEvent.click(screen.getByRole('button', { expanded: false }));
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  expect((await screen.findByRole('alert')).textContent).toBe('disk is full');
  expect(fold).not.toHaveBeenCalled();
});

test('a folded row shows only its confirmation', () => {
  row(notice('n-folded', { folded: 'Removed from the inbox' }));
  expect(screen.getByRole('status').textContent).toBe('Removed from the inbox');
  expect(screen.queryByRole('button')).toBeNull();
});

const HOSTILE = '<img src=x onerror="window.__xss=1"> <script>window.__xss=1</script>';
const homeport = { key: 'alpha', name: 'Homeport', color: '#2a9d8f' };
const westwind = { key: 'zulu', name: 'Westwind', color: '#e76f51' };

test('a question row names its ship, that it asked, the question and its fleet, and links to its item in Peek', () => {
  const e = {
    key: 'item:s-v/q-port',
    type: 'item',
    session: 's-v',
    id: 'q-port',
    folded: null,
    since: 0,
    fleet: homeport,
    ship: { session: 's-v', name: 'Visitor' },
    item: { id: 'q-port', kind: 'question', name: 'Visitor', title: 'Which port should the visitor use?' },
  } as unknown as Entry;
  row(e);
  const li = screen.getByRole('listitem');
  for (const t of ['Visitor', 'asked', 'Which port should the visitor use?', 'Homeport']) expect(li.textContent).toContain(t);
  expect(screen.getByRole('link').getAttribute('href')).toBe('/app/inbox/s-v/item/q-port');
});

test('a stop row says what the ship wants and carries its own fleet, so two fleets read apart', () => {
  const stop = (fleet: typeof homeport) =>
    ({ key: `stop:${fleet.key}`, type: 'stop', session: `s-${fleet.key}`, folded: null, since: 0, fleet, ship: { session: `s-${fleet.key}`, name: `Ship ${fleet.key}`, status: 'needs_you', reason: 'permission:Bash' } }) as unknown as Entry;
  row(stop(westwind));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('Ship zulu');
  expect(li.textContent).toMatch(/wants to run bash/i);
  expect(li.textContent).toContain('Westwind');
  expect(li.textContent).not.toContain('Homeport');
  expect(screen.getByRole('link').getAttribute('href')).toBe('/app/inbox/s-zulu');
});

test('a notice carries no fleet, and its body shows as text with nothing in it running', () => {
  row(notice('n-hostile', { item: { id: 'n-hostile', kind: 'notice', title: 'Heads up', notice: { body: HOSTILE } } } as unknown as Partial<Entry>));
  const li = screen.getByRole('listitem');
  expect(li.textContent).not.toMatch(/Homeport|Westwind/);
  fireEvent.click(screen.getByRole('button', { expanded: false }));
  expect(li.textContent).toContain(HOSTILE);
  expect(li.querySelector('img, script')).toBeNull();
  expect((window as unknown as { __xss?: number }).__xss).toBeUndefined();
});

test('a notice body renders as markdown, and a script in it stays text', () => {
  const md = '## Heading\n\n- first point\n\n[the docs](https://example.com/docs) and `inline_code`\n\n```\nfenced line\n```\n\n<script>window.__xss=1</script>';
  const { container } = row(notice('n-md', { item: { id: 'n-md', kind: 'notice', title: 'Release notes', notice: { body: md } } } as unknown as Partial<Entry>));
  fireEvent.click(screen.getByRole('button', { expanded: false }));
  expect(container.querySelector('h1, h2, h3, h4')?.textContent).toBe('Heading');
  expect(container.querySelector('.md li')?.textContent).toBe('first point');
  expect(container.querySelector('a[href="https://example.com/docs"]')?.textContent).toBe('the docs');
  expect(container.querySelector('pre > code')?.textContent).toContain('fenced line');
  expect(container.querySelector('script')).toBeNull();
  expect(container.textContent).toContain('<script>window.__xss=1</script>');
});

test('a notice title stays plain text', () => {
  const { container } = row(notice('n-title', { item: { id: 'n-title', kind: 'notice', title: 'Use **care** now', notice: { body: 'b' } } } as unknown as Partial<Entry>));
  expect(container.textContent).toContain('Use **care** now');
  expect(container.querySelector('strong')).toBeNull();
});

const titled = { session: 'calm-otter', name: 'Calm Otter', title: 'Fix the login redirect', status: 'moored', prs: [] };
const mergeRow = (ship: Record<string, unknown>, folded: string | null = null) =>
  ({ key: 'merge:calm-otter', type: 'merge', session: 'calm-otter', folded, since: 0, ship }) as unknown as Entry;

test('a ready-to-merge row shows the ship name and its title', () => {
  row(mergeRow(titled));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('Calm Otter');
  expect(li.textContent).toContain('is ready to merge');
  expect(screen.getByText('Fix the login redirect')).toBeTruthy();
});

test('a ready-to-merge row of a ship with no title shows its name alone, with nothing empty beside it', () => {
  row(mergeRow({ ...titled, title: '' }));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('Calm Otter');
  expect(Array.from(li.querySelectorAll('.ship-main *')).filter((n) => n.textContent?.trim() === '')).toEqual([]);
});

test('a folded ready-to-merge row keeps the ship name and its title beside the confirmation', () => {
  row(mergeRow(titled, 'Merged'));
  const li = screen.getByRole('listitem');
  expect(screen.getByRole('status').textContent).toBe('Merged');
  expect(li.textContent).toContain('Calm Otter');
  expect(li.textContent).toContain('Fix the login redirect');
});

test('a folded row of a ship with no title shows its name and confirmation alone', () => {
  row(mergeRow({ ...titled, title: '' }, 'Merged'));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('Calm Otter');
  expect(Array.from(li.querySelectorAll('*')).filter((n) => n.textContent?.trim() === '')).toEqual([]);
});

const questionOf = (over: Record<string, unknown>) =>
  ({
    key: 'item:s-v/q-title',
    type: 'item',
    session: 's-v',
    id: 'q-title',
    folded: null,
    since: 0,
    ship: { session: 's-v', name: 'Visitor' },
    item: { id: 'q-title', kind: 'question', name: 'Visitor', title: 'Which port should the visitor use?', ...over },
  }) as unknown as Entry;

test("a question row shows its ship's title beside the name and keeps the question's own heading", () => {
  row(questionOf({ ship_title: 'Fix the login redirect' }));
  const li = screen.getByRole('listitem');
  for (const t of ['Visitor', 'asked', 'Fix the login redirect', 'Which port should the visitor use?']) expect(li.textContent).toContain(t);
});

test('a question row of a ship with no title shows the name and the heading alone', () => {
  row(questionOf({}));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('Visitor');
  expect(li.textContent).toContain('Which port should the visitor use?');
  expect(Array.from(li.querySelectorAll('.ship-main *')).filter((n) => n.textContent?.trim() === '')).toEqual([]);
});

test('a ship title is shown as text, never as markup', () => {
  row(questionOf({ ship_title: HOSTILE }));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain(HOSTILE);
  expect(li.querySelector('img, script')).toBeNull();
});

const wakeOf = (over: Record<string, unknown>) =>
  ({
    key: 'item:_admiral/wake-1',
    type: 'item',
    session: '_admiral',
    id: 'wake-1',
    folded: null,
    since: 0,
    item: { id: 'wake-1', kind: 'wake_proposal', name: 'Admiral', title: "Wake Saltpaw for @stranger's review?", wake_proposal: { ship: 'Saltpaw', session: 'saltpaw', pr: 'https://github.com/acme/widgets/pull/9', login: 'stranger', ...over } },
  }) as unknown as Entry;

test("a wake proposal row shows the moored ship's title", () => {
  row(wakeOf({ ship_title: 'Fix the login redirect' }));
  const li = screen.getByRole('listitem');
  const text = li.textContent ?? '';
  const heading = text.indexOf("Wake Saltpaw for @stranger's review?");
  expect(heading).toBeGreaterThan(text.indexOf('Admiral'));
  expect(text.indexOf('Fix the login redirect')).toBeGreaterThan(heading);
});

test("a wake proposal row of a ship with no title shows the proposal's own words alone", () => {
  row(wakeOf({}));
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('Saltpaw');
  expect(Array.from(li.querySelectorAll('.ship-main *')).filter((n) => n.textContent?.trim() === '')).toEqual([]);
});

const draft = (over: Record<string, unknown> = {}) =>
  ({
    key: 'item:_admiral/draft-map',
    type: 'item',
    session: '_admiral',
    id: 'draft-map',
    folded: null,
    since: 0,
    fleet: homeport,
    item: {
      id: 'draft-map',
      kind: 'campaign_draft',
      name: 'AdmiralBot',
      title: 'AdmiralBot drafted a campaign',
      fleet: 'alpha',
      campaign_draft: { fleet: 'alpha', repo: 'acme/widgets', title: 'Speed up the fleet map', body: 'Load it fast.', via: 'admiralbot' },
      ...over,
    },
  }) as unknown as Entry;

test('a campaign draft row reads "AdmiralBot drafted a campaign", marks it via AdmiralBot, names the campaign under it and shows no expiry', () => {
  row(draft());
  const link = screen.getByRole('link') as HTMLAnchorElement;
  expect(link.querySelector('.inbox-who')!.textContent).toMatch(/^AdmiralBot\s+drafted a campaign\s+via AdmiralBot\s*$/);
  expect(link.querySelector('.inbox-title')!.textContent!.trim()).toBe('Speed up the fleet map');
  expect(link.textContent!.match(/drafted a campaign/g)).toHaveLength(1);
  expect(link.textContent).not.toMatch(/expire|open until/i);
  expect(link.getAttribute('href')).toBe('/app/inbox/_admiral/item/draft-map');
});

test('a campaign draft row shows a hostile model-written title as text', () => {
  row(draft({ campaign_draft: { fleet: 'alpha', repo: 'acme/widgets', title: HOSTILE, body: '', via: 'admiralbot' } }));
  expect(document.querySelector('img, script')).toBeNull();
  expect(screen.getByRole('link').textContent).toContain('<img src=x');
});

const ended = (name: string, over: Record<string, unknown> = {}) =>
  ({
    key: 'item:_admiral/d-1',
    type: 'item',
    session: '_admiral',
    id: 'd-1',
    folded: null,
    since: 0,
    fleet: homeport,
    item: {
      id: 'd-1',
      kind: 'drafting_ended',
      name: 'Admiral',
      title: `${name} ended without filing a campaign`,
      fleet: 'alpha',
      drafting_ended: { ship: 'saltpaw', name, fleet: 'alpha', harness: 'claude' },
      ...over,
    },
  }) as unknown as Entry;

test('a drafting-ended row reads Admiral, a drafting ship ended, then the title with the ship name in italics', () => {
  row(ended('Saltpaw'));
  const link = screen.getByRole('link') as HTMLAnchorElement;
  expect(link.querySelector('.inbox-who')!.textContent!.replace(/\s+/g, ' ').trim()).toBe('Admiral a drafting ship ended');
  const title = link.querySelector('.inbox-title')!;
  expect(title.textContent!.trim()).toBe('Saltpaw ended without filing a campaign');
  expect(title.querySelector('em')!.textContent).toBe('Saltpaw');
  expect(link.textContent!.match(/ended without filing a campaign/g)).toHaveLength(1);
  expect(link.getAttribute('href')).toBe('/app/inbox/_admiral/item/d-1');
});

test('the italic name comes from the item data, so a name with markup or asterisks stays literal', () => {
  const name = '<b>Salt</b> *paw* <img src=x onerror="window.__xss=1">';
  row(ended(name));
  const title = screen.getByRole('link').querySelector('.inbox-title')!;
  expect(title.querySelector('em')!.textContent).toBe(name);
  expect(title.querySelectorAll('em')).toHaveLength(1);
  expect(title.querySelector('b, img')).toBeNull();
  expect(title.textContent!.trim()).toBe(`${name} ended without filing a campaign`);
});

test('a seen stop row names itself seen to a reader with no visible label, and an unseen stop does not', () => {
  const stop = (seen: boolean) =>
    ({ key: 'stop:s-zulu', type: 'stop', session: 's-zulu', folded: null, since: 0, fleet: westwind, ship: { session: 's-zulu', name: 'Ship zulu', status: 'needs_you', reason: 'question', seen } }) as unknown as Entry;
  const { unmount } = row(stop(false));
  expect(screen.getByRole('link').getAttribute('href')).toBe('/app/inbox/s-zulu');
  expect(screen.queryByRole('link', { name: /seen/i })).toBeNull();
  unmount();

  row(stop(true));
  expect(screen.getByRole('link', { name: /seen/i }).getAttribute('href')).toBe('/app/inbox/s-zulu');
  expect(screen.getByRole('link', { name: /Ship zulu/ })).toBeTruthy();
  expect(screen.getByRole('link', { name: new RegExp(westwind.name) })).toBeTruthy();
  const label = screen.getByText(/seen/i);
  expect(label.classList.contains('visually-hidden')).toBe(true);
  expect(screen.getByRole('link').classList.contains('inbox-seen')).toBe(true);
});

test('a stop row of a ship waiting in its terminal says so, shows what it asks and opens the terminal', () => {
  const terminal = { permission: true, asks: ['git push'] };
  const e = { key: 'stop:t', type: 'stop', session: 's-t', folded: null, since: 0, fleet: westwind, ship: { session: 's-t', name: 'Tern', fleet: 'zulu', status: 'needs_you', reason: 'question', crew: [], terminal } } as unknown as Entry;
  row(e);
  const li = screen.getByRole('listitem');
  expect(li.textContent).toContain('needs your approval in its terminal');
  expect(li.textContent).not.toMatch(/asked a question/i);
  expect(li.textContent).toContain('git push');
  fireEvent.click(screen.getByRole('button', { name: 'Open terminal' }));
  expect(location.pathname + location.search).toBe('/app/ships/s-t?fleet=zulu&tab=terminal');
  // The tap chose the ship's fleet, which later rows would carry.
  go('/app/inbox', '');
});
