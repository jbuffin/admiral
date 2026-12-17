import { vi } from 'vitest';

/** A fetch that stays open until the page gives up, or until the returned call answers with the relay's 504. */
export function silentStation(): (error: string) => void {
  let answer: (r: Response) => void;
  vi.stubGlobal(
    'fetch',
    vi.fn(
      (_path: string, init: RequestInit) =>
        new Promise<Response>((resolve, reject) => {
          answer = resolve;
          init.signal!.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
        }),
    ),
  );
  return (error) => answer(new Response(JSON.stringify({ error }), { status: 504 }));
}
