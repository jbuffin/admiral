import { useEffect, useState } from 'preact/hooks';

/** Starts a watcher on mount and stops it on unmount. */
export function useWatch(start: () => () => void): void {
  const [first] = useState(() => start);
  useEffect(() => first(), [first]);
}
