import type { FullResult, Reporter, TestCase, TestResult } from '@playwright/test/reporter';

/**
 * Names every test that took more than half its deadline, and on CI fails the run for it. Such a test is one slow
 * runner away from timing out. Off CI it only warns, because a developer machine's load is not the runner's.
 */
export default class HalfTimeout implements Reporter {
  private slow: string[] = [];

  onTestEnd(test: TestCase, result: TestResult) {
    // The override only lets a person watch the gate fail; a timeout of 0 means the test has no deadline.
    const limit = Number(process.env.ADMIRAL_E2E_HALF_TIMEOUT_MS) || test.timeout / 2;
    if (limit > 0 && result.duration > limit) this.slow.push(`  ${result.duration} ms, limit ${limit} ms: ${test.titlePath().filter(Boolean).join(' › ')}`);
  }

  onEnd(): Promise<{ status?: FullResult['status'] } | undefined> {
    if (this.slow.length === 0) return Promise.resolve(undefined);
    console.log(`\nTests over half their timeout (give each journey its own test, see docs/agents/testing.md):\n${this.slow.join('\n')}`);
    return Promise.resolve(process.env.CI ? { status: 'failed' } : undefined);
  }

  printsToStdio() {
    return false;
  }
}
