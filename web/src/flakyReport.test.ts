import type { FullConfig, Suite, TestCase } from '@playwright/test/reporter';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { expect, onTestFinished, test } from 'vitest';
import FlakyReport, { type Flaky } from '../e2e/flaky-report';

const spec = '/repo/web/e2e/harbor.spec.ts';
const at = (line: number) => ({ file: spec, line, column: 1 });
const TIMEOUT = { message: '\u001b[31mTest timeout of 30000ms exceeded.\u001b[39m' };

interface Step { title: string; duration: number; location?: ReturnType<typeof at>; error?: { message: string }; steps: Step[] }
const step = (title: string, line?: number, extra: Partial<Step> = {}): Step => ({ title, duration: 5, location: line ? at(line) : undefined, steps: [], ...extra });
const hook = (title: string, ...steps: Step[]) => step(title, undefined, { steps });

/** What flaky.json says of a test whose first attempt ended this way and whose retry passed. */
function report(errors: { message: string; location?: ReturnType<typeof at> }[], steps: Step[], status = 'timedOut'): Flaky {
  const outputDir = mkdtempSync(join(tmpdir(), 'flaky-report-'));
  onTestFinished(() => rmSync(outputDir, { recursive: true }));
  const t = {
    location: at(3),
    parent: { project: () => ({ name: 'ipad' }) },
    titlePath: () => ['', 'ipad', 'e2e/harbor.spec.ts', 'the ship docks'],
    outcome: () => 'flaky',
    results: [{ status, error: errors[0], errors, steps }, { status: 'passed', errors: [], steps: [] }],
  } as unknown as TestCase;
  const r = new FlakyReport();
  r.onBegin({ configFile: '/repo/web/playwright.config.ts', projects: [{ outputDir }] } as unknown as FullConfig, { allTests: () => [t] } as unknown as Suite);
  r.onEnd();
  return JSON.parse(readFileSync(join(outputDir, 'flaky.json'), 'utf8'))[0];
}

// The shapes below are what Playwright reports for a step the test timeout cuts off.
test('a step the timeout cut off is named with its line, and its call log is kept', () => {
  const cut = { message: 'Error: locator.click: Test timeout of 30000ms exceeded.\nCall log:\n  - waiting for the Dock button' };
  const flaky = report([TIMEOUT, { ...cut, location: at(9) }], [
    step('Set content', 8),
    step('Click', 9, { error: cut }),
    hook('After Hooks', step('Close context')),
  ]);
  expect(flaky.step).toBe('not finished: "Click" at web/e2e/harbor.spec.ts:9');
  expect(flaky.error).toContain('Test timeout of 30000ms exceeded.');
  expect(flaky.error).toContain('waiting for the Dock button');
});

test('an assertion still retrying is the unfinished step, though its message names no timeout', () => {
  const failed = { message: 'Error: expect(locator).toBeVisible() failed' };
  expect(report([TIMEOUT, failed], [step('Expect "toBeVisible"', 12, { error: failed })]).step).toBe('not finished: "Expect "toBeVisible"" at web/e2e/harbor.spec.ts:12');
});

test('the innermost step that never completed is named', () => {
  const flaky = report([TIMEOUT], [step('dock the ship', 20, { duration: -1, steps: [step('wait for the pilot', 21, { duration: -1 })] })]);
  expect(flaky.step).toBe('not finished: "wait for the pilot" at web/e2e/harbor.spec.ts:21');
});

test('a call that leaves no step is named from its error', () => {
  const cut = { message: 'Error: locator.textContent: Test timeout of 30000ms exceeded.', location: at(30) };
  expect(report([TIMEOUT, cut], [step('Set content', 8)]).step).toBe('not finished: locator.textContent at web/e2e/harbor.spec.ts:30');
});

test('with nothing left running, the last step is named, not one whose error the test caught', () => {
  const caught = { message: 'TimeoutError: locator.click: Timeout 100ms exceeded.' };
  const flaky = report([TIMEOUT], [hook('Before Hooks', step('Create page')), step('Click', 14, { error: caught }), step('Set content', 15), hook('After Hooks', step('Close context', 40))]);
  expect(flaky.step).toBe('nothing left running; last step: "Set content" at web/e2e/harbor.spec.ts:15');
});

// expect.poll and toPass give up just before the test deadline, and name the timeout only in the call log.
test('a poll that ran into the test timeout is named as not finished', () => {
  const stuck = { message: 'Error: the ship is docked\n\nexpect(received).toBe(expected) // Object.is equality\n\nExpected: 200\nReceived: 401\n\nCall Log:\n- Test timeout of 30000ms exceeded' };
  const flaky = report([{ ...stuck, location: at(5) }], [step('the ship is docked', 5, { error: stuck, steps: [step('the ship is docked', undefined, { error: stuck })] })], 'failed');
  expect(flaky.step).toBe('not finished: "the ship is docked" at web/e2e/harbor.spec.ts:5');
});

test('a failure that was not a timeout is named by its step and line', () => {
  const failed = { message: 'Error: the ship is docked' };
  const flaky = report([{ ...failed, location: at(5) }], [step('the ship is docked', 5, { error: failed, steps: [step('the ship is docked', undefined, { error: failed })] })], 'failed');
  expect(flaky.step).toBe('failed: "the ship is docked" at web/e2e/harbor.spec.ts:5');
});

test('an error thrown outside any step is named by its own line', () => {
  const thrown = { message: 'TypeError: no berth', location: at(7) };
  expect(report([thrown], [step('Set content', 6)], 'failed').step).toBe('failed: TypeError: no berth at web/e2e/harbor.spec.ts:7');
});
