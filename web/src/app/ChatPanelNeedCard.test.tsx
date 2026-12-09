import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Ship } from './api';
import type { NeedCard } from './chat';
import { ChatPanel } from './ChatPanel';
import { fleets } from './fleets';
import { loc } from './router';
import { ships } from './shipsLink';
import type { Surface } from './surfaces';

const nav = vi.hoisted(() => ({ go: vi.fn() }));
vi.mock('./router', async (orig) => ({ ...(await orig<typeof import('./router')>()), go: nav.go }));

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const alpha = { key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } } as unknown as Fleet;

const port = { id: 'port', text: 'Which port?', options: [{ label: 'Harbor', description: 'the **calm** one' }, { label: 'Bay' }] };
const mode = { id: 'mode', text: 'Which modes?', multi: true, options: [{ label: 'Fast' }, { label: 'Safe' }] };
const card: NeedCard = { ship: 'calm-otter', item: 'q-port', item_kind: 'question', questions: [port], state: 'open' };
const live = (over: Partial<Ship> = {}) => ({ session: 'calm-otter', name: 'Calm Otter', first_launched: '2026-01-02T03:04:05Z', status: 'working', ...over }) as Ship;

const entry = (id: string, text: string, c: Partial<NeedCard> = {}) => ({ id, kind: 'need_card', text, at: '2026-01-02T03:04:05Z', card: { ...card, ...c } });

// A session read serves the current entries; an answer POST is recorded and answered with `answer`.
function serve(entries: () => unknown[], answer: () => Response = () => new Response(JSON.stringify({ answered: 'q-port' }))) {
  const posts: { url: string; body: unknown }[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST' && url.includes('/need-cards/')) {
      posts.push({ url, body: JSON.parse(String(init.body)) });
      return answer();
    }
    return url.endsWith('/session') ? new Response(JSON.stringify({ fleet: 'alpha', running: true, state: 'idle', questions: [], messages: entries() })) : new Response('{}');
  });
  return posts;
}

const start = { loc: loc.value, fleets: fleets.value, ships: ships.value };
beforeEach(() => {
  nav.go.mockClear();
  fleets.value = [alpha];
  ships.value = [live()];
  loc.value = { path: '/app/chat', search: '?fleet=alpha' };
});
afterEach(() => {
  vi.unstubAllGlobals();
  loc.value = start.loc;
  fleets.value = start.fleets;
  ships.value = start.ships;
});

const shown = async () => {
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelector('.chat-card')).not.toBeNull());
  return document.querySelector('.chat-card') as HTMLElement;
};

test('an open need card shows the ship, the title and its choices', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.textContent).toContain('Calm Otter');
  expect(el.textContent).toContain('Pick a port');
  expect(screen.getByRole('radio', { name: /Harbor/ })).not.toBeNull();
  expect(screen.getByRole('radio', { name: /Bay/ })).not.toBeNull();
  expect(screen.getByRole('button', { name: 'Send answers' })).not.toBeNull();
});

test('a ship not in the list shows by its session', async () => {
  ships.value = [];
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.textContent).toContain('calm-otter');
});

test('choosing then Send answers posts to the card route and nothing before', async () => {
  const posts = serve(() => [entry('need-1', 'Pick a port')]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  expect(posts).toHaveLength(0);
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe('/api/v1/chat/alpha/need-cards/need-1/answer');
  expect(posts[0].body).toEqual({ answers: { port: { choice: 'Harbor' } } });
});

test('a card with several questions sends once, with every answer, and only when all are answered', async () => {
  const posts = serve(() => [entry('need-1', 'Pick', { questions: [port, mode] })]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Bay/ }));
  expect((screen.getByRole('button', { name: 'Send answers' }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole('checkbox', { name: /Fast/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: /Safe/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toEqual({ answers: { port: { choice: 'Bay' }, mode: { choice: ['Fast', 'Safe'] } } });
});

test('typed Other text and a note go in the same send', async () => {
  const posts = serve(() => [entry('need-1', 'Pick a port')]);
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Other/ }));
  fireEvent.input(screen.getByLabelText('Your answer to question 1'), { target: { value: 'Dock 9' } });
  fireEvent.input(screen.getByLabelText('Note (optional)'), { target: { value: 'soon' } });
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toEqual({ answers: { port: { other: 'Dock 9' } }, note: 'soon' });
});

test('a 409 shows no error, and the card shows answered once the next snapshot says so', async () => {
  let served: ReturnType<typeof entry> = entry('need-1', 'Pick a port');
  serve(
    () => [served],
    () => {
      served = entry('need-1', 'Pick a port', { state: 'answered', answered_in: 'inbox' });
      return new Response(JSON.stringify({ error: 'item q-port is already answered' }), { status: 409 });
    },
  );
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(document.querySelector('.chat-card.quiet')?.textContent).toContain('Answered in the Inbox'));
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.queryByText(/already answered/)).toBeNull();
});

