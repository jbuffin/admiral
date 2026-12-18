import type { FullConfig, Reporter, Suite, TestCase } from '@playwright/test/reporter';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';

/** One test that failed and then passed on a retry in this run. */
export interface Flaky {
  /** Stable across runs: the spec path, the test's titles and its project. */
  key: string;
  file: string;
  line: number;
  project: string;
  /** The first failed attempt's error, cut short. */
  error: string;
  attempts: number;
}

const ERROR_CHARS = 1500;

// Escape codes from Playwright's colored diffs would show as noise in an issue.
const plain = (s: string) => s.replace(/\u001b\[[0-9;]*m/g, '');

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
    const error = plain(failed?.error?.message ?? failed?.status ?? '').slice(0, ERROR_CHARS);
    return { key: `${file} › ${t.titlePath().slice(3).join(' › ')} [${project}]`, file, line: t.location.line, project, error, attempts: t.results.length };
  }

  printsToStdio() {
    return false;
  }
}
