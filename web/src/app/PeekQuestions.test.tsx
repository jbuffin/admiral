import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { useState } from 'preact/hooks';
import { afterEach, expect, test, vi } from 'vitest';
import { type AnswerBody, type Draft, blankDraft } from '../questions';
import type { InboxQuestion } from './inbox';
import type { Entry } from './inbox';
import { Peek, peekKeys } from './Peek';
import { PeekQuestions } from './PeekQuestions';

const HOSTILE = '<img src=x onerror="window.__xss=1"> <script>window.__xss=1</script>';

const questions: InboxQuestion[] = [
  { id: 'p', text: `Which port? ${HOSTILE}`, options: [{ label: '80' }, { label: '8080', description: 'unprivileged' }], recommended: '8080' },
  { id: 'f', text: 'Which flags?', multi: true, options: [{ label: '--tls' }, { label: '--gzip' }] },
];

function Form({ onSend, start, locked }: { onSend: (b: AnswerBody) => void; start?: Partial<Draft>; locked?: boolean }) {
  const [draft, setDraft] = useState<Draft>({ ...blankDraft(), ...start });
  return <PeekQuestions questions={questions} draft={draft} edit={(fn) => setDraft(fn)} onSend={onSend} locked={locked} />;
}

test('shows the questions as text with the recommended option, and Send waits until every question is answered', () => {
  const onSend = vi.fn();
  const { container } = render(<Form onSend={onSend} />);
  expect(screen.getByText(/Which port\?/).textContent).toContain(HOSTILE);
  expect(container.querySelector('img, script')).toBeNull();
  expect(screen.getByRole('radio', { name: /8080/ }).textContent).toContain('Recommended');
  expect(screen.getByRole('radio', { name: '80' }).textContent).not.toContain('Recommended');
  expect(screen.getByText('0 of 2 answered')).toBeTruthy();
  const send = screen.getByRole('button', { name: 'Send answers' }) as HTMLButtonElement;
  expect(send.disabled).toBe(true);

  fireEvent.click(screen.getByRole('radio', { name: /8080/ }));
  expect(screen.getByText('1 of 2 answered')).toBeTruthy();
  expect(send.disabled).toBe(true);
  fireEvent.click(screen.getByRole('checkbox', { name: '--tls' }));
  expect(screen.getByText('2 of 2 answered')).toBeTruthy();
  expect(send.disabled).toBe(false);
  expect(onSend).not.toHaveBeenCalled();
});

test('Send hands over the choices, the multi-choice list and the trimmed note', () => {
  const onSend = vi.fn();
  render(<Form onSend={onSend} />);
  fireEvent.click(screen.getByRole('radio', { name: /8080/ }));
  fireEvent.click(screen.getByRole('checkbox', { name: '--tls' }));
  fireEvent.click(screen.getByRole('checkbox', { name: '--gzip' }));
  fireEvent.input(screen.getByRole('textbox', { name: 'Note (optional)' }), { target: { value: ' thanks ' } });
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  expect(onSend).toHaveBeenCalledTimes(1);
  expect(onSend).toHaveBeenCalledWith({ answers: { p: { choice: '8080' }, f: { choice: ['--tls', '--gzip'] } }, note: 'thanks' });
});

