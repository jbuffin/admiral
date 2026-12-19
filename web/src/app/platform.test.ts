import { afterEach, expect, test, vi } from 'vitest';
import { installCommand, platformNoun, setPlatform, the, these, thisOne } from './platform';

afterEach(() => setPlatform('darwin'));

test('each platform is named the way its owner would say it', () => {
  const said = (goos: string) => {
    setPlatform(goos);
    return [platformNoun(), thisOne(), the(), these()];
  };
  expect(said('darwin')).toEqual(['Mac', 'this Mac', 'the Mac', 'Macs']);
  expect(said('windows')).toEqual(['PC', 'this PC', 'the PC', 'PCs']);
  expect(said('linux')).toEqual(['computer', 'this computer', 'the computer', 'computers']);
});

test('an unknown platform reads as a computer', () => {
  setPlatform('freebsd');
  expect(thisOne()).toBe('this computer');
});

test('an install command exists only where Admiral knows the package manager', () => {
  setPlatform('darwin');
  expect(installCommand('gh')).toBe('brew install gh');
  setPlatform('linux');
  expect(installCommand('gh')).toBeNull();
});

test('before the server has named its platform the machine is a computer, and darwin once it is', async () => {
  vi.resetModules();
  const stored = new Map<string, string>();
  vi.stubGlobal('localStorage', { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => void stored.set(k, v) });
  const fresh = await import('./platform');
  expect(fresh.thisOne()).toBe('this computer');
  expect(fresh.installCommand('gh')).toBeNull();
  fresh.setPlatform('darwin');
  expect(fresh.thisOne()).toBe('this Mac');
  vi.resetModules();
  expect((await import('./platform')).thisOne()).toBe('this Mac');
  vi.unstubAllGlobals();
});
