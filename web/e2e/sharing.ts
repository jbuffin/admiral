import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';
import { expect } from './fixtures';

export function answerer(rest: string) {
  mkdirSync(rest, { recursive: true });
  return (key: string, endpoint: string, body: unknown, status = 200, method = 'GET') => {
    writeFileSync(join(rest, `${key}.endpoint`), endpoint);
    writeFileSync(join(rest, `${key}.method`), method);
    writeFileSync(join(rest, `${key}.status`), String(status));
    writeFileSync(join(rest, `${key}.json`), JSON.stringify(body));
  };
}

export async function turnOnSharing(page: Page, url: string, fleet = 'zulu') {
  await page.goto(url + `app/preferences/${fleet}/fleet`);
  await page.getByRole('switch', { name: 'Crew sharing' }).click();
  await expect(page.getByRole('switch', { name: 'Crew sharing' })).toHaveAttribute('aria-checked', 'true');
}