test('a 409 with the card still open after the reread shows the server\'s message', async () => {
  serve(() => [entry('need-1', 'Pick a port')], () => new Response(JSON.stringify({ error: 'item q-port is already answered' }), { status: 409 }));
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('item q-port is already answered'));
});

test('any other failure shows its error on the card and keeps the choice', async () => {
  serve(() => [entry('need-1', 'Pick a port')], () => new Response(JSON.stringify({ error: 'disk full' }), { status: 500 }));
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('disk full'));
  expect(screen.getByRole('radio', { name: /Harbor/ }).getAttribute('aria-checked')).toBe('true');
});

test('two cards for one item id on different ships keep separate drafts', async () => {
  ships.value = [live(), live({ session: 'brisk-heron', name: 'Brisk Heron' })];
  serve(() => [entry('need-1', 'First'), entry('need-2', 'Second', { ship: 'brisk-heron' })]);
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelectorAll('.chat-card')).toHaveLength(2));
  fireEvent.click(screen.getAllByRole('radio', { name: /Harbor/ })[0]);
  expect(screen.getAllByRole('radio', { name: /Harbor/ })[0].getAttribute('aria-checked')).toBe('true');
  expect(screen.getAllByRole('radio', { name: /Harbor/ })[1].getAttribute('aria-checked')).toBe('false');
});

test.each([
  [{ state: 'answered', answered_in: 'chat' }, 'Answered in the chat'],
  [{ state: 'answered', answered_in: 'inbox' }, 'Answered in the Inbox'],
  [{ state: 'removed' }, 'Removed'],
] as [Partial<NeedCard>, string][])('a card served %j collapses to one line saying %s, with the title', async (over, words) => {
  serve(() => [entry('need-1', 'Pick a port', over)]);
  const el = await shown();
  expect(el.classList.contains('quiet')).toBe(true);
  expect(el.textContent).toContain('Pick a port');
  expect(el.textContent).toContain(words);
  expect(el.textContent).not.toContain(words === 'Removed' ? 'Answered' : 'Removed');
  expect(screen.queryByRole('radio')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Send answers' })).toBeNull();
});

test('an answered in the chat card does not say Inbox, and the other way round', async () => {
  serve(() => [entry('need-1', 'A', { state: 'answered', answered_in: 'chat' }), entry('need-2', 'B', { state: 'answered', answered_in: 'inbox' })]);
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelectorAll('.chat-card.quiet')).toHaveLength(2));
  const [a, b] = Array.from(document.querySelectorAll('.chat-card.quiet')).map((e) => e.textContent ?? '');
  expect(a).not.toContain('Inbox');
  expect(b).not.toContain('in the chat');
});

test('the choices are buttons, which iPad Safari taps', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  await shown();
  for (const name of [/Harbor/, /Bay/, /Other/]) expect(screen.getByRole('radio', { name }).tagName).toBe('BUTTON');
});

test('hostile ship-written text shows inert', async () => {
  const hostile = '<img src=x onerror="window.__xss=1"><script>window.__xss=1</script>';
  serve(() => [entry('need-1', hostile, { questions: [{ id: 'port', text: hostile, options: [{ label: hostile, description: hostile }] }] })]);
  const el = await shown();
  expect(el.textContent).toContain(hostile);
  expect(el.querySelector('img, script')).toBeNull();
  expect((window as unknown as { __xss?: number }).__xss).toBeUndefined();
});

test('an option description renders through the shared markdown renderer', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.querySelector('.inbox-option-desc strong')?.textContent).toBe('calm');
});

test('a title that equals the only question is shown once, and one that differs is still shown', async () => {
  serve(() => [entry('need-1', ' Which port? ')]);
  const el = await shown();
  expect(el.textContent?.split('Which port?')).toHaveLength(2);
});

