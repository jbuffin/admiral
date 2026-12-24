// The server reports its GOOS on /api/v1/version; the shell remembers it so a page that cannot ask (sign-in, unreachable) still names the machine right.
import { signal } from '@preact/signals';

const KEY = 'admiral-platform';

function remembered(): string {
  try {
    return globalThis.localStorage?.getItem(KEY) || '';
  } catch {
    return '';
  }
}

// Empty until the server has answered once: no platform is guessed, so the copy says "computer".
// A signal, so a component that read the name re-renders when the server's answer changes it.
const goos = signal(remembered());

export function setPlatform(next: string | undefined): void {
  if (!next) return;
  goos.value = next;
  try {
    globalThis.localStorage?.setItem(KEY, next);
  } catch {
    /* storage blocked: the name lasts until the page closes */
  }
}

export const isWindows = (): boolean => goos.value === 'windows';
export const platformNoun = (): string => (goos.value === 'darwin' ? 'Mac' : goos.value === 'windows' ? 'PC' : 'computer');
export const thisOne = (): string => `this ${platformNoun()}`;
export const the = (): string => `the ${platformNoun()}`;
export const these = (): string => `${platformNoun()}s`;

/** The shell command that installs a tool, or null where Admiral does not know the machine's package manager. */
export function installCommand(brewFormula: string): string | null {
  return goos.value === 'darwin' ? `brew install ${brewFormula}` : null;
}
export const nounCap = (): string => {
  const n = platformNoun();
  return n[0].toUpperCase() + n.slice(1);
};
/** "This Mac": the name of the card or row for the station the server runs on. */
export const thisCap = (): string => `This ${platformNoun()}`;
