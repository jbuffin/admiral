// What the person at a terminal sends, as against what xterm.js itself sends in reply to the program's queries.
import type { Terminal } from '@xterm/xterm';

// Private in xterm.js, which web/package.json pins: it fires just before onData for input, and not for a reply.
interface Marking {
  _core?: { coreService?: { onUserInput?: (fn: () => void) => void } };
}

export function typedInput(term: Terminal, hostAnswers: () => boolean, send: (data: string, binary?: boolean) => void): void {
  const core = (term as unknown as Marking)._core?.coreService;
  let typed = false;
  core?.onUserInput?.(() => void (typed = true));
  term.onData((data) => {
    const user = typed;
    typed = false;
    // Without the mark every byte is sent, as a doubled reply does less harm than a lost key.
    if (user || !core?.onUserInput || !hostAnswers()) send(data);
  });
  // Mouse reports in the old encoding, which carry no mark and are never replies.
  term.onBinary((data) => {
    if (hostAnswers()) send(data, true);
  });
}
