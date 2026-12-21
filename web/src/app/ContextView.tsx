import { MarkdownView } from './MarkdownView';
import { hidesText, INVISIBLE } from './markdown';

const visible = (s: string) => s.replace(new RegExp(INVISIBLE.source, 'gu'), (c) => `<U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}>`);

/** AdmiralBot's context as markdown; when the markdown would hide some of it, the exact text shows beside it. */
export function ContextView({ src, class: cls }: { src: string; class?: string }) {
  return (
    <>
      <MarkdownView src={src} variant="restricted" class={cls} />
      {hidesText(src) ? (
        <details class="context-raw">
          <summary>Exact text AdmiralBot will read</summary>
          <pre class="inbox-pre">{visible(src)}</pre>
        </details>
      ) : null}
    </>
  );
}
