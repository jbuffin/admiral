import { useEffect, useReducer, useRef } from 'preact/hooks';
import type { Result } from '../api';
import { canDraft, type DescribeEvent, type Describing } from '../describeDraft';

/** Runs the one draft request behind the steps; Stop and closing the panel cancel it. */
export function useDescribeDraft<S extends Describing>(step: (s: S, e: DescribeEvent) => S, start: S, request: (description: string, signal: AbortSignal) => Promise<Result<unknown>>) {
  const [s, send] = useReducer(step, start);
  const abort = useRef<AbortController | null>(null);
  const drafting = s.phase === 'drafting';
  useEffect(() => {
    if (!drafting) return;
    const t = setInterval(() => send({ type: 'tick' }), 1000);
    return () => clearInterval(t);
  }, [drafting]);
  useEffect(() => () => abort.current?.abort(), []);
  const draft = async () => {
    if (!canDraft(s.description)) return;
    send({ type: 'draft' });
    abort.current?.abort();
    const ctl = new AbortController();
    abort.current = ctl;
    const result = await request(s.description, ctl.signal);
    if (abort.current === ctl) send({ type: 'result', result });
  };
  const stop = () => {
    abort.current?.abort();
    abort.current = null;
    send({ type: 'stop' });
  };
  return { s, send, draft, stop };
}
