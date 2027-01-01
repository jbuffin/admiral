import type { RefObject } from 'preact';
import { useEffect, useLayoutEffect, useRef } from 'preact/hooks';

export type FocusTarget = RefObject<HTMLElement | null> | (() => HTMLElement | null | undefined);

const resolve = (target: FocusTarget) => (typeof target === 'function' ? target() : target.current);

// Focus runs in a passive effect, after the render that made the target visible.
// `layout` focuses before paint instead, for a target the person could reach
// and start typing into before a passive effect lands.
export function useFocusOnOpen(open: boolean, target: FocusTarget, opts?: { layout?: boolean }): void {
  const latest = useRef(target);
  latest.current = target;
  const layout = opts?.layout === true;
  useEffect(() => {
    if (open && !layout) resolve(latest.current)?.focus();
  }, [open, layout]);
  useLayoutEffect(() => {
    if (open && layout) resolve(latest.current)?.focus();
  }, [open, layout]);
}

// Only the open-to-closed edge focuses: a closed mount does nothing.
export function useFocusOnClose(open: boolean, target: FocusTarget): void {
  const latest = useRef(target);
  latest.current = target;
  const wasOpen = useRef(open);
  useEffect(() => {
    if (wasOpen.current && !open) resolve(latest.current)?.focus();
    wasOpen.current = open;
  }, [open]);
}

/** Focuses the target when `after` changes to something truthy and the control that had the focus is gone. */
export function useFocusWhenLost(after: unknown, target: FocusTarget): void {
  const latest = useRef(target);
  latest.current = target;
  useLayoutEffect(() => {
    if (after && document.activeElement === document.body) resolve(latest.current)?.focus();
  }, [after]);
}

// A box that stops being usable or goes away without a blur still tells its owner it lost focus.
export function useReleaseFocusWhen(unusable: boolean, onFocusChange: ((focused: boolean) => void) | undefined): void {
  const latest = useRef(onFocusChange);
  latest.current = onFocusChange;
  useLayoutEffect(() => {
    if (unusable) latest.current?.(false);
    return () => latest.current?.(false);
  }, [unusable]);
}

/** Each time `count` rises, focuses the target and centers it with its message, so a sticky header or a keyboard can't cover it. */
export function useShowRefusal(count: number, target: FocusTarget): void {
  const latest = useRef(target);
  latest.current = target;
  useLayoutEffect(() => {
    const el = count > 0 ? resolve(latest.current) : null;
    if (!el) return;
    el.focus({ preventScroll: true });
    (el.closest('.field, fieldset') ?? el).scrollIntoView?.({ block: 'center' });
  }, [count]);
}
