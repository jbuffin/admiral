// A wake's first prompt shows AdmiralBot's words as AdmiralBot's card, between what Admiral wrote around them.
import { render, screen } from '@testing-library/preact';
import { expect, test } from 'vitest';
import type { Item } from './api';
import { ConversationView } from './ConversationView';

type Part = { text: string; from?: 'admiralbot' };

const at = new Date(2026, 0, 2, 10, 0).toISOString();
const view = (...parts: Part[]) => {
  const item = { id: 'u1', kind: 'user', text: parts.map((p) => p.text).join('\n\n'), parts, at } as Item;
  return render(<ConversationView conv={{ state: 'ok', items: [item], more: false }} harness="claude" working={false} card={{ kind: 'none' }} ship={{ session: 'calm-otter' }} loadOlder={() => {}} />);
};
// Every card and bubble on the page, in the order a person reads them.
const drawn = (container: Element) => [...container.querySelectorAll('.msg.user, .msg.from-admiralbot')];
const kinds = (container: Element) => drawn(container).map((d) => (d.matches('.from-admiralbot') ? 'AdmiralBot' : 'mine'));
const timesIn = (el: Element) => [...el.querySelectorAll('time.msg-time')].map((t) => t.getAttribute('datetime'));

const resume = '/commodore resume run-7';
const words = 'Rebase on **main** first.';
const after = 'You are Admiral ship Saltpaw, woken for round 1.';
const bot: Part = { text: words, from: 'admiralbot' };

test('a wake’s first prompt reads as a bubble, AdmiralBot’s card, then a bubble', () => {
  const { container } = view({ text: resume }, bot, { text: after });
  expect(kinds(container)).toEqual(['mine', 'AdmiralBot', 'mine']);
  const [first, card, last] = drawn(container);
  expect(first.textContent).toBe(resume);
  expect(last.textContent).toContain(after);
  expect(card.textContent).toContain('AdmiralBot');
  expect(card.querySelector('img')?.getAttribute('src')).toBe('/favicon.svg');
  expect(card.querySelector('strong')?.textContent).toBe('main');
  expect(screen.getAllByText('main')).toHaveLength(1);
  expect(container.textContent?.split(after)).toHaveLength(2);
});

test('the prompt shows its time once, on its last part', () => {
  const { container } = view({ text: resume }, bot, { text: after });
  expect(timesIn(container)).toEqual([at]);
  expect(drawn(container).map(timesIn)).toEqual([[], [], [at]]);
});

test('a wake with no resume text opens with AdmiralBot’s card', () => {
  const { container } = view(bot, { text: after });
  expect(kinds(container)).toEqual(['AdmiralBot', 'mine']);
});

test('a prompt that ends with AdmiralBot’s words shows its time on the card', () => {
  const { container } = view({ text: resume }, bot);
  expect(kinds(container)).toEqual(['mine', 'AdmiralBot']);
  expect(timesIn(container)).toEqual([at]);
  expect(timesIn(drawn(container)[1])).toEqual([at]);
});
