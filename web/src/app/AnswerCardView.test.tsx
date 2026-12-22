import { act, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { AnswerCard } from './answerCard';
import { SLOW_TIMEOUT_MS } from './api';
import { silentStation } from './testRelay';
import { AnswerCardView } from './ConversationView';

afterEach(() => {
  vi.useRealTimers();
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
