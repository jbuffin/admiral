import { useEffect, useRef, useState } from 'preact/hooks';
import { Actions, Button } from './Button';
import { call, fleetLaunchOptions, launchInFleet, launchListsPath, launchShip, LAUNCH_TIMEOUT_MS, SLOW_TIMEOUT_MS, type DirsAnswer, type Fleet } from './api';
import { fleetAddress, isLocalFleet, localFleet } from './fleetAddress';
import { modeLabel, skillLabel, type Mode, type SkillView } from './campaign';
import {
  bareSkillName,
  campaignLaunch, commodoreRefusal,
  campaignOrder,
  sliceOrder,
  type CrewAnswer,
  crewOptions,
  defaultSkill,
  effortsFor,
  keepSkill,
  launchBody,
  memberRun,
  type SkillChoice,
  type SkillsAnswer,
  pickWarning,
  startSkill,
  togglePin,
  typedSkill,
  viewChoice,
} from './launchForm';
import { IssueLabels } from './IssueLabels';
import { cap, CheckoutSelect, CLONE, DockPicker, ModelEffortPair, NO_DIR, ResourcesPicker } from './LaunchPickers';
import { useSkillUses } from './hooks/skillUses';
import { LaunchSkillPicker } from './LaunchSkillPicker';
import { LaunchCommodoreOffer } from './LaunchCommodoreOffer';
import { relayReason, stationName } from './stations';
import { thisOne } from './platform';
import { useCommodoreRun } from './useCommodoreRun';
import { LaunchStationPicker } from './LaunchStationPicker';
import { useLaunchStation, useStationNames, useStationView, namedBy } from './useLaunchStation';
import { showResult } from './ToastRegion';
import { stationApi } from './shipAddress';
import { useCrewCheck } from './useCrewCheck';
import { riskStation, useRiskGate } from './RiskSheet';

export interface OrderRef {
  source: string;
  id: string;
  title: string;
  text: string;
  /** Launch another ship on an order that already has one. */
  anyway?: boolean;
  /** Launch on the GitHub stack the order's layer sits in. */
  stack?: boolean;
  /** The order is a pull request, so another station's claim reads "this PR". */
  pr?: boolean;
  /** Lines the dialog shows under the title: who a GitHub stack launch reviews, and the layers that already have a ship. */
  notes?: string[];
}

/** A campaign child launched by hand: the server picks its skill, text and autopilot. */
export interface CampaignChildRef {
  campaignId: string;
  url: string;
  /** A slice's children in row order, `url` the first; `title` then names the slice. */
  issues?: string[];
  title: string;
  mode: Mode;
  skill?: SkillView;
  labels?: string[];
  startAnyway: boolean;
  /** Launch although a ship already holds the child. */
  another?: boolean;
}

const NONE = NO_DIR;

