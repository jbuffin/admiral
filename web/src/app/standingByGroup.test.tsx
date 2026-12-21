/** The Standing by group in the ship list: its heading, its own glyph and its color slot. */
import { cleanup, render, screen } from '@testing-library/preact';
import { readFileSync } from 'node:fs';
import { afterEach, expect, test } from 'vitest';
import type { Ship } from './api';
import { ShipStatusGroup } from './ShipStatusGroup';
import type { ShipGroup } from './shipList';

afterEach(cleanup);

const ship = (name: string, status: string): Ship =>
  ({ session: `s-${name}`, name, fleet: 'zulu', harness: 'claude', status, reason: 'stop', order_id: '', title: '', tail: '', fleet_color: '', launched: '', crew_live: 0, dir: `/src/${name}`, repo: name, exit_code: null, exit_signal: null, crew: [] }) as unknown as Ship;

const heading = (status: string) => {
  const group = { status, ships: [ship('dory', status)] } as unknown as ShipGroup;
  render(<ShipStatusGroup group={group} bar="#369" now={Date.now()} byRepo={false} />);
  const head = screen.getByRole('heading', { level: 2 });
  return { head, glyph: head.querySelector('svg')! };
};

test('headed Standing by, with the count', () => {
  const { head } = heading('standing_by');
  expect(head.textContent).toContain('Standing by');
  expect(head.textContent).toContain('1');
});

test('draws a glyph of its own, not the Needs you or Underway one', () => {
  const standing = heading('standing_by').glyph.innerHTML;
  cleanup();
  expect(standing).not.toBe('');
  expect(standing).not.toBe(heading('needs_you').glyph.innerHTML);
  cleanup();
  expect(standing).not.toBe(heading('underway').glyph.innerHTML);
});

test('takes a status color slot of its own that Needs you does not use', () => {
  const css = readFileSync('src/app/shell.css', 'utf8');
  const line = css.split('\n').find((l) => l.includes('.group-standing_by .glyph'));
  expect(line).toBeTruthy();
  expect(line).not.toContain('--status-needs');
});