test('a title that differs from the question is shown beside it', async () => {
  serve(() => [entry('need-1', 'Pick a port')]);
  const el = await shown();
  expect(el.textContent).toContain('Pick a port');
  expect(el.textContent).toContain('Which port?');
});

test('a hidden character in the title shows by its code point, open and collapsed', async () => {
  serve(() => [entry('need-1', 'Pick\u202Ea port'), entry('need-2', 'Done\u202Eit', { state: 'removed' })]);
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.querySelectorAll('.chat-card')).toHaveLength(2));
  const [open, quiet] = Array.from(document.querySelectorAll('.chat-card')).map((e) => e.textContent ?? '');
  expect(open).toContain('Pick⟨U+202E⟩a port');
  expect(quiet).toContain('Done⟨U+202E⟩it');
});

test('a 404 from the card route shows its error', async () => {
  serve(() => [entry('need-1', 'Pick a port')], () => new Response(JSON.stringify({ error: 'no such card' }), { status: 404 }));
  await shown();
  fireEvent.click(screen.getByRole('radio', { name: /Harbor/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('no such card'));
});

// Stop cards: a permission prompt, a finished turn, or a ship that has not started.
const stop = (id: string, text: string, c: Partial<NeedCard>) => ({ id, kind: 'need_card', text, at: '2026-01-02T03:04:05Z', card: { ship: 'calm-otter', item: 'p-1', item_kind: 'permission', tool: 'Bash', answerable: true, state: 'open', ...c } });

test('an open permission card names the ship and tool and offers Allow once and Deny', async () => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})]);
  const el = await shown();
  expect(el.textContent).toContain('Calm Otter');
  expect(el.textContent).toContain('Bash');
  expect(screen.getByRole('button', { name: 'Allow once' })).not.toBeNull();
  expect(screen.getByRole('button', { name: 'Deny' })).not.toBeNull();
});

test.each([
  ['Allow once', 'allow'],
  ['Deny', 'deny'],
])('tapping %s posts the choice to the card route', async (label, choice) => {
  const posts = serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})], () => new Response(JSON.stringify({ answered: 'p-1' })));
  await shown();
  fireEvent.click(screen.getByRole('button', { name: label }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe('/api/v1/chat/alpha/need-cards/need-p/answer');
  expect(posts[0].body).toEqual({ choice });
});

test('a tap that gets 409 shows no error and the card reads what the next snapshot says', async () => {
  let served = stop('need-p', 'Calm Otter wants to run Bash', {});
  serve(
    () => [served],
    () => {
      served = stop('need-p', 'Calm Otter wants to run Bash', { state: 'settled_terminal' });
      return new Response(JSON.stringify({ error: 'item p-1 is already answered' }), { status: 409 });
    },
  );
  await shown();
  fireEvent.click(screen.getByRole('button', { name: 'Allow once' }));
  await waitFor(() => expect(document.querySelector('.chat-card.quiet')?.textContent).toContain('Settled in the terminal'));
  expect(screen.queryByRole('alert')).toBeNull();
});

test('a failed tap shows its error and keeps the buttons', async () => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})], () => new Response(JSON.stringify({ error: 'tmux is gone' }), { status: 500 }));
  await shown();
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('tmux is gone'));
  expect((screen.getByRole('button', { name: 'Deny' }) as HTMLButtonElement).disabled).toBe(false);
});

test('a permission card the menu cannot answer has no buttons and says to answer in the terminal', async () => {
  serve(() => [stop('need-p', 'Calm Otter asks a question', { tool: 'AskUserQuestion', answerable: false })]);
  const el = await shown();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull();
  expect(el.textContent).toMatch(/terminal/i);
});

const finished = (over: Partial<NeedCard> = {}) => stop('need-s', 'Calm Otter finished its turn', { item: 't-1', item_kind: 'stop', tool: undefined, ...over });
const nextPrompt = (el: HTMLElement) => within(el).getByRole('textbox', { name: 'Next prompt for Calm Otter' }) as HTMLInputElement;

