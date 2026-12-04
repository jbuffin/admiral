import { useEffect, useRef } from 'preact/hooks';
import { call } from './api';
import type { CrewAnswer } from './launchForm';

/** Hands `onList` the names in the crew list at `path`, or `onFail` why it wasn't read; '' checks nothing, and with no names picked the list isn't read. */
export function useCrewCheck(path: string, pinned: string[], member: string, onList: (names: Set<string>) => void, onFail: (error: string) => void) {
  const done = useRef(onList);
  done.current = onList;
  const failed = useRef(onFail);
  failed.current = onFail;
  useEffect(() => {
    if (!path) return;
    if (!pinned.length && !member) return done.current(new Set());
    let live = true;
    void call<CrewAnswer>('GET', path).then((r) => {
      if (!live) return;
      if (!r.ok) return failed.current(r.error);
      done.current(new Set(r.data.members.map((m) => m.name)));
    });
    return () => {
      live = false;
    };
  }, [path, pinned, member]);
}
