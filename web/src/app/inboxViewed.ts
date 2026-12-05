import { computed, effect, signal, type ReadonlySignal } from '@preact/signals';
import { call } from './api';
import { shownSources } from './fleets';
import { resolveModule } from './modules';
import { loc, surfaceOf } from './router';
import { servedBadge } from './shipsLink';

// The same choice the shell makes: a path that names no surface and no module shows the Inbox.
function inboxSurface(path: string): boolean {
  const known = surfaceOf(path);
  if (known) return known.id === 'inbox';
  const state = resolveModule(path, shownSources.value.list, shownSources.value.loaded)?.state;
  return state !== 'open' && state !== 'pending';
}

/** Tells the server the Inbox was viewed while it is on screen, visible and uncovered; returns a stop. */
export function watchInboxViewed(overlay: ReadonlySignal<boolean>): () => void {
  const visible = signal(document.visibilityState === 'visible');
  const onVisibility = () => (visible.value = document.visibilityState === 'visible');
  document.addEventListener('visibilitychange', onVisibility);
  // The badge while viewing, so moving about inside the Inbox posts nothing new.
  const toView = computed(() => (visible.value && !overlay.value && inboxSurface(loc.value.path) ? (servedBadge.value ?? 0) : 0));
  const stop = effect(() => {
    if (toView.value > 0) void call('POST', '/inbox/viewed');
  });
  return () => {
    stop();
    document.removeEventListener('visibilitychange', onVisibility);
  };
}