test('an open stop card has one single-line next-prompt box and Send, which posts the text and nothing before', async () => {
  const posts = serve(() => [finished()]);
  const el = await shown();
  const send = () => within(el).getByRole('button', { name: 'Send' }) as HTMLButtonElement;
  expect(send().disabled).toBe(true);
  expect(within(el).getAllByRole('textbox')).toHaveLength(1);
  const box = nextPrompt(el);
  expect(box.tagName).toBe('INPUT');
  fireEvent.input(box, { target: { value: 'now run the tests' } });
  expect(posts).toHaveLength(0);
  fireEvent.click(send());
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe('/api/v1/chat/alpha/need-cards/need-s/answer');
  expect(posts[0].body).toEqual({ text: 'now run the tests' });
});

test('Enter in the next-prompt box sends the same, and Enter on a blank box sends nothing', async () => {
  const posts = serve(() => [finished()]);
  const el = await shown();
  const box = nextPrompt(el);
  fireEvent.keyDown(box, { key: 'Enter' });
  expect(posts).toHaveLength(0);
  fireEvent.input(box, { target: { value: '   ' } });
  fireEvent.keyDown(box, { key: 'Enter' });
  expect(posts).toHaveLength(0);
  fireEvent.input(box, { target: { value: 'now run the tests' } });
  fireEvent.keyDown(box, { key: 'Enter' });
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe('/api/v1/chat/alpha/need-cards/need-s/answer');
  expect(posts[0].body).toEqual({ text: 'now run the tests' });
});

test.each([
  ['isComposing', { isComposing: true }],
  ['keyCode 229', { keyCode: 229 }],
  ['a held key repeating', { repeat: true }],
])('Enter that confirms an input method (%s) sends nothing', async (_k, init) => {
  const posts = serve(() => [finished()]);
  const el = await shown();
  const box = nextPrompt(el);
  fireEvent.input(box, { target: { value: 'now run the tests' } });
  fireEvent.keyDown(box, { key: 'Enter', ...init });
  expect(posts).toHaveLength(0);
});

test('the next-prompt box says what it is for', async () => {
  serve(() => [finished()]);
  const el = await shown();
  expect(nextPrompt(el).placeholder).toBe('Next prompt for Calm Otter');
});

test('a tail with a bidi control written as a character reference shows no raw control', async () => {
  ships.value = [live({ tail: 'safe &#x202E;txt.exe &#x2067; done' })];
  serve(() => [finished()]);
  const el = await shown();
  const text = el.querySelector('.need-tail')!.textContent!;
  expect(text).not.toMatch(/[‮⁧]/);
  expect(text).toContain('U+202E');
});

test('Send stays held while the next-prompt box holds only spaces', async () => {
  serve(() => [finished()]);
  const el = await shown();
  fireEvent.input(nextPrompt(el), { target: { value: '   ' } });
  expect((within(el).getByRole('button', { name: 'Send' }) as HTMLButtonElement).disabled).toBe(true);
});

test('a failed next prompt shows its error under the box and keeps the text', async () => {
  serve(() => [finished()], () => new Response(JSON.stringify({ error: 'tmux is gone' }), { status: 500 }));
  const el = await shown();
  fireEvent.input(nextPrompt(el), { target: { value: 'now run the tests' } });
  fireEvent.click(within(el).getByRole('button', { name: 'Send' }));
  await waitFor(() => expect(within(el).getByRole('alert').textContent).toContain('tmux is gone'));
  expect(nextPrompt(el).value).toBe('now run the tests');
});

test('an open stop card the server leaves to the terminal has no next-prompt box', async () => {
  serve(() => [finished({ answerable: false })]);
  const el = await shown();
  expect(within(el).queryByRole('textbox')).toBeNull();
  expect(within(el).queryByRole('button', { name: 'Send' })).toBeNull();
});

test('an open stop card shows no ship eyebrow, no waiting line and no AdmiralBot reply box', async () => {
  serve(() => [finished()]);
  const el = await shown();
  expect(el.querySelector('.chat-card-eyebrow')).toBeNull();
  expect(el.textContent).not.toContain("It's waiting for its next prompt.");
  expect(within(el).queryByRole('textbox', { name: 'Reply to AdmiralBot' })).toBeNull();
  expect(within(el).queryByRole('button', { name: 'Send reply' })).toBeNull();
  expect(within(el).queryByPlaceholderText('Or ask AdmiralBot about it')).toBeNull();
});

