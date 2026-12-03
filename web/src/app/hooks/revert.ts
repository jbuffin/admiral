import { useEffect, useRef } from 'preact/hooks';

/** Undoes a passing change after a delay; a newer change undoes the one before it first. */
export function useRevert(ms: number): (undo: () => void) => void {
  const pending = useRef<{ timer: ReturnType<typeof setTimeout>; undo: () => void } | null>(null);
  useEffect(() => () => clearTimeout(pending.current?.timer), []);
  return (undo) => {
    if (pending.current) {
      clearTimeout(pending.current.timer);
      pending.current.undo();
    }
    pending.current = { timer: setTimeout(undo, ms), undo };
  };
}
