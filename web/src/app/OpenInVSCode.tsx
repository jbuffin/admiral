import { useEffect, useState } from 'preact/hooks';
import { call, type Ship } from './api';
import { Button } from './Button';
import { MenuItem } from './MoreMenu';
import { thisOne } from './platform';

export interface Editors {
  local: boolean;
  vscode: { installed: boolean };
}

// null while loading or when the request failed: neither may show a reason that might be wrong.
export function useEditors(ask = true): Editors | null {
  const [editors, setEditors] = useState<Editors | null>(null);
  useEffect(() => {
    if (!ask) return;
    let live = true;
    void call<Editors>('GET', '/editors').then((r) => {
      if (live && r.ok) setEditors(r.data);
    });
    return () => {
      live = false;
    };
  }, [ask]);
  return editors;
}

// The server picks open_dir; the fallbacks cover a ship it sent none for.
const folder = (ship: Ship) => ship.open_dir || ship.worktree || ship.dir;

// VS Code's folder form is vscode://file/<absolute path>/; each segment is encoded so a space or # survives.
// A Windows path starts with its drive, whose colon stays bare, and may use either slash.
export function vscodeUrl(path: string): string | null {
  const drive = /^[A-Za-z]:(?=[\\/])/.exec(path)?.[0];
  if (!drive && !path.startsWith('/')) return null;
  const parts = drive ? path.slice(drive.length).replaceAll('\\', '/') : path;
  const encoded = parts.split('/').map(encodeURIComponent).join('/').replace(/\/+$/, '');
  return `vscode://file${drive ? `/${drive}` : ''}${encoded}/`;
}

// The control and its note are separate so the note can sit under the header's actions; the header asks once with useEditors and gives both the answer.
export function OpenInVSCode({ ship, editors, phone = false }: { ship: Ship; editors: Editors | null; phone?: boolean }) {
  const url = vscodeUrl(folder(ship) ?? '');
  if (!url) return null;
  const open = !!editors && editors.local && editors.vscode.installed;
  if (phone) return <MenuItem label="Open in VS Code" link href={open ? url : undefined} disabled={!open} reason={unavailable(editors)} />;
  return <Button local label="Open in VS Code" class="open-in-vscode" href={open ? url : undefined} disabled={!open} />;
}

function unavailable(editors: Editors | null): string | undefined {
  if (!editors) return undefined;
  if (!editors.local) return 'Not available for remote users yet.';
  if (!editors.vscode.installed) return `VS Code isn't installed on ${thisOne()}.`;
  return undefined;
}

export function OpenInVSCodeNote({ ship, editors }: { ship: Ship; editors: Editors | null }) {
  if (!vscodeUrl(folder(ship) ?? '')) return null;
  const reason = unavailable(editors);
  return reason ? <p class="note hand-note">{reason}</p> : null;
}
