import type { FullConfig, FullResult, Reporter, TestCase, TestResult, TestStep } from '@playwright/test/reporter';
import { mkdirSync, writeFileSync } from 'node:fs';
import { basename, join } from 'node:path';

// Shorter steps are not where a slow test's time went.
const WORTH_NAMING_MS = 500;

/** The steps that took long, nested as they ran, each with when it started in the test. One with no duration never ended. */
function breakdown(steps: TestStep[], testStart: Date, indent = '    '): string[] {
  return steps
    .filter((s) => s.duration < 0 || s.duration >= WORTH_NAMING_MS)
    .flatMap((s) => {
      const took = s.duration < 0 ? 'unfinished' : `${s.duration} ms`;
      const at = s.location ? ` (${basename(s.location.file)}:${s.location.line})` : '';
      return [`${indent}+${s.startTime.getTime() - testStart.getTime()} ms, ${took}: ${s.title}${at}`, ...breakdown(s.steps, testStart, indent + '  ')];
    });
}

/**
 * Names every test that took more than a third of its deadline, with where its time went. Past half, a test is one slow
 * runner away from timing out, and on CI the run fails for it. Off CI it only warns, because a developer machine's load is
 * not the runner's. Between a third and half it is a near miss: named, so a spike under the gate still leaves its steps.
 */
export default class HalfTimeout implements Reporter {
  private slow: string[] = [];
  private near: string[] = [];
  private outputDir = '';

  onBegin(config: FullConfig) {
    this.outputDir = config.projects[0]?.outputDir ?? '';
  }

  onTestEnd(test: TestCase, result: TestResult) {
    // The override only lets a person watch the gate fail; a timeout of 0 means the test has no deadline.
    const limit = Number(process.env.ADMIRAL_E2E_HALF_TIMEOUT_MS) || test.timeout / 2;
    // Only a passing attempt is gated: a failed one fails or, passed on a retry, is reported flaky (flaky-report.ts).
    const over = result.status === 'passed' && limit > 0 && result.duration > limit;
    const nearMiss = !over && test.timeout > 0 && result.duration > test.timeout / 3;
    if (!over && !nearMiss) return;
    const name = `  ${result.duration} ms, limit ${limit} ms: ${test.titlePath().filter(Boolean).join(' › ')}`;
    (over ? this.slow : this.near).push([name, ...breakdown(result.steps, result.startTime)].join('\n'));
  }

  onEnd(): Promise<{ status?: FullResult['status'] } | undefined> {
    const report = [
      ['Tests over half their timeout (give each journey its own test, see docs/agents/testing.md):', ...this.slow],
      ['Near misses, over a third of their timeout and under the gate:', ...this.near],
    ]
      .filter((section) => section.length > 1)
      .map((section) => `${section.join('\n')}\n`)
      .join('\n');
    if (!report) return Promise.resolve(undefined);
    console.log(`\n${report}`);
    // Written at the end, after Playwright has cleared the folder, so the artifact CI uploads holds it.
    if (this.outputDir) {
      mkdirSync(this.outputDir, { recursive: true });
      writeFileSync(join(this.outputDir, 'slow-tests.txt'), report);
    }
    return Promise.resolve(process.env.CI && this.slow.length > 0 ? { status: 'failed' } : undefined);
  }

  printsToStdio() {
    return false;
  }
}
