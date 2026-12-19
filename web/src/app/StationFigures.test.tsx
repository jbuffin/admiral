// A station's CPU, RAM and SSD figures, in each of their states.
import { cleanup, render, screen, within } from '@testing-library/preact';
import { afterEach, expect, test } from 'vitest';
import type { StationLoad } from './api';
import { StationFigures, type Figures } from './StationFigures';

afterEach(cleanup);

const show = (figures: Figures) => render(<StationFigures figures={figures} />);
const showLoad = (load: StationLoad) => show({ state: 'ok', load });
const figure = (name: 'CPU' | 'RAM' | 'SSD') => screen.getByRole('group', { name });
const value = (name: 'CPU' | 'RAM' | 'SSD') => (figure(name).textContent ?? '').replace(name, '').trim();
const tone = (name: 'CPU' | 'RAM' | 'SSD') => {
  const group = figure(name);
  return (group.matches('[data-tone]') ? group : group.querySelector('[data-tone]'))?.getAttribute('data-tone') ?? null;
};
const shown = (el: Element) => (el.textContent ?? '').replace(/\s/g, '');

test('CPU, RAM and SSD show in that order as whole percents, without load averages', () => {
  const { container } = showLoad({ cpuPercent: 23.4, ramPercent: 67.5, memoryPressure: 1, ssdPercent: 82.6, load: [6.2, 5.8, 5.1], cores: 16 });
  expect(screen.getAllByRole('group').map((g) => g.getAttribute('aria-label'))).toEqual(['CPU', 'RAM', 'SSD']);
  expect(shown(container)).toBe('CPU23%RAM68%SSD83%');
});

test('a station with no CPU figure yet shows a named spinner in its place', () => {
  showLoad({ ramPercent: 50, memoryPressure: 1, ssdPercent: 40 });
  const spinner = within(figure('CPU')).getByRole('status', { name: 'Reading CPU' });
  expect(spinner.classList.contains('spinner')).toBe(true);
  expect(value('CPU')).toBe('');
  expect(value('RAM')).toBe('50%');
  expect(value('SSD')).toBe('40%');
});

test('a RAM or SSD figure that could not be read shows a dash', () => {
  showLoad({ cpuPercent: 10 });
  expect(value('RAM')).toBe('—');
  expect(value('SSD')).toBe('—');
  expect(value('CPU')).toBe('10%');
});

test.each([
  [0, null],
  [79, null],
  [80, 'warn'],
  [94, 'warn'],
  [95, 'err'],
  [100, 'err'],
])('CPU and SSD at %d%% have the tone %s', (percent, want) => {
  showLoad({ cpuPercent: percent, ramPercent: 10, memoryPressure: 1, ssdPercent: percent });
  expect(tone('CPU')).toBe(want);
  expect(tone('SSD')).toBe(want);
});

test.each([
  [99, 1, null],
  [5, 2, 'warn'],
  [5, 4, 'err'],
  [99, 3, null],
  [99, undefined, 'err'],
])('RAM at %d%% with pressure %s has the tone %s', (ramPercent, memoryPressure, want) => {
  showLoad({ cpuPercent: 10, ramPercent, memoryPressure, ssdPercent: 10 });
  expect(value('RAM')).toBe(`${ramPercent}%`);
  expect(tone('RAM')).toBe(want);
});

test('a station that gives no load shows dashes and asks for an update', () => {
  show({ state: 'no-load' });
  for (const name of ['CPU', 'RAM', 'SSD'] as const) expect(value(name)).toBe('—');
  expect(screen.getByText('update to show load')).toBeTruthy();
});

test('a station whose load failed shows dashes and nothing else', () => {
  const { container } = show({ state: 'failed' });
  expect(shown(container)).toBe('CPU—RAM—SSD—');
  expect(screen.queryByRole('status')).toBeNull();
});

test.each([
  [79, null],
  [80, 'warn'],
  [95, 'err'],
])('a RAM figure of %s%% with no memory pressure (Linux) reads %s from the used share', (ramPercent, want) => {
  showLoad({ ramPercent });
  expect(tone('RAM')).toBe(want);
});

test('a full RAM with calm memory pressure (a Mac) stays plain', () => {
  showLoad({ ramPercent: 97, memoryPressure: 1 });
  expect(tone('RAM')).toBe(null);
});
