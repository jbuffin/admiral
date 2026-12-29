import type { FullConfig, Location, Reporter, Suite, TestCase, TestResult, TestStep } from '@playwright/test/reporter';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';

/** One test that failed and then passed on a retry in this run. */
export interface Flaky {
  /** Stable across runs: the spec path, the test's titles and its project. */
  key: string;
  file: string;
  line: number;
  project: string;
  /** The first failed attempt's errors, cut short. */
  error: string;
  /** Where the first failed attempt stood. */
  step?: string;
  attempts: number;
}

const ERROR_CHARS = 1500;

// Escape codes from Playwright's colored diffs would show as noise in an issue.
const plain = (s: string) => s.replace(/\u001b\[[0-9;]*m/g, '');
const firstLine = (error?: { message?: string }) => plain(error?.message ?? '').split('\n')[0];

const TIMED_OUT = /Test timeout of \d+ms exceeded/;
const TEARDOWN = ['After Hooks', 'Worker Cleanup'];

// Steps in the order they started, so the last match is the latest and innermost.
const walk = (steps: TestStep[]): TestStep[] => steps.flatMap((s) => [s, ...walk(s.steps)]);

/**
 * Writes flaky.json, the tests whose final outcome is flaky: failed, then passed on a retry. The run stays green for them,
 * and CI files or updates one GitHub issue per test from this file (scripts/flaky-issues.sh), so a flake is tracked to its
 * fix instead of hidden.
 */
export default class FlakyReport implements Reporter {
  private root?: Suite;
  private outputDir = '';
  private rootDir = '';

  onBegin(config: FullConfig, suite: Suite) {
    this.root = suite;
    this.outputDir = config.projects[0]?.outputDir ?? '';
    // The repo root, one up from web/, so a path in an issue links to the file.
    this.rootDir = config.configFile ? join(dirname(config.configFile), '..') : config.rootDir;
  }

  onEnd() {
    const flaky: Flaky[] = (this.root?.allTests() ?? []).filter((t) => t.outcome() === 'flaky').map((t) => this.entry(t));
    if (flaky.length === 0 || !this.outputDir) return;
    console.log(`\nFlaky, passed on a retry (tracked as GitHub issues labeled flaky on CI):\n${flaky.map((f) => `  ${f.key}`).join('\n')}\n`);
    // Written at the end, after Playwright has cleared the folder, so the step after the run finds it.
    mkdirSync(this.outputDir, { recursive: true });
    writeFileSync(join(this.outputDir, 'flaky.json'), `${JSON.stringify(flaky, null, 2)}\n`);
  }

  private entry(t: TestCase): Flaky {
    const file = relative(this.rootDir, t.location.file);
    const project = t.parent.project()?.name ?? '';
    const failed = t.results.find((r) => r.status !== 'passed' && r.status !== 'skipped');
    // A timeout's own message says nothing; the call log of what was waiting is in the errors after it.
    const error = plain(failed?.errors.map((e) => e.message).join('\n\n') || (failed?.status ?? '')).slice(0, ERROR_CHARS);
    const step = failed && this.stuck(failed);
    return { key: `${file} › ${t.titlePath().slice(3).join(' › ')} [${project}]`, file, line: t.location.line, project, error, ...(step && { step }), attempts: t.results.length };
  }

  private stuck(result: TestResult): string | undefined {
    // expect.poll and toPass give up just before the test deadline, and name the timeout only in the call log.
    const timedOut = result.errors.some((e) => TIMED_OUT.test(e.message ?? ''));
    const at = (what: string, l: Location) => `${timedOut ? 'not finished' : 'failed'}: ${what} at ${relative(this.rootDir, l.file)}:${l.line}`;
    // Playwright gives a cut-off step one of the test's own errors, or leaves it at duration -1.
    const failing = new Set(result.errors.map(firstLine));
    const cut = (s: TestStep) => s.location && (s.duration < 0 || (s.error && failing.has(firstLine(s.error))));
    const body = walk(result.steps.filter((s) => !TEARDOWN.includes(s.title)));
    const step = body.filter(cut).at(-1) ?? walk(result.steps).filter(cut).at(-1);
    if (step) return at(`"${step.title}"`, step.location!);
    // Some calls, such as textContent, report no step, only an error with a location.
    const error = result.errors.find((e) => e.location && !firstLine(e).startsWith('Test timeout'));
    if (error) {
      const line = firstLine(error);
      return at(timedOut ? line.replace(/^\w*Error: /, '').split(':')[0] : line, error.location!);
    }
    const last = timedOut && body.filter((s) => s.location && !s.error).at(-1);
    if (last) return `nothing left running; last step: "${last.title}" at ${relative(this.rootDir, last.location!.file)}:${last.location!.line}`;
  }

  printsToStdio() {
    return false;
  }
}
