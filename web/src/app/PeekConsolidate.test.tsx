// The read-only view of the crew note items only an older Admiral serves.
import { cleanup, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { loadStations } from './stations';

const studio = 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2';

beforeAll(async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify({ stations: [{ id: studio, name: 'Studio' }] }))),
  );
  await loadStations();
  vi.unstubAllGlobals();
});
afterEach(cleanup);

const HOSTILE = '<img src=x onerror=alert(1)> zero\u200Bwidth';

const old = {
  consolidation: {
    changes: [
      { id: 'c1', type: 'merge', member: 'ada', scope: 'fleet', lines: [`2026-11-01 (run-a): ${HOSTILE}`, '2026-11-01 (run-a): second'], note: HOSTILE },
      { id: 'c2', type: 'rename', member: 'ada', scope: 'fleet', lines: ['2026-11-01 (run-a): malformed'], note: 'malformed' },
    ],
  },
  crew_notes: {
    fleet: 'zulu',
    notes: [
      { id: 'n1', member: 'ada', scope: 'fleet', note: HOSTILE, replaces: `2026-11-01 (run-a): ${HOSTILE}`, sources: [] },
      { member: 'ada', scope: 'fleet', note: 'malformed' },
    ],
  },
};

const show = (kind: keyof typeof old, station?: string) =>
  render(
    <Peek
      entry={{ key: `item:_admiral/old-${kind}`, type: 'item', session: '_admiral', station, id: `old-${kind}`, folded: null, since: 0, item: { id: `old-${kind}`, kind, name: 'Admiral', title: 'Old notes', [kind]: old[kind] } } as unknown as Entry}
      fold={vi.fn()}
    />,
  );

describe.each([
  ['consolidation', 'Change card'],
  ['crew_notes', 'Note card'],
] as const)('an old %s item', (kind, card) => {
  test('offers nothing to answer with and names the machine to update', () => {
    show(kind, studio);
    expect(screen.getByText('Update Admiral on Studio to accept these notes.')).toBeTruthy();
    const first = screen.getByRole('region', { name: `${card} 1` });
    expect(within(first).queryByRole('button')).toBeNull();
    expect(screen.queryByRole('button', { name: /^(Send|Accept|Keep|Drop|Edit|Leave out)/ })).toBeNull();
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  test('says so of a machine whose name is not known', () => {
    show(kind, 'c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3');
    expect(screen.getByText('Update Admiral on that machine to accept these notes.')).toBeTruthy();
  });

  test('does not tell the engineer to update this machine', () => {
    show(kind);
    expect(screen.queryByText(/Update Admiral/)).toBeNull();
    expect(screen.getByText("Admiral couldn't convert these old notes. It tries again each time it starts.")).toBeTruthy();
  });

  test('draws no element from HTML, marks hidden characters and leaves a malformed row out', () => {
    const { container } = show(kind, studio);
    expect(container.querySelector('img')).toBeNull();
    expect(container.textContent).toContain('<img src=x onerror=alert(1)> zero⟨U+200B⟩width');
    expect(container.textContent).not.toContain('\u200B');
    expect(container.textContent).not.toContain('malformed');
  });
});