export function LaunchForm({ fleet, order: given, campaign, issues, onClose, onLaunched }: { fleet: Fleet; order?: OrderRef; campaign?: CampaignChildRef; /** A hand launch on these GitHub issues, as from a module page. */ issues?: string[]; onClose: () => void; /** `station` is set when the ship is another station's. */ onLaunched?: (session: string, station?: string) => void }) {
  const order: OrderRef | undefined = campaign ? { ...(campaign.issues ? sliceOrder(campaign.campaignId, campaign.issues) : campaignOrder(campaign.campaignId, campaign.url)), title: campaign.title, text: '' } : given;
  const [dockPick, setHarness] = useState(fleet.docks[0]?.harness ?? '');
  const [dirs, setDirs] = useState<DirsAnswer | null>(null);
  const [dir, setDir] = useState(NONE);
  const picked = useRef(false);
  const [text, setText] = useState(order?.text ?? (campaign ? '' : (issues ?? []).join('\n')));
  // The answer carries the dock and checkout it was read for, so one read for another dock never counts.
  const [read, setRead] = useState<{ key: string; answer?: SkillsAnswer; error?: string } | null>(null);
  const [skill, setSkill] = useState<SkillChoice>((!campaign?.issues && viewChoice(campaign?.skill)) || { kind: 'none' });
  // What the engineer typed in the skill box, or null while it shows the pick.
  const [typed, setTyped] = useState<string | null>(null);
  const skillPicked = useRef(false);
  // The uses can arrive after the skills, and the start depends on both.
  const uses = useSkillUses((arrived) => {
    usesNow.current = arrived;
    if (skills && !skillPicked.current) setSkill(startOf(skills));
  });
  const usesNow = useRef(uses);
  usesNow.current = uses;
  const [models, setModels] = useState<Record<string, string>>({});
  const [effort, setEffort] = useState('');
  const [crewAnswer, setCrewAnswer] = useState<CrewAnswer | null>(null);
  const [crewFailed, setCrewFailed] = useState(false);
  const [pinned, setPinned] = useState<string[]>([]);
  const [membersAnswer, setMembersAnswer] = useState<CrewAnswer | null>(null);
  const [membersFailed, setMembersFailed] = useState(false);
  const [member, setMember] = useState('');
  const [held, setHeld] = useState<string[]>([]);
  const [autopilot, setAutopilot] = useState(false);
  const [autoMerge, setAutoMerge] = useState(false);
  const [error, setError] = useState('');
  // Another station's claim on the issue or pull request, which Launch anyway may pass.
  const [claim, setClaim] = useState<{ by: string; station: string; just: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const gate = useRiskGate();
  // Which control started the launch in flight, so only it spins.
  const [via, setVia] = useState<'form' | 'just' | 'anyway'>('form');
  const box = useRef<HTMLDivElement>(null);
  const dirsError = useRef('');
  const skillNow = useRef(skill);
  skillNow.current = skill;
  const typedNow = useRef(typed);
  typedNow.current = typed;
  // Set by a station or fleet switch until the pins and the member are checked against the new crew list.
  const [checkCrew, setCheckCrew] = useState(false);
  const [dropped, setDropped] = useState<string[]>([]);
  const [checkError, setCheckError] = useState('');

  // Everything read from one station and fleet goes before another's is read; setters only, so a late caller is safe.
  const reset = () => {
    setDirs(null);
    setDir(NONE);
    picked.current = false;
    dirsError.current = '';
    setError('');
    setClaim(null);
    setCrewAnswer(null);
    setCrewFailed(false);
    setMembersAnswer(null);
    setMembersFailed(false);
    setHeld([]);
    setDropped([]);
    setCheckError('');
    setCheckCrew(true);
  };
  const address = fleetAddress(fleet);
  // The other station whose fleet this is: its launches are its own, with no station to pick.
  const elsewhere = isLocalFleet(address) ? undefined : address.station;
  const station = useLaunchStation(fleet, !elsewhere && !campaign && !issues?.length, reset);
  const away = station.away;
  // Dock readiness and resources where this launches; an away station's view is read with its pick.
  const own = useStationView(away || station.blocked ? undefined : (elsewhere ?? ''));
  const theirResources = elsewhere ? (own?.resources ?? []) : undefined;
  useStationNames(elsewhere);
  const lists = (list: 'dirs' | 'skills' | 'crew') => (away ? stationApi(away.id, `/launch-orders/${list}`) : launchListsPath(address, list));
  // Empty until another station's fleet and a dock of it are known, and nothing is read from it before then.
  const fleetKey = station.blocked ? '' : away ? (away.docks.length ? away.fleet : '') : fleet.key;
  const target = `${lists('dirs')}\n${fleetKey}`;
  // Preact cleans an effect up a frame after the render, so `live` alone lets in the answer of a station just left.
  const shown = useRef(target);
  shown.current = target;
  const docks = away ? away.docks : fleet.docks;
  // A station without the picked dock shows its first one, and never borrows this station's.
  const harness = docks.some((d) => d.harness === dockPick) ? dockPick : (docks[0]?.harness ?? (away ? '' : dockPick));
  // Relayed list reads don't say which station failed.
  const named = (message: string) => (away ? namedBy(away.name, message) : message);

  // The preselection: an order's repo, else a URL in the text, else the dock's last directory; a freeform text is asked again as it changes.
  useEffect(() => {
    if (!fleetKey) return;
    let live = true;
    const t = setTimeout(
      async () => {
        const r = await call<DirsAnswer>('POST', lists('dirs'), order ? { fleet: fleetKey, harness, source: order.source, order_id: order.id } : { fleet: fleetKey, harness, text });
        if (!live || shown.current !== target) return;
        if (!r.ok) {
          dirsError.current = named(r.error);
          return setError(named(r.error));
        }
        const stale = dirsError.current;
        dirsError.current = '';
        setError((cur) => (cur === stale ? '' : cur));
        setDirs(r.data);
        if (picked.current) return;
        const clone = r.data.clone;
        if (clone && !clone.exists) setDir(CLONE);
        else setDir(r.data.selected ?? (order ? (r.data.entries[0]?.path ?? NONE) : NONE));
      },
      order || !dirs ? 0 : 400,
    );
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [target, harness, order ? '' : text]);

  const dirForSkills = dir && dir !== CLONE ? dir : (dirs?.entries[0]?.path ?? '');
  const readKey = `${target}\n${harness}\n${dirForSkills}`;
  const skills = read?.key === readKey ? (read.answer ?? null) : null;
  const skillsError = read?.key === readKey ? read.error : undefined;
  const commodoreRun = useCommodoreRun(address, harness);
  const readNow = useRef(read);
  readNow.current = read;
  const startOf = (answer: SkillsAnswer) => (campaign ? startSkill(answer, campaign.skill, usesNow.current) : defaultSkill(answer, usesNow.current));
  useEffect(() => {
    // A slice's skill is the server's pick, but one that runs Commodore still needs to know whether it can.
    if (!fleetKey || !dirForSkills || (campaign?.issues && !viewChoice(campaign.skill))) return;
    let live = true;
    const q = new URLSearchParams({ fleet: fleetKey, harness, dir: dirForSkills });
    void call<SkillsAnswer>('GET', `${lists('skills')}?${q}`).then((r) => {
      if (!live || shown.current !== target) return;
      if (!away) commodoreRun.read();
      if (!r.ok) return setRead({ key: readKey, error: named(r.error) });
      // Text that named a skill of the last list is that pick, which this list may keep or replace; other text stays and is still refused.
      const was = readNow.current?.answer;
      if (typedNow.current !== null && was && 'choice' in typedSkill(was, typedNow.current, harness)) setTyped(null);
      setRead({ key: readKey, answer: r.data });
      // A pick this dock doesn't offer falls back to the start, so the box shows what is sent.
      const start = startOf(r.data);
      const cur = skillNow.current;
      const kept = skillPicked.current ? keepSkill(r.data, cur, usesNow.current) : start;
      if (skillPicked.current && kept !== cur) skillPicked.current = false;
      setSkill(skillPicked.current ? kept : start);
    });
    return () => {
      live = false;
    };
  }, [target, dirForSkills, harness, commodoreRun.refresh]);

  // A clone launch has no repo yet, so it offers the built-in and fleet members only.
  const crewDir = dir && dir !== CLONE ? dir : '';
  const pinning = !campaign && skill.kind === 'commodore';
  useEffect(() => {
    if (!pinning || !fleetKey) return;
    let live = true;
    const q = new URLSearchParams({ fleet: fleetKey, harness, ...(crewDir && { dir: crewDir }) });
    void call<CrewAnswer>('GET', `${lists('crew')}?${q}`).then((r) => {
      if (!live || shown.current !== target) return;
      setCrewFailed(!r.ok);
      setCrewAnswer(r.ok ? r.data : null);
    });
    return () => {
      live = false;
    };
  }, [target, pinning, harness, crewDir]);

  // Launch as lists the members of a Just launch, with its own fetch.
  const launchingAs = !campaign && skill.kind === 'none';
  useEffect(() => {
    if (!launchingAs || !fleetKey) return;
    let live = true;
    const q = new URLSearchParams({ fleet: fleetKey, harness, ...(crewDir && { dir: crewDir }) });
    void call<CrewAnswer>('GET', `${lists('crew')}?${q}`).then((r) => {
      if (!live || shown.current !== target) return;
      setMembersFailed(!r.ok);
      setMembersAnswer(r.ok ? r.data : null);
    });
    return () => {
      live = false;
    };
  }, [target, launchingAs, harness, crewDir]);

  // Waits for the dirs, so the list read is the one for the checkout this station preselects.
  const crewCheck = checkCrew && fleetKey && dirs ? `${lists('crew')}?${new URLSearchParams({ fleet: fleetKey, harness, ...(crewDir && { dir: crewDir }) })}` : '';
  useCrewCheck(crewCheck, pinned, member, (has) => {
    setDropped([...new Set([...pinned, member])].filter((n) => n && !has.has(n)));
    setPinned(pinned.filter((n) => has.has(n)));
    if (!has.has(member)) setMember('');
    setCheckError('');
    setCheckCrew(false);
  }, (error) => setCheckError(`Couldn't check the crew list: ${named(error)}`));

  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    box.current?.focus();
    return () => opener?.isConnected && opener.focus();
  }, []);

  // Focus stays on the dialog box through a launch, which draws the global focus ring, so it moves to the busy button.
  useEffect(() => {
    if (busy) box.current?.querySelector<HTMLElement>('[aria-busy="true"]')?.focus();
  }, [busy]);

  const efforts = effortsFor(harness);
  const modelKey = `${target}\n${harness}`;
  const model = models[modelKey] ?? '';
  const farDock = away?.docks.find((d) => d.harness === harness);
  // A failed list read of the same crew already says so.
  const listUnread = (launchingAs && membersFailed) || (pinning && crewFailed);
  const clone = dirs?.clone ?? null;
  const cloning = dir === CLONE && !!clone;
  const crewOffered = crewOptions(crewAnswer?.members ?? [], harness);
  const crew = pinned.filter((n) => crewOffered.some((o) => o.name === n));
  const memberViews = membersAnswer?.members ?? [];
  const as = launchingAs ? memberRun(memberViews, harness, member) : null;
  const readiness = away ? away.docks : own?.fleets.find((f) => f.key === fleet.key)?.docks;
  const dockSays = (h: string) => readiness?.find((d) => d.harness === h);
  // A member locked to a harness runs there, whatever dock is picked.
  const runHarness = as?.harness ?? harness;
  const runDock = dockSays(runHarness);
  // What a station doesn't say holds nothing back.
  const noExecutable = runDock?.executable_found === false;
  // Unaccepted risks leave it offered: Launch opens the Accept sheet.
  const autopilotOffered = runDock?.autopilot_ready !== false || runDock?.autopilot_needs_acceptance === true;
  const computer = away?.name ?? (elsewhere ? stationName(elsewhere) : thisOne());
  const blocked = station.blocked || noExecutable || !fleetKey || !!away?.cant;
  const refusal = typed !== null && skills && bareSkillName(typed) ? typedSkill(skills, typed, harness) : null;
  const warning = refusal ? ('warning' in refusal ? refusal.warning : null) : typed === null && skills && !campaign?.issues ? pickWarning(skills, skill, harness) : null;
  const sliceRefusal = campaign?.issues && skills ? commodoreRefusal(skills, viewChoice(campaign.skill)) : null;
  // Without an answer for this dock and checkout, a skill name or typed text can't be checked, so it can't launch.
  const unchecked = !skills && !campaign?.issues && (typed !== null || (skill.kind === 'skill' && (!campaign || skillPicked.current)));
  const stop = blocked || !!warning || !!sliceRefusal || unchecked || (typed !== null && !bareSkillName(typed));
  const type = (text: string | null) => {
    setTyped(text);
    const named = text !== null && skills && bareSkillName(text) ? typedSkill(skills, text, harness) : null;
    if (named && 'choice' in named) {
      skillPicked.current = true;
      setSkill(named.choice);
    }
  };
  const pick = (c: SkillChoice) => {
    skillPicked.current = true;
    setTyped(null);
    setSkill(c);
  };

  const keys = (e: KeyboardEvent) => {
    if (e.key === 'Escape') return busy ? undefined : onClose();
    if (e.key !== 'Tab' || !box.current) return;
    const items = [...box.current.querySelectorAll<HTMLElement>('button, input, select, textarea, [tabindex]:not([tabindex="-1"])')].filter((i) => !(i as HTMLButtonElement).disabled && i.offsetParent !== null && !(i instanceof HTMLInputElement && i.type === 'radio' && !i.checked));
    if (items.length === 0) return;
    // Safari's default Tab order skips buttons and checkboxes and can leave the dialog, so Tab moves focus here, in a ring.
    e.preventDefault();
    const at = items.indexOf(document.activeElement as HTMLElement);
    const step = e.shiftKey ? -1 : 1;
    items[at < 0 ? (e.shiftKey ? items.length - 1 : 0) : (at + step + items.length) % items.length]!.focus();
  };

  const submit = (e: Event) => {
    e.preventDefault();
    if (busy) return;
    if (stop) return;
    setVia('form');
    void launch(skill);
  };

  const launch = async (s: SkillChoice, anyway = false) => {
    if (busy) return;
    setBusy(true);
    setError('');
    const effortNow = efforts.includes(effort) ? effort : '';
    // A hand or order launch has no path of its own: the fleet's address gives it.
    const sent: { path?: string; body: Record<string, unknown> } = campaign
      ? campaignLaunch({ station: address.station, campaignId: campaign.campaignId, ...(campaign.issues ? { issues: campaign.issues } : { childUrl: campaign.url }), harness, dir: cloning ? '' : dir, clone: cloning, cloneRepo: cloning ? clone!.repo : undefined, startAnyway: campaign.startAnyway, another: campaign.another, model, effort: effortNow, ...(skills && { skill: s }) })
      : { body: launchBody({
      fleet: fleet.key,
      harness,
      dir: cloning ? '' : dir,
      clone: cloning,
      cloneRepo: cloning ? clone!.repo : undefined,
      skill: s,
      text,
      model,
      effort: effortNow,
      autopilot: autopilot && autopilotOffered,
      autoMerge: autopilot && autopilotOffered && autoMerge,
      resources: held,
      source: order?.source,
      orderId: order?.id,
      anyway: order?.anyway,
      stack: order?.stack,
      issues,
      crew,
      member: as ? member : undefined,
      memberHarness: as?.harness,
    }) };
    if (anyway) sent.body.anyway = true;
    // A local launch from the picker goes by this station's route to count as recent; a remote fleet's would hit the same key here.
    if (away) sent.path = stationApi(away.id, '/ships');
    else if (station.view && isLocalFleet(address)) sent.path = stationApi(station.view.self.id, '/ships');
    if (away) {
      Object.assign(sent.body, { station_fleet: away.fleet, ...(!away.linked && { link: true }) });
    }
    // The relay gives a launch across the same 3 minutes, a clone included.
    const timeoutMs = away ? SLOW_TIMEOUT_MS : cloning ? LAUNCH_TIMEOUT_MS : undefined;
    const opts = timeoutMs ? { timeoutMs } : undefined;
    type Launched = { ship: { session: string }; link_error?: string };
    const r = await gate.guard(() => (sent.path ? launchShip<Launched>(sent.path, sent.body, fleetLaunchOptions(address, opts)) : launchInFleet<Launched>(address, sent.body, opts)), { what: order?.title, station: away?.id ?? riskStation(address) });
    setBusy(false);
    // Cancel on the Accept sheet leaves the form as it was, with no error line.
    if (!r) return;
    setClaim(!r.ok && r.held_by && r.held_station ? { by: r.held_by, station: r.held_station, just: s.kind === 'none' } : null);
    if (!r.ok) return setError(r.error);
    // Not awaited: a use that can't be recorded must not hold up or fail the launch. A slice's skill is the server's pick, and so is a child's sent before the skills answer.
    if (s.kind === 'skill' && s.name !== skills?.commodore.name && !campaign?.issues && (!campaign || skills)) {
      void call('POST', '/skill-uses', { name: s.name }).then((u) => u.ok || console.warn(`Couldn't record the skill use: ${u.error}`));
    }
    if (away && r.data.link_error) showResult({ tag: `link-${away.id}`, name: `Launched on ${away.name}`, line: `The fleets weren't linked with ${away.name}: ${r.data.link_error}`, error: true });
    const on = away?.id ?? elsewhere;
    if (on) onLaunched?.(r.data.ship.session, on);
    else onLaunched?.(r.data.ship.session);
    onClose();
  };

  return (
    <div class="backdrop launch-backdrop" onClick={(e) => e.target === e.currentTarget && !busy && onClose()}>
      <div ref={box} class="sheet launch-form" role="dialog" aria-modal="true" aria-label="Launch" tabIndex={-1} onKeyDown={keys}>
      <form class="launch-inner" onSubmit={submit}>
        <h2 class="sheet-title">Launch</h2>
        {order ? <p class="launch-order">{order.title}</p> : null}
        {!order && !campaign ? issues?.map((u) => <p class="launch-order" key={u}>{u}</p>) : null}
        {issues?.length && !campaign ? <p class="launch-note">{`Launches in ${fleet.name}.`}</p> : null}
        {order?.notes?.map((n) => (
          <p class="launch-note" key={n}>
            {n}
          </p>
        ))}
        <div class="launch-body">
          {station.picker ? <LaunchStationPicker view={station.view} fleet={fleet} chosen={station.chosen} home={station.home} failed={station.failed} onChoose={station.choose} /> : null}
          {station.line ? <p class="note warn">{station.line}</p> : null}
          {away?.view ? (
            <label class="field">
              <span>{`Fleet on ${away.name}`}</span>
              <select value={away.fleet} onChange={(e) => station.chooseFleet((e.target as HTMLSelectElement).value)}>
                {away.fleet ? null : <option value="">Choose a fleet</option>}
                {away.offered.map((f) => (
                  <option key={f.key} value={f.key}>
                    {f.name}
                  </option>
                ))}
              </select>
            </label>
          ) : null}
          {away?.view && !away.linked ? <p class="note">{`No link joins ${fleet.name} with a fleet on ${away.name}. Launching links the two fleets.`}</p> : null}

          {away?.cant ? <p class="note warn">{named(away.cant)}</p> : null}
          <DockPicker docks={docks} harness={harness} onChange={setHarness} note={(h) => {
            const found = dockSays(h)?.executable_found;
            return found === undefined ? undefined : found ? 'executable found' : 'executable not found';
          }} />
          {noExecutable ? <p class="note warn">{`${cap(runHarness)} can't launch: its executable was not found on ${computer}.`}</p> : null}

          {campaign ? null : (
          <label class="field">
            <span>Text</span>
            <textarea
              rows={4}
              value={text}
              readOnly={!!order}
              placeholder={order ? '' : 'Optional. Leave empty to start the harness with no prompt.'}
              onInput={(e) => setText((e.target as HTMLTextAreaElement).value)}
            />
          </label>
          )}

          <CheckoutSelect
            dir={dir}
            dirs={dirs}
            allowClone
            onChange={(v) => {
              picked.current = true;
              setDir(v);
            }}
          />
          {cloning ? <p class="note">{`Clone ${clone!.repo} into ${clone!.path} before launch.`}</p> : null}
          {clone?.exists ? <p class="note warn">{`A folder already exists at ${clone.path}, so cloning there will be refused.`}</p> : null}
          {(dirs?.entries.find((d) => d.path === dir)?.ships_here ?? 0) > 0 ? <p class="note warn">Another ship already runs here.</p> : null}

          {campaign ? (
            <>
              <p class="note">{campaign.issues ? `${modeLabel(campaign.mode)} · ${skillLabel(campaign.skill)}` : modeLabel(campaign.mode)}</p>
              <IssueLabels labels={campaign.labels} />
              {sliceRefusal ? <p class="note warn">{sliceRefusal}</p> : null}
            </>
          ) : null}
          {campaign?.issues ? null : <LaunchSkillPicker answer={skills} uses={uses} value={skill} blank={!skills && !!campaign && !viewChoice(campaign.skill)} typed={typed} warning={warning} failure={skillsError ? `Couldn't load skills: ${skillsError}` : null} onType={type} onPick={pick} />}

          {campaign?.issues || !skills || away ? null : <LaunchCommodoreOffer commodore={skills.commodore} run={commodoreRun.run} note={commodoreRun.note} onRun={(a) => void commodoreRun.start(a)} reason={relayReason(fleet.station)} />}

          {launchingAs && membersFailed ? <p class="note warn">{`Couldn't load crew members${away ? ` from ${away.name}` : ''}`}</p> : null}
          {launchingAs && memberViews.length > 0 ? (
            <label class="field">
              <span>Launch as</span>
              <select value={as ? member : ''} onChange={(e) => setMember((e.target as HTMLSelectElement).value)}>
                <option value="">None</option>
                {memberViews.map((m) => (
                  <option key={m.name} value={m.name}>
                    {`${m.name} (${m.role}, ${m.layer})`}
                  </option>
                ))}
              </select>
            </label>
          ) : null}
          {as?.hint ? <p class="note">{as.hint}</p> : null}
          {dropped.map((n) => (
            <p class="note warn" key={n}>{`${n} isn't in ${away ? `${away.name}'s` : 'this'} crew list, so it was dropped.`}</p>
          ))}

          {checkError && !listUnread ? <p class="note warn">{checkError}</p> : null}
          {pinning && crewFailed ?<p class="note warn">{`Couldn't load crew members${away ? ` from ${away.name}` : ''}`}</p> : null}
          {pinning && crewAnswer && crewAnswer.errors.length > 0 ? (
            <p class="note warn">{`Crew members can't be pinned: ${crewAnswer.errors.map((e) => `${e.layer}${e.file ? `/${e.file}` : ''}: ${e.message}`).join('; ')}`}</p>
          ) : null}
          {pinning && crewOffered.length > 0 ? (
            <fieldset class="checks">
              <legend>Crew</legend>
              {crewOffered.map((m) => (
                <label key={m.name} class="check">
                  <input type="checkbox" checked={crew.includes(m.name)} onChange={() => setPinned(togglePin(crew, crewOffered, m.name))} />
                  {m.name}
                  <span class="meta">{m.hint ? `${m.role}, ${m.layer}, ${m.hint}` : `${m.role}, ${m.layer}`}</span>
                </label>
              ))}
            </fieldset>
          ) : null}

          {as && as.harness !== harness ? (
            <p class="note">{`Model and effort are the ${as.harness} default; the member sets its own model.`}</p>
          ) : (
          <ModelEffortPair key={target} harness={harness} dock={away ? farDock : fleet.docks.find((d) => d.harness === harness)} model={model} effort={effort} onModel={(m) => setModels({ ...models, [modelKey]: m })} onEffort={setEffort} />
          )}

          {campaign ? null : <ResourcesPicker held={held} onChange={setHeld} list={away ? (away.view?.resources ?? []) : elsewhere ? theirResources : undefined} />}

          {campaign ? null : (
          <>
          <label class="check">
            <input
              type="checkbox"
              checked={autopilot && autopilotOffered}
              disabled={!autopilotOffered}
              onChange={(e) => {
                const on = (e.target as HTMLInputElement).checked;
                setAutopilot(on);
                if (!on) setAutoMerge(false);
              }}
            />
            <span>
              Autopilot <span class="meta">runs under the guard and counts toward Autopilot ships at once</span>
            </span>
          </label>
          {runDock?.autopilot_reason ? <p class="note">{runDock.autopilot_reason}</p> : null}
          <label class="check">
            <input type="checkbox" checked={autoMerge} disabled={!(autopilot && autopilotOffered)} onChange={(e) => setAutoMerge((e.target as HTMLInputElement).checked)} />
            <span>
              Auto-merge <span class="meta">with Autopilot: merges on its own once GitHub allows it and checks pass</span>
            </span>
          </label>
          </>
          )}
          {claim || error ? <p role="alert" class="launch-error">{claim ? `${claim.by} on ${claim.station} already has this ${order?.pr ? 'PR' : 'issue'}.` : error}</p> : null}
        </div>
        <Actions class="launch-foot">
          <Button label="Cancel" onClick={onClose} />
          {campaign || launchingAs ? null : <Button label="Just launch" disabled={blocked || (!cloning && !dir)} onClick={() => {
            setVia('just');
            return launch({ kind: 'none' });
          }} />}
          {claim ? <Button label="Launch anyway" disabled={(!cloning && !dir) || (claim.just ? blocked : stop)} onClick={() => {
            setVia('anyway');
            return launch(claim.just ? { kind: 'none' } : skill, true);
          }} /> : null}
          <Button type="submit" variant="primary" label="Launch" busy={busy && via === 'form'} disabled={(!cloning && !dir) || stop} />
        </Actions>
      </form>
      </div>
      {gate.sheet}
    </div>
  );
}
