import { useLayoutEffect, useRef } from 'preact/hooks';

/** Calls `expire` each time `stale` turns true, so what it drops stays dropped if `stale` turns false again. */
export function useExpire(stale: boolean, expire: () => void): void {
  const latest = useRef(expire);
  latest.current = expire;
  useLayoutEffect(() => {
    if (stale) latest.current();
  }, [stale]);
}
