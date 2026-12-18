import { signal } from '@preact/signals';
import { useEffect } from 'preact/hooks';

/** The Peek key whose Accept sheet is open: the Peek stays while the sheet does, even once its item has closed under it. */
export const pinnedPeek = signal('');

/** Lets go of the pin when the Peek that holds it unmounts with its sheet open (Back, a route change). */
export function useReleasePin(key: string) {
  useEffect(
    () => () => {
      if (pinnedPeek.value === key) pinnedPeek.value = '';
    },
    [key],
  );
}
