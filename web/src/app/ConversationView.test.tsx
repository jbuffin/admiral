import { render, screen } from '@testing-library/preact';
import { expect, test } from 'vitest';
import type { Item } from './api';
import { ConversationView } from './ConversationView';

const items: Item[] = [
  { id: 'u1', kind: 'user', text: 'Do the thing' },
  { id: 'x1', kind: 'interrupted', text: 'Interrupted', at: '2026-01-02T14:02:00Z' },
  { id: 'a1', kind: 'assistant', text: 'Back again' },
];

test('a ship conversation shows an interrupted item as a divider with its time', () => {
  render(<ConversationView conv={{ state: 'ok', items, more: false }} harness="claude" working={false} card={{ kind: 'none' }} session="calm-otter" loadOlder={() => {}} />);
  const divider = screen.getByRole('separator');
  expect(divider.textContent).toMatch(/^Interrupted · \S+/);
  expect(document.body.textContent).toContain('Back again');
});

const view = (list: Item[]) => render(<ConversationView conv={{ state: 'ok', items: list, more: false }} harness="claude" working={false} card={{ kind: 'none' }} session="calm-otter" loadOlder={() => {}} />);

test('a user and an assistant message each show a time under their text', () => {
  const { container } = view([
    { id: 'u1', kind: 'user', text: 'Do the thing', at: '2026-01-02T14:02:00Z' },
    { id: 'a1', kind: 'assistant', text: 'Done **now**', at: '2026-01-02T14:03:00Z' },
  ]);
  for (const [cls, at, body] of [['user', '2026-01-02T14:02:00Z', '.msg-text'], ['assistant', '2026-01-02T14:03:00Z', '.md']] as const) {
    const bubble = container.querySelector(`.msg.${cls}`) as HTMLElement;
    const time = bubble.querySelector('time.msg-time') as HTMLTimeElement;
    expect(time.getAttribute('datetime')).toBe(at);
    expect(time.textContent?.trim()).not.toBe('');
    expect(bubble.querySelector(body)).not.toBeNull();
    expect(bubble.lastElementChild).toBe(time);
    expect(time.compareDocumentPosition(bubble.querySelector(body)!) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  }
});

test('a message with no time shows no time element', () => {
  const { container } = view([{ id: 'u1', kind: 'user', text: 'Do the thing' }, { id: 'a1', kind: 'assistant', text: 'Back again' }]);
  expect(container.querySelector('.msg')).not.toBeNull();
  expect(container.querySelector('time')).toBeNull();
});

test('a tool call and a notice show no message time', () => {
  const { container } = view([
    { id: 't1', kind: 'tool_call', at: '2026-01-02T14:02:00Z', tool: { name: 'Bash', summary: 'ls', done: true } },
    { id: 'n1', kind: 'notice', text: 'Heads up', at: '2026-01-02T14:02:00Z' },
  ]);
  expect(container.querySelector('time.msg-time')).toBeNull();
});

const local = (h: number, m: number, sec = 0) => new Date(2026, 0, 2, h, m, sec).toISOString();
const timesOf = (container: Element) => [...container.querySelectorAll('time.msg-time')].map((t) => t.getAttribute('datetime'));

test('assistant messages seconds apart show one time, on the last', () => {
  const { container } = view([
    { id: 'a1', kind: 'assistant', text: 'one', at: local(10, 0, 0) },
    { id: 'a2', kind: 'assistant', text: 'two', at: local(10, 0, 10) },
    { id: 'a3', kind: 'assistant', text: 'three', at: local(10, 0, 20) },
  ]);
  expect(timesOf(container)).toEqual([local(10, 0, 20)]);
  expect(container.querySelectorAll('.msg.assistant')[2].querySelector('time.msg-time')).not.toBeNull();
});

test('a tool call between two assistant messages leaves them one group', () => {
  const { container } = view([
    { id: 'a1', kind: 'assistant', text: 'one', at: local(10, 0) },
    { id: 't1', kind: 'tool_call', at: local(10, 1), tool: { name: 'Bash', summary: 'ls', done: true } },
    { id: 'a2', kind: 'assistant', text: 'two', at: local(10, 2) },
  ]);
  expect(timesOf(container)).toEqual([local(10, 2)]);
});
