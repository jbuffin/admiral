import { fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { MergeControl, UpdateBranchControl } from './PeekMerge';
import { loadStation } from './shipAddress';
import { loadStations } from './stations';
import { STUDIO, stubStations } from './testStations';

afterEach(() => vi.unstubAllGlobals());

const ship = (session: string, method: Ship['merge_method'] = 'squash') => ({ session, name: 'Zulu', merge_method: method }) as Ship;

function stub(merge: () => Response) {
  const calls: { path: string; method: string; body: string }[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string, init: RequestInit = {}) => {
    calls.push({ path, method: init.method ?? 'GET', body: String(init.body ?? '') });
    return path.endsWith('/merge') ? merge() : new Response('{}', { status: 202 });
  }));
  return calls;
}

test('Merge names the repository\'s method, and one tap posts one merge, then asks for a poll and reports it merged', async () => {
  const calls = stub(() => new Response('{}', { status: 202 }));
  const onMerged = vi.fn();
  render(<MergeControl ship={ship('merge-ok')} onMerged={onMerged} onError={() => undefined} />);
  expect(screen.getByText('squash')).toBeTruthy();

  const merge = screen.getByRole('button', { name: 'Merge' });
  fireEvent.click(merge);
  fireEvent.click(merge);
  await waitFor(() => expect(onMerged).toHaveBeenCalledTimes(1));

  expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual(['POST /api/v1/ships/merge-ok/merge', 'POST /api/v1/moored/refresh']);
});

