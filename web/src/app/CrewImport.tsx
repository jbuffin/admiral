import { useCallback, useId, useRef, useState } from 'preact/hooks';
import { call, relayBudget } from './api';
import { Actions, Button } from './Button';
import { crewApi, updateStateWords } from './crew';
import { ConnectGitHubLink, CREW_FILES, noScan, type Scan, scanLine, type ShareKind, stationOf, UnpublishConfirm, type SharingView } from './CrewShare';
import { type FleetAddress } from './fleetAddress';
import { useShowRefusal } from './hooks/focus';
import { usePollUntil } from './hooks/poll';
import { MarkdownView } from './MarkdownView';
import { MissionFacts } from './MissionFacts';
import type { MissionFields } from './missions';

interface MemberCard {
  name: string;
  role: string;
  'based-on': string | null;
  skills: string[];
  model: string | null;
  harness: string | null;
  'pick-me-when': string;
  instructions?: string;
}

interface Preview {
  source?: string;
  bytes: string;
  card: MemberCard | MissionFields;
  owner: string;
  repo: string;
  path: string;
  commit: string;
  tag: string | null;
  sha256: string;
  clash: { name: string; suggested: string | null } | null;
  /** A member's only. */
  missing_skills?: string[];
  warnings?: string[];
  scan: Scan;
}

interface Row {
  name: string;
  path: string;
  imported: string | null;
  update?: string | null;
  published: boolean;
}

type Sharing = SharingView & { crew_sharing: { sources: string[] } };

const slash = (repo: string) => repo.split('/').map(encodeURIComponent).join('/');

export function ScanNote({ scan }: { scan: Scan }) {
  if (noScan(scan)) return null;
  if (scan.state === 'clean') return <p class="note">{scanLine(scan)}</p>;
  if (scan.state === 'hit') {
    return (
      <>
        <p class="note">The secret scan found something in this file. You can still import it.</p>
        <ul class="crew-skills">
          {scan.findings.map((f, i) => (
            <li key={i}>Possible secret on line {f.line}: {f.rule}</li>
          ))}
        </ul>
      </>
    );
  }
  return <p class="note">Secret scan did not run: {scan.error || scan.state}.</p>;
}

function MemberFacts({ card }: { card: MemberCard }) {
  return (
    <>
      <p class="muted">{card.role}</p>
      <dl class="crew-facts">
        {[
          ['Based on', card['based-on']],
          ['Skills', card.skills.length > 0 ? card.skills.join(', ') : null],
          ['Model', card.model],
          ['Harness', card.harness],
        ].map(([label, value]) =>
          value ? (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ) : null,
        )}
      </dl>
      <MarkdownView src={card['pick-me-when']} />
      {card.instructions ? <MarkdownView src={card.instructions} /> : null}
    </>
  );
}

interface ImportProps {
  kind?: ShareKind;
  fleet: FleetAddress;
  harness: string;
  reload: () => Promise<void>;
  /** Takes the imported file over from the panel, which would otherwise say what it imported. */
  onImported?: (name: string) => void;
  /** Hears of a written file before the reload, even with the panel closed. */
  onWritten?: (name: string) => void;
  /** The station has no import route; without it the panel shows the refusal. */
  onMissing?: () => void;
  onClose: () => void;
}

