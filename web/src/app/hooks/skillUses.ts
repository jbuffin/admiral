import { useEffect, useRef, useState } from 'preact/hooks';
import { call } from '../api';
import type { SkillUse } from '../launchForm';

type Answer = { uses: SkillUse[] };

/** The home station's skill uses; none until they are read, or when they can't be. */
export function useSkillUses(onRead?: (uses: SkillUse[]) => void): SkillUse[] {
  const [uses, setUses] = useState<SkillUse[]>([]);
  const latest = useRef(onRead);
  latest.current = onRead;
  useEffect(() => {
    let live = true;
    void call<Answer>('GET', '/skill-uses').then((r) => {
      if (!live || !r.ok) return;
      setUses(r.data.uses);
      latest.current?.(r.data.uses);
    });
    return () => {
      live = false;
    };
  }, []);
  return uses;
}