test('a merge of one independent PR sends that PR alone, and a stack\'s hint says the whole stack merges', async () => {
  const calls = stub(() => new Response('{}', { status: 202 }));
  const { unmount } = render(<MergeControl ship={ship('merge-pr')} pr="https://github.com/acme/api/pull/8" onMerged={() => undefined} onError={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Merge' }));
  await waitFor(() => expect(calls[0]).toBeTruthy());
  expect(JSON.parse(calls[0].body)).toEqual({ pr: 'https://github.com/acme/api/pull/8' });
  unmount();

  render(<MergeControl ship={ship('merge-stack')} stack onMerged={() => undefined} onError={() => undefined} />);
  expect(screen.getByText('squash · whole stack')).toBeTruthy();
});

test('a merge gh refuses reports its message and merges nothing more', async () => {
  const calls = stub(() => new Response(JSON.stringify({ error: 'GraphQL: Pull request is not mergeable (mergePullRequest)' }), { status: 502 }));
  const onError = vi.fn();
  const onMerged = vi.fn();
  render(<MergeControl ship={ship('merge-fails')} onMerged={onMerged} onError={onError} />);

  fireEvent.click(screen.getByRole('button', { name: 'Merge' }));
  await waitFor(() => expect(onError).toHaveBeenLastCalledWith('GraphQL: Pull request is not mergeable (mergePullRequest)'));

  expect(onMerged).not.toHaveBeenCalled();
  expect(calls.map((c) => c.path)).toEqual(['/api/v1/ships/merge-fails/merge']);
  expect(screen.queryByRole('button', { name: 'Reload' })).toBeNull();
});

test('a merge the server answers 403 says Admiral restarted and offers Reload', async () => {
  stub(() => new Response(JSON.stringify({ error: 'forbidden' }), { status: 403 }));
  const onError = vi.fn();
  render(<MergeControl ship={ship('merge-stale')} onMerged={() => undefined} onError={onError} />);

  fireEvent.click(screen.getByRole('button', { name: 'Merge' }));
  await waitFor(() => expect(onError).toHaveBeenLastCalledWith('Admiral restarted, reload to merge'));

  expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy();
});

const remote = (session: string) => ({ ...ship(session), station: STUDIO }) as Ship;
const POSTS = (calls: { path: string; method: string }[]) => calls.filter((c) => c.method === 'POST').map((c) => c.path);

test("a merge on another station's ship asks that station for a poll, and not this one", async () => {
  const calls = stub(() => new Response('{}', { status: 202 }));
  const onMerged = vi.fn();
  render(<MergeControl ship={remote('merge-far')} onMerged={onMerged} onError={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Merge' }));
  await waitFor(() => expect(onMerged).toHaveBeenCalledTimes(1));
  expect(POSTS(calls)).toEqual([`/api/v1/stations/${STUDIO}/ships/merge-far/merge`, `/api/v1/stations/${STUDIO}/moored/refresh`]);
});

test("Update branch on another station's ship asks that station for a poll, and a local ship's asks this one", async () => {
  const far = stub(() => new Response('{}', { status: 202 }));
  const { unmount } = render(<UpdateBranchControl ship={remote('upd-far')} pr="https://github.com/acme/api/pull/8" onError={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Update branch' }));
  await waitFor(() => expect(POSTS(far).at(-1)).toBe(`/api/v1/stations/${STUDIO}/moored/refresh`));
  expect(POSTS(far)).not.toContain('/api/v1/moored/refresh');
  unmount();

  const near = stub(() => new Response('{}', { status: 202 }));
  render(<UpdateBranchControl ship={ship('upd-near')} pr="https://github.com/acme/api/pull/8" onError={() => undefined} />);
  fireEvent.click(screen.getByRole('button', { name: 'Update branch' }));
  await waitFor(() => expect(POSTS(near).at(-1)).toBe('/api/v1/moored/refresh'));
});

const TOKEN = 'fake-token-work-2';
const ALL = ['merge', 'squash', 'rebase'] as const satisfies Ship['merge_methods'];
const withMethods = (session: string, extra: Partial<Ship>): Ship => ({ session, name: 'Zulu', merge_method: 'squash', merge_methods: [...ALL], merge_method_default: 'merge', ...extra }) as Ship;
const picker = () => screen.getByRole('combobox', { name: 'Merge method' }) as HTMLSelectElement;

type Put = { path: string; body: string; token: string };
// A server that records each merge-method PUT with its merge token and answers it with `answer`.
function serveMethod(answer: (body: { method: string }) => Response) {
  const puts: Put[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string, init: RequestInit = {}) => {
    if (init.method !== 'PUT' || !path.endsWith('/merge-method')) return new Response('{}', { status: 200 });
    puts.push({ path, body: String(init.body ?? ''), token: new Headers(init.headers).get('X-Admiral-Merge-Token') ?? '' });
    return answer(JSON.parse(String(init.body)));
  }));
  return puts;
}

beforeEach(() => {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = TOKEN;
  document.head.append(meta);
});
afterEach(() => document.querySelector('meta[name="admiral-merge-token"]')?.remove());

test('the picker offers exactly the methods the repository allows, named as GitHub names them, and marks the default', () => {
  serveMethod(() => new Response('{}'));
  render(<MergeControl ship={withMethods('mm-pick', { merge_methods: ['merge', 'squash'] })} onMerged={() => undefined} onError={() => undefined} />);

  const options = within(picker()).getAllByRole('option');
  expect(options.map((o) => o.textContent)).toEqual([expect.stringMatching(/^Create a merge commit.*default/), 'Squash and merge']);
  expect(picker().value).toBe('squash');
});

test('choosing a method sends one PUT with the method and the merge token, and the hint follows it', async () => {
  const puts = serveMethod(({ method }) => new Response(JSON.stringify({ merge_method: method || 'merge', merge_methods: ALL, merge_method_default: 'merge' })));
  render(<MergeControl ship={withMethods('mm-choose', {})} onMerged={() => undefined} onError={() => undefined} />);
  expect(screen.getByText('squash')).toBeTruthy();

  fireEvent.change(picker(), { target: { value: 'rebase' } });

  await waitFor(() => expect(screen.getByText('rebase')).toBeTruthy());
  expect(puts).toEqual([{ path: '/api/v1/ships/mm-choose/merge-method', body: JSON.stringify({ method: 'rebase' }), token: TOKEN }]);
  expect(picker().value).toBe('rebase');
  expect(screen.queryByText('squash')).toBeNull();
});

test('a method the server refuses shows its reason inline and leaves the hint and the choice as they were', async () => {
  serveMethod(() => new Response(JSON.stringify({ error: 'the repository does not allow rebase' }), { status: 409 }));
  const onError = vi.fn();
  render(<MergeControl ship={withMethods('mm-refused', {})} onMerged={() => undefined} onError={onError} />);

  fireEvent.change(picker(), { target: { value: 'rebase' } });

  expect(await screen.findByText('the repository does not allow rebase')).toBeTruthy();
  expect(screen.getByText('squash')).toBeTruthy();
  expect(picker().value).toBe('squash');
});

test('a repository that allows one method shows it as plain text, with no picker', () => {
  serveMethod(() => new Response('{}'));
  render(<MergeControl ship={withMethods('mm-one', { merge_methods: ['squash'] })} onMerged={() => undefined} onError={() => undefined} />);

  expect(screen.queryByRole('combobox')).toBeNull();
  expect(screen.getByText(/Squash and merge/)).toBeTruthy();
});

test('until the allowed methods are known, the read-only hint shows and no picker', () => {
  serveMethod(() => new Response('{}'));
  render(<MergeControl ship={ship('mm-unknown')} onMerged={() => undefined} onError={() => undefined} />);

  expect(screen.queryByRole('combobox')).toBeNull();
  expect(screen.getByText('squash')).toBeTruthy();
});

test('a ship on a station without the merge-method capability shows the picker disabled with the needs-an-update reason', async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  stubStations({ [STUDIO]: { name: 'Studio', online: true, missing: ['merge-method'] } });
  await loadStation();
  await loadStations();
  render(<MergeControl ship={withMethods('mm-old', { station: STUDIO, merge_methods: undefined, merge_method_default: undefined })} onMerged={() => undefined} onError={() => undefined} />);

  expect(picker().disabled).toBe(true);
  expect(within(picker()).getAllByRole('option').map((o) => o.textContent)).toEqual(['Squash and merge']);
  expect(screen.getByText('Studio needs an update for this')).toBeTruthy();
});

test('a ship on a station that has the capability keeps the picker enabled', async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  stubStations({ [STUDIO]: { name: 'Studio', online: true, missing: [] } });
  await loadStation();
  await loadStations();
  render(<MergeControl ship={withMethods('mm-new', { station: STUDIO })} onMerged={() => undefined} onError={() => undefined} />);

  expect(picker().disabled).toBe(false);
  expect(screen.queryByText('Studio needs an update for this')).toBeNull();
});

test('choosing the repository\'s GitHub default sends an empty method, so the repository follows GitHub again', async () => {
  const puts = serveMethod(() => new Response(JSON.stringify({ merge_method: 'merge', merge_methods: ALL, merge_method_default: 'merge' })));
  render(<MergeControl ship={withMethods('mm-default', {})} onMerged={() => undefined} onError={() => undefined} />);

  fireEvent.change(picker(), { target: { value: 'merge' } });

  await waitFor(() => expect(picker().value).toBe('merge'));
  expect(puts.map((p) => p.body)).toEqual([JSON.stringify({ method: '' })]);
});

test('an answer to a choice is dropped once the ship pushes a different method, even when a later push returns to the old one', async () => {
  serveMethod(({ method }) => new Response(JSON.stringify({ merge_method: method, merge_methods: ALL, merge_method_default: 'merge' })));
  const { rerender } = render(<MergeControl ship={withMethods('mm-aba', { merge_method: 'squash' })} onMerged={() => undefined} onError={() => undefined} />);
  fireEvent.change(picker(), { target: { value: 'rebase' } });
  await waitFor(() => expect(picker().value).toBe('rebase'));

  rerender(<MergeControl ship={withMethods('mm-aba', { merge_method: 'merge' })} onMerged={() => undefined} onError={() => undefined} />);
  await waitFor(() => expect(picker().value).toBe('merge'));
  rerender(<MergeControl ship={withMethods('mm-aba', { merge_method: 'squash' })} onMerged={() => undefined} onError={() => undefined} />);
  await waitFor(() => expect(picker().value).toBe('squash'));
});
