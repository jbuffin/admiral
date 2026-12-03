import { useRef, useState } from 'preact/hooks';
import { Button } from './Button';
import { Icon } from './Icon';
import { copyOutcome } from './remoteTailscale';
import { selectText } from './selectText';

export function CopyCommand({
  command,
  selectHint = 'Select the command and copy it.',
  class: cls = 'gh-cmd',
  codeClass,
}: {
  command: string;
  selectHint?: string;
  class?: string;
  codeClass?: string;
}) {
  const [state, setState] = useState<'copied' | 'select' | null>(null);
  const el = useRef<HTMLElement>(null);
  const copy = async () => {
    const outcome = await copyOutcome(command, navigator.clipboard);
    if (outcome === 'select' && el.current) selectText(el.current);
    setState(outcome);
  };
  return (
    <div class={cls} role="group" aria-label={command}>
      <code ref={el} class={codeClass}>
        {command}
      </code>
      <Button label="Copy" icon onClick={() => void copy()}>
        <Icon name="copy" />
      </Button>
      <span class="note" role="status">
        {state === 'copied' ? 'Copied.' : state === 'select' ? selectHint : ''}
      </span>
    </div>
  );
}
