import type { Terminal } from '@xterm/xterm';
import { expect, it } from 'vitest';
import { typedInput } from './typedInput';

it('sends everything when xterm.js has no event that marks input', () => {
  let data: (d: string) => void = () => {};
  const term = { _core: {}, onData: (fn: typeof data) => void (data = fn), onBinary: () => {} };
  const sent: string[] = [];
  typedInput(term as unknown as Terminal, () => true, (d) => sent.push(d));
  data('ahoy');
  expect(sent).toEqual(['ahoy']);
});
