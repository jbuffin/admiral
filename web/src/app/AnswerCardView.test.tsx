import { act, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { AnswerCard } from './answerCard';
import { SLOW_TIMEOUT_MS, type Item, type Ship } from './api';
import { ships } from './shipsLink';
import { silentStation } from './testRelay';
import { AnswerCardView } from './ConversationView';

afterEach(() => {
  vi.useRealTimers();
  ships.value = [];
  vi.unstubAllGlobals();
});

const permission = (reason: string): AnswerCard => ({ kind: 'permission', tool: 'Bash', reason });

function stub(status: number, error = 'refused') {
  const calls: { path: string; body: string }[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string, init: RequestInit = {}) => {
    calls.push({ path, body: String(init.body ?? '') });
    return new Response(status < 300 ? '{}' : JSON.stringify({ error }), { status });
  }));
  return calls;
}

test('one tap on Allow once posts one answer for the card and keeps the card, busy, until the ship moves on', async () => {
  const calls = stub(200);
  render(<AnswerCardView card={permission('allow-one')} ship={{ session: 'card-ok' }} openTerminal={() => undefined} />);

  const allow = screen.getByRole('button', { name: 'Allow once' });
  fireEvent.click(allow);
  fireEvent.click(allow);
  await waitFor(() => expect(allow.getAttribute('aria-busy')).toBe('true'));

  expect(calls).toHaveLength(1);
  expect(calls[0].path).toBe('/api/v1/ships/card-ok/answer');
  expect(JSON.parse(calls[0].body)).toEqual({ card: 'permission', reason: 'allow-one', choice: 'allow' });
  expect(screen.getByText('Bash needs your permission')).toBeTruthy();
});

test('an answer the server refuses clears the card, and the next prompt shows its own', async () => {
  stub(409);
  const { rerender } = render(<AnswerCardView card={permission('refused-1')} ship={{ session: 'card-refused' }} openTerminal={() => undefined} />);

  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  await waitFor(() => expect(screen.queryByText('Bash needs your permission')).toBeNull());

  rerender(<AnswerCardView card={permission('refused-2')} ship={{ session: 'card-refused' }} openTerminal={() => undefined} />);
  expect(screen.getByText('Bash needs your permission')).toBeTruthy();
});

test('an answer refused as the terminal’s says why and keeps the card', async () => {
  const code = 'answer_in_terminal';
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const posts: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (_path: string, init: RequestInit) => {
    posts.push(String(init.body));
    return posts.length > 1 ? new Response('{}') : new Response(JSON.stringify({ error: 'several prompts are open', code }), { status: 409 });
  }));
  const openTerminal = vi.fn();
  render(<AnswerCardView card={permission(`kept-${code}`)} ship={{ session: `card-kept-${code}` }} openTerminal={openTerminal} />);

  fireEvent.click(screen.getByRole('button', { name: 'Allow once' }));
  // Past the spinner's minimum.
  await act(async () => void (await vi.advanceTimersByTimeAsync(3000)));
  expect(screen.getByRole('alert').textContent).toBe('several prompts are open');
  fireEvent.click(screen.getByRole('button', { name: 'Open terminal' }));
  expect(openTerminal).toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Allow once' }));
  await act(async () => void (await vi.advanceTimersByTimeAsync(0)));

  expect(posts).toEqual([posts[0], posts[0]]);
  expect(screen.queryByRole('alert')).toBeNull();
});

const station = 'b'.repeat(32);
const tick = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const bash = (done: boolean, approving: boolean) => ({ id: 'c1', kind: 'tool_call' as const, tool: { name: 'Bash', done, approving } });
const asking = (call?: ReturnType<typeof bash>): AnswerCard => ({ kind: 'permission', tool: 'Bash', reason: 'notification:permission_prompt', call });

/** Refuses every answer with `status`, then serves each conversation read from `reads`: the items, or a failed read. */
function failing(status: number, error: string, reads: (ReturnType<typeof bash>[] | 'offline')[] = []) {
  const posts: string[] = [];
  const reply = (code: number, body: object) => new Response(JSON.stringify(body), { status: code });
  vi.stubGlobal('fetch', vi.fn(async (path: string, init: RequestInit = {}) => {
    if (init.method === 'POST') {
      posts.push(path);
      return reply(status, { error });
    }
    const read = reads.shift();
    return read && read !== 'offline' ? reply(200, { state: 'ok', items: read }) : reply(502, {});
  }));
  return posts;
}

