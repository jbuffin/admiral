import { execFileSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { expect, onTestFinished, test } from 'vitest';

const script = resolve(__dirname, '../../scripts/flaky-issues.sh');
const flaky = { key: 'web/e2e/harbor.spec.ts › the ship docks [ipad]', file: 'web/e2e/harbor.spec.ts', line: 3, attempts: 2, error: 'Test timeout of 30000ms exceeded.' };

// Stands in for gh: lists the given open issues and logs what would be written.
const fakeGh = `#!/bin/sh
case "$1 $2" in
'issue list') cat "$FAKE_GH/open.json" ;;
'issue create') printf 'create\\n%s\\n' "$*" >>"$FAKE_GH/log"; echo https://example.test/issues/7 ;;
'issue comment') printf 'comment %s\\n%s\\n' "$3" "$5" >>"$FAKE_GH/log" ;;
esac
`;

/** What the script writes to GitHub for one flaky test. */
function file(report: object, open: object[] = [], env: Record<string, string> = {}): string {
  const dir = mkdtempSync(join(tmpdir(), 'flaky-issues-'));
  onTestFinished(() => rmSync(dir, { recursive: true }));
  writeFileSync(join(dir, 'gh'), fakeGh);
  chmodSync(join(dir, 'gh'), 0o755);
  writeFileSync(join(dir, 'open.json'), JSON.stringify(open));
  writeFileSync(join(dir, 'flaky.json'), JSON.stringify([report]));
  execFileSync('sh', [script, join(dir, 'flaky.json'), 'ubuntu'], {
    env: { PATH: `${dir}:${process.env.PATH}`, FAKE_GH: dir, GITHUB_SERVER_URL: 'https://example.test', GITHUB_REPOSITORY: 'o/r', GITHUB_RUN_ID: '1', GITHUB_SHA: 'abcdef123456', ...env },
  });
  return readFileSync(join(dir, 'log'), 'utf8');
}

test('a new issue names the step and links the trace', () => {
  const wrote = file({ ...flaky, step: 'not finished: "Click" at web/e2e/harbor.spec.ts:9' }, [], { TRACES_URL: 'https://example.test/artifacts/9' });
  expect(wrote).toMatch(/^create\n/);
  expect(wrote).toContain('~~~~text\nnot finished: "Click" at web/e2e/harbor.spec.ts:9\n\nTest timeout of 30000ms exceeded.\n~~~~');
  expect(wrote).toContain('[Trace of the failed attempt](https://example.test/artifacts/9)');
});

test('a comment on the open issue carries no step or trace link when there is none', () => {
  const wrote = file(flaky, [{ number: 5, title: `Flaky on ubuntu: ${flaky.key}` }]);
  expect(wrote).toMatch(/^comment 5\n/);
  expect(wrote).toContain('~~~~text\nTest timeout of 30000ms exceeded.\n~~~~\n');
  expect(wrote).not.toContain('Trace of the failed attempt');
});
