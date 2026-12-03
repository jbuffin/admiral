import type { Signal } from '@preact/signals';
import { useLayoutEffect } from 'preact/hooks';

// A layout effect, so readers know before the next message arrives.
/** Keeps a signal equal to a component's flag while it is mounted, and false after. */
export function useMirror(into: Signal<boolean>, value: boolean): void {
  useLayoutEffect(() => {
    into.value = value;
    return () => void (into.value = false);
  }, [into, value]);
}
