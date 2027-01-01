import type { ComponentChildren } from 'preact';
import { createContext } from 'preact';
import { useContext, useId, useRef, useState } from 'preact/hooks';
import { ReasonContext } from './Button';
import { useListKeys } from './Sheet';
import { useOutsidePress } from './useOutsidePress';

const CloseMenu = createContext<() => void>(() => {});

/** The ⋯ button and its menu panel: keys, outside press and the busy spinner. The items are the caller's. */
export function MoreMenu({ busy = false, disabled = false, small, children }: { busy?: boolean; disabled?: boolean; small?: boolean; children: (close: () => void) => ComponentChildren }) {
  const [open, setOpen] = useState(false);
  // Adjusting state while rendering: a menu that goes disabled while open closes for good and does not reopen when re-enabled.
  if (disabled && open) setOpen(false);
  const wrap = useRef<HTMLSpanElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const close = (refocus = true) => {
    setOpen(false);
    if (refocus) trigger.current?.focus();
  };
  useListKeys(panel, open, () => close());
  useOutsidePress(open, [wrap], () => close(false));
  const pick = () => close(false);
  return (
    <span ref={wrap} class="mmenu">
      <button
        ref={trigger}
        type="button"
        class={`btn mact${small ? ' mact-small' : ''}`}
        aria-label="More actions"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-busy={busy ? 'true' : undefined}
        disabled={disabled}
        onClick={() => setOpen(!open)}
      >
        ⋯{busy ? <span class="spinner" aria-hidden="true" /> : null}
      </button>
      {open ? (
        <div ref={panel} class="menu mmenu-panel" role="menu" aria-label="More actions">
          <CloseMenu.Provider value={pick}>{children(pick)}</CloseMenu.Provider>
        </div>
      ) : null}
    </span>
  );
}

/** A menu item that acts, links or, when disabled, says why on a tap and leaves the menu open. A link keeps its element while it is disabled, so a loading answer does not swap the node under a tap. */
export function MenuItem({ label, onSelect, href, link = href !== undefined, disabled = false, reason, icon }: { icon?: ComponentChildren; label: string; onSelect?: () => void; href?: string; link?: boolean; disabled?: boolean; reason?: string }) {
  const close = useContext(CloseMenu);
  const shared = useContext(ReasonContext);
  // A link sends nothing to the ship's station, so a shared reason leaves it on.
  if (!link && shared) {
    disabled = true;
    reason = shared;
  }
  const [tipShown, setTipShown] = useState(false);
  const tip = useId();
  const showTip = disabled && tipShown && !!reason;
  const props = {
    role: 'menuitem' as const,
    class: 'menu-item',
    'aria-disabled': disabled ? ('true' as const) : undefined,
    'aria-describedby': showTip ? tip : undefined,
  };
  const body = (
    <>
      {icon}
      <span class="menu-name">{label}</span>
    </>
  );
  return (
    <div role="none">
      {link ? (
        <a
          {...props}
          {...(disabled || !href ? {} : { href })}
          tabIndex={disabled ? -1 : undefined}
          onClick={disabled ? () => setTipShown(true) : close}
          onKeyDown={(e) => {
            if (disabled && (e.key === 'Enter' || e.key === ' ')) {
              e.preventDefault();
              setTipShown(true);
            }
          }}
        >
          {body}
        </a>
      ) : (
        <button
          {...props}
          type="button"
          onClick={() => {
            if (disabled) return setTipShown(true);
            close();
            onSelect?.();
          }}
        >
          {body}
        </button>
      )}
      {showTip ? (
        <p id={tip} role="tooltip" class="menu-tip">
          {reason}
        </p>
      ) : null}
    </div>
  );
}
