import { defineConfig } from '@playwright/test';
import { existsSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const bin = resolve(dirname(fileURLToPath(import.meta.url)), '..', 'bin', 'admiral');
if (!existsSync(bin)) {
  throw new Error('bin/admiral not found: run make build');
}

// A spawn with no env inherits this process's, so a ship's variables go before any worker starts.
for (const key of Object.keys(process.env)) {
  if (key.startsWith('ADMIRAL_') && !key.startsWith('ADMIRAL_E2E_')) delete process.env[key];
}

const phoneSpecs =/-phone\.spec\.ts$/;

export default defineConfig({
  testDir: './e2e',
  // A browser test can flake on the runner's WebKit. On CI a failed test runs again; one that then passes leaves the run
  // green and is reported flaky, and CI tracks it as an issue to fix (e2e/flaky-report.ts). Locally a failure stays a failure.
  retries: process.env.CI ? 2 : 0,
  // 0 makes an assertion wait for its condition until the test's own deadline, the one clock a test has.
  expect: { timeout: 0 },
  workers: process.env.CI ? undefined : 3,
  reporter: [['list'], ['./e2e/half-timeout.ts'], ['./e2e/flaky-report.ts']],
  use: {
    // The journeys fake the API with page.route, which a worker would bypass; the install journeys allow it.
    serviceWorkers: 'block',
    trace: process.env.CI ? 'retain-on-failure' : { mode: 'retain-on-failure', screenshots: false },
  },
  projects: [
    {
      name: 'ipad-landscape',
      testIgnore: phoneSpecs,
      use: { browserName: 'webkit', viewport: { width: 1194, height: 834 }, hasTouch: true, isMobile: true },
    },
    {
      name: 'phone',
      testMatch: phoneSpecs,
      use: { browserName: 'webkit', viewport: { width: 402, height: 874 }, hasTouch: true, isMobile: true },
    },
  ],
});
