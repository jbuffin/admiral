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
 * Names every test that took more than half its deadline, with where its time went, and on CI fails the run for it. Such a
 * test is one slow runner away from timing out. Off CI it only warns, because a developer machine's load is not the runner's.
 */
export default class HalfTimeout implements Reporter {
  private slow: string[] = [];
  private outputDir = '';

  onBegin(config: FullConfig) {
    this.outputDir = config.projects[0]?.outputDir ?? '';
  }

  onTestEnd(test: TestCase, result: TestResult) {
    // The override only lets a person watch the gate fail; a timeout of 0 means the test has no deadline.
    const limit = Number(process.env.ADMIRAL_E2E_HALF_TIMEOUT_MS) || test.timeout / 2;
    if (limit <= 0 || result.duration <= limit) return;
    const name = `  ${result.duration} ms, limit ${limit} ms: ${test.titlePath().filter(Boolean).join(' › ')}`;
    this.slow.push([name, ...breakdown(result.steps, result.startTime)].join('\n'));
  }

  onEnd(): Promise<{ status?: FullResult['status'] } | undefined> {
    if (this.slow.length === 0) return Promise.resolve(undefined);
    const report = `Tests over half their timeout (give each journey its own test, see docs/agents/testing.md):\n${this.slow.join('\n')}\n`;
    console.log(`\n${report}`);
    // Written at the end, after Playwright has cleared the folder, so the failure artifact CI uploads holds it.
    if (this.outputDir) {
      mkdirSync(this.outputDir, { recursive: true });
      writeFileSync(join(this.outputDir, 'slow-tests.txt'), report);
    }
    return Promise.resolve(process.env.CI ? { status: 'failed' } : undefined);
  }

  printsToStdio() {
    return false;
  }
}
