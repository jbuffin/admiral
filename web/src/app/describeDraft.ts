// The describe-and-draft steps that Add crew and Add mission share: nothing is written until the draft is saved.
import type { Result } from './api';

export const DESCRIPTION_MAX = 4000;

/** A description with something in it, of at most 4000 code points, which is how the server counts. */
export const canDraft = (description: string) => description.trim() !== '' && [...description].length <= DESCRIPTION_MAX;

export interface Describing {
  phase: 'describe' | 'drafting' | 'draft' | 'failed' | 'nojudge';
  description: string;
  seconds: number;
  error?: string;
  kind?: string;
  reason?: string;
}

export const DESCRIBE_START: Describing = { phase: 'describe', description: '', seconds: 0 };

export type DescribeEvent =
  | { type: 'edit'; description: string }
  | { type: 'draft' }
  | { type: 'tick' }
  | { type: 'stop' }
  | { type: 'result'; result: Result<unknown> }
  | { type: 'discard' };

/** The panel's steps; read takes the draft route's answer, null for one it can't use. The description survives every one of them, and a result that lands outside drafting is stale. */
export function draftSteps<R extends object>(read: (raw: unknown) => R | null) {
  return (s: Describing & Partial<R>, e: DescribeEvent): Describing & Partial<R> => {
    const at = (rest: Partial<Describing>) => ({ phase: 'describe', description: s.description, seconds: 0, ...rest }) as Describing & Partial<R>;
    switch (e.type) {
      case 'edit':
        return { ...s, description: e.description };
      case 'draft':
        return s.phase !== 'drafting' && s.phase !== 'draft' && canDraft(s.description) ? at({ phase: 'drafting' }) : s;
      case 'tick':
        return s.phase === 'drafting' ? { ...s, seconds: s.seconds + 1 } : s;
      case 'stop':
        return s.phase === 'drafting' ? at({}) : s;
      case 'discard':
        return s.phase === 'draft' ? at({}) : s;
      case 'result': {
        if (s.phase !== 'drafting') return s;
        const r = e.result;
        if (r.ok) {
          const draft = read(r.data);
          return draft ? { ...at({ phase: 'draft' }), ...draft } : at({ phase: 'failed', kind: 'bad reply', error: "The draft's answer couldn't be read." });
        }
        if (r.aborted) return at({});
        if (r.status === 409 && r.reason) return at({ phase: 'nojudge', reason: r.reason });
        return at({ phase: 'failed', kind: r.kind ?? 'error', error: r.error });
      }
    }
  };
}
