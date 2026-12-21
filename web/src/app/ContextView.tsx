import { MarkdownView } from './MarkdownView';

// What the rendering can hide but the Answer turn still carries: invisible format characters, link reference definitions and character references.
const HIDDEN = /\p{Cf}|^ {0,3}\[[^\]\n]+\]:|&(#\d+|#x[\da-f]+|[a-z][a-z\d]*);/imu;

const visible = (s: string) => s.replace(/\p{Cf}/gu, (c) => `<U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}>`);

/** AdmiralBot's context as markdown; when the markdown would hide some of it, the exact text shows beside it. */
export function ContextView({ src, class: cls }: { src: string; class?: string }) {
  return (
    <>
      <MarkdownView src={src} variant="restricted" class={cls} />
      {HIDDEN.test(src) ? (
        <details class="context-raw">
          <summary>Exact text AdmiralBot will read</summary>
          <pre>{visible(src)}</pre>
        </details>
      ) : null}
    </>
  );
}
