import { useEffect, useState } from 'preact/hooks';
import { fetchSourcePR, type PRDetail } from './api';
import type { SourceAddress } from './fleetAddress';

export type PRRead = { state: 'loading' } | { state: 'ready'; detail: PRDetail } | { state: 'failed'; error: string };

/** One PR read through its source. */
export function usePRDetail({ station, key }: SourceAddress, url: string): PRRead {
  const [read, setRead] = useState<PRRead>({ state: 'loading' });
  useEffect(() => {
    let alive = true;
    setRead({ state: 'loading' });
    void fetchSourcePR({ station, key }, url).then((r) => {
      if (alive) setRead(r.ok ? { state: 'ready', detail: r.data } : { state: 'failed', error: r.error });
    });
    return () => {
      alive = false;
    };
  }, [station, key, url]);
  return read;
}