test('an open stop card shows the ship tail as one line, with its markdown rendered', async () => {
  ships.value = [live({ tail: 'Ran `go test ./...` and it passed' })];
  serve(() => [finished()]);
  const el = await shown();
  const line = el.querySelector('.need-tail') as HTMLElement;
  expect(line.textContent!.trim()).toBe('Ran go test ./... and it passed');
  expect(line.querySelector('code')?.textContent).toBe('go test ./...');
});

test('hostile HTML in a ship tail stays inert', async () => {
  ships.value = [live({ tail: '<img src=x onerror="window.__tailRan = 1"> done <script>window.__tailRan = 2</script>' })];
  serve(() => [finished()]);
  const el = await shown();
  expect(el.querySelector('.need-tail')).not.toBeNull();
  expect(el.querySelector('img, script')).toBeNull();
  expect((window as unknown as { __tailRan?: number }).__tailRan).toBeUndefined();
});

test.each([
  ['an empty tail', live({ tail: '' })],
  ['no tail', live()],
])('an open stop card with %s has no tail line', async (_k, ship) => {
  ships.value = [ship];
  serve(() => [finished()]);
  const el = await shown();
  expect(el.querySelector('.need-tail')).toBeNull();
});

test('a stop card for a ship not in the list has no tail line', async () => {
  ships.value = [];
  serve(() => [finished()]);
  const el = await shown();
  expect(el.querySelector('.need-tail')).toBeNull();
  expect(el.textContent).toContain('Calm Otter finished its turn');
});

test('an open stop card links to its ship, and a plain click opens it in the app', async () => {
  serve(() => [stop('need-s', 'Calm Otter finished its turn', { item: 't-1', item_kind: 'stop', tool: undefined })]);
  const el = await shown();
  const link = within(el).getByRole('link', { name: 'Open ship Calm Otter' });
  expect(link.textContent).toBe('Open ship');
  expect(link.getAttribute('href')).toBe('/app/ships/calm-otter?fleet=alpha');
  fireEvent.click(link, { metaKey: true });
  fireEvent.click(link, { button: 1 });
  expect(fireEvent.click(link)).toBe(false);
  expect(nav.go.mock.calls).toEqual([['/app/ships/calm-otter', '?fleet=alpha']]);
});

test('an open permission card links to its ship and does not say it waits for a prompt', async () => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', {})]);
  const el = await shown();
  expect(within(el).getByRole('link', { name: 'Open ship Calm Otter' }).getAttribute('href')).toBe('/app/ships/calm-otter?fleet=alpha');
  expect(el.textContent).not.toContain('waiting for its next prompt');
});

test('a stop card loses its ship link when the ship leaves the list', async () => {
  serve(() => [stop('need-s', 'Calm Otter finished its turn', { item: 't-1', item_kind: 'stop', tool: undefined })]);
  const el = await shown();
  expect(within(el).getByRole('link', { name: 'Open ship Calm Otter' })).not.toBeNull();
  ships.value = [];
  await waitFor(() => expect(within(el).queryByRole('link', { name: /^Open ship/ })).toBeNull());
});

test('a not-started card has no buttons or text box and points to the Terminal tab', async () => {
  serve(() => [stop('need-n', 'Calm Otter has not started', { item: 'n-1', item_kind: 'not_started', tool: undefined, answerable: false })]);
  const el = await shown();
  expect(within(el).queryByRole('button')).toBeNull();
  expect(within(el).queryByRole('textbox')).toBeNull();
  expect(el.textContent).toContain('Terminal tab');
  expect(within(el).getByRole('link', { name: 'Open ship Calm Otter' })).not.toBeNull();
});

test.each([
  [{ state: 'answered', answered_in: 'admiralbot' }, 'Answered via AdmiralBot'],
  [{ state: 'settled_terminal' }, 'Settled in the terminal'],
  [{ state: 'moved_on' }, 'Moved on'],
] as [Partial<NeedCard>, string][])('a stop card served %j collapses to one line saying %s', async (over, words) => {
  serve(() => [stop('need-p', 'Calm Otter wants to run Bash', over)]);
  const el = await shown();
  expect(el.classList.contains('quiet')).toBe(true);
  expect(el.textContent).toContain('Calm Otter wants to run Bash');
  expect(el.textContent).toContain(words);
  expect(within(el).queryByRole('button')).toBeNull();
  expect(within(el).queryByRole('textbox')).toBeNull();
});