const allowOnce = () => screen.getByRole('button', { name: 'Allow once' }) as HTMLButtonElement;

test.each([
  [502, 'Outpost is offline'],
  [504, 'Outpost did not answer in time'],
])('an answer that gets %i from another station says why and keeps the card, without offering the answer again', async (status, error) => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const posts = failing(status, error);
  render(<AnswerCardView card={asking(bash(false, true))} ship={{ station, session: `card-away-${status}` }} openTerminal={() => undefined} />);

  fireEvent.click(allowOnce());
  await tick(3000);
  fireEvent.click(allowOnce());

  expect(screen.getByRole('alert').textContent).toBe(error);
  expect(screen.getByText('Bash needs your permission')).toBeTruthy();
  expect(allowOnce().disabled).toBe(true);
  expect(posts).toEqual([`/api/v1/stations/${station}/ships/card-away-${status}/answer`]);
});

test.each([
  ['still waiting', [[bash(false, true)]], false],
  ['still waiting, once the station can be read again', ['offline' as const, [bash(false, true)]], false],
  ['already run', [[bash(true, false)]], true],
  ['no longer asking', [[bash(false, false)]], true],
])('after a failed answer, a read showing the call %s decides whether it can be answered again', async (name, reads, disabled) => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const posts = failing(502, 'Outpost is offline', [...reads]);
  render(<AnswerCardView card={asking(bash(false, true))} ship={{ station, session: `card-read-${name}` }} />);

  fireEvent.click(allowOnce());
  await screen.findByRole('alert');
  await tick(0);
  // Past the spinner's minimum and short of the first read.
  await tick(2000);
  expect(allowOnce().disabled).toBe(true);
  await tick(10_000);
  expect(allowOnce().disabled).toBe(disabled);
  fireEvent.click(allowOnce());
  await tick(0);

  expect(posts).toHaveLength(disabled ? 1 : 2);
});

test("an answer to another station's approval outwaits the relay, and names the station that did not answer", async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const relayGivesUp = silentStation();
  render(<AnswerCardView card={asking()} ship={{ station, session: 'card-slow' }} />);

  fireEvent.click(allowOnce());
  await tick(SLOW_TIMEOUT_MS);
  relayGivesUp('Outpost did not answer in time');

  expect((await screen.findByRole('alert')).textContent).toBe('Outpost did not answer in time');
});

test('a call that stops asking before the failure comes back is not offered again', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  failing(502, 'Outpost is offline', [[bash(false, false)]]);
  const ship = { station, session: 'card-moved-on' };
  const view = render(<AnswerCardView card={asking(bash(false, true))} ship={ship} />);

  fireEvent.click(allowOnce());
  view.rerender(<AnswerCardView card={asking(bash(false, false))} ship={ship} />);
  await tick(0);
  await tick(10_000);

  expect(allowOnce().disabled).toBe(true);
});

test('a failed answer to a prompt that names no call is not offered again, and the terminal is', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  failing(502, 'Outpost is offline', [[bash(false, true)]]);
  const openTerminal = vi.fn();
  render(<AnswerCardView card={asking()} ship={{ station, session: 'card-no-call' }} openTerminal={openTerminal} />);

  fireEvent.click(allowOnce());
  await tick(0);
  await tick(10_000);

  expect(allowOnce().disabled).toBe(true);
  fireEvent.click(screen.getByRole('button', { name: 'Open terminal' }));
  expect(openTerminal).toHaveBeenCalledTimes(1);
});

