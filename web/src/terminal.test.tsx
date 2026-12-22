// Which keys the web terminal sends to the pane and which it leaves to the browser, by the browser's platform.
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { Term } from './terminal';

const BROWSERS = {
  windows: {
    userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36',
    platform: 'Win32',
    brand: 'Windows',
  },
  mac: {
    userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15',
    platform: 'MacIntel',
    brand: 'macOS',
  },
  linux: {
    userAgent: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36',
    platform: 'Linux x86_64',
    brand: 'Linux',
  },
};

let term: Term | undefined;
let host: HTMLDivElement;
let sent: string[];

beforeEach(() => {
  // happy-dom has no FontFaceSet.
  Object.defineProperty(document, 'fonts', { configurable: true, value: { load: async () => [] } });
});

afterEach(() => {
  term?.dispose();
  term = undefined;
  host.remove();
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, 'userAgentData');
  Reflect.deleteProperty(document, 'fonts');
});

// The station runs the other OS, so a rule that reads the station's platform gives the wrong answer.
async function openOn(browser: keyof typeof BROWSERS) {
  const b = BROWSERS[browser];
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(b.userAgent);
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue(b.platform);
  Object.defineProperty(navigator, 'userAgentData', { configurable: true, value: { platform: b.brand } });
  // xterm.js and the terminal may read the platform as they load.
  vi.resetModules();
  (await import('./app/platform')).setPlatform(browser === 'windows' ? 'darwin' : 'windows');
  const { createTerminal } = await import('./terminal');
  host = document.createElement('div');
  document.body.append(host);
  term = await createTerminal(host);
  sent = [];
  term.onData((data) => sent.push(data));
}

function press(key: string, keyCode: number, mods: { ctrlKey?: boolean; shiftKey?: boolean }) {
  const e = new KeyboardEvent('keydown', { key, keyCode, bubbles: true, cancelable: true, ...mods });
  host.querySelector('textarea')!.dispatchEvent(e);
  return e;
}

const ctrlV = () => press('v', 86, { ctrlKey: true });
const ctrlShiftV = () => press('V', 86, { ctrlKey: true, shiftKey: true });

describe('a Windows browser', () => {
  test('leaves Ctrl+V to the browser to paste', async () => {
    await openOn('windows');
    const e = ctrlV();
    expect(sent).toEqual([]);
    expect(e.defaultPrevented).toBe(false);
  });

  test('leaves Ctrl+Shift+V to the browser to paste', async () => {
    await openOn('windows');
    const e = ctrlShiftV();
    expect(sent).toEqual([]);
    expect(e.defaultPrevented).toBe(false);
  });

  test('still sends Ctrl+C to the pane', async () => {
    await openOn('windows');
    press('c', 67, { ctrlKey: true });
    expect(sent).toEqual(['\x03']);
  });
});

describe('a Mac browser', () => {
  test('sends Ctrl+V to the pane', async () => {
    await openOn('mac');
    ctrlV();
    expect(sent).toEqual(['\x16']);
  });

  // xterm.js sends nothing for Ctrl+Shift+V.
  test('leaves Ctrl+Shift+V to the browser', async () => {
    await openOn('mac');
    const e = ctrlShiftV();
    expect(sent).toEqual([]);
    expect(e.defaultPrevented).toBe(false);
  });
});

describe('a Linux browser', () => {
  test('sends Ctrl+V to the pane', async () => {
    await openOn('linux');
    ctrlV();
    expect(sent).toEqual(['\x16']);
  });
});
