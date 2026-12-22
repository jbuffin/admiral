import type { Result } from './api';

/**
 * What an Install or Update of Commodore came to, in words for the engineer: what happened, whether it is a real
 * problem, and what to do next. Every way the request can end has its own words, so none reads as a bare error.
 */
export interface CommodoreOutcome {
  /** done: it worked. fine: it did not run or did not matter, and nothing is wrong. problem: the engineer has to act. */
  tone: 'done' | 'fine' | 'problem';
  what: string;
  worry: string;
  next: string;
  /** What Admiral or the harness said, word for word. */
  detail?: string;
  commandsLabel?: string;
  commands?: string[];
  output?: string;
}

export interface CommodoreAsk {
  action: 'install' | 'update';
  /** The dock's harness: claude, codex or copilot. */
  harness: string;
  /** The fleet's key, for a command that names it. */
  fleet: string;
  /** The label of the button the words send the engineer back to, where it is not the launch dialog's. */
  button?: string;
  /** The name of the other station the dock is on; unset for this station's. */
  station?: string;
}

/** The answer to a run that worked. */
export interface CommodoreDone {
  state: string;
  /** Set when the version can't be read: whether a plain skill folder is why, and the folder that wins. */
  loose?: boolean;
  path?: string;
  installed?: string;
  minimum?: string;
  latest?: string;
  version?: string;
  warning?: string;
  commands?: string[];
}

const HARNESS_NAMES: Record<string, string> = { claude: 'Claude Code', codex: 'Codex', copilot: 'Copilot CLI' };
export const harnessName = (h: string) => HARNESS_NAMES[h] ?? h;
const button = (a: CommodoreAsk['action']) => (a === 'install' ? 'Install Commodore' : 'Update');
const pastTense = (a: CommodoreAsk['action']) => (a === 'install' ? 'installed' : 'updated');
const BY_HAND = 'To run it by hand in a terminal:';
const REOPEN = 'Close this and open it again';
const LOOSE_FIX = 'Press Switch to plugin in the Commodore sheet, which the badge beside the version opens. It installs the harness plugin and moves the loose skills into a backup.';
export const unreadableVersion = (path?: string) =>
  `${path ? `Commodore loads from ${path}, but its` : "This dock's Commodore"} version can't be read, so Admiral can't tell what to fix.`;
export const unreadableSteps = (path?: string) =>
  `${path ? `Check that ${path} is the copy you mean to use. ` : ''}To use the harness plugin instead, move ${path ? 'that folder' : 'that copy'} out of the way and press Install.`;
const SIGN_IN = /not (logged|signed) in|log ?in|sign ?in|unauthori[sz]ed|authenticat/i;

/** Words for a run the server answered with 200. */
export function commodoreSucceeded(ask: CommodoreAsk, done: CommodoreDone): CommodoreOutcome {
  const { action } = ask;
  const version = done.version ? ` ${done.version}` : '';
  if (done.state === 'ok' && done.warning) {
    return {
      tone: 'fine',
      what: `Commodore${version} is installed, but Admiral couldn't turn on auto-update for it.`,
      worry: "Not urgent: Commodore works now. New releases just won't arrive on their own, and the Commodore badge will say when this Admiral needs one.",
      next: "No action needed. To turn auto-update on yourself, set autoUpdate to true on the jbuffin/skills marketplace's entry under extraKnownMarketplaces in this dock's settings.json.",
      detail: done.warning,
    };
  }
  if (done.state === 'ok') {
    return action === 'install'
      ? { tone: 'done', what: `Commodore${version} is installed.`, worry: 'Nothing to worry about.', next: 'No action needed. New launches from this dock can use it.' }
      : {
          tone: 'done',
          what: done.version ? `Commodore is updated to ${done.version}.` : 'Commodore is updated.',
          worry: 'Nothing to worry about.',
          next: 'No action needed. Ships already running keep the Commodore they started with; new launches, and ships woken or resumed, get the new version. Nothing is restarted.',
        };
  }
  const byHand = done.commands?.length ? { commandsLabel: BY_HAND, commands: done.commands } : {};
  if (done.state === 'update-available') {
    // An Update promises the latest, so staying behind is a problem to fix by hand.
    if (action === 'update') {
      return {
        tone: 'problem',
        what: `The update ran, but Commodore is still ${done.installed ?? done.version ?? 'an older version'}, behind the latest version, ${done.latest}.`,
        worry: 'This is a real problem: launches from this dock still get the old Commodore.',
        next: `This dock's copy of the jbuffin/skills marketplace may not have the new release yet. Run the commands below in a terminal and read what they print, then ${REOPEN.toLowerCase()}. If they say Commodore is already up to date, the release hasn't reached the marketplace and there is nothing more to do until it does.`,
        detail: done.warning,
        ...byHand,
      };
    }
    // An Install only promises a Commodore that works, so its commands are not offered again.
    return {
      tone: 'fine',
      what: `Commodore${version} is installed and works.`,
      worry: `Nothing to worry about: a newer version, ${done.latest}, is available.`,
      next: 'No action needed. New launches from this dock can use it.',
      detail: done.warning,
    };
  }
  if (done.state === 'outdated') {
    const installed = done.installed ?? done.version;
    return {
      tone: 'problem',
      what: `The ${action} ran, but Commodore is still ${installed ?? 'an older version'}${done.minimum ? `, older than the ${done.minimum} this Admiral needs` : ''}.`,
      worry: 'This is a real problem: launches from this dock still get the old Commodore.',
      next: `This dock's copy of the jbuffin/skills marketplace may not have the new release yet. Run the command below in a terminal and read what it prints, then ${REOPEN.toLowerCase()}. If it says Commodore is already up to date, the release isn't out yet and there is nothing more to do until it is.`,
      ...byHand,
    };
  }
  if (done.state === 'unknown-version' && !done.loose) {
    return {
      tone: 'problem',
      what: `The ${action} finished, but the version of the Commodore this dock loads can't be read.`,
      worry: unreadableVersion(done.path),
      next: unreadableSteps(done.path),
    };
  }
  if (done.state === 'unknown-version') {
    return {
      tone: 'problem',
      what: `The ${action} finished, but this dock still loads Commodore as loose skills, so Admiral can't tell which version runs.`,
      worry: "Not urgent: Commodore works, but Admiral can't keep a loose copy up to date.",
      next: LOOSE_FIX,
    };
  }
  return {
    tone: 'problem',
    what: `The ${action} finished, but Admiral still can't find the Commodore plugin on this dock.`,
    worry: 'This is a real problem: launches from this dock run without Commodore.',
    next: `Run the commands below in a terminal and read what they print, then ${REOPEN.toLowerCase()}.`,
    ...byHand,
  };
}

