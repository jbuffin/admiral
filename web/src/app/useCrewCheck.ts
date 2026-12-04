import { useEffect, useRef } from 'preact/hooks';
import { call } from './api';
import type { CrewAnswer } from './launchForm';

/** Hands `onList` the names in the crew list at `path`; '' checks nothing, and with no names picked the list isn't read. */
export function useCrewCheck(path: string, pinned: string[], member: string, onList: (names: Set<string>) => void) {
  const done = useRef(onList);
  done.current = onList;
  useEffect(() => {
    if (!path) return;
    if (!pinned.length && !member) return done.current(new Set());
    let live = true;
    void call<CrewAnswer>('GET', path).then((r) => {
      if (live && r.ok) done.current(new Set(r.data.members.map((m) => m.name)));
    });
    return () => {
      live = false;
    };
  }, [path, pinned, member]);
}
