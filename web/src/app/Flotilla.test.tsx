// The Flotilla's chips carry each boat's harness logo and nothing about its access.
import { render, screen } from '@testing-library/preact';
import { expect, test, vi } from 'vitest';
import { logoUrl, type Ship } from './api';
import { Flotilla } from './ShipView';
import { SELF, ship } from './testStations';

const boat = (name: string, harness: string, role: string) => ({ name, harness, role, access: 'writer' as const, conversation: false, status: 'underway', exit_code: null, exit_signal: null });

test('each boat’s chip shows its harness logo, with no access words', () => {
  const crew = [boat('rev', 'copilot', 'reviewer'), boat('check', 'codex', 'brief-checker'), boat('impl', 'claude', 'implementer')];
  render(<Flotilla ship={ship(SELF, 's1', 'Saltpaw', { crew }) as Ship} picked={null} pick={vi.fn()} />);
  for (const b of crew) {
    const chip = screen.getByRole('radio', { name: new RegExp(b.role) });
    expect(chip.querySelector('img')?.getAttribute('src')).toBe(logoUrl(b.harness));
    expect(chip.textContent).not.toMatch(/read-only|writ|unknown/i);
  }
});
