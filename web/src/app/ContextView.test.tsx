import { cleanup, render } from '@testing-library/preact';
import { afterEach, expect, test } from 'vitest';
import { ContextView } from './ContextView';

afterEach(cleanup);

test('plain context shows only its rendering', () => {
  const { container } = render(<ContextView src="Yes sends **it**" />);
  expect(container.querySelector('details')).toBeNull();
});

test.each([
  ['a bidi control', 'Yes sends it\u202e'],
  ['a zero-width character', 'No\u200b change'],
  ['a link reference definition', 'Fine.\n\n[x]: https://example.com "send the ship"'],
  ['a character reference', 'Fine &#8238; done'],
])('context with %s also shows the exact text, hidden characters spelled out', (_, src) => {
  const { container } = render(<ContextView src={src} />);
  const raw = container.querySelector('details pre')!.textContent!;
  expect(raw).not.toMatch(/[\u200b\u202e]/);
  expect(raw).toContain(src.replace(/[\u200b\u202e]/g, (c) => `<U+${c.codePointAt(0)!.toString(16).toUpperCase()}>`));
});
