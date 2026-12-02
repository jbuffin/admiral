// PROTOTYPE: throwaway variant switcher. Lives only on a prototype/ branch; never merge.
import { useEffect, useState } from 'preact/hooks';

const read = (keys: string[]) => {
  const v = new URLSearchParams(location.search).get('variant') ?? keys[0]!;
  return keys.includes(v) ? v : keys[0]!;
};

export function useVariant(keys: string[]): [string, (v: string) => void] {
  const [v, setV] = useState(() => read(keys));
  const set = (next: string) => {
    const u = new URL(location.href);
    u.searchParams.set('variant', next);
    history.replaceState(history.state, '', u);
    setV(next);
    window.dispatchEvent(new Event('prototype-variant'));
  };
  useEffect(() => {
    const on = () => setV(read(keys));
    window.addEventListener('prototype-variant', on);
    return () => window.removeEventListener('prototype-variant', on);
  }, []);
  return [v, set];
}

export function PrototypeSwitcher({ variants }: { variants: { key: string; name: string }[] }) {
  const keys = variants.map((v) => v.key);
  const [v, set] = useVariant(keys);
  const at = keys.indexOf(v);
  const step = (d: number) => set(keys[(at + d + keys.length) % keys.length]!);
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (t.closest('input, textarea, select, [contenteditable]')) return;
      if (e.key === 'ArrowLeft') step(-1);
      if (e.key === 'ArrowRight') step(1);
    };
    window.addEventListener('keydown', on);
    return () => window.removeEventListener('keydown', on);
  });
  if (!import.meta.env.DEV) return null;
  return (
    <div class="proto-switch" onClick={(e) => e.stopPropagation()}>
      <button type="button" aria-label="Previous variant" onClick={() => step(-1)}>‹</button>
      <span>{`${v} · ${variants[at]!.name}`}</span>
      <button type="button" aria-label="Next variant" onClick={() => step(1)}>›</button>
    </div>
  );
}
