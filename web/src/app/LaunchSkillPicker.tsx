import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { bareSkillName, sameChoice, skillOptions, type SkillChoice, type SkillsAnswer, type SkillUse } from './launchForm';

const LIST_MAX = 264;
// About four rows: a list this tall stays below the box though there is more room above.
const LIST_ENOUGH = 186;
// Keep equal to the offset in .skill-drop (shell.css).
const GAP = 4;

interface Placement {
  above: boolean;
  maxHeight: number;
}

// The keyboard shrinks only the visual viewport and the form clips what runs past it, so room is measured inside both.
function place(input: HTMLElement, rows: number): Placement {
  const r = input.getBoundingClientRect();
  const vv = window.visualViewport;
  const form = input.closest('.launch-body')?.getBoundingClientRect();
  const viewTop = vv?.offsetTop ?? 0;
  const top = Math.max(viewTop, form?.top ?? -Infinity);
  const bottom = Math.min(viewTop + (vv?.height ?? window.innerHeight), form?.bottom ?? Infinity);
  const below = Math.max(0, bottom - r.bottom - GAP * 2);
  const above = Math.max(0, r.top - top - GAP * 2);
  const want = Math.min(LIST_ENOUGH, rows * 44 + 10);
  const down = below >= want || below >= above;
  return { above: !down, maxHeight: Math.min(LIST_MAX, down ? below : above) };
}

const same = (a: Placement | null, b: Placement) => (a && a.above === b.above && a.maxHeight === b.maxHeight ? a : b);

export const choiceLabel = (c: SkillChoice, mark: string) => (c.kind === 'skill' ? `${mark}${c.name}` : c.kind === 'commodore' ? 'Commodore' : 'Just launch');

interface Props {
  answer: SkillsAnswer | null;
  uses: SkillUse[];
  /** The box has no pick to show yet. */
  blank?: boolean;
  value: SkillChoice;
  /** What the engineer typed, or null while the box shows the pick. */
  typed: string | null;
  warning: string | null;
  failure?: string | null;
  onType: (text: string | null) => void;
  onPick: (choice: SkillChoice) => void;
}

export function LaunchSkillPicker({ answer, uses, value, blank, typed, warning, failure, onType, onPick }: Props) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const [at, setAt] = useState<Placement | null>(null);
  const rows = answer ? skillOptions(answer, typed ?? '', uses) : [];
  const shown = open && rows.length > 0;
  const rowKeys = rows.map((r) => `${r.choice.kind}:${r.label}`).join();
  const listId = `${id}-list`;

  const show = () => {
    setActive(Math.max(0, typed === null ? rows.findIndex((r) => sameChoice(r.choice, value)) : 0));
    setOpen(true);
  };

  useLayoutEffect(() => {
    // Each opening starts unplaced, so it never scrolls against the last opening's height.
    if (!shown || !input.current) return setAt(null);
    const el = input.current;
    const measure = () => setAt((cur) => same(cur, place(el, rows.length)));
    measure();
    const vv = window.visualViewport;
    vv?.addEventListener('resize', measure);
    vv?.addEventListener('scroll', measure);
    window.addEventListener('resize', measure);
    return () => {
      vv?.removeEventListener('resize', measure);
      vv?.removeEventListener('scroll', measure);
      window.removeEventListener('resize', measure);
    };
    // The list scrolls with the form, so measuring on a scroll or an unrelated render would only resize or flip it under the finger.
  }, [shown, rowKeys]);

  // Not the placement itself: a viewport change must not undo the engineer's own scroll of the list.
  const placed = at !== null;
  useEffect(() => {
    // Before placement the list has no height to scroll within.
    if (!shown || !placed) return;
    const row = document.getElementById(`${id}-${active}`);
    const list = row?.parentElement;
    if (!row || !list) return;
    // Only the list scrolls: scrollIntoView would also move the form, away from the side just measured.
    const atEnd = row.offsetTop + row.offsetHeight - list.clientHeight;
    list.scrollTop = Math.min(row.offsetTop, Math.max(list.scrollTop, atEnd));
  }, [shown, active, placed]);

  const take = (i: number) => {
    const row = rows[i];
    if (!row || row.disabled) return;
    onPick(row.choice);
    setOpen(false);
  };

  const keys = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      if (!open) return;
      e.stopPropagation();
      if (typed !== null && !bareSkillName(typed)) onType(null);
      return setOpen(false);
    }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!shown) return show();
      return setActive(Math.min(rows.length - 1, Math.max(0, active + (e.key === 'ArrowDown' ? 1 : -1))));
    }
    // An open list takes Enter to pick; the form is sent from a closed one.
    if (e.key === 'Enter' && open) {
      e.preventDefault();
      take(active);
    }
  };

  return (
    <div class="field skill-field">
      <label class="skill-label" for={`${id}-box`}>
        <span>Skill</span>
      </label>
      <div class="skill-anchor">
        <input
          ref={input}
          id={`${id}-box`}
          type="text"
          role="combobox"
          aria-expanded={shown}
          aria-controls={shown ? listId : undefined}
          aria-activedescendant={shown ? `${id}-${active}` : undefined}
          aria-autocomplete="list"
          aria-describedby={warning ? `${id}-warn` : undefined}
          aria-invalid={warning ? true : undefined}
          autocomplete="off"
          autocapitalize="off"
          spellcheck={false}
          value={typed ?? (blank ? '' : choiceLabel(value, answer?.mark ?? ''))}
          placeholder={blank ? 'Loading skills' : undefined}
          onFocus={(e) => {
            (e.currentTarget as HTMLInputElement).select();
            (e.currentTarget as HTMLInputElement).scrollIntoView?.({ block: 'nearest' });
          }}
          onClick={() => !open && show()}
          onBlur={() => {
            setOpen(false);
            if (typed !== null && !bareSkillName(typed)) onType(null);
          }}
          onInput={(e) => {
            onType((e.currentTarget as HTMLInputElement).value);
            setActive(0);
            setOpen(true);
          }}
          onKeyDown={keys}
        />
        {shown ? (
          <ul
            class={at?.above ? 'skill-options skill-drop above' : 'skill-options skill-drop'}
            role="listbox"
            id={listId}
            aria-label="Skills"
            style={at ? { maxHeight: `${at.maxHeight}px` } : { visibility: 'hidden' }}
            // Keeps focus in the box, so a tap on a row doesn't blur it and close the list first.
            onMouseDown={(e) => e.preventDefault()}
          >
            {rows.map((r, i) => (
              <li
                key={`${r.choice.kind}:${r.label}`}
                id={`${id}-${i}`}
                class={i === active ? 'skill-choice active' : 'skill-choice'}
                role="option"
                aria-selected={typed === null && sameChoice(r.choice, value)}
                aria-disabled={r.disabled ? true : undefined}
                onClick={() => take(i)}
              >
                <span class="skill-name">{`${r.mark}${r.label}`}</span>
                {r.description ? <span class="skill-desc">{r.description}</span> : null}
              </li>
            ))}
          </ul>
        ) : null}
      </div>
      {warning ? (
        <p id={`${id}-warn`} class="note warn">
          {warning}
        </p>
      ) : null}
      {failure ? <p class="note warn">{failure}</p> : null}
    </div>
  );
}
