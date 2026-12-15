import { signal } from '@preact/signals';

/** The Peek key whose Accept sheet is open: the Peek stays while the sheet does, even once its item has closed under it. */
export const pinnedPeek = signal('');
