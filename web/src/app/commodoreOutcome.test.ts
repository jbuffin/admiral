import { describe, expect, test } from 'vitest';
import type { Result } from './api';
import { commodoreFailed, commodoreSucceeded, type CommodoreAsk, type CommodoreOutcome } from './commodoreOutcome';

type Failure = Extract<Result<unknown>, { ok: false }>;

const update: CommodoreAsk = { action: 'update', harness: 'claude', fleet: 'work' };
const install: CommodoreAsk = { action: 'install', harness: 'claude', fleet: 'work' };
const updateCmd = ['claude plugin update jasonbuffin@jbuffinskills'];
const fail = (f: Partial<Failure>): Failure => ({ ok: false, error: 'x', ...f });

// No outcome may come back as a bare error: each says what happened, whether to worry, and what to do.
function says(o: CommodoreOutcome) {
  expect(o.what.length).toBeGreaterThan(20);
  expect(o.worry.length).toBeGreaterThan(10);
  expect(o.next.length).toBeGreaterThan(10);
  expect(o.what).not.toMatch(/^there('s| is) a problem/i);
}

describe('a run that answered 200', () => {
  test('an update to ok names the new version and says no action is needed', () => {
    const o = commodoreSucceeded(update, { state: 'ok', version: '3.6.0' });
    says(o);
    expect(o).toMatchObject({ tone: 'done', what: 'Commodore is updated to 3.6.0.', worry: 'Nothing to worry about.' });
    expect(o.next).toMatch(/^No action needed\./);
    expect(o.next).toContain('keep the Commodore they started with');
  expect(o.next).toContain('woken or resumed');
  });

  test('an update to ok with no version still reads whole', () => {
    expect(commodoreSucceeded(update, { state: 'ok' }).what).toBe('Commodore is updated.');
  });

  test('an install to ok names the version and needs nothing', () => {
    const o = commodoreSucceeded(install, { state: 'ok', version: '3.6.0' });
    says(o);
    expect(o).toMatchObject({ tone: 'done', what: 'Commodore 3.6.0 is installed.' });
    expect(o.next).toMatch(/^No action needed/);
  });

  test('an install whose auto-update could not be turned on is not urgent and names the settings key', () => {
    const o = commodoreSucceeded(install, { state: 'ok', version: '3.6.0', warning: 'could not turn on auto-update: settings.json is not JSON' });
    says(o);
    expect(o.tone).toBe('fine');
    expect(o.what).toBe("Commodore 3.6.0 is installed, but Admiral couldn't turn on auto-update for it.");
    expect(o.worry).toMatch(/^Not urgent/);
    expect(o.next).toContain('autoUpdate to true on the jbuffin/skills marketplace');
    expect(o.detail).toBe('could not turn on auto-update: settings.json is not JSON');
  });

  test('an update that ran but left Commodore outdated is a real problem with the command to run by hand', () => {
    const o = commodoreSucceeded(update, { state: 'outdated', installed: '3.2.0', minimum: '3.5.0', version: '3.2.0', commands: updateCmd });
    says(o);
    expect(o.tone).toBe('problem');
    expect(o.what).toBe('The update ran, but Commodore is still 3.2.0, older than the 3.5.0 this Admiral needs.');
    expect(o.worry).toMatch(/real problem/);
    expect(o.next).toMatch(/marketplace/);
    expect(o.commands).toEqual(updateCmd);
  });

  const behind = { state: 'update-available', version: '3.8.0', installed: '3.8.0', latest: '3.8.1' };

  test('an install that worked but is behind the latest version is not a problem', () => {
    const o = commodoreSucceeded(install, behind);
    says(o);
    expect(o).toMatchObject({ tone: 'fine', what: 'Commodore 3.8.0 is installed and works.', worry: 'Nothing to worry about: a newer version, 3.8.1, is available.' });
    expect(`${o.what} ${o.worry} ${o.next}`).not.toMatch(/can't find/);
  });

  test('an update that ran but is still behind the latest version is a problem with the commands to run by hand', () => {
    const commands = ['claude plugin marketplace update jbuffinskills', ...updateCmd];
    const o = commodoreSucceeded(update, { ...behind, commands });
    says(o);
    expect(o.tone).toBe('problem');
    expect(o.what).toBe('The update ran, but Commodore is still 3.8.0, behind the latest version, 3.8.1.');
    expect(o.next).toMatch(/marketplace may not have the new release yet/);
    expect(o.commandsLabel).toBeDefined();
    expect(o.commands).toEqual(commands);
  });

  test('a run that left the plugin missing is a real problem with the commands', () => {
    const o = commodoreSucceeded(install, { state: 'missing', commands: ['claude plugin install jasonbuffin@jbuffinskills'] });
    says(o);
    expect(o.tone).toBe('problem');
    expect(o.what).toBe("The install finished, but Admiral still can't find the Commodore plugin on this dock.");
    expect(o.commands).toHaveLength(1);
  });

  test('a run that left loose skills in charge says how to switch', () => {
    const o = commodoreSucceeded(update, { state: 'unknown-version', loose: true });
    says(o);
    expect(o.what).toMatch(/loose skills/);
    expect(o.next).toMatch(/Switch to plugin/);
    expect(o.next).not.toMatch(/delete/i);
  });

  test("a run that left a version Admiral can't read names the folder and never offers a switch", () => {
    const o = commodoreSucceeded(update, { state: 'unknown-version', path: '/home/fake-engineer/.claude/skills/pkg' });
    says(o);
    expect(o.what).toMatch(/can't be read/);
    expect(o.next).toBe('Check that /home/fake-engineer/.claude/skills/pkg is the copy you mean to use. To use the harness plugin instead, move that folder out of the way and press Install.');
    expect(`${o.what} ${o.worry} ${o.next}`).not.toMatch(/Switch to plugin|loose/);
  });
});

describe('a run that did not answer 200', () => {
  test.each<[string, Failure, Partial<CommodoreOutcome>, RegExp]>([
    ['the request was stopped', fail({ aborted: true }), { tone: 'fine', what: 'The update request was stopped before Admiral answered.' }, /open it again/],
    ['the page stopped waiting', fail({ timedOut: true }), { tone: 'fine', what: "Admiral didn't answer before this page stopped waiting, so the result of the update isn't known yet." }, /Only press Update again if Commodore still shows as out of date/],
    ['Admiral could not be reached', fail({ error: 'Failed to fetch' }), { tone: 'problem', what: "This page couldn't reach Admiral, so the update may not have started.", detail: 'Failed to fetch' }, /Admiral is running/],
    ['the engineer is signed out', fail({ status: 401 }), { tone: 'fine', what: "You're signed out of Admiral, so the update didn't run." }, /^Sign in again/],
    ['another run holds the dock', fail({ status: 409, code: 'busy' }), { tone: 'fine', what: "Another install or update of Commodore is already running on this Claude Code dock, so this one didn't start." }, /Wait for it to finish/],
    ['Commodore is already current', fail({ status: 409, code: 'nothing-to-update', state: 'ok' }), { tone: 'fine', what: 'Commodore is already up to date on this dock, so there was nothing to update.' }, /^No action needed/],
    ['Commodore is gone', fail({ status: 409, code: 'nothing-to-update', state: 'missing' }), { tone: 'fine', what: 'Commodore is no longer installed on this dock, so there was nothing to update.' }, /press Install Commodore/],
    ['Commodore is a loose copy', fail({ status: 409, code: 'nothing-to-update', state: 'unknown-version', loose: true }), { tone: 'fine', what: "Commodore is installed on this dock as loose skills, not as the plugin, so Update can't change it." }, /Switch to plugin/],
    ['Commodore has a version nothing can read', fail({ status: 409, code: 'nothing-to-update', state: 'unknown-version', path: '/home/fake-engineer/pkg' }), { tone: 'fine', what: "Admiral can't read the version of Commodore on this dock, so Update can't change it." }, /^Check that \/home\/fake-engineer\/pkg is the copy/],
    ['the fleet is gone', fail({ status: 404, code: 'fleet-not-found' }), { tone: 'fine', what: "Fleet work is no longer in Admiral's settings, so nothing was updated." }, /current fleets/],
    ['the dock is gone', fail({ status: 400, code: 'no-dock' }), { tone: 'fine', what: 'Fleet work no longer has a Claude Code dock, so nothing was updated.' }, /current docks/],
    ['the request was malformed', fail({ status: 400, code: 'bad-request', error: 'request is not valid JSON' }), { tone: 'problem', what: 'Admiral rejected the update request as malformed, so nothing was updated.', detail: 'request is not valid JSON' }, /report it/],
    ['Admiral failed inside', fail({ status: 500, code: 'internal', error: 'abs: no home', commands: updateCmd }), { tone: 'problem', what: "Admiral couldn't start the update, so Commodore is unchanged.", commands: updateCmd }, /Admiral's log/],
    ['the harness is not installed', fail({ status: 502, code: 'no-executable', commands: updateCmd }), { tone: 'problem', what: "Claude Code isn't installed on this machine: Admiral found no claude executable for this dock, so nothing was updated.", commands: ['admiral fleet edit work --executable claude=<path to claude>'] }, /^Install Claude Code/],
    ['the harness has no plugin commands', fail({ status: 502, code: 'unsupported-harness' }), { tone: 'fine' }, /^No action needed/],
    ['a command hung', fail({ status: 502, code: 'timed-out', error: 'claude plugin update jasonbuffin@jbuffinskills: timed out after 5m0s', output: 'Fetching…', commands: updateCmd }), { tone: 'problem', what: "The update didn't finish in time, so Admiral stopped it and Commodore is unchanged.", output: 'Fetching…', commands: updateCmd }, /Run the commands below/],
    ['a command failed', fail({ status: 502, code: 'command-failed', command: updateCmd[0], error: 'exit status 1', output: 'fatal: could not read from remote', commands: updateCmd }), { tone: 'problem', what: 'claude plugin update jasonbuffin@jbuffinskills failed, so Commodore wasn\'t updated.', output: 'fatal: could not read from remote', commands: updateCmd }, /Read the output below/],
    ['a command failed signed out', fail({ status: 502, code: 'command-failed', command: updateCmd[0], error: 'exit status 1', output: 'Error: not logged in', commands: updateCmd }), { tone: 'problem' }, /isn't signed in\. Sign Claude Code in/],
    ['an older Admiral failed with no code', fail({ status: 502, error: 'exit status 1', output: 'boom', commands: updateCmd }), { tone: 'problem', what: "A Claude Code plugin command failed, so Commodore wasn't updated.", detail: 'exit status 1' }, /Read the output below/],
    ['an error of no known kind', fail({ status: 418, error: 'teapot' }), { tone: 'problem', what: "The update failed, and Admiral didn't say how.", detail: 'teapot' }, /check Commodore's state/],
  ])('%s', (_name, r, want, next) => {
    const o = commodoreFailed(update, r);
    says(o);
    expect(o).toMatchObject(want);
    expect(o.next).toMatch(next);
  });

  test("a missing harness on another station's dock names that station, not this machine", () => {
    const o = commodoreFailed({ ...update, station: 'Studio' }, fail({ status: 502, code: 'no-executable' }));
    expect(o.what).toBe("Claude Code isn't installed on Studio: Admiral found no claude executable for this dock, so nothing was updated.");
  });

  test('the worry line says whether it is a real problem', () => {
    expect(commodoreFailed(update, fail({ status: 502, code: 'command-failed' })).worry).toMatch(/real problem/);
    expect(commodoreFailed(update, fail({ status: 409, code: 'busy' })).worry).toMatch(/^Nothing to worry about/);
    expect(commodoreFailed(update, fail({ status: 409, code: 'nothing-to-update', state: 'ok' })).worry).toMatch(/^Nothing to worry about/);
  });

  test('an install names its own button', () => {
    expect(commodoreFailed(install, fail({ status: 401 })).next).toBe('Sign in again, then press Install Commodore again.');
    expect(commodoreFailed(install, fail({ timedOut: true })).next).toMatch(/not installed/);
  });
});