test('Other takes the typed answer instead of a choice', () => {
  const onSend = vi.fn();
  render(<Form onSend={onSend} />);
  fireEvent.click(screen.getByRole('radio', { name: /Other/ }));
  fireEvent.input(screen.getByRole('textbox', { name: 'Your answer to question 1' }), { target: { value: ' 9090 ' } });
  fireEvent.click(screen.getByRole('checkbox', { name: '--gzip' }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  expect(onSend).toHaveBeenCalledWith({ answers: { p: { other: '9090' }, f: { choice: ['--gzip'] } } });
});

test('a refused answer shows its error and keeps Send usable, and a locked form cannot send again', () => {
  const answered = { picks: { p: { sel: ['80'], other: false, text: '' }, f: { sel: ['--tls'], other: false, text: '' } } };
  const { unmount } = render(<Form onSend={vi.fn()} start={{ ...answered, error: 'that answer is not valid' }} />);
  expect(screen.getByRole('alert').textContent).toBe('that answer is not valid');
  expect((screen.getByRole('button', { name: 'Send answers' }) as HTMLButtonElement).disabled).toBe(false);
  unmount();

  render(<Form onSend={vi.fn()} start={{ ...answered, error: 'inbox item is already answered' }} locked />);
  expect(screen.getByRole('alert').textContent).toBe('inbox item is already answered');
  expect((screen.getByRole('button', { name: 'Send answers' }) as HTMLButtonElement).disabled).toBe(true);
});

test('Send stays off while an answer is in flight', () => {
  const answered = { picks: { p: { sel: ['80'], other: false, text: '' }, f: { sel: ['--tls'], other: false, text: '' } } };
  render(<Form onSend={vi.fn()} start={{ ...answered, sending: true }} />);
  expect((screen.getByRole('button', { name: 'Send answers' }) as HTMLButtonElement).disabled).toBe(true);
});

test('the question text renders as markdown with headings, lists, links and code, and a script in it stays text', () => {
  const md = '## Heading\n\n- first point\n\n[the docs](https://example.com/docs) and `inline_code`\n\n```\nfenced line\n```';
  const qs: InboxQuestion[] = [{ id: 'm', text: md, options: [{ label: 'A' }] }];
  const { container } = render(<PeekQuestions questions={qs} draft={blankDraft()} edit={() => {}} onSend={() => {}} />);
  expect(container.querySelector('h1, h2, h3, h4')?.textContent).toBe('Heading');
  expect(container.querySelector('li')?.textContent).toBe('first point');
  expect(container.querySelector('a[href="https://example.com/docs"]')?.textContent).toBe('the docs');
  expect([...container.querySelectorAll('code')].some((c) => c.textContent === 'inline_code')).toBe(true);
  expect(container.querySelector('pre > code')?.textContent).toContain('fenced line');
  expect(container.querySelector('button h1, button h2, button h3, button p, button pre')).toBeNull();
});

test('a script in the question text comes out as text', () => {
  const qs: InboxQuestion[] = [{ id: 'x', text: 'Hello <script>window.__xss=1</script>', options: [{ label: 'A' }] }];
  const { container } = render(<PeekQuestions questions={qs} draft={blankDraft()} edit={() => {}} onSend={() => {}} />);
  expect(container.querySelector('script')).toBeNull();
  expect(container.textContent).toContain('<script>window.__xss=1</script>');
});

test("an option's description renders as inline markdown inside its button", () => {
  render(<Form onSend={vi.fn()} />);
  const option = screen.getByRole('radio', { name: /8080/ });
  expect(option.querySelector('code, strong')).toBeNull();
  cleanup();
  render(<PeekQuestions questions={[{ id: 'q', text: 'Which tool?', options: [{ label: 'pnpm', description: 'Use `pnpm` for **speed**' }] }]} draft={blankDraft()} edit={() => {}} onSend={vi.fn()} />);
  const radio = screen.getByRole('radio', { name: /pnpm/ });
  expect(radio.querySelector('code')!.textContent).toBe('pnpm');
  expect(radio.querySelector('strong')!.textContent).toBe('speed');
  expect(radio.textContent).not.toContain('`');
});

test('inline code in an option button picks the option without copying, while code in the question text copies', async () => {
  const writeText = vi.fn(async (_text: string) => {});
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
  const qs: InboxQuestion[] = [{ id: 'q', text: 'Run `make` with which tool?', options: [{ label: 'pnpm', description: 'Use `pnpm`' }] }];
  function One() {
    const [draft, setDraft] = useState<Draft>(blankDraft());
    return <PeekQuestions questions={qs} draft={draft} edit={(fn) => setDraft(fn)} onSend={() => {}} />;
  }
  render(<One />);
  const option = screen.getByRole('radio', { name: /^pnpm/ });
  expect(option.querySelector('[role="button"], [tabindex], [aria-description]')).toBeNull();
  fireEvent.click(option.querySelector('code')!);
  await act(async () => {});
  expect(option.getAttribute('aria-checked')).toBe('true');
  expect(writeText).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('make'));
  await waitFor(() => expect(writeText.mock.calls).toEqual([['make']]));
});

// A chat question in Peek: context, Dismiss and the notice for a question that is gone.
const EXPIRED = 'This question expired or was dismissed.';
const ANSWERED = 'This question was already answered.';
afterEach(() => vi.unstubAllGlobals());

const chatEntry = (context?: string) =>
  ({
    key: 'item:_chat-alpha/q1',
    type: 'item',
    session: '_chat-alpha',
    id: 'q1',
    folded: null,
    since: 0,
    item: { id: 'q1', kind: 'question', name: 'AdmiralBot', title: 'Send the ship?', ...(context === undefined ? {} : { context }), question: { questions: [{ id: 'a', text: 'Send it?', options: [{ label: 'Yes' }, { label: 'No' }] }] } },
  }) as unknown as Entry;

function serve(reply: () => Response) {
  const sent: string[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') sent.push(url);
    return url.endsWith('/remove') || url.endsWith('/answer') ? reply() : new Response('{}');
  });
  return sent;
}
const refusal = (status: number, error: string) => new Response(JSON.stringify({ error }), { status });
const dismiss = () => screen.getByRole('button', { name: 'Dismiss' });

