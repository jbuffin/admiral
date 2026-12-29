import { useLayoutEffect } from 'preact/hooks';

/** Sizes a textarea to all of its text. */
export function useAutoGrow(target: { current: HTMLTextAreaElement | null }, text: string | undefined): void {
  useLayoutEffect(() => {
    const el = target.current;
    if (!el) return;
    const fit = () => {
      el.style.height = 'auto';
      // The border is outside scrollHeight, and the box is border-box.
      el.style.height = `${el.scrollHeight + el.offsetHeight - el.clientHeight}px`;
    };
    fit();
    // Turning the device changes the width, and so the height the text needs.
    window.addEventListener('resize', fit);
    return () => window.removeEventListener('resize', fit);
  }, [target, text]);
}
