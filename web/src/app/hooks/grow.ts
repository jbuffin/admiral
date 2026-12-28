import { useLayoutEffect } from 'preact/hooks';

/** Sizes a textarea to all of its text. */
export function useAutoGrow(target: { current: HTMLTextAreaElement | null }, text: string | undefined): void {
  useLayoutEffect(() => {
    const el = target.current;
    if (!el) return;
    el.style.height = 'auto';
    // The border is outside scrollHeight, and the box is border-box.
    el.style.height = `${el.scrollHeight + el.offsetHeight - el.clientHeight}px`;
  }, [text]);
}