/** Words for a run that did not answer 200: refused, failed, or never reached Admiral. */
export function commodoreFailed(ask: CommodoreAsk, r: Extract<Result<unknown>, { ok: false }>): CommodoreOutcome {
  const { action, harness, fleet } = ask;
  const machine = ask.station ?? 'this machine';
  const name = harnessName(harness);
  const again = `press ${ask.button ?? button(action)} again`;
  const byHand = r.commands?.length ? { commandsLabel: BY_HAND, commands: r.commands } : {};
  const output = r.output ? { output: r.output } : {};

  if (r.aborted) {
    return {
      tone: 'fine',
      what: `The ${action} request was stopped before Admiral answered.`,
      worry: `Probably nothing to worry about, but the ${action} may still have run.`,
      next: `${REOPEN} to see Commodore's state now.`,
    };
  }
  if (r.timedOut) {
    return {
      tone: 'fine',
      what: `Admiral didn't answer before this page stopped waiting, so the result of the ${action} isn't known yet.`,
      worry: `Not necessarily a problem: the ${action} may still be running, or may have finished.`,
      next: `Wait a minute, then ${REOPEN.toLowerCase()}. Only ${again} if Commodore still shows as ${action === 'install' ? 'not installed' : 'out of date'}.`,
    };
  }
  if (r.status === undefined) {
    return {
      tone: 'problem',
      what: `This page couldn't reach Admiral, so the ${action} may not have started.`,
      worry: 'This is a connection problem between this page and Admiral, not a problem with Commodore.',
      next: `Check that Admiral is running and this device can reach it, reload the page, then ${again}.`,
      detail: r.error,
    };
  }
  if (r.status === 401) {
    return {
      tone: 'fine',
      what: `You're signed out of Admiral, so the ${action} didn't run.`,
      worry: 'Nothing is wrong with Commodore.',
      next: `Sign in again, then ${again}.`,
    };
  }

  switch (r.code) {
    case 'busy':
      return {
        tone: 'fine',
        what: `Another install or update of Commodore is already running on this ${name} dock, so this one didn't start.`,
        worry: 'Nothing to worry about: it was started from another window, or from a fleet that shares this configuration directory.',
        next: `Wait for it to finish (up to 5 minutes), then ${REOPEN.toLowerCase()} to see the result.`,
      };
    case 'nothing-to-fix':
      return {
        tone: 'fine',
        what: `Commodore has nothing left to fix on this ${name} dock, so nothing was changed.`,
        worry: 'Nothing to worry about: it was fixed after this page last checked.',
        next: `${REOPEN} to see Commodore's state now.`,
      };
    case 'nothing-to-update':
      if (r.state === 'ok') {
        return {
          tone: 'fine',
          what: 'Commodore is already up to date on this dock, so there was nothing to update.',
          worry: 'Nothing to worry about: it was updated after this page last checked.',
          next: `No action needed. ${REOPEN} to clear the Update button.`,
        };
      }
      if (r.state === 'missing') {
        return {
          tone: 'fine',
          what: 'Commodore is no longer installed on this dock, so there was nothing to update.',
          worry: 'Not a fault: Admiral works without Commodore, but task-force launches, the built-in crew, the autopilot judge and Hand to Commodore need it.',
          next: `${REOPEN}, then press Install Commodore.`,
        };
      }
      if (r.state === 'unknown-version' && !r.loose) {
        return {
          tone: 'fine',
          what: "Admiral can't read the version of Commodore on this dock, so Update can't change it.",
          worry: unreadableVersion(r.path),
          next: unreadableSteps(r.path),
        };
      }
      if (r.state === 'unknown-version') {
        return {
          tone: 'fine',
          what: "Commodore is installed on this dock as loose skills, not as the plugin, so Update can't change it.",
          worry: "Not urgent: the loose copy works, but Admiral can't tell its version or keep it up to date.",
          next: LOOSE_FIX,
        };
      }
      break;
    case 'fleet-not-found':
      return {
        tone: 'fine',
        what: `Fleet ${fleet} is no longer in Admiral's settings, so nothing was ${pastTense(action)}.`,
        worry: 'Not a problem with Commodore: the fleet was removed or renamed after this page loaded.',
        next: `${REOPEN} to see the current fleets.`,
      };
    case 'no-dock':
      return {
        tone: 'fine',
        what: `Fleet ${fleet} no longer has a ${name} dock, so nothing was ${pastTense(action)}.`,
        worry: "Not a problem with Commodore: the dock was removed from the fleet after this page loaded.",
        next: `${REOPEN} to see the current docks.`,
      };
    case 'bad-request':
      return {
        tone: 'problem',
        what: `Admiral rejected the ${action} request as malformed, so nothing was ${pastTense(action)}.`,
        worry: 'This is a bug in Admiral, not a problem with Commodore.',
        next: `Reload the page and ${again}. If it happens again, report it with the message below.`,
        detail: r.error,
      };
    case 'internal':
      return {
        tone: 'problem',
        what: `Admiral couldn't start the ${action}, so Commodore is unchanged.`,
        worry: 'This is a problem inside Admiral, not with Commodore.',
        next: `Try again. If it keeps failing, check Admiral's log, or run the commands below in a terminal.`,
        detail: r.error,
        ...byHand,
      };
    case 'no-executable':
      return {
        tone: 'problem',
        what: `${name} isn't installed on ${machine}: Admiral found no ${harness} executable for this dock, so nothing was ${pastTense(action)}.`,
        worry: `This is a real problem for this dock: it can't run ${name} at all until the executable is there.`,
        next: `Install ${name}, or point the dock at it with the command below, then ${again}.`,
        commandsLabel: 'To point the dock at it:',
        commands: [`admiral fleet edit ${fleet} --executable ${harness}=<path to ${harness}>`],
      };
    case 'unsupported-harness':
      return {
        tone: 'fine',
        what: `Admiral can't ${action} Commodore on a ${name} dock: it only knows the plugin commands for Claude Code, Codex and Copilot CLI.`,
        worry: 'Not a fault: this dock runs without Commodore.',
        next: "No action needed. To use Commodore here, install it with that harness's own plugin tools.",
      };
    case 'timed-out':
      return {
        tone: 'problem',
        what: `The ${action} didn't finish in time, so Admiral stopped it and Commodore is unchanged.`,
        worry: `This is a real problem. It's usually a slow or blocked network, or ${name} waiting for a sign-in or an answer.`,
        next: `Run the commands below in a terminal to see where it stops. If ${name} asks you to sign in, do that, then ${again}.`,
        detail: r.error,
        ...byHand,
        ...output,
      };
    case 'command-failed':
    case undefined:
      if (r.code === 'command-failed' || r.status === 502) {
        const signIn = SIGN_IN.test(r.output ?? '') || SIGN_IN.test(r.error);
        return {
          tone: 'problem',
          what: r.command ? `${r.command} failed, so Commodore wasn't ${pastTense(action)}.` : `A ${name} plugin command failed, so Commodore wasn't ${pastTense(action)}.`,
          worry: 'This is a real problem: Commodore on this dock is unchanged.',
          next: signIn
            ? `${name} says it isn't signed in. Sign ${name} in for this dock (run it and log in), then ${again}.`
            : `Read the output below for the reason, fix it, then ${again}. Or run the commands below in a terminal.`,
          detail: r.error,
          ...byHand,
          ...output,
        };
      }
  }
  return {
    tone: 'problem',
    what: `The ${action} failed, and Admiral didn't say how.`,
    worry: "Treat it as a real problem until Commodore's state says otherwise.",
    next: r.commands?.length
      ? `${REOPEN} to check Commodore's state. If it hasn't changed, run the commands below in a terminal.`
      : `${REOPEN} to check Commodore's state, then ${again} if it hasn't changed.`,
    detail: r.error,
    ...byHand,
    ...output,
  };
}
