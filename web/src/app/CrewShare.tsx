import { useId, useRef, useState } from 'preact/hooks';
import { call, relayBudget } from './api';
import { Actions, Button } from './Button';
import { crewApi, type CrewMember } from './crew';
import { fleetRef, type FleetAddress } from './fleetAddress';
import { fleetSearch } from './fleets';
import { Confirm } from './ListPage';
import type { PendingKey } from './busy';
import { missionsApi } from './missions';
import { usePollUntil } from './hooks/poll';
import { useShowRefusal } from './hooks/focus';
import { LineDiff } from './LineDiff';
import { MarkdownView } from './MarkdownView';
import { githubPath, go } from './router';
import { otherStation } from './shipAddress';
import { stationName } from './stations';

export interface Scan {
  state: string;
  findings: { line: number; rule: string }[];
  install?: string;
  error?: string;
}

/** Which kind of file is shared: its folder in the share repo and the routes that serve it. */
export interface ShareKind {
  folder: 'crew' | 'missions';
  noun: 'member' | 'mission';
  plural: 'crew members' | 'missions';
  api: (fleet: FleetAddress, harness: string, tail: string) => string;
  item: (name: string) => string;
  /** A ref to one file: what a Browse row asks for, and the import box shows as an example. */
  refOf: (repo: string, name: string) => string;
  addSource: string;
  card: string;
}

export const CREW_FILES: ShareKind = { folder: 'crew', noun: 'member', plural: 'crew members', api: crewApi, item: (name) => `/members/${encodeURIComponent(name)}`, refOf: (repo, name) => `${repo}/${name}`, addSource: 'Add as a crew source', card: 'Member card' };
export const MISSION_FILES: ShareKind = { folder: 'missions', noun: 'mission', plural: 'missions', api: missionsApi, item: (name) => `/${encodeURIComponent(name)}`, refOf: (repo, name) => `${repo}/missions/${name}`, addSource: 'Add as a source', card: 'Mission card' };

interface Preview {
  /** A mission's only: the fleet's own members and skills its text names. */
  mentions?: { name: string; kind: string }[];
  path: string;
  repo: string;
  bytes: string;
  sha256: string;
  private: boolean;
  replaces_blob: string | null;
  published_bytes?: string | null;
  scan: Scan;
}

/** What the Crew and Missions pages learn from the fleet's sharing view. */
export interface SharingView {
  connected: boolean;
  login: string;
  published_error: string;
  crew_sharing: { enabled: boolean; share_repo: string };
  repo?: { exists: boolean; private?: boolean; archived?: boolean; pushable?: boolean; error?: string };
}

const noScanText = (repo: string) => `This file goes to ${repo} without a secret scan. Anyone who can read that repo can read it. Read it for keys, tokens and passwords before you publish.`;
const GITLEAKS_DOCS = 'https://github.com/gitleaks/gitleaks#installing';
const CHOOSE_ANOTHER = 'Choose another repo';
const isNoAccess = (r: { status?: number; code?: string }) => r.status === 403 && r.code === 'no_access';

export const noScan = (scan: Scan) => scan.state === 'missing' || scan.state === 'too-old';

/** The name of the station a fleet is on, or undefined on this one; the panels' facts about the machine are that station's. */
export const stationOf = (fleet: FleetAddress): string | undefined => {
  const id = otherStation(fleet);
  return id ? stationName(id) : undefined;
};

export function scanLine(scan: Scan, station?: string): string {
  if (scan.state === 'clean') return 'Secret scan: nothing found.';
  if (scan.state === 'too-old') return 'Secret scan: not run, the installed gitleaks is too old.';
  if (scan.state === 'missing') return `Secret scan: not run, gitleaks is not installed${station ? ` on ${station}` : ''}.`;
  return `Secret scan: ${scan.state}.`;
}

/** The link to the fleet's GitHub page, for a fleet that isn't connected. */
export function ConnectGitHubLink({ fleet }: { fleet: FleetAddress }) {
  const path = githubPath(fleetRef(fleet));
  return (
    <a
      href={path + fleetSearch.value}
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(path, fleetSearch.value);
      }}
    >
      Connect GitHub
    </a>
  );
}

