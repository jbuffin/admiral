import type { Ref } from 'preact';
import { useRef } from 'preact/hooks';
import { approvalMarkdown } from './crewItems';
import { useRevert } from './hooks/revert';
import { renderMarkdown, renderRestrictedInline, renderRestrictedMarkdown, type ShipLinks } from './markdown';
import { copyOutcome } from './remoteTailscale';
import { go } from './router';
import { selectText } from './selectText';

export interface MarkdownViewProps {
  src: string;
  variant?: 'full' | 'restricted' | 'inline' | 'approval';
  /** False inside a button or link, which keeps its own action. */
  copy?: boolean;
  links?: ShipLinks;
  class?: string;
  tag?: 'div' | 'span' | 'p' | 'blockquote';
  elRef?: Ref<HTMLDivElement>;
}

// Backticks, tildes or an indent: the only ways markdown makes code.
const MAY_HOLD_CODE = /[`~]| {4}|\t/;

/** Markdown on the page; the one place that sets rendered HTML, and where its copy buttons act. */
export function MarkdownView({ src, variant = 'full', copy = true, links, class: cls, tag, elRef }: MarkdownViewProps) {
  const status = useRef<HTMLSpanElement>(null);
  // Set on the element, not through state: a re-render must not wait between the copy and its announcement.
  const say = (text: string) => status.current && (status.current.textContent = text);
  const revert = useRevert(2000);

  const copyFrom = async (control: Element) => {
    const block = control.matches('.md-copy');
    const code = block ? control.parentElement?.querySelector('pre > code') : control;
    if (!code) return;
    const text = code.textContent ?? '';
    // The renderer ends a block with a newline the author did not write.
    if ((await copyOutcome(block ? text.replace(/\n$/, '') : text, navigator.clipboard)) === 'select') {
      revert.flush();
      return selectText(code);
    }
    // A live region that ends on the same text is not read again.
    const again = status.current?.textContent === 'Copied';
    revert.later(() => {
      control.removeAttribute('data-copied');
      say('');
    });
    control.setAttribute('data-copied', '');
    say(again ? 'Copied again' : 'Copied');
  };
  const target = (e: Event) => (copy ? (e.target as Element).closest('.md-copy, .md-icode') : null);
  const onClick = (e: MouseEvent) => {
    const control = target(e);
    if (control) return void copyFrom(control);
    // A link into the app opens in place, as an Open ship button does; a modifier-click is left to the browser.
    const a = (e.target as Element).closest?.('a[data-app]');
    if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    const href = a.getAttribute('href') ?? '';
    const at = href.search(/[?#]/);
    go(at < 0 ? href : href.slice(0, at), at < 0 ? '' : href.slice(at));
  };
  // A block's control is a real button, which turns Enter and Space into a click itself.
  const onKeyDown = (e: KeyboardEvent) => {
    const control = target(e);
    if (!control?.matches('.md-icode') || (e.key !== 'Enter' && e.key !== ' ')) return;
    e.preventDefault();
    e.stopPropagation();
    if (!e.repeat) void copyFrom(control);
  };

  const Tag = (tag ?? (variant === 'inline' ? 'span' : 'div')) as 'div';
  const props = { ref: elRef, class: cls ? `md ${cls}` : 'md', onClick, onKeyDown };
  const opts = { copy };
  return (
    <>
      {variant === 'inline' ? (
        <Tag {...props} dangerouslySetInnerHTML={{ __html: renderRestrictedInline(src, opts) }} />
      ) : variant === 'restricted' ? (
        <Tag {...props} dangerouslySetInnerHTML={{ __html: renderRestrictedMarkdown(src, opts) }} />
      ) : variant === 'approval' ? (
        <Tag {...props} dangerouslySetInnerHTML={{ __html: approvalMarkdown(src, opts) }} />
      ) : (
        <Tag {...props} dangerouslySetInnerHTML={{ __html: renderMarkdown(src, links, opts) }} />
      )}
      {copy && MAY_HOLD_CODE.test(src) ? (
        <span ref={status} class="visually-hidden" role="status" />
      ) : null}
    </>
  );
}