test('a prompt Admiral cannot answer shows the terminal card, and its button opens the terminal', () => {
  const openTerminal = vi.fn();
  render(<AnswerCardView card={{ kind: 'terminal' }} ship={{ session: 'card-terminal' }} openTerminal={openTerminal} />);

  expect(screen.getByText('Answer this in the terminal')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Open terminal' }));
  expect(openTerminal).toHaveBeenCalledTimes(1);
});

test('a session that has not started names its folder as plain text, and Open terminal opens the terminal and sends nothing', () => {
  const fetchSpy = vi.fn();
  vi.stubGlobal('fetch', fetchSpy);
  const openTerminal = vi.fn();
  render(<AnswerCardView card={{ kind: 'not_started', dir: '/work/my_repo_*x*' }} ship={{ session: 'card-not-started' }} openTerminal={openTerminal} />);

  expect(screen.getByText('/work/my_repo_*x*')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Open terminal' }));
  expect(openTerminal).toHaveBeenCalledTimes(1);
  expect(fetchSpy).not.toHaveBeenCalled();
});

test('a terminal card for a Copilot question says why under its title', () => {
  const why = "This question has a shape Admiral can't show yet";
  render(<AnswerCardView card={{ kind: 'terminal', why }} ship={{ session: 'card-why' }} openTerminal={() => undefined} />);

  expect(screen.getByText('Answer this in the terminal')).toBeTruthy();
  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getByRole('button', { name: 'Open terminal' })).toBeTruthy();
});

test('a terminal card with no why shows only its title and button', () => {
  render(<AnswerCardView card={{ kind: 'terminal' }} ship={{ session: 'card-no-why' }} openTerminal={() => undefined} />);

  expect(screen.getByText('Answer this in the terminal')).toBeTruthy();
  expect(screen.queryByRole('alert')).toBeNull();
});

// The answer path over the ship's UI server: the feedback box, the answer body and the outcomes.
type Call = Item;
const serverCall = (over: { id?: string; answerable?: boolean; done?: boolean; approving?: boolean; extra?: object } = {}): Call => ({
  id: over.id ?? 'toolu_1',
  kind: 'tool_call',
  tool: { name: 'Bash', done: over.done ?? false, approving: over.approving ?? true, answerable: over.answerable ?? true, ...over.extra },
});
const copilotAsking = (call?: Call): AnswerCard => ({ kind: 'permission', tool: 'Bash', reason: 'notification:permission_prompt', call });
const feedbackBox = () => screen.queryByRole('textbox', { name: /^Reason for denying/ }) as HTMLTextAreaElement | null;
const typeFeedback = (text: string) => {
  expect(feedbackBox(), 'the feedback box').not.toBeNull();
  fireEvent.input(feedbackBox()!, { target: { value: text } });
};
const view = (card: AnswerCard, session: string) => <AnswerCardView card={card} ship={{ session }} openTerminal={() => undefined} />;

/** Answers every POST with `reply`, and records the parsed bodies. */
function answers(reply: object, status = 200) {
  const bodies: Record<string, unknown>[] = [];
  vi.stubGlobal('fetch', vi.fn(async (_path: string, init: RequestInit = {}) => {
    if (init.method === 'POST') bodies.push(JSON.parse(String(init.body)));
    return new Response(JSON.stringify(reply), { status });
  }));
  return bodies;
}

test.each([
  ['the server holds a handle for the call', copilotAsking(serverCall()), true],
  ['the call is not answerable', copilotAsking(serverCall({ answerable: false })), false],
  ['the call is done', copilotAsking(serverCall({ done: true })), false],
  ['the card names no call', copilotAsking(), false],
])('the feedback box shows only when the server can take it: %s', (_name, card, shown) => {
  render(view(card, 'card-box'));

  expect(feedbackBox() !== null).toBe(shown);
  if (shown) expect(feedbackBox()!.getAttribute('maxlength')).toBe('2000');
});

test.each([
  ['with a handle', serverCall()],
  ['without one', serverCall({ answerable: false })],
])('the card offers only Allow once and Deny, never an approval for the session, even when the prompt could offer one, %s', (_name, call) => {
  const offering = serverCall({ answerable: call.tool!.answerable, extra: { canOfferSessionApproval: true } });
  render(view(copilotAsking(offering), 'card-no-session'));

  expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Allow once', 'Deny']);
  expect(screen.queryByText(/always|for (the|this) session/i)).toBeNull();
});

test('an answer for a card with a call names the call by id, with or without the server path', async () => {
  const bodies = answers({ answered: true, sent: 'keys' });
  render(view(copilotAsking(serverCall({ id: 'toolu_keys', answerable: false })), 'card-item'));

  fireEvent.click(allowOnce());
  await waitFor(() => expect(bodies).toHaveLength(1));

  expect(bodies[0]).toEqual({ card: 'permission', reason: 'notification:permission_prompt', choice: 'allow', item: 'toolu_keys' });
});

test('Deny sends the typed feedback trimmed, and nothing when there is none', async () => {
  const bodies = answers({ answered: true, sent: 'server' });
  const { unmount } = render(view(copilotAsking(serverCall({ id: 'toolu_fb' })), 'card-deny-fb'));

  typeFeedback('  Use rg, not grep.  \n');
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toEqual({ card: 'permission', reason: 'notification:permission_prompt', choice: 'deny', item: 'toolu_fb', feedback: 'Use rg, not grep.' });
  unmount();

  render(view(copilotAsking(serverCall({ id: 'toolu_fb' })), 'card-deny-blank'));
  typeFeedback('   \n ');
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  await waitFor(() => expect(bodies).toHaveLength(2));
  expect(bodies[1]).toEqual({ card: 'permission', reason: 'notification:permission_prompt', choice: 'deny', item: 'toolu_fb' });
});

test('Allow once never sends the feedback, even with text typed', async () => {
  const bodies = answers({ answered: true, sent: 'server' });
  render(view(copilotAsking(serverCall({ id: 'toolu_allow' })), 'card-allow-fb'));

  typeFeedback('this should stay home');
  fireEvent.click(allowOnce());
  await waitFor(() => expect(bodies).toHaveLength(1));

  expect(bodies[0]).toEqual({ card: 'permission', reason: 'notification:permission_prompt', choice: 'allow', item: 'toolu_allow' });
});

const terminalAnswered = { answered: false, outcome: 'answered_in_terminal' };

test('a prompt the terminal answered first says so and offers nothing more, also when the call stops asking', async () => {
  answers(terminalAnswered);
  const call = serverCall({ id: 'toolu_t1' });
  const { rerender } = render(view(copilotAsking(call), 'card-terminal-won'));

  fireEvent.click(allowOnce());
  expect((await screen.findByRole('status')).textContent).toBe('Answered in the terminal');
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull();

  // The terminal's answer closes the call; the ship is still needs_you, and the card loses its call and its key.
  rerender(view(copilotAsking(), 'card-terminal-won'));
  expect(screen.getByText('Answered in the terminal')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();

  rerender(view(copilotAsking(serverCall({ id: 'toolu_t1', done: true, approving: false, answerable: false })), 'card-terminal-won'));
  expect(screen.getByText('Answered in the terminal')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
});

test('a different call that becomes the prompt after the terminal answered is offered fresh', async () => {
  answers(terminalAnswered);
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_t1' })), 'card-next'));

  fireEvent.click(allowOnce());
  await screen.findByText('Answered in the terminal');
  rerender(view(copilotAsking(), 'card-next'));
  rerender(view(copilotAsking(serverCall({ id: 'toolu_t2' })), 'card-next'));

  expect(screen.queryByText('Answered in the terminal')).toBeNull();
  expect(allowOnce().disabled).toBe(false);
  expect(feedbackBox()).not.toBeNull();
});

test('an answer the keys sent after the server could not says why in one muted line, and that the feedback was not sent', async () => {
  answers({ answered: true, sent: 'keys', fallback: 'the prompt handle was closed' });
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_f1' })), 'card-fallback'));

  typeFeedback('Use rg');
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  const line = await screen.findByText(/the prompt handle was closed/);
  expect(line.className).toContain('muted');
  expect(line.textContent).toMatch(/feedback wasn't sent/);

  // The keys answered, so the call stops asking and the card loses it; the line stays.
  rerender(view(copilotAsking(), 'card-fallback'));
  expect(screen.getByText(/the prompt handle was closed/)).toBeTruthy();
});

test('a fallback without feedback typed does not mention feedback', async () => {
  answers({ answered: true, sent: 'keys', fallback: 'the prompt handle was closed' });
  render(view(copilotAsking(serverCall({ id: 'toolu_f2' })), 'card-fallback-plain'));

  fireEvent.click(allowOnce());
  const line = await screen.findByText(/the prompt handle was closed/);

  expect(line.textContent).not.toMatch(/feedback/i);
});

test('an answer with neither outcome nor fallback leaves the card busy until the ship moves on, as before', async () => {
  const bodies = answers({ answered: true });
  render(view(copilotAsking(serverCall({ id: 'toolu_old' })), 'card-old-station'));

  fireEvent.click(allowOnce());
  await waitFor(() => expect(bodies).toHaveLength(1));
  await waitFor(() => expect(allowOnce().getAttribute('aria-busy')).toBe('true'));

  expect(screen.queryByText('Answered in the terminal')).toBeNull();
  expect(screen.queryByText(/Sent as keys/)).toBeNull();
  expect(screen.getByText('Bash needs your permission')).toBeTruthy();
});

test('while an answer is in flight the box and its text stay, disabled, though the handle closes', async () => {
  let settle: (r: Response) => void = () => undefined;
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((resolve) => (settle = resolve))));
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_fl' })), 'card-flight'));

  typeFeedback('Use rg');
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  rerender(view(copilotAsking(serverCall({ id: 'toolu_fl', answerable: false })), 'card-flight'));

  expect(feedbackBox()).not.toBeNull();
  expect(feedbackBox()!.value).toBe('Use rg');
  expect(feedbackBox()!.disabled).toBe(true);
  await act(async () => settle(new Response('{}', { status: 200 })));
});

test('after a failed answer the typed feedback is kept while the box is still shown', async () => {
  answers({ error: 'Outpost is offline' }, 502);
  render(view(copilotAsking(serverCall({ id: 'toolu_kept' })), 'card-kept'));

  typeFeedback('Use rg');
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  await screen.findByRole('alert');

  expect(feedbackBox()!.value).toBe('Use rg');
});

test('a later prompt that names no call is offered again after the answered one is gone', async () => {
  answers(terminalAnswered);
  ships.value = listed('card-later', 'needs_you');
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_t1' })), 'card-later'));

  fireEvent.click(allowOnce());
  await screen.findByText('Answered in the terminal');
  ships.value = listed('card-later', 'underway');
  rerender(view({ kind: 'none' }, 'card-later'));
  ships.value = listed('card-later', 'needs_you');
  rerender(view(copilotAsking(), 'card-later'));

  expect(screen.queryByText('Answered in the terminal')).toBeNull();
  expect(allowOnce().disabled).toBe(false);
});

test('a card that loses its call while the answer is in flight stays as it was, and sends nothing more', async () => {
  const fetchSpy = vi.fn(() => new Promise<Response>(() => undefined));
  vi.stubGlobal('fetch', fetchSpy);
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_lost', extra: { input: 'rm -rf build' } })), 'card-lost-call'));

  fireEvent.click(allowOnce());
  rerender(view({ kind: 'permission', tool: '', reason: 'notification:permission_prompt' }, 'card-lost-call'));

  await waitFor(() => expect(allowOnce().getAttribute('aria-busy')).toBe('true'));
  expect(screen.getByText('Bash needs your permission')).toBeTruthy();
  expect(screen.getByText('rm -rf build')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));
  expect(fetchSpy).toHaveBeenCalledTimes(1);
});

test('a prompt with another reason that names no call is not taken for the answered one', async () => {
  const bodies = answers({ answered: true });
  const card = (tool: string, call?: Item): AnswerCard => ({ kind: 'permission', tool, reason: `permission:${tool}`, call });
  const { rerender } = render(view(card('Bash', serverCall({ id: 'toolu_a', answerable: false })), 'card-reason'));

  fireEvent.click(allowOnce());
  await waitFor(() => expect(bodies).toHaveLength(1));
  rerender(view(card('Edit'), 'card-reason'));
  expect(screen.getByText('Edit needs your permission')).toBeTruthy();
  fireEvent.click(allowOnce());

  await waitFor(() => expect(bodies).toHaveLength(2));
  expect(bodies[1]).toMatchObject({ reason: 'permission:Edit' });
});

test('a late failure for an earlier prompt does not unlock the answer in flight for the next one', async () => {
  const settles: ((r: Response) => void)[] = [];
  const fetchSpy = vi.fn(() => new Promise<Response>((resolve) => settles.push(resolve)));
  vi.stubGlobal('fetch', fetchSpy);
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_a' })), 'card-late'));

  fireEvent.click(allowOnce());
  rerender(view(copilotAsking(serverCall({ id: 'toolu_b' })), 'card-late'));
  fireEvent.click(allowOnce());
  // A bare object reads in microtasks only, all drained by the next timer turn.
  await act(async () => {
    settles[0]({ ok: false, status: 409, text: async () => '{}' } as Response);
    await new Promise((resolve) => setTimeout(resolve));
  });
  fireEvent.click(allowOnce());

  expect(fetchSpy).toHaveBeenCalledTimes(2);
});

test('an answer Copilot did not confirm says to check the terminal and offers nothing more, until another call asks', async () => {
  answers({ answered: false, outcome: 'unconfirmed' });
  const line = "Sent, but Copilot didn't confirm it. Check the terminal.";
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_u1' })), 'card-unconfirmed'));

  fireEvent.click(allowOnce());
  expect((await screen.findByText(line)).className).toContain('muted');
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
  expect(screen.getByRole('alert').textContent).toBe(line);
  expect(screen.getByRole('button', { name: 'Open terminal' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull();

  rerender(view(copilotAsking(), 'card-unconfirmed'));
  expect(screen.getByText(line)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();

  rerender(view(copilotAsking(serverCall({ id: 'toolu_u2' })), 'card-unconfirmed'));
  expect(screen.queryByText(line)).toBeNull();
  expect(allowOnce().disabled).toBe(false);
});

test('typed feedback that the keys dropped, with no reason given, is said not to have been sent', async () => {
  answers({ answered: true, sent: 'keys' });
  render(view(copilotAsking(serverCall({ id: 'toolu_dropped' })), 'card-dropped'));

  typeFeedback('Use rg');
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));

  expect((await screen.findByText("Sent as keys; your feedback wasn't sent.")).className).toContain('muted');
});

/** Holds every POST open until the test settles it. */
function pendingPosts() {
  const settles: ((status: number, reply?: object) => Promise<void>)[] = [];
  const fetchSpy = vi.fn(
    () =>
      new Promise<Response>((resolve) => {
        settles.push((status, reply = {}) =>
          act(async () => {
            // A bare object reads in microtasks only, all drained by the next timer turn.
            resolve({ ok: status < 300, status, text: async () => JSON.stringify(reply) } as Response);
            await new Promise((r) => setTimeout(r));
          }),
        );
      }),
  );
  vi.stubGlobal('fetch', fetchSpy);
  return { fetchSpy, settles };
}

test('a card mounted again while its answer is in flight stays busy and sends no second one', async () => {
  const { fetchSpy, settles } = pendingPosts();
  const card = copilotAsking(serverCall({ id: 'toolu_r1' }));
  const first = render(view(card, 'card-remount-flight'));
  fireEvent.click(allowOnce());
  first.unmount();

  render(view(card, 'card-remount-flight'));
  fireEvent.click(allowOnce());

  expect(allowOnce().getAttribute('aria-busy')).toBe('true');
  expect(fetchSpy).toHaveBeenCalledTimes(1);
  await settles[0](200, { answered: false, outcome: 'unconfirmed' });
  expect(screen.getByText(/didn't confirm it/)).toBeTruthy();
});

test.each([
  ['with its call', copilotAsking(serverCall({ id: 'toolu_r2' }))],
  ['before the conversation names the call again', copilotAsking()],
])('a card mounted again after its outcome, %s, still says it and offers nothing', async (name, again) => {
  answers({ answered: false, outcome: 'unconfirmed' });
  const session = `card-remount-${name}`;
  const first = render(view(copilotAsking(serverCall({ id: 'toolu_r2' })), session));
  fireEvent.click(allowOnce());
  await screen.findByText(/didn't confirm it/);
  first.unmount();

  render(view(again, session));

  expect(screen.getByText(/didn't confirm it/)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
});

const listed = (session: string, status: Ship['status']) => [{ session, status, reason: 'notification:permission_prompt', crew: [] } as unknown as Ship];

test('an outcome is forgotten once the ship stops needing you, seen or not by the card', async () => {
  answers(terminalAnswered);
  ships.value = listed('card-forgotten', 'needs_you');
  const first = render(view(copilotAsking(serverCall({ id: 'toolu_r3' })), 'card-forgotten'));
  fireEvent.click(allowOnce());
  await screen.findByText('Answered in the terminal');
  first.unmount();

  ships.value = listed('card-forgotten', 'underway');
  ships.value = listed('card-forgotten', 'needs_you');
  render(view(copilotAsking(), 'card-forgotten'));

  expect(screen.queryByText('Answered in the terminal')).toBeNull();
  expect(allowOnce().disabled).toBe(false);
});

test('feedback typed before the handle closed is said not to have been sent', async () => {
  answers({ answered: true, sent: 'keys' });
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_closed' })), 'card-closed'));

  typeFeedback('Use rg');
  rerender(view(copilotAsking(serverCall({ id: 'toolu_closed', answerable: false })), 'card-closed'));
  fireEvent.click(screen.getByRole('button', { name: 'Deny' }));

  expect(await screen.findByText("Sent as keys; your feedback wasn't sent.")).toBeTruthy();
});

test.each([
  ['the next call', 'card-late-call', 'card-late-call'],
  ['another ship', 'card-late-from', 'card-late-to'],
])('a late failure does not land on %s', async (_name, from, to) => {
  const { settles } = pendingPosts();
  const { rerender } = render(view(copilotAsking(serverCall({ id: `toolu_${from}_a` })), from));
  fireEvent.click(allowOnce());
  rerender(view(copilotAsking(serverCall({ id: `toolu_${from}_b` })), to));

  await settles[0](502, { error: 'Outpost is offline' });

  expect(screen.queryByRole('alert')).toBeNull();
  expect(allowOnce().disabled).toBe(false);
});

test('a refusal that arrives after the card lost its call clears the card', async () => {
  const { settles } = pendingPosts();
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_409' })), 'card-409-lost'));
  fireEvent.click(allowOnce());
  rerender(view(copilotAsking(), 'card-409-lost'));

  await settles[0](409, { error: 'refused' });

  expect(screen.queryByText('Bash needs your permission')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();
});

test("one ship's outcome is not shown on another ship's card that names no call", async () => {
  answers(terminalAnswered);
  const { rerender } = render(view(copilotAsking(serverCall({ id: 'toolu_s1' })), 'card-ship-1'));
  fireEvent.click(allowOnce());
  await screen.findByText('Answered in the terminal');

  rerender(view(copilotAsking(), 'card-ship-2'));

  expect(screen.queryByText('Answered in the terminal')).toBeNull();
  expect(allowOnce().disabled).toBe(false);
});

test('a refused prompt that names no call does not hide the next one once the pane has moved on', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const posts = answers({ error: 'refused' }, 409);
  const at = (reason: string) => [{ session: 'card-moved-on', status: 'needs_you', reason, crew: [] } as unknown as Ship];
  ships.value = at('notification:permission_prompt');
  const { rerender } = render(view(copilotAsking(), 'card-moved-on'));
  fireEvent.click(allowOnce());
  await tick(0);
  expect(screen.queryByRole('button', { name: 'Allow once' })).toBeNull();

  ships.value = at('bell');
  rerender(view({ kind: 'terminal' }, 'card-moved-on'));
  ships.value = at('notification:permission_prompt');
  rerender(view(copilotAsking(), 'card-moved-on'));
  // Past the first tap's spinner minimum.
  await tick(2000);

  expect(allowOnce().disabled).toBe(false);
  fireEvent.click(allowOnce());
  expect(posts).toHaveLength(2);
});

test("a boat's outcome lasts while the boat needs you, whatever its ship does", async () => {
  answers(terminalAnswered);
  const crewed = (ship: Ship['status'], boat: string) => [{ session: 'card-boat', status: ship, crew: [{ name: 'mate', status: boat, reason: 'notification:permission_prompt' }] } as unknown as Ship];
  const card = <AnswerCardView card={copilotAsking(serverCall({ id: 'toolu_boat' }))} ship={{ session: 'card-boat' }} crew="mate" />;
  ships.value = crewed('needs_you', 'needs_you');
  const first = render(card);
  fireEvent.click(allowOnce());
  await screen.findByText('Answered in the terminal');
  first.unmount();

  ships.value = crewed('underway', 'needs_you');
  const second = render(card);
  expect(screen.getByText('Answered in the terminal')).toBeTruthy();
  second.unmount();

  ships.value = crewed('needs_you', 'underway');
  render(card);
  expect(screen.queryByText('Answered in the terminal')).toBeNull();
});

test('a failed answer is still checked, and offered again, after the card is mounted again', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const posts = failing(502, 'Outpost is offline', [[bash(false, true)]]);
  const ship = { station, session: 'card-remount-held' };
  const first = render(<AnswerCardView card={asking(bash(false, true))} ship={ship} />);
  fireEvent.click(allowOnce());
  await screen.findByRole('alert');
  first.unmount();

  render(<AnswerCardView card={asking(bash(false, true))} ship={ship} />);
  // Past the spinner's minimum and short of the first read.
  await tick(2000);
  expect(allowOnce().disabled).toBe(true);
  await tick(10_000);
  fireEvent.click(allowOnce());
  await tick(0);

  expect(posts).toHaveLength(2);
});