function RepoStep({ kind, fleet, harness, login, onRepo }: { kind: ShareKind; fleet: FleetAddress; harness: string; login: string; onRepo: (repo: string) => void }) {
  const [name, setName] = useState('admiral-crew');
  const [description, setDescription] = useState('Crew members and missions published from Admiral');
  const [existing, setExisting] = useState('');
  const [isPrivate, setPrivate] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [offer, setOffer] = useState('');
  const [readmeText, setReadmeText] = useState('');
  const id = useId();
  const owner = login || 'your-account';
  const station = stationOf(fleet);
  // The README is templated on the server, so what shows is what will be written.
  usePollUntil(
    async (isLive) => {
      const r = await call<{ readme: string }>('POST', kind.api(fleet, harness, '/sharing/repo'), { preview: true, owner, name: name.trim() }, undefined, relayBudget(fleet));
      if (isLive()) setReadmeText(r.ok ? r.data.readme : '');
      return true;
    },
    [kind, fleet, harness, owner, name],
    { everyMs: 1000 },
  );
  const send = async (body: object) => {
    setBusy(true);
    setError('');
    setOffer('');
    const r = await call<{ share_repo: string }>('POST', kind.api(fleet, harness, '/sharing/repo'), body, undefined, relayBudget(fleet));
    setBusy(false);
    if (r.ok) return onRepo(r.data.share_repo);
    setError(r.error);
    if (r.use_existing) setOffer(r.use_existing);
  };
  return (
    <form
      class="crew-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (!busy) void send({ name: name.trim(), description: description.trim(), private: isPrivate });
      }}
    >
      <p class="note">{station ? `Crew members and missions are published to a GitHub repo the fleet on ${station} owns. Admiral creates it under that fleet's GitHub account, or you can use one it has.` : 'Crew members and missions are published to a GitHub repo you own. Admiral creates it under your account, or you can use one you have.'}</p>
      <div class="field crew-field">
        <span>Owner</span>
        <strong>{owner}</strong>
      </div>
      <div class="field crew-field">
        <label for={id}>Repo name</label>
        <input id={id} type="text" value={name} autocapitalize="none" autocomplete="off" onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
      </div>
      <fieldset class="seg crew-visibility" role="radiogroup" aria-labelledby={`${id}-visibility`}>
        <legend id={`${id}-visibility`}>Visibility</legend>
        {[
          { key: 'public', label: 'Public', on: !isPrivate, sentence: 'Anyone can read and import your crew members and missions.' },
          { key: 'private', label: 'Private', on: isPrivate, sentence: 'Only you and people you add to the repo can read and import them.' },
        ].map((o) => (
          <div key={o.key}>
            <label class={o.on ? 'seg-opt on' : 'seg-opt'}>
              <input type="radio" name={`${id}-visibility`} checked={o.on} aria-describedby={`${id}-${o.key}-note`} onChange={() => setPrivate(o.key === 'private')} />
              {o.label}
            </label>
            <p class="note" id={`${id}-${o.key}-note`}>
              {o.sentence}
            </p>
          </div>
        ))}
      </fieldset>
      <div class="field crew-field">
        <label for={`${id}-description`}>Description</label>
        <input id={`${id}-description`} type="text" value={description} autocomplete="off" onInput={(e) => setDescription((e.currentTarget as HTMLInputElement).value)} />
      </div>
      {readmeText ? (
        <>
          <p class="note">The README Admiral will write first:</p>
          <MarkdownView src={readmeText} class="crew-readme" />
        </>
      ) : null}
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      <Actions class="crew-actions">
        <Button type="submit" variant="primary" label={isPrivate ? 'Create private repo' : 'Create public repo'} busy={busy} disabled={!name.trim()} />
      </Actions>
      {offer ? (
        <Actions class="crew-actions">
          <Button label={`Use ${offer}`} disabled={busy} onClick={() => void send({ repo: offer })} />
        </Actions>
      ) : null}
      <div class="field crew-field">
        <label for={`${id}-existing`}>Use an existing repo</label>
        <input id={`${id}-existing`} type="text" value={existing} placeholder="owner/name" autocapitalize="none" autocomplete="off" onInput={(e) => setExisting((e.currentTarget as HTMLInputElement).value)} />
      </div>
      <Actions class="crew-actions">
        <Button label="Use this repo" disabled={busy || !existing.trim()} onClick={() => void send({ repo: existing.trim() })} />
      </Actions>
    </form>
  );
}

