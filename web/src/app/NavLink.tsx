import type { ComponentChildren } from 'preact';
import { fleetSearch } from './fleets';
import { useState } from 'preact/hooks';
import { go, loc, surfaceOf, surfacePath } from './router';
import { peekPath, type PeekTarget } from './shipAddress';
import type { Surface } from './surfaces';

/** Moves inside the app, so state held in memory survives; a modified or middle click stays the browser's. */
function followInApp(e: MouseEvent, path: string, search: string): boolean {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return false;
  e.preventDefault();
  go(path, search);
  return true;
}

export function Link({ surface, class: cls, onNavigate, children }: { surface: Surface; class: string; onNavigate?: () => void; children: ComponentChildren }) {
  const current = surfaceOf(loc.value.path)?.id === surface.id;
  const search = fleetSearch.value;
  return (
    <a
      class={cls}
      href={surfacePath(surface) + search}
      aria-current={current ? 'page' : undefined}
      onClick={(e) => {
        if (followInApp(e, surfacePath(surface), search)) onNavigate?.();
      }}
    >
      {children}
    </a>
  );
}

let followed = '';

/** A link from one Inbox item's page, or the Crew page, to another item. */
export function PeekLink({ target, children }: { target: PeekTarget; children: ComponentChildren }) {
  const path = peekPath(target);
  const search = fleetSearch.value;
  return (
    <a
      class="btn link"
      href={path + search}
      onClick={(e) => {
        if (followInApp(e, path, search)) followed = path;
      }}
    >
      {children}
    </a>
  );
}

/** True for the page a PeekLink just opened: its link is gone, so the page has to take the focus. */
export function useFollowedHere(): boolean {
  return useState(() => {
    const here = followed === loc.peek().path;
    if (here) followed = '';
    return here;
  })[0];
}
