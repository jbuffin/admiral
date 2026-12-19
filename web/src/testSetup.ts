import { cleanup, render } from '@testing-library/preact';
import { h } from 'preact';
import { useEffect } from 'preact/hooks';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach } from 'vitest';
import { setPlatform } from './app/platform';

const Flush = () => {
  useEffect(() => {});
  return null;
};

// Vitest globals are off, so Testing Library cannot register its own cleanup.
// Preact defers effect cleanups until after paint, and act flushes only if something is queued while it runs,
// so Flush's effect also runs what a test's own unmount left pending, before the next test starts.
afterEach(() => {
  void act(() => {
    render(h(Flush, null));
    cleanup();
  });
});

// The wording tests read Mac copy; the unknown-platform default is pinned in platform.test.ts.
beforeEach(() => setPlatform('darwin'));