/** Previews a shared file by ref or URL, imports it, and manages the repos the fleet imports from. */
export function CrewImport({ kind = CREW_FILES, fleet, harness, reload, onImported, onWritten, onMissing, onClose }: ImportProps) {
  const id = useId();
  const station = stationOf(fleet);
  const [view, setView] = useState<Sharing | null>(null);
  const [sources, setSources] = useState<string[]>([]);
  const [ref, setRef] = useState('');
  const [preview, setPreview] = useState<Preview | null>(null);
  // What the shown preview was asked for, which a Browse row sets without touching the box.
  const [previewed, setPreviewed] = useState('');
  const [name, setName] = useState('');
  const [newSource, setNewSource] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [done, setDone] = useState('');
  const [browsing, setBrowsing] = useState<{ repo: string; rows: Row[] } | null>(null);
  const [unpublishing, setUnpublishing] = useState('');
  // The role of each browse row whose file has been read, by repo and path.
  const [roles, setRoles] = useState<Record<string, string>>({});
  const alert = useRef<HTMLParagraphElement>(null);
  // Null once this panel is closed, so a late answer can't move the page.
  const panel = useRef<HTMLElement>(null);
  useShowRefusal(error && !busy ? 1 : 0, () => alert.current);

  // A missing file or fleet is a 404 too; only a missing route answers with these words.
  const refuse = useCallback(
    (r: { status?: number; error: string }) => {
      if (onMissing && fleet.station && r.status === 404 && r.error === 'not found') onMissing();
      else setError(r.error);
    },
    [onMissing, fleet],
  );

  usePollUntil(
    async (isLive) => {
      const r = await call<Sharing>('GET', kind.api(fleet, harness, '/sharing'), undefined, undefined, relayBudget(fleet));
      if (!isLive()) return true;
      if (!r.ok) refuse(r);
      else {
        setView(r.data);
        setSources(r.data.crew_sharing.sources ?? []);
      }
      return true;
    },
    [kind, fleet, harness, refuse],
    { everyMs: 1000 },
  );

  const loadPreview = async (text: string) => {
    setBusy(true);
    setError('');
    setDone('');
    const r = await call<Preview>('POST', kind.api(fleet, harness, '/imports/preview'), { ref: text }, undefined, relayBudget(fleet));
    setBusy(false);
    if (!r.ok) {
      setPreview(null);
      refuse(r);
      return;
    }
    setPreview(r.data);
    setPreviewed(text);
    setName(r.data.clash?.suggested ?? '');
    if (!r.data.source && 'role' in r.data.card) {
      const { role } = r.data.card;
      setRoles((was) => ({ ...was, [`${r.data.owner}/${r.data.repo}/${r.data.path}`]: role }));
    }
  };

  const putSources = async (next: string[]) => {
    setBusy(true);
    setError('');
    const r = await call<{ sources: string[] }>('PUT', crewApi(fleet, harness, '/sources'), { sources: next });
    setBusy(false);
    if (!r.ok) {
      setError(r.error);
      return false;
    }
    setSources(r.data.sources);
    return true;
  };

  const browse = async (repo: string) => {
    setError('');
    const r = await call<Record<string, Row[]>>('GET', kind.api(fleet, harness, `/sources/${slash(repo)}`), undefined, undefined, relayBudget(fleet));
    if (!r.ok) return refuse(r);
    setBrowsing({ repo, rows: r.data[`${kind.noun}s`] ?? [] });
  };

  const doImport = async (p: Preview) => {
    setBusy(true);
    setError('');
    const typed = name.trim();
    const r = await call<{ name: string; missing_skills?: string[] }>('POST', kind.api(fleet, harness, '/imports'), { repo: `${p.owner}/${p.repo}`, path: p.path, commit: p.commit, sha256: p.sha256, ...(typed ? { name: typed } : {}) }, undefined, relayBudget(fleet));
    setBusy(false);
    if (!r.ok) {
      if (r.suggested !== undefined) {
        setPreview({ ...p, clash: { name: typed || p.card.name, suggested: r.suggested || null } });
        setName(r.suggested);
        setError(r.error);
        return;
      }
      if (r.kind === 'changed') await loadPreview(previewed);
      // The mission is written, so another Import of this preview would find its name taken.
      if (r.kind === 'sidecar') {
        setPreview(null);
        setError(r.error);
        await reload();
        return;
      }
      // The file is written even when saving who shared it failed.
      if (r.status === 500) await reload();
      setError(r.error);
      return;
    }
    onWritten?.(r.data.name);
    setPreview(null);
    setRef('');
    if (onImported) {
      await reload();
      if (panel.current) onImported(r.data.name);
      return;
    }
    const missing = r.data.missing_skills ?? [];
    setDone(`Imported as ${r.data.name}.${missing.length > 0 ? ` Not installed ${station ? `on ${station}` : 'here'}: ${missing.join(', ')}.` : ''}`);
    await reload();
    if (browsing) await browse(browsing.repo);
  };

  const shareRepo = view?.crew_sharing.share_repo ?? '';
  const repos = [...(shareRepo ? [shareRepo] : []), ...sources];
  return (
    <section ref={panel} class="crew-import" aria-label="Import">
      {view && !view.connected ? (
        <p class="note">
          Connect GitHub (github.com) for this fleet first. <ConnectGitHubLink fleet={fleet} />
        </p>
      ) : (
        <>
          <form
            class="crew-form"
            onSubmit={(e) => {
              e.preventDefault();
              if (!busy && ref.trim()) void loadPreview(ref.trim());
            }}
          >
            <div class="field crew-field">
              <label for={id}>Ref or URL</label>
              <input id={id} type="text" value={ref} placeholder={`${kind.refOf('owner/repo', 'name')} or a github.com URL`} autocapitalize="none" autocomplete="off" onInput={(e) => setRef((e.currentTarget as HTMLInputElement).value)} />
            </div>
            <Actions class="crew-actions">
              <Button type="submit" variant="primary" label="Preview" busy={busy} disabled={!ref.trim()} />
            </Actions>
          </form>
          {error ? (
            <p ref={alert} class="alert" role="alert" tabIndex={-1}>
              {error}
            </p>
          ) : null}
          {done ? <p class="note">{done}</p> : null}
          {preview?.source ? (
            <Actions class="crew-actions">
              <Button
                label={kind.addSource}
                disabled={busy}
                onClick={async () => {
                  const added = preview.source!;
                  if (await putSources([...sources, added])) {
                    setPreview(null);
                    setRef('');
                    await browse(added);
                  }
                }}
              />
            </Actions>
          ) : null}
          {preview && !preview.source ? (
            <div class="crew-preview">
              <p>
                Shared by {preview.owner}/{preview.repo}
              </p>
              <p class="muted">
                Commit {preview.commit.slice(0, 7)}
                {preview.tag ? ` (tag ${preview.tag})` : ''}
              </p>
              <div class="crew-card" role="group" aria-label={kind.card}>
                <h3>{preview.card.name}</h3>
                {'role' in preview.card ? <MemberFacts card={preview.card} /> : <MissionFacts m={preview.card} />}
              </div>
              <pre class="line-diff" aria-label="File to import">
                {preview.bytes}
              </pre>
              {preview.warnings?.map((w) => (
                <p class="note" key={w}>
                  {w}
                </p>
              ))}
              {preview.missing_skills?.map((s) => (
                <p class="note" key={s}>
                  Not installed: {s}
                </p>
              ))}
              <ScanNote scan={preview.scan} />
              {preview.clash ? (
                <>
                  <p class="note">The name {preview.clash.name} is already taken in this fleet. Choose another name.</p>
                  <div class="field crew-field">
                    <label for={`${id}-name`}>Name in this fleet</label>
                    <input id={`${id}-name`} type="text" value={name} autocapitalize="none" autocomplete="off" onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
                  </div>
                </>
              ) : null}
              <Actions class="crew-actions">
                <Button variant="primary" label="Import" busy={busy} disabled={!!preview.clash && !name.trim()} onClick={() => void doImport(preview)} />
              </Actions>
            </div>
          ) : null}
          <ul class="crew-sources">
            {shareRepo ? (
              <li>
                <span>Your share repo</span> <code>{shareRepo}</code>
                <Button label="Browse" onClick={() => void browse(shareRepo)} />
              </li>
            ) : null}
            {sources.map((s) => (
              <li key={s}>
                <code>{s}</code>
                <Button label="Browse" onClick={() => void browse(s)} />
                <Button
                  label="Remove"
                  disabled={busy}
                  onClick={async () => {
                    if (await putSources(sources.filter((x) => x !== s)) && browsing?.repo === s) setBrowsing(null);
                  }}
                />
              </li>
            ))}
          </ul>
          <form
            class="crew-form"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!busy && newSource.trim() && (await putSources([...sources, newSource.trim()]))) setNewSource('');
            }}
          >
            <div class="field crew-field">
              <label for={`${id}-source`}>Source repo</label>
              <input id={`${id}-source`} type="text" value={newSource} placeholder="owner/repo" autocapitalize="none" autocomplete="off" onInput={(e) => setNewSource((e.currentTarget as HTMLInputElement).value)} />
            </div>
            <Actions class="crew-actions">
              <Button type="submit" label="Add source" busy={busy} disabled={!newSource.trim()} />
            </Actions>
          </form>
          {browsing ? (
            <ul class="crew-browse" aria-label={browsing.repo}>
              {browsing.rows.length === 0 ? (
                <li class="muted">
                  {browsing.repo} has no {kind.plural}.
                </li>
              ) : null}
              {browsing.rows.map((m) => (
                <li key={m.name}>
                  <span>{m.name}</span>
                  {roles[`${browsing.repo}/${m.path}`] ? <span class="muted">{roles[`${browsing.repo}/${m.path}`]}</span> : null}
                  {m.imported ? <span class="pill">Imported</span> : <Button label="Import" disabled={busy} onClick={() => void loadPreview(kind.refOf(browsing.repo, m.name))} />}
                  {m.imported && updateStateWords(m.update, browsing.repo) ? <span class="pill">{updateStateWords(m.update, browsing.repo)}</span> : null}
                  {browsing.repo === shareRepo ? <Button label="Unpublish" onClick={() => setUnpublishing(m.name)} /> : null}
                </li>
              ))}
            </ul>
          ) : null}
          {unpublishing ? (
            <UnpublishConfirm
              kind={kind}
              name={unpublishing}
              fleet={fleet}
              harness={harness}
              onCancel={() => setUnpublishing('')}
              onDone={async () => {
                setUnpublishing('');
                if (browsing) await browse(browsing.repo);
                await reload();
              }}
              onGone={async () => {
                setUnpublishing('');
                if (browsing) await browse(browsing.repo);
                await reload();
              }}
            />
          ) : null}
        </>
      )}
      <Actions class="crew-actions">
        <Button label="Close" onClick={onClose} />
      </Actions>
    </section>
  );
}