test('a chat question with a context shows it as markdown above the choices, and one without shows nothing extra', () => {
  const { container } = render(<Peek entry={chatEntry('Yes sends **Calm Otter**: [PR 7](https://github.com/acme/api/pull/7)')} fold={vi.fn()} />);
  const link = container.querySelector('a[href="https://github.com/acme/api/pull/7"]')!;
  expect(link.textContent).toBe('PR 7');
  expect(container.querySelector('strong')?.textContent).toBe('Calm Otter');
  expect(link.compareDocumentPosition(screen.getByRole('radio', { name: 'Yes' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  cleanup();
  const bare = render(<Peek entry={chatEntry()} fold={vi.fn()} />);
  expect(bare.container.querySelector('.peek-form a, .peek-form strong')).toBeNull();
  expect(bare.container.querySelector('.peek-form')!.firstElementChild!.textContent).toContain('Send it?');
});

test('Dismiss on a chat question posts remove for that item and closes the Peek, with no answer sent', async () => {
  const sent = serve(() => new Response('{}'));
  const fold = vi.fn();
  render(<Peek entry={chatEntry()} fold={fold} />);
  fireEvent.click(dismiss(), { detail: 1 });
  await waitFor(() => expect(fold).toHaveBeenCalledTimes(1));
  expect(sent).toEqual(['/api/v1/inbox/_chat-alpha/q1/remove']);
});

test('E dismisses a chat question the way the button does', async () => {
  const sent = serve(() => new Response('{}'));
  const fold = vi.fn();
  render(<Peek entry={chatEntry()} fold={fold} />);
  act(() => peekKeys.current?.({ kind: 'remove' }));
  await waitFor(() => expect(fold).toHaveBeenCalledTimes(1));
  expect(sent).toEqual(['/api/v1/inbox/_chat-alpha/q1/remove']);
});

test.each([
  [404, 'inbox item _chat-alpha/q1 not found', EXPIRED],
  [409, 'inbox item _chat-alpha/q1 is already answered', ANSWERED],
])('a Dismiss refused with %i shows the plain notice, never the server text, and Dismiss is gone', async (status, error, notice) => {
  serve(() => refusal(status, error));
  const fold = vi.fn();
  const { container } = render(<Peek entry={chatEntry()} fold={fold} />);
  fireEvent.click(dismiss(), { detail: 1 });
  expect((await screen.findByRole('alert')).textContent).toBe(notice);
  expect(container.textContent).not.toContain('_chat');
  expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull();
  expect(fold).not.toHaveBeenCalled();
});

test('a chat question that disappears while open shows the expired notice and no Dismiss', () => {
  render(<Peek entry={chatEntry()} fold={vi.fn()} gone />);
  expect(screen.getByRole('alert').textContent).toBe(EXPIRED);
  expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull();
});

test('a Send refused with 404 shows the expired notice', async () => {
  serve(() => refusal(404, 'inbox item _chat-alpha/q1 not found'));
  render(<Peek entry={chatEntry()} fold={vi.fn()} />);
  fireEvent.click(screen.getByRole('radio', { name: 'Yes' }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }), { detail: 1 });
  expect((await screen.findByRole('alert')).textContent).toBe(EXPIRED);
});
