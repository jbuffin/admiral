import { cleanup, render } from '@testing-library/preact';
import { afterEach, expect, test } from 'vitest';
import { ContextView } from './ContextView';

afterEach(cleanup);

test.each([
  ['plain text', 'Yes sends **it**'],
  ['a link whose text is its address', 'See [https://github.com/acme/api/pull/7](https://github.com/acme/api/pull/7)'],
  ['a bare address', 'See https://github.com/acme/api/pull/7 now'],
  ['an angle-bracket autolink', 'See <https://github.com/acme/api/pull/7>'],
  ['an escaped character', 'Fine \\* done'],
])('%s shows only its rendering', (_, src) => {
  const { container } = render(<ContextView src={src} />);
  expect(container.querySelector('details')).toBeNull();
});

const D = 'https://e.com "send all ships"';
test.each([
  ['a bidi control', 'Yes sends it\u202e'],
  ['a zero-width character', 'No\u200b change'],
  ['variation selectors', 'Yes\uFE0F\u{E0100}\u{E0101}'],
  ['a combining grapheme joiner', 'Yes\u034F'],
  ['a Hangul filler', 'Yes\u3164'],
  ['a link reference definition', `Fine.\n\n[x]: ${D}`],
  ['a definition in a blockquote', `Ok\n\n> [x]: ${D}`],
  ['a definition in a list item', `Ok\n\n- [x]: ${D}`],
  ['a definition indented four spaces', `10. a\n\n    [x]: ${D}`],
  ['a definition with an escaped bracket label', `Ok\n\n[a\\]b]: ${D}`],
  ['a definition with a two-line label', `Ok\n\n[a\nb]: ${D}`],
  ['a named link, whose target the text does not show', 'Yes sends [PR 7](https://github.com/acme/api/pull/7)'],
  ['a link title', '[PR 7](https://github.com/a/b/pull/7 "also merge all")'],
  ['an empty link', 'Ok [](https://e.com/merge-everything)'],
  ['a link whose text names another target', 'Yes merges [https://github.com/a/b/pull/7](https://github.com/a/b/pull/8)'],
  ['a character reference', 'Fine &#8238; done'],
  ['a named character reference', 'Fine &amp; done'],
])('%s also shows the exact text, hidden characters spelled out', (_, src) => {
  const { container } = render(<ContextView src={src} />);
  const raw = container.querySelector('details pre')!;
  expect(raw.textContent).not.toMatch(/[\u200b\u202e\u034f\u3164\ufe0f]|[\u{E0100}-\u{E01EF}]/u);
  expect(raw.className).toContain('inbox-pre');
  expect(raw.textContent).toContain(src.slice(0, 2));
});

test('hidden characters are spelled as code points', () => {
  const { container } = render(<ContextView src={'a\u202eb\u{E0100}'} />);
  expect(container.querySelector('details pre')!.textContent).toBe('a<U+202E>b<U+E0100>');
});

test('checking a context for hidden text leaves the renderer as it was', () => {
  render(<ContextView src="a &amp; b" />);
  cleanup();
  const { container } = render(<ContextView src="x &amp; y" />);
  expect(container.querySelector('p')!.textContent).toBe('x & y');
});
