// Which keys the web terminal sends to the pane and which it leaves to the browser, by the browser's platform.
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { JoinMsg } from './bridgeReplay';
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
let opened: import('@xterm/xterm').Terminal;

// The parts of xterm.js 6.0.0 that hold the size of a cell.
interface Size {
  width: number;
  height: number;
}
interface Core {
  _renderService: { dimensions: { css: { cell: Size; canvas: Size } } };
  _charSizeService: Size;
}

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
  const { Terminal } = await import('@xterm/xterm');
  const open = Terminal.prototype.open;
  vi.spyOn(Terminal.prototype, 'open').mockImplementation(function (this: typeof opened, at: HTMLElement) {
    opened = this;
    open.call(this, at);
  });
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

// A session host that keeps its own terminal state has already answered the program's queries.
describe('what the terminal sends', () => {
  const join = (answers?: true): JoinMsg => ({
    type: 'join',
    screen: '',
    scrollback: '',
    cursor: { x: 0, y: 0, visible: true },
    modes: { alternate: false, application_cursor: false, bracketed_paste: false, mouse: false },
    size: { cols: 80, rows: 24 },
    ship: { status: 'running', exit_code: null, exit_signal: null },
    ...(answers && { answers_queries: answers }),
  });

  async function joined(answers?: true) {
    // happy-dom has no WebGL, and xterm.js is left without a renderer when the addon fails to load.
    vi.doMock('@xterm/addon-webgl', () => ({ WebglAddon: class { activate() {} dispose() {} onContextLoss() {} } }));
    await openOn('mac');
    vi.useFakeTimers();
    term!.join(join(answers));
    vi.runAllTimers();
  }

  // What the program in the pane writes.
  function output(text: string) {
    term!.write(new TextEncoder().encode(text));
    vi.runAllTimers();
  }

  afterEach(() => {
    vi.useRealTimers();
    vi.doUnmock('@xterm/addon-webgl');
  });

  const textarea = () => host.querySelector('textarea')!;

  function paste(text: string) {
    const e = new Event('paste', { bubbles: true, cancelable: true });
    Object.defineProperty(e, 'clipboardData', { value: { getData: () => text } });
    textarea().dispatchEvent(e);
    vi.runAllTimers();
  }

  // happy-dom lays nothing out, so the cell under the pointer is worked out from a cell size given here.
  function click({ clientX = 55, clientY = 45, ...mods }: { altKey?: boolean; clientX?: number; clientY?: number } = {}) {
    const core = (opened as unknown as { _core: Core })._core;
    Object.assign(core._renderService.dimensions.css.cell, { width: 10, height: 20 });
    Object.assign(core._renderService.dimensions.css.canvas, { width: opened.cols * 10, height: 480 });
    core._charSizeService.width = 10;
    core._charSizeService.height = 20;
    const screen = host.querySelector<HTMLElement>('.xterm-screen')!;
    // happy-dom computes no padding, which xterm.js's cell arithmetic reads as not a number.
    for (const at of host.querySelectorAll<HTMLElement>('.xterm, .xterm div')) at.style.padding = '0px';
    for (const [type, buttons] of [['mousedown', 1], ['mouseup', 0]] as const) {
      screen.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, button: 0, buttons, clientX, clientY, ...mods }));
    }
    vi.runAllTimers();
  }

  const DEVICE_QUERY = '\x1b[c';

  test("drops xterm.js's answer to a query", async () => {
    await joined(true);
    output(DEVICE_QUERY);
    expect(sent).toEqual([]);
  });

  test('drops a focus report', async () => {
    await joined(true);
    output('\x1b[?1004h');
    textarea().focus();
    textarea().blur();
    expect(sent).toEqual([]);
  });

  test('sends typing and a paste', async () => {
    await joined(true);
    press('c', 67, { ctrlKey: true });
    paste('ahoy');
    expect(sent).toEqual(['\x03', 'ahoy']);
  });

  test('sends an SGR mouse report', async () => {
    await joined(true);
    output('\x1b[?1000h\x1b[?1006h');
    click();
    expect(sent).toEqual(['\x1b[<0;6;3M', '\x1b[<0;6;3m']);
  });

  // Column 95 is the last the old encoding reports in one UTF-8 byte.
  test('sends a mouse report in the old encoding up to column 95', async () => {
    await joined(true);
    opened.resize(100, 24);
    output('\x1b[?1000h');
    click({ clientX: 945 });
    expect(sent).toEqual(['\x1b[M \x7f#', '\x1b[M#\x7f#']);
  });

  test('sends the cursor keys of an alt-click', async () => {
    await joined(true);
    // Alt-click moves along the cursor's own line.
    click({ altKey: true, clientY: 5 });
    expect(sent.join('')).toContain('\x1b[C');
  });

  test("sends xterm.js's answers when the host does not answer them", async () => {
    await joined();
    output(DEVICE_QUERY);
    expect(sent).toEqual(['\x1b[?1;2c']);
  });
});