function PreviewStep({ kind, name, dropsUnknown, fleet, harness, onDone, onClose, onChoose }: { kind: ShareKind; name: string; dropsUnknown?: boolean; fleet: FleetAddress; harness: string; onDone: () => Promise<void>; onClose: () => void; onChoose: () => void }) {
  const [preview, setPreview] = useState<Preview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [repoProblem, setRepoProblem] = useState(false);
  const [skip, setSkip] = useState(false);
  const [busy, setBusy] = useState(false);
  const [commit, setCommit] = useState('');
  const station = stationOf(fleet);
  const base = `${kind.item(name)}/share`;
  // usePollUntil as a one-shot load: it runs while `loading` is true and a returned true ends it; the repo has no load hook of its own.
  usePollUntil(
    async (isLive) => {
      const r = await call<Preview>('POST', kind.api(fleet, harness, `${base}/preview`), undefined, undefined, relayBudget(fleet));
      if (!isLive()) return true;
      setLoading(false);
      if (r.ok) {
        setPreview(r.data);
      } else {
        setPreview(null);
        setError(r.error);
        setRepoProblem(r.status === 409 || isNoAccess(r));
      }
      return true;
    },
    [kind, fleet, harness, base],
    { everyMs: 1000, active: loading },
  );
  const reload = () => {
    setLoading(true);
    setSkip(false);
  };
  const unscanned = preview ? noScan(preview.scan) : false;
  const publish = async () => {
    if (!preview || busy) return;
    setBusy(true);
    setError('');
    const r = await call<{ commit_url: string }>('POST', kind.api(fleet, harness, base), { sha256: preview.sha256, repo: preview.repo, private: preview.private, replaces_blob: preview.replaces_blob, ...(skip && { skip_secret_scan: true }) }, undefined, relayBudget(fleet));
    setBusy(false);
    if (r.ok) return setCommit(r.data.commit_url);
    setError(r.error);
    if (isNoAccess(r)) return setRepoProblem(true);
    if (r.status === 409) {
      // The share repo changed, or the file here or the published one did; either way the preview is stale.
      setRepoProblem(r.error.includes(CHOOSE_ANOTHER));
      reload();
    }
  };
  const commitLink = commit.startsWith('https://github.com/') ? commit : '';
  return (
    <>
      {loading ? <p class="line">Checking the file…</p> : null}
      {error ? (
        <p class="alert" role="alert">
          {error}
        </p>
      ) : null}
      {repoProblem ? (
        <Actions class="crew-actions">
          <Button label={CHOOSE_ANOTHER} onClick={onChoose} />
        </Actions>
      ) : null}
      {preview && !loading ? (
        <>
          <p class="note">
            {preview.path} in {preview.repo}
          </p>
          <p class="note">{preview.private ? `${preview.repo} is private. Anyone with access to it can read this file.` : `${preview.repo} is public. Anyone can read this file.`}</p>
          {preview.replaces_blob && preview.published_bytes != null ? <p class="note">Replaces the published version</p> : null}
          <p class="note">The file that goes to {preview.repo}, exactly:</p>
          <pre class="line-diff" aria-label="File to publish">
            {preview.bytes}
          </pre>
          {preview.replaces_blob && preview.published_bytes != null ? (
            <>
              <p class="note">What changes:</p>
              <LineDiff before={preview.published_bytes} after={preview.bytes} />
            </>
          ) : null}
          <p class="note">{scanLine(preview.scan, station)}</p>
          {unscanned ? (
            <>
              <p class="note">
                {station ? `On ${station}: ` : ''}{preview.scan.install} <a href={GITLEAKS_DOCS} target="_blank" rel="noopener noreferrer">gitleaks install guide</a>
              </p>
              <label class="check">
                <input type="checkbox" checked={skip} onChange={(e) => setSkip((e.currentTarget as HTMLInputElement).checked)} />
                {noScanText(preview.repo)}
              </label>
            </>
          ) : null}
        </>
      ) : null}
      {commitLink ? (
        <p class="note">
          <a href={commitLink} target="_blank" rel="noopener noreferrer">
            View the commit
          </a>
        </p>
      ) : null}
      {commit && !commitLink ? <p class="note">Published.</p> : null}
      {preview && !commit && !loading ? (
        <>
          {preview.mentions?.map((m) => (
            <p class="note" key={m.name}>
              This mission names <code>{m.name}</code>. People who import it may not have it.
            </p>
          ))}
          {dropsUnknown ? <p class="note">The published file leaves out the fields Commodore doesn't know.</p> : null}
        </>
      ) : null}
      <Actions class="crew-actions">
        {preview && !commit && !loading ? <Button variant="primary" label="Publish" busy={busy} disabled={unscanned && !skip} onClick={() => void publish()} /> : null}
        <Button label={commit ? 'Done' : 'Cancel'} onClick={() => void (commit ? onDone() : onClose())} />
      </Actions>
    </>
  );
}

/** Shows exactly the file that would go to the share repo and publishes it; with no share repo it first creates or adopts one. It stands in for the item's facts, so the file shows once. */
export function SharePanel({ kind, name, dropsUnknown, fleet, harness, repo, login, onRepo, onPublished, onClose }: { kind: ShareKind; name: string; dropsUnknown?: boolean; fleet: FleetAddress; harness: string; repo: string; login: string; onRepo: (repo: string) => void; onPublished: () => Promise<void>; onClose: () => void }) {
  const [choosing, setChoosing] = useState(false);
  const done = async () => {
    await onPublished();
    onClose();
  };
  return (
    <section class="crew-share" aria-label={`Share ${name}`}>
      <h3>Share {name}</h3>
      {repo && !choosing ? (
        <PreviewStep kind={kind} name={name} dropsUnknown={dropsUnknown} fleet={fleet} harness={harness} onDone={done} onClose={onClose} onChoose={() => setChoosing(true)} />
      ) : (
        <RepoStep
          kind={kind}
          fleet={fleet}
          harness={harness}
          login={login}
          onRepo={(next) => {
            setChoosing(false);
            onRepo(next);
          }}
        />
      )}
    </section>
  );
}

interface PublishedFile {
  name: string;
  repo: string;
  bytes: string;
  blob: string;
}

/** Takes the published file out of the share repo. It shows the file as GitHub holds it now, and deletes that blob, so a changed file is refused and reloaded. */
export function UnpublishConfirm({ kind, name, fleet, harness, onDone, onGone, onCancel }: { kind: ShareKind; name: string; fleet: FleetAddress; harness: string; onDone: () => Promise<void>; onGone: () => Promise<void>; onCancel: () => void }) {
  const [file, setFile] = useState<PublishedFile | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const gone = useRef(onGone);
  gone.current = onGone;
  const url = kind.api(fleet, harness, `/published/${encodeURIComponent(name)}`);
  // Below the published file, the error can be off a phone's screen; after a 409 it waits for the file to be redrawn.
  const alert = useRef<HTMLParagraphElement>(null);
  useShowRefusal(error && !loading ? 1 : 0, () => alert.current);
  // One-shot load, as in the preview; setting `loading` again re-runs it after a 409.
  usePollUntil(
    async (isLive) => {
      const r = await call<PublishedFile>('GET', url, undefined, undefined, relayBudget(fleet));
      if (!isLive()) return true;
      setLoading(false);
      if (r.ok) setFile(r.data);
      else {
        setFile(null);
        setError(r.error);
        if (r.status === 404) await gone.current();
      }
      return true;
    },
    [url, fleet],
    { everyMs: 1000, active: loading },
  );
  const confirm = async () => {
    if (!file || busy) return;
    setBusy(true);
    setError('');
    const r = await call('DELETE', url, { blob: file.blob, repo: file.repo }, undefined, relayBudget(fleet));
    setBusy(false);
    if (r.ok) return void (await onDone());
    if (r.status === 404) return void (await onGone());
    setError(r.error);
    if (r.status === 409) {
      setLoading(true);
    }
  };
  return (
    <div class="crew-confirm">
      {loading ? <p class="line">Reading the published file…</p> : null}
      {file && !loading ? (
        <>
          <p>Delete {kind.folder}/{name}.md from {file.repo}? People who imported it keep their copy; they'll see it as removed upstream. It stays in the repo's history.</p>
          <pre class="line-diff" aria-label="Published file">
            {file.bytes}
          </pre>
        </>
      ) : null}
      {error ? (
        <p ref={alert} class="alert" role="alert" tabIndex={-1}>
          {error}
        </p>
      ) : null}
      <Actions class="crew-actions">
        <Button variant="danger" label="Confirm unpublish" busy={busy} disabled={!file || loading} onClick={() => void confirm()} />
        <Button label="Cancel" onClick={onCancel} />
      </Actions>
    </div>
  );
}

type SharedFrom = CrewMember['shared'];

/** Whether the share repo holds the file, and who it came from. */
export function SharingMarks({ kind, item, repo }: { kind: ShareKind; item: { name: string; published?: boolean; shared?: SharedFrom; shared_url?: string | null }; repo: string }) {
  const { shared } = item;
  return (
    <>
      {item.published ? (
        repo ? (
          <a class="pill" href={`https://github.com/${repo}/blob/HEAD/${kind.folder}/${encodeURIComponent(item.name)}.md`} target="_blank" rel="noopener noreferrer">
            Published
          </a>
        ) : (
          <span class="pill">Published</span>
        )
      ) : null}
      {shared ? (
        <>
          {item.shared_url ? (
            <a class="pill" href={item.shared_url} target="_blank" rel="noopener noreferrer">
              Shared by {shared.owner}
            </a>
          ) : (
            <span class="pill">Shared by {shared.owner}</span>
          )}
          <span class="muted">
            {shared.commit.slice(0, 7)}
            {shared.tag ? ` ${shared.tag}` : ''}
          </span>
        </>
      ) : null}
    </>
  );
}

export function DetachedNote({ shared }: { shared?: SharedFrom }) {
  if (!shared?.detached) return null;
  return (
    <p class="note">
      Edited here, so it no longer gets updates from {shared.owner}/{shared.repo}.
    </p>
  );
}

export function ConnectGitHubNote({ fleet }: { fleet: FleetAddress }) {
  return (
    <p class="note">
      Sharing needs GitHub. <ConnectGitHubLink fleet={fleet} />
    </p>
  );
}

export function PublishedError({ view }: { view?: SharingView | null }) {
  if (!view?.published_error) return null;
  return (
    <p class="alert" role="alert">
      Admiral could not read what is published, so Published marks are missing: {view.published_error}
    </p>
  );
}

export function DetachQuestion({ kind, shared, onContinue, onCancel }: { kind: ShareKind; shared: NonNullable<SharedFrom>; onContinue: () => void; onCancel: () => void }) {
  return <Confirm question={`Editing detaches this ${kind.noun} from ${shared.owner}/${shared.repo}. It won't get updates.`} answer={{ variant: 'primary', label: 'Continue', onClick: onContinue }} onCancel={onCancel} />;
}

export function MakeMineQuestion({ kind, shared, pending, onConfirm, onCancel }: { kind: ShareKind; shared?: SharedFrom; pending: PendingKey; onConfirm: () => unknown; onCancel: () => void }) {
  const from = shared ? `Stop tracking ${shared.owner}/${shared.repo}?` : `Stop tracking where this ${kind.noun} came from?`;
  return <Confirm question={`${from} This ${kind.noun} will no longer get updates or show who shared it.`} answer={{ variant: 'primary', label: 'Confirm', pending, onClick: onConfirm }} onCancel={onCancel} />;
}
