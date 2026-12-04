import { cleanup } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach } from 'vitest';

// Vitest globals are off, so Testing Library cannot register its own cleanup.
// Preact defers effect cleanups on unmount to after paint; act runs them before the next test starts.
afterEach(() => {
  void act(() => cleanup());
});
