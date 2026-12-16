// Backup: what is copied, where to, when, and how to get it back.
import type { Page } from "./main";
import { useEffect, useRef, useState } from "preact/hooks";
import { ago, bytes, call, capital, day, number, sentence, span, useGet, when } from "./api";
import { JobEditor, What } from "./backupjob";
import { kinds, PlaceEditor, placeSays } from "./backupplace";
import { Restore } from "./backupback";
import { Folder, Plan } from "./fields";
import { Icon } from "./icons";
import { Tile } from "./dashboard";
import type * as T from "./types";
import { Card, Check, Dialog, Field, go, Link, Menu, Meter, Note, SaveBar, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

export type Say = (v: T.BackupView) => void;
export interface Part { v: T.BackupView; set: Say; again: () => void; change: boolean; at: string[] }

const tabs: [string, string][] = [["", "Dashboard"], ["jobs", "Jobs"], ["sets", "Backup Sets"], ["places", "Destinations"], ["restore", "Restore"], ["history", "History"], ["settings", "Settings"]];
const under: Record<string, string> = { new: "jobs", job: "jobs", set: "sets", place: "places" };

export function Backup(p: Page) {
  const v = useGet<T.BackupView>("/backup", 3), at = p.path[0] ?? "", change = p.me.can.includes("backup:change"), bar = useRef<HTMLElement>(null);
  useEffect(() => { const n = bar.current, a = n?.querySelector<HTMLElement>("[aria-current]"); if (n && a) n.scrollLeft = a.offsetLeft - n.offsetLeft - (n.clientWidth - a.offsetWidth) / 2; }, [at]); // on a phone, the open one is in sight
  if (p.me.role !== "admin") return <Note>Only administrators can see backups.</Note>;
  const shown = under[at] ?? at, part = v.data && { v: v.data, set: v.set, again: v.again, change, at: p.path };
  return <>
    <h1 class="unseen">Backup</h1>
    <div class="subtabs"><nav ref={bar} aria-label="Parts of Backup">{tabs.map(([k, t]) => <Link key={k} to={"/backup" + (k && "/" + k)} aria-current={k === shown ? "page" : undefined}>{t}</Link>)}</nav>
      {change && at !== "new" && <button class="main" onClick={() => go("/backup/new")}><Icon name="add" size={15} thick={2.6} /> New backup job</button>}</div>
    <Wrong error={v.error} />
    {!part ? !v.error && <p class="soft">Looking …</p> : at === "" ? <Overview {...part} /> : at === "jobs" ? <Jobs {...part} /> : at === "new" || at === "job" ? <JobEditor key={p.path.join("/")} {...part} />
      : at === "sets" ? <Sets {...part} /> : at === "set" ? <SetPage key={p.path[1]} {...part} /> : at === "places" ? <Places {...part} /> : at === "place" ? <PlacePage key={p.path.join("/")} {...part} />
      : at === "restore" ? <Restore {...part} /> : at === "history" ? <History {...part} /> : at === "settings" ? <Rules {...part} /> : <Note kind="warn">There is no such page.</Note>}
  </>;
}

// ---- how a job is doing

const doing: Record<string, string> = { backup: "Copies", proof: "Reads a copy again", back: "Brings files back", seed: "Writes the first copy onto a drive" };
export const why: Record<string, string> = { plan: "by plan", hand: "by hand", connected: "drive connected", again: "goes on", seed: "first copy for another server" };
const states: Record<string, [string, string]> = { done: ["good", "Done"], failed: ["bad", "Didn't work"], asks: ["warn", "Needs an answer"], stopped: ["", "Stopped"], waits: ["warn", "Waits"] };

/** good, warn, bad or nothing for one that hasn't run. */
export function health(j: T.BackupJobSeen): string {
  const k = j.kept;
  return j.now ? "run" : k.asks ? "warn" : k.last?.state === "failed" ? "bad" : k.last?.notes?.length ? "warn" : k.good ? "good" : "";
}

/** What a job does now, or how it went last, in one line. */
export function How({ j, v }: { j: T.BackupJobSeen; v: T.BackupView }) {
  const n = j.now, k = j.kept;
  if (n) {
    const all = n.of_bytes || v.sets.find(s => s.id === j.set)?.items.reduce((a, i) => a + (v.sizes[i]?.bytes ?? 0), 0) || 0, part = all ? Math.min(99, 100 * n.bytes / all) : 0, fast = n.copied_bytes / Math.max(1, (Date.now() - +new Date(n.began)) / 1000);
    return <div class="how"><div class="small"><strong>{doing[j.doing ?? "backup"]}</strong>{n.drive && <>: {n.drive}</>}{n.files > 0 ? <span class="soft">{` · ${number(n.files)} files, ${bytes(n.copied_bytes)} copied`}{n.copied_bytes > 0 && ` · ${bytes(fast)}/s`}</span> : <span class="soft"> · {capital(n.phase)}</span>}</div>
      {part > 0 && <Meter part={part} label="Progress" />}{n.file && <div class="small soft mono file" title={n.file}><bdi>{n.file}</bdi></div>}</div>;
  }
  const l = k.last, waits = k.waits && <> · <span class="warn">{`waits: ${k.waits}`}</span></>;
  if (k.asks) return <div class="small warn">Needs your answer</div>;
  if (!l) return <div class="small soft">{k.pending ? "Waiting to start" : "Has not run yet"}{waits}</div>;
  return <div class="small soft">{l.state === "done" ? <>{`Complete ${ago(k.good)}`}{!!l.notes?.length && <> · <span class="warn">{l.notes.length === 1 ? "1 note" : `${l.notes.length} notes`}</span></>}</> : l.state === "failed" ? <span class="bad">Didn't work {ago(l.ended)}: {l.error}</span> : l.state === "stopped" ? `Stopped ${ago(l.ended)}` : <>Goes on by itself. {sentence(capital(l.error ?? ""))}</>}{waits}</div>;
}

/** What a job wants to know before it goes on. */
export function Question({ j, set }: { j: T.BackupJobSeen; set: Say }) {
  const d = useDo(), a = j.kept.asks;
  if (!a) return null;
  const tell = (yes: boolean) => d.go(async () => set(await call<T.BackupView>("POST", `/backup/jobs/${j.id}/answer`, { yes })));
  return <Note kind="warn"><strong>{j.name}</strong><p>{sentence(a.text)}</p><p class="small soft">All older versions are kept until you answer.{a.version && " The new copy is kept too."}</p><Wrong error={d.error} />
    <div class="row"><button disabled={d.busy} onClick={() => tell(true)}>Yes, that's right</button><button disabled={d.busy} onClick={() => tell(false)}>No, switch this job off</button>{a.version && <Link to={`/backup/restore/${j.id}`}>Look at the versions</Link>}</div></Note>;
}

export function Run({ j, set, small }: { j: T.BackupJobSeen; set: Say; small?: boolean }) {
  const d = useDo(), act = (what: string) => d.go(async () => set(await (what === "stop" ? call<T.BackupView>("POST", `/backup/jobs/${j.id}/stop`) : call<T.BackupView>("POST", `/backup/jobs/${j.id}/start`))));
  return <>{j.now || j.kept.pending ? <button disabled={d.busy} onClick={() => act("stop")}>Stop</button> : <button disabled={d.busy || !!j.kept.asks} onClick={() => act("start")}>Run now</button>}
    {d.error && <Dialog title="That didn't work" close={d.clear} submit={d.clear}><p>{d.error.message}</p><footer><button class="main">Close</button></footer></Dialog>}{small}</>;
}

// ---- Dashboard

export const sizeOf = (v: T.BackupView, s?: T.BackupSet) => s?.items.reduce((a, i) => a + (v.sizes[i]?.bytes ?? 0), 0) ?? 0;
export const sized = (v: T.BackupView, s?: T.BackupSet) => !!s && s.items.every(i => i.startsWith("arknas:") || v.sizes[i]);

/** One sentence about all of it: [tone, words]. */
export function verdict(v: T.BackupView): [string, string] {
  const on = v.jobs.filter(j => j.on), bad = on.filter(j => j.kept.last?.state === "failed").length, ask = v.jobs.filter(j => j.kept.asks).length, run = v.jobs.filter(j => j.now).length, never = on.filter(j => !j.kept.good).length;
  if (ask) return ["warn", ask === 1 ? "One job needs your answer" : `${ask} jobs need your answer`];
  if (bad) return ["bad", bad === 1 ? "One job didn't work" : `${bad} jobs didn't work`];
  if (run) return ["", run === 1 ? "A backup is running" : `${run} backups are running`];
  if (!on.length) return ["warn", "All jobs are switched off"];
  if (never) return ["warn", never === 1 ? "One job hasn't run yet" : `${never} jobs haven't run yet`];
  return ["good", "Everything that you chose is backed up"];
}

/** The tile on the Dashboard. Without a job, there is none. */
export function BackupTile() {
  const v = useGet<T.BackupView>("/backup", 10).data;
  if (!v?.jobs.length) return null;
  const [kind, text] = verdict(v);
  return <Tile icon="archive" title="Backup" to="/backup" sub={<><span class={"dot " + (kind || "run")} />{text}</>}><table><tbody>{v.jobs.map(j => { const h = health(j); return <tr key={j.id}><td><span class={"dot " + h} /><Link to={"/backup/job/" + j.id}>{j.name}</Link></td>
    <td class="n small">{j.now ? "running" : j.kept.good ? ago(j.kept.good) : <span class="soft">not yet</span>}</td></tr>; })}</tbody></table></Tile>;
}

function Overview({ v, set, change }: Part) {
  const d = useDo();
  if (!v.jobs.length) return <Card><div class="welcome"><Icon name="archive" size={56} thick={1.2} /><h2>Welcome to Backup</h2>
    <p>A backup job is <b>what</b> to back up, <b>where</b> it goes, <b>when</b> it runs, and <b>how many versions</b> to keep.</p>
    {change && <p><button class="main" onClick={() => go("/backup/new")}>Create your first backup job</button></p>}
    <p class="small soft">Parity survives a failed disk, not deleted files, ransomware, fire or theft. A backup does.</p></div></Card>;
  const [tone, says] = verdict(v), next = v.jobs.filter(j => j.next).sort((a, b) => a.next! < b.next! ? -1 : 1)[0], good = v.jobs.map(j => j.kept.good ?? "").sort().pop();
  const covered = [...new Set(v.jobs.filter(j => j.on).map(j => j.set))].map(id => v.sets.find(s => s.id === id)), known = covered.every(s => sized(v, s));
  const serials = new Set(v.places.flatMap(p => p.drives?.map(x => x.serial) ?? []));
  return <>
    {v.jobs.map(j => <Question key={j.id} j={j} set={set} />)}
    {v.parity && v.rules.wait_parity && <Note>The array is being checked. Backups go on when that's done.</Note>}
    <div class="stats">
      <div><span>Overall</span><strong class={tone}>{says}</strong><small>{good ? `Last complete ${ago(good)}` : "Nothing is complete yet"}</small></div>
      <div><span>Data covered by jobs</span><strong>{known ? bytes(covered.reduce((a, s) => a + sizeOf(v, s), 0)) : "–"}</strong><small>{v.measuring ? "Folders are being measured …" : change ? <button class="link" disabled={d.busy} onClick={() => d.go(async () => set(await call<T.BackupView>("POST", "/backup/measure", { paths: [] })))}>{known ? "Measure again" : "Measure the folders"}</button> : null}</small></div>
      <div><span>Next run</span><strong>{next ? when(next.next) : "–"}</strong><small>{next?.name ?? "No job has a plan"}</small></div>
    </div>
    <Wrong error={d.error} />
    {v.offer_trial && <Note><strong>Try it once: bring back one file.</strong><p>Test a restore: choose a version and a file, and save it to your computer.</p><div class="row"><button onClick={() => go("/backup/restore")}>Try it</button><button class="quiet" onClick={() => d.go(async () => set(await call<T.BackupView>("POST", "/backup/trial")))}>Not now</button></div></Note>}
    <div class="pair"><div>
      <Card title="Jobs" icon="archive">{v.jobs.map(j => <div class="jobline" key={j.id}><span class={"dot " + health(j)} /><div><div class="row"><Link to={"/backup/job/" + j.id}><strong>{j.name}</strong></Link>{!j.on && <Tag>off</Tag>}</div><How j={j} v={v} /></div><div class="act"><small class="soft nowrap">{j.next && !j.now ? `next ${when(j.next)}` : ""}</small>{change && <Run j={j} set={set} />}</div></div>)}</Card>
      {v.without.length > 0 && <Card title="Shares without a backup" icon="folder"><p class="small soft">{v.without.length === v.shares ? "None of the shares is part of a job." : `${v.without.length} of ${v.shares} shares aren't part of a job. If one of them can be lost, that's fine.`}</p><div class="chiprow">{v.without.map(s => <Link key={s} to={"/shares/" + encodeURIComponent(s)} class="tag">{s}</Link>)}</div></Card>}
    </div><div>
      <Budget v={v} set={set} change={change} />
      {(serials.size > 0 || v.drives.length > 0) && <Card title="USB drives" icon="disk"><Known v={v} change={change} serials={serials} /></Card>}
      {v.places.filter(p => p.kind === "drives").map(p => <Card key={p.id} title={p.name} icon="disks"><Spread p={p} v={v} /></Card>)}
    </div></div>
  </>;
}

/** All drives of destinations, and others that are connected. */
function Known({ v, change, serials }: { v: T.BackupView; change: boolean; serials: Set<string> }) {
  return <table class="plain"><tbody>{v.places.flatMap(p => (p.drives ?? []).map(d => {
    const here = v.drives.some(x => x.serial === d.serial), last = v.jobs.filter(j => j.place === p.id).map(j => j.kept.drives?.[d.serial] ?? "").sort().pop(), old = !!last && v.rules.stale_days > 0 && Date.now() - +new Date(last) > v.rules.stale_days * 864e5;
    return <tr key={p.id + d.serial}><td><span class={"dot " + (here ? "good" : "")} /><strong>{p.kind === "drives" ? `${p.name}: ${d.name}` : p.name}</strong></td><td>{here ? word("connected") : "not connected"}</td><td class={"small " + (old ? "warn" : "soft")}>{last ? `last backup ${ago(last)}` : "no backup yet"}</td></tr>;
  }))}{v.drives.filter(d => !serials.has(d.serial)).map(d => <tr key={d.serial}><td><span class="dot good" />{d.label || d.model} <Tag>new</Tag></td><td>{bytes(d.bytes)}</td><td>{change && <Link to={"/backup/place/new/drive/" + encodeURIComponent(d.serial)}>Use for backups</Link>}</td></tr>)}</tbody></table>;
}

/** What is on which drive of a set. */
export function Spread({ p, v }: { p: T.BackupPlaceSeen; v: T.BackupView }) {
  const s = p.spread, plug = v.jobs.some(j => j.place === p.id && j.on && j.when_connected), away = s?.drives.filter(d => !d.here && d.units.length) ?? [];
  if (!s) return <p class="soft small">Once a job uses it, you see here what goes onto which drive.</p>;
  return <><div class="bays2">{s.drives.map(d => <div key={d.serial} class={"drv " + (d.here ? "" : "away")}><div class="row"><span class={"dot " + (d.here ? "good" : "")} /><strong>{d.name}</strong></div>
    <Meter part={d.bytes ? 100 * d.planned_bytes / d.bytes : 0} label={`Planned on ${d.name}`} /><small class="soft">{bytes(d.planned_bytes)} of {bytes(d.bytes)}</small><small class="soft">{d.last ? `last backup ${ago(d.last)}` : "no backup yet"}</small>
    <small title={d.units.join(", ")}>{d.units.slice(0, 5).join(", ")}{d.units.length > 5 && ` and ${d.units.length - 5} more`}</small></div>)}</div>
    {!!s.over?.length && <Note kind="warn">There isn't enough room for: {s.over.join(", ")}. Add a drive to this destination.</Note>}
    {!!s.unknown?.length && <p class="small soft">The size of {s.unknown.join(", ")} isn't known yet, so this may change.</p>}
    {plug && away.length > 0 && <p class="small">Connect {away.map(d => d.name).join(", ")} for their part. It begins by itself.</p>}</>;
}

/** Use of the internet this month. */
export function Budget({ v, set, change, always }: { v: T.BackupView; set: Say; change: boolean; always?: boolean }) {
  const i = v.rules.internet, used = v.meter.sent_bytes, left = i.budget_bytes - used, days = Math.max(0, Math.ceil((+new Date(v.meter_until) - Date.now()) / 864e5)), far = v.places.some(p => p.internet), [fix, ask] = useState(false);
  if (!far && !always) return null;
  const c = (m: number) => `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
  return <Card title="Internet data budget" icon="globe" right={<Tag>{`begins anew ${day(new Date(v.meter_until))}`}</Tag>}><div class="stack">
    {i.on && i.budget_bytes > 0 ? <><div class="row between"><span><strong>{bytes(used)}</strong> of {bytes(i.budget_bytes)} used</span><span class="soft small">{left > 0 ? bytes(left) : "nothing"} left · {days === 1 ? "1 day" : `${days} days`}</span></div><Meter part={100 * used / i.budget_bytes} kind={left <= 0 ? "bad" : used > .9 * i.budget_bytes ? "warn" : ""} label="Used this month" /></>
      : <p>{bytes(used)} sent this month. <span class="soft">There is no limit.</span></p>}
    {i.on && (!!i.hours?.length || i.speed_bytes > 0) && <p class="small soft">{!!i.hours?.length && `Only from ${i.hours.map(h => `${c(h.from)} to ${c(h.to)}`).join(", ")}. `}{i.speed_bytes > 0 && `At most ${bytes(i.speed_bytes)} each second.`}</p>}
    {change && <div class="row"><Link to="/backup/settings">Change the limit</Link><button class="link" onClick={() => ask(true)}>Correct what was used</button></div>}
  </div>{fix && <Correct v={v} set={set} close={() => ask(false)} />}</Card>;
}

function Correct({ v, set, close }: { v: T.BackupView; set: Say; close: () => void }) {
  const [n, put] = useState(String(Math.round(v.meter.sent_bytes / 1e8) / 10)), d = useDo();
  return <Dialog title="Correct what was used" close={close} submit={() => d.go(async () => { set(await call<T.BackupView>("POST", "/backup/meter", { sent_bytes: Math.round(+n * 1e9) })); close(); })}><Wrong error={d.error} /><p>For example if your provider's counter says something else.</p>
    <Field label="Used so far this month, in GB"><input type="number" class="short" min={0} step="any" required value={n} onInput={e => put(e.currentTarget.value)} /></Field><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Save</button></footer></Dialog>;
}

// ---- Jobs

export const Kept = ({ of: k }: { of: T.KeepRule }) => {
  const l = [k.last && (k.last === 1 ? "the last one" : `the last ${k.last}`), k.hours && `${k.hours} hourly`, k.days && `${k.days} daily`, k.weeks && `${k.weeks} weekly`, k.months && `${k.months} monthly`, k.years && `${k.years} yearly`].filter(Boolean);
  return <>{l.length ? capital(l.join(", ")) : "All"}</>;
};

function Jobs({ v, set, change }: Part) {
  const [gone, drop] = useState<T.BackupJobSeen>(), [first, seed] = useState<T.BackupJobSeen>(), d = useDo();
  if (!v.jobs.length) return <Card><div class="welcome"><p>There are no jobs yet.</p>{change && <button class="main" onClick={() => go("/backup/new")}>New backup job</button>}</div></Card>;
  return <><Wrong error={d.error} />{v.jobs.map(j => <Question key={j.id} j={j} set={set} />)}
    <Card flat title="Jobs" icon="archive"><div class="over"><table class="jobs"><thead><tr><th>Job</th><th>What</th><th>Where</th><th>When</th><th>Versions</th><th /></tr></thead><tbody>{v.jobs.map(j => { const p = v.places.find(x => x.id === j.place)!; return <tr key={j.id}>
      <td><div class="jobname"><span class={"dot " + health(j)} /><div><div class="row"><Link to={"/backup/job/" + j.id}><strong>{j.name}</strong></Link>{!j.on && <Tag>off</Tag>}{p.internet && !!j.rank && <Tag>{`turn ${j.rank}`}</Tag>}</div><How j={j} v={v} /></div></div></td>
      <td><Link to={"/backup/set/" + j.set}>{j.set_name}</Link></td><td><Link to={"/backup/place/" + j.place}>{j.place_name}</Link></td>
      <td class="small">{j.when ? <Plan of={j.when} /> : j.when_connected ? "" : "only by hand"}{j.when_connected && <div>{j.when ? "and when the drive is connected" : "when the drive is connected"}</div>}{j.next && <div class="soft nowrap">next {when(j.next)}</div>}</td><td class="small"><Kept of={j.keep} /></td>
      <td class="act"><div class="row nowrap">{change && <Run j={j} set={set} />}<Menu dots label={`More for ${j.name}`} items={[
        ["Change …", () => go("/backup/job/" + j.id), "note"], ["Bring files back …", () => go("/backup/restore/" + j.id), "history"],
        change && !!j.kept.good && p.kind !== "pool" && ["Check the newest copy", () => d.go(async () => set(await call<T.BackupView>("POST", `/backup/jobs/${j.id}/prove`))), "shield"],
        change && p.kind === "server" && ["First copy by hand …", () => seed(j), "disk"], "-",
        change && [j.on ? "Switch off" : "Switch on", () => d.go(async () => { const { id, name, set: s, folder, place, when: w, when_connected, keep, make_room, rank, proof, taken_over } = j; await call("PUT", "/backup/jobs", { id, name, set: s, folder, place, when: w, when_connected, keep, make_room, rank, proof, taken_over, on: !j.on }); set(await call<T.BackupView>("GET", "/backup")); }), "power"],
        change && ["Remove …", () => drop(j), "trash"]]} /></div></td></tr>; })}</tbody></table></div></Card>
    <p class="small soft">Interrupted backups resume. At most two jobs run at once, internet jobs one at a time.</p>
    {gone && <Sure title={`Remove the job “${gone.name}”?`} yes="Remove" danger close={() => drop(undefined)} go={async () => set(await call<T.BackupView>("DELETE", "/backup/jobs/" + gone.id))}><p>What it copied stays at its destination, in the folder <span class="mono">{gone.its_folder}</span>. Its set and its destination stay too.</p></Sure>}
    {first && <Seed j={first} v={v} set={set} close={() => seed(undefined)} />}
  </>;
}

/** The first copy is carried to the other server. */
function Seed({ j, v, set, close }: { j: T.BackupJobSeen; v: T.BackupView; set: Say; close: () => void }) {
  const fine = v.drives.filter(d => !d.why), [serial, pick] = useState(fine[0]?.serial ?? ""), d = useDo(), p = v.places.find(x => x.id === j.place)!;
  const line = `rsync -aHAX --info=progress2 /mnt/disks/DRIVE/arknas-first-copy/${j.its_folder}/ ${p.path}/${j.its_folder}/`;
  return <Dialog wide title="First copy by hand" close={close} submit={() => d.go(async () => { set(await call<T.BackupView>("POST", `/backup/jobs/${j.id}/first`, { serial })); close(); })}><div class="stack"><Wrong error={d.error} />
    <p>The first copy can go on a USB drive that you take to the other server. Then only changes are sent.</p>
    <ol><li><p>Connect a drive with enough room here, and start the copy. What is on the drive stays.</p>{fine.length ? <Field label="Drive"><Select value={serial} set={pick} of={fine.map(x => [x.serial, `${x.label || x.model}, ${bytes(x.bytes)}`] as [string, string])} /></Field> : <p class="warn small">No suitable drive is connected.</p>}</li>
      <li><p>Take the drive to the other server, and copy its folder there as root. Write the drive's own folder in place of DRIVE:</p><pre class="mono small wrapline">{line}</pre></li><li>Run the job. It finds the copy, and goes on from it.</li></ol>
    {j.kept.seeded && <p class="small soft">A first copy was written {ago(j.kept.seeded)}.</p>}
    <footer><button type="button" onClick={close}>Close</button><button class="main" disabled={d.busy || !serial || !!j.now}>Start the copy</button></footer></div></Dialog>;
}

// ---- Backup sets

function Sets({ v, set, change }: Part) {
  const [gone, drop] = useState<T.BackupSet>(), d = useDo();
  return <><Wrong error={d.error} /><Card flat title="Backup sets" icon="cubes" right={change && <><button disabled={d.busy || v.measuring || !v.sets.length} onClick={() => d.go(async () => set(await call<T.BackupView>("POST", "/backup/measure", { paths: [] })))}>{v.measuring ? "Measures …" : "Measure"}</button><button class="main" onClick={() => go("/backup/set/new")}>New set</button></>}>
    {!v.sets.length ? <p class="in soft">A set says what is backed up: shares, folders, and the server's own settings. There are none yet.</p> : <div class="over"><table><thead><tr><th>Name</th><th>What is in it</th><th class="n">Size</th><th>Used by</th><th /></tr></thead><tbody>{v.sets.map(s => { const by = v.jobs.filter(j => j.set === s.id); return <tr key={s.id}>
      <td class="name"><Link to={"/backup/set/" + s.id}><strong>{s.name}</strong></Link></td><td class="small"><What items={s.items} most={6} /></td><td class="n">{sized(v, s) ? bytes(sizeOf(v, s)) : "–"}</td><td class="small">{by.map(j => j.name).join(", ") || <span class="soft">no job</span>}</td>
      <td class="act">{change && <Menu dots label={`More for ${s.name}`} items={[["Change …", () => go("/backup/set/" + s.id), "note"], ["Remove …", () => drop(s), "trash"]]} />}</td></tr>; })}</tbody></table></div>}</Card>
    {gone && <Sure title={`Remove the set “${gone.name}”?`} yes="Remove" danger close={() => drop(undefined)} go={async () => set(await call<T.BackupView>("DELETE", "/backup/sets/" + gone.id))}><p>The folders themselves stay, and so does everything that was copied.</p></Sure>}</>;
}

function SetPage(p: Part) {
  const s = p.v.sets.find(x => x.id === p.at[1]);
  if (p.at[1] !== "new" && !s) return <Note kind="warn">This set isn't there any more. <Link to="/backup/sets">See all sets</Link></Note>;
  return <SetEditor {...p} of={s} done={() => { p.again(); go("/backup/sets"); }} cancel={() => go("/backup/sets")} />;
}

/** What belongs to a set: shares, the server's own things, and other folders. */
export function SetEditor({ v, set, of, done, cancel }: Part & { of?: T.BackupSet; done: (id: string) => void; cancel: () => void }) {
  const [x, put] = useState<T.BackupSet>(of ?? { id: "", name: "", items: [], leave: [] }), shares = useGet<T.Shares>("/shares"), [other, type] = useState(""), [adding, add] = useState(false), d = useDo();
  const turn = (i: string, on: boolean) => { put({ ...x, items: on ? [...x.items, i] : x.items.filter(y => y !== i) }); if (on && !v.sizes[i] && !i.startsWith("arknas:")) call<T.BackupView>("POST", "/backup/measure", { paths: [i] }).then(set, () => {}); };
  const names = (shares.data?.shares ?? []).map(s => "/mnt/user/" + s.name), own = ["arknas:settings", "arknas:containers"], rest = x.items.filter(i => !names.includes(i) && !own.includes(i));
  const Line = ({ i, title, help }: { i: string; title: string; help?: string }) => <div class="pickline"><Check on={x.items.includes(i)} set={on => turn(i, on)} help={help}>{title}</Check><span class="soft num small">{v.sizes[i] ? bytes(v.sizes[i]!.bytes) : x.items.includes(i) && !i.startsWith("arknas:") ? "…" : ""}</span></div>;
  return <form onSubmit={e => { e.preventDefault(); d.go(async () => done((await call<T.BackupMade>("PUT", "/backup/sets", { ...x, leave: x.leave?.map(l => l.trim()).filter(Boolean) })).id)); }}>
    <Card title={of ? of.name : "New backup set"} icon="cubes" right={x.items.length > 0 && <Tag>{bytes(sizeOf(v, x))}{sized(v, x) ? "" : " …"}</Tag>}><div class="stack"><Wrong error={d.error ?? shares.error} />
      <Field label="Name"><Text value={x.name} set={name => put({ ...x, name })} placeholder="Such as Essentials" required maxLength={80} autofocus={!of} /></Field>
      <div class="field" role="group" aria-label="Shares"><span>Shares</span><div class="picklist">{names.map(i => <Line key={i} i={i} title={i.slice(10)} />)}{shares.data && !names.length && <p class="soft">There are no shares yet.</p>}</div></div>
      <div class="field" role="group" aria-label="Of the server itself"><span>Of the server itself</span><div class="picklist"><Line i="arknas:settings" title="The server's settings" help="Everything that is needed to set it up again on a new stick." /><Line i="arknas:containers" title="Containers" help="Each container is stopped briefly while its folders are read. Set up under Docker." /></div></div>
      <div class="field"><span>Other folders</span><div>{rest.map(i => <Line key={i} i={i} title={i} />)}{adding ? <div class="stack"><Folder bare label="Another folder" value={other} set={type} of="backup" placeholder="/mnt/…" /><div class="row"><button type="button" disabled={!other.startsWith("/mnt/") || x.items.includes(other)} onClick={() => { turn(other.replace(/\/+$/, ""), true); type(""); add(false); }}>Add it</button><button type="button" class="quiet" onClick={() => add(false)}>Cancel</button></div></div> : <button type="button" onClick={() => add(true)}>Add a folder</button>}</div></div>
      <Field label="Leave out" help={<>One in each line. A name such as <span class="mono">*.tmp</span> counts everywhere, a path such as <span class="mono">/Downloads/unfinished</span> from the top of each folder, and with a slash at the end it's only for folders. What is always left out is in the settings.</>}><textarea class="mono" rows={3} value={(x.leave ?? []).join("\n")} onInput={e => put({ ...x, leave: e.currentTarget.value.split("\n") })} spellcheck={false} /></Field>
    </div></Card>
    <div class="save"><button class="main" disabled={d.busy || !x.name.trim() || !x.items.length}>{of ? "Save" : "Make this set"}</button><button type="button" onClick={cancel}>Cancel</button></div></form>;
}

// ---- Destinations

function Places({ v, set, change }: Part) {
  const [gone, drop] = useState<T.BackupPlaceSeen>();
  return <><Card flat title="Destinations" icon="arrive" right={change && <button class="main" onClick={() => go("/backup/place/new")}>New destination</button>}>
    {!v.places.length ? <p class="in soft">A destination is where backups go, such as a USB drive, another server or a cloud. There are none yet.</p> : <div class="over"><table><thead><tr><th>Name</th><th>Where</th><th>Room</th><th>Used by</th><th /></tr></thead><tbody>{v.places.map(p => { const by = v.jobs.filter(j => j.place === p.id), k = kinds[p.kind]; return <tr key={p.id}>
      <td class="name"><span class={"dot " + (p.here ? "good" : "")} /><Icon name={k?.[0] ?? "folder"} size={18} /> <Link to={"/backup/place/" + p.id}><strong>{p.name}</strong></Link></td>
      <td class="small"><div>{placeSays(p)}</div><div class="soft">{!p.here ? `${capital(p.why ?? "")}${p.seen ? `, last seen ${ago(p.seen)}` : ""}` : ""}</div><div class="row">{p.encrypt && <Tag kind={p.key_saved ? "good" : "warn"}>{p.key_saved ? "encrypted" : "save its key first"}</Tag>}{p.internet && <Tag>through the internet</Tag>}</div></td>
      <td class="small">{p.free_bytes ? <>{bytes(p.free_bytes)} free{p.size_bytes ? <div class="soft">of {bytes(p.size_bytes)}</div> : null}</> : p.size_bytes ? bytes(p.size_bytes) : <span class="soft">–</span>}</td><td class="small">{by.map(j => j.name).join(", ") || <span class="soft">no job</span>}</td>
      <td class="act">{change && <Menu dots label={`More for ${p.name}`} items={[["Change …", () => go("/backup/place/" + p.id), "note"], ["Remove …", () => drop(p), "trash"]]} />}</td></tr>; })}</tbody></table></div>}</Card>
    {v.places.filter(p => p.kind === "drives").map(p => <Card key={p.id} title={p.name} icon="disks"><Spread p={p} v={v} /></Card>)}
    <Budget v={v} set={set} change={change} />
    {gone && <Sure title={`Remove the destination “${gone.name}”?`} yes="Remove" danger close={() => drop(undefined)} go={async () => set(await call<T.BackupView>("DELETE", "/backup/places/" + gone.id))}><p>What was copied there stays. If it's encrypted, keep its key: without it, nobody can read the copies.</p></Sure>}</>;
}

function PlacePage(p: Part) {
  const x = p.v.places.find(y => y.id === p.at[1]);
  if (p.at[1] !== "new" && !x) return <Note kind="warn">This destination isn't there any more. <Link to="/backup/places">See all destinations</Link></Note>;
  return <PlaceEditor {...p} of={x} kind={p.at[2]} serial={p.at[3]} done={() => { p.again(); go("/backup/places"); }} cancel={() => go("/backup/places")} />;
}

// ---- History

function History({ v }: Part) {
  const [job, pick] = useState(""), [open, show] = useState(""), list = v.runs.filter(r => !job || r.job === job);
  const names = new Map(v.runs.map(r => [r.job, r.name] as const));
  return <Card flat title="History" icon="history" right={names.size > 1 && <Select class="auto" aria-label="Job" value={job} set={pick} of={[["", "All jobs"], ...[...names].map(([k, n]): [string, string] => [k, n])]} />}>
    {!list.length ? <p class="in soft">Nothing has run yet.</p> : <div class="over"><table class="runs"><thead><tr><th>When</th><th>Job</th><th>How it went</th><th class="n">Files</th><th class="n">Copied</th><th class="n">Took</th></tr></thead><tbody>{list.map(r => {
      const [tone, says] = states[r.state] ?? ["", r.state], more = !!r.notes?.length || !!r.error, sent = r.sent_bytes ?? 0;
      return <tr key={r.id}><td class="nowrap">{when(r.began)}<div class="small soft">{r.back ? "brought back" : why[r.why] ?? r.why}</div></td><td>{r.name}</td>
        <td><Tag kind={r.notes?.length && tone === "good" ? "warn" : tone}>{r.notes?.length && tone === "good" ? "Done, with notes" : says}</Tag>{more && <> <button class="link small" aria-expanded={open === r.id} onClick={() => show(open === r.id ? "" : r.id)}>{open === r.id ? "Less" : "Details"}</button></>}
          {open === r.id && <div class="small details">{r.error && <p>{sentence(capital(r.error))}</p>}{!!r.notes?.length && <ul>{r.notes.map(n => <li key={n}>{sentence(capital(n))}</li>)}</ul>}</div>}</td>
        <td class="n">{r.files ? number(r.files) : "–"}{r.copied_files > 0 && <div class="small soft">{number(r.copied_files)} new</div>}</td><td class="n">{r.copied_bytes ? bytes(r.copied_bytes) : "–"}{sent > 0 && <div class="small soft">{bytes(sent)} sent</div>}</td><td class="n">{r.ended ? span((+new Date(r.ended) - +new Date(r.began)) / 1000) : "…"}</td></tr>;
    })}</tbody></table></div>}</Card>;
}

// ---- Settings

const clock = (m: number) => `${String(Math.floor(m / 60) % 24).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`, minutes = (s: string) => +s.slice(0, 2) * 60 + +s.slice(3);
function Times({ of, set }: { of: T.BackupHours[]; set: (h: T.BackupHours[]) => void }) {
  return <div class="stack">{of.map((h, i) => <div class="row nowrap hours" key={i}><input type="time" class="short" aria-label="From" required value={clock(h.from)} onInput={e => e.currentTarget.value && set(of.map((y, k) => k === i ? { ...y, from: minutes(e.currentTarget.value) } : y))} /> to <input type="time" class="short" aria-label="To" required value={clock(h.to)} onInput={e => e.currentTarget.value && set(of.map((y, k) => k === i ? { ...y, to: minutes(e.currentTarget.value) } : y))} /><button type="button" class="quiet" aria-label="Remove these hours" title="Remove these hours" onClick={() => set(of.filter((_, k) => k !== i))}><Icon name="cross" size={16} /></button></div>)}
    <button type="button" onClick={() => set([...of, { from: 60, to: 420 }])}>Add hours</button></div>;
}

function Rules({ v, set, change }: Part) {
  const was = v.rules, [mine, edit] = useState<T.BackupRules>(), x = mine ?? was, i = x.internet, [saved, mark] = useState(false), d = useDo();
  const put = (y: Partial<T.BackupRules>) => { edit({ ...x, ...y }); mark(false); }, net = (y: Partial<T.BackupInternet>) => put({ internet: { ...i, ...y } });
  const same = (a: unknown, b: unknown) => JSON.stringify(a ?? []) === JSON.stringify(b ?? []);
  const changes = ([[!same(x.internet, was.internet), "Internet data budget"], [x.tell !== was.tell, "Messages"], [x.freeze !== was.freeze, "Copy from a snapshot where there is ZFS"], [x.wait_parity !== was.wait_parity, "Wait while the array is checked"], [x.close_drives !== was.close_drives, "USB drives"], [x.stale_days !== was.stale_days, "Remind after"], [x.brake_percent !== was.brake_percent, "Safety brake"], [x.reread !== was.reread, "Read a part of the copies again after each run"], [!same(x.leave, was.leave), "Always leave out"]] as [boolean, string][]).filter(c => c[0]).map(c => c[1]);
  const gb = (n: number) => Math.round(n / 1e8) / 10;
  return <form onSubmit={e => e.preventDefault()}><fieldset disabled={!change}><div class="pair">
    <Card title="Internet data budget" icon="globe"><div class="stack"><p class="small soft">For destinations that are reached through the internet.</p>
      <Check on={i.on} set={on => net({ on })}>Limit what backups use</Check>
      {i.on && <><Field label="Each month" help="With 0, nothing is limited by amount."><span class="row"><input type="number" class="short" min={0} step="any" value={gb(i.budget_bytes)} onInput={e => net({ budget_bytes: Math.round(+e.currentTarget.value * 1e9) })} /> GB</span></Field>
        <Field label="Begins anew"><span class="row">on day <input type="number" class="short" min={1} max={28} value={i.day} onInput={e => net({ day: Math.max(1, Math.min(28, +e.currentTarget.value || 1)) })} /> of the month</span></Field>
        <Field label="Highest speed" help="With 0, it's as fast as it can be."><span class="row"><input type="number" class="short" min={0} step="any" value={gb(i.speed_bytes * 1000)} onInput={e => net({ speed_bytes: Math.round(+e.currentTarget.value * 1e6) })} /> MB/s</span></Field>
        <div class="field"><span>Only at these hours</span><Times of={i.hours ?? []} set={hours => net({ hours })} /></div>
        <div class="field"><span>Hours that don't count</span><Times of={i.free ?? []} set={free => net({ free })} /></div></>}
      <div class="field"><span>Used so far</span><div class="row"><span>{bytes(v.meter.sent_bytes)}</span>{change && <Fix v={v} set={set} />}</div></div>
    </div></Card>
    <Card title="Behaviour" icon="gear"><div class="stack">
      <Check on={x.freeze} set={freeze => put({ freeze })} help="All files in a copy are from the same moment. The snapshot is removed afterwards.">Copy from a snapshot where there is ZFS</Check>
      <Check on={x.wait_parity} set={wait_parity => put({ wait_parity })}>Wait while the array is checked</Check>
      <Check on={x.close_drives} set={close_drives => put({ close_drives })} help="Then they can be unplugged at any time.">Close USB drives after a backup</Check>
      <Check on={x.reread} set={reread => put({ reread })} help="It finds drives that lose data before you need the copy. Each part gets its turn.">Read a part of the copies again after each run</Check>
      <Field label="Remind after" help="If a job had no success for so long. With 0 never."><span class="row"><input type="number" class="short" min={0} max={1000} value={x.stale_days} onInput={e => put({ stale_days: +e.currentTarget.value })} /> days</span></Field>
      <Field label="Safety brake" help="If unusually many files are gone or changed, old versions are kept until you confirm. Protects against ransomware and empty disks."><span class="row"><input type="number" class="short" min={5} max={100} value={x.brake_percent} onInput={e => put({ brake_percent: +e.currentTarget.value })} /> percent</span></Field>
      <Field label="Messages"><Select value={x.tell} set={tell => put({ tell })} of={[["all", "After every run"], ["problems", "Only about problems"], ["none", "None"]]} /></Field>
      <Field label="Always leave out" help="Names or patterns, one in each line. Each set can have more."><textarea class="mono" rows={6} spellcheck={false} value={x.leave.join("\n")} onInput={e => put({ leave: e.currentTarget.value.split("\n") })} /></Field>
    </div></Card></div></fieldset>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => edit(undefined)} save={() => d.go(async () => { set(await call<T.BackupView>("PUT", "/backup/rules", { ...x, leave: x.leave.map(l => l.trim()).filter(Boolean) })); edit(undefined); mark(true); })} />}</form>;
}
function Fix({ v, set }: { v: T.BackupView; set: Say }) {
  const [on, ask] = useState(false);
  return <><button type="button" class="link" onClick={() => ask(true)}>Correct it</button>{on && <Correct v={v} set={set} close={() => ask(false)} />}</>;
}
