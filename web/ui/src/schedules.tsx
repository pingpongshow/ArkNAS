// Everything that the server does by a plan, in one place.
import type { Page } from "./main";
import type { ComponentChildren } from "preact";
import { Fragment } from "preact";
import { useState } from "preact/hooks";
import { bytes, call, capital, hour, number, sentence, span, useGet, when, ago, spell } from "./api";
import { type Care, MoverPart, ParityPart, ScrubPart, TestPart, TrimPart, useCare } from "./care";
import { Plan as Told } from "./fields";
import { Icon } from "./icons";
import { Plan } from "./plan";
import type * as T from "./types";
import { Card, Link, Meter, Note, SaveBar, Tag, useDo, Wrong } from "./ui";

interface Kind { name: string; icon: string; says: string; to?: (p: T.Planned) => string; part?: (p: Care) => ComponentChildren; heavy?: boolean }
const kinds: Record<string, Kind> = {
  mover: { name: "Mover", icon: "move", says: "moves files to their second place", part: p => <><MoverPart {...p} /><Moved /></>, heavy: true },
  parity: { name: "Parity check", icon: "shield", says: "compares every disk of the array with parity", part: p => <ParityPart {...p} />, heavy: true },
  scrub: { name: "Checksums", icon: "check", says: "compares every file of a pool with its checksum", part: p => <ScrubPart {...p} />, heavy: true },
  trim: { name: "TRIM", icon: "wand", says: "tells SSDs which space is free", part: p => <TrimPart {...p} /> },
  "test-short": { name: "Short health tests", icon: "heart", says: "each drive tests itself for two minutes", part: p => <TestPart {...p} /> },
  "test-long": { name: "Long health tests", icon: "heart", says: "each drive reads all of itself", part: p => <TestPart {...p} /> },
  snapshots: { name: "Snapshots", icon: "camera", says: "keeps earlier states of a dataset", to: () => "/tools/zfs" },
  backup: { name: "Backup", icon: "archive", says: "", to: p => `/backup/job/${p.of}`, heavy: true },
  containers: { name: "Backup of the containers", icon: "archive", says: "saves the settings of all containers", to: () => "/settings/docker", heavy: true },
  updates: { name: "Updates of containers", icon: "box", says: "looks for newer versions", to: () => "/settings/docker" },
  system: { name: "Updates of ArkNAS", icon: "arrive", says: "looks whether there is a newer version", to: () => "/tools/update" },
  script: { name: "Script", icon: "script", says: "", to: () => "/tools/scripts" },
};
const key = (p: T.Planned) => p.kind + " " + (p.of ?? ""), title = (p: T.Planned) => p.kind === "backup" || p.kind === "script" || p.kind === "snapshots" ? p.name ?? p.of! : kinds[p.kind]?.name ?? p.kind;
const about = (p: T.Planned) => p.kind === "backup" ? "Backup" : p.kind === "script" ? "Script" : p.kind === "snapshots" ? "Snapshots of this dataset" : p.of ? <>Pool {p.of}: {kinds[p.kind]?.says}</> : capital(kinds[p.kind]?.says ?? "");
const took = (l?: T.LastRan) => l?.ended ? (+new Date(l.ended) - +new Date(l.at)) / 1000 : 0;

export function Schedules({ me, array, pools, again }: Page) {
  const g = useGet<T.Planned[]>("/schedules", 10), c = useCare(), d = useDo(), [open, show] = useState(""), [ask, plan] = useState<{ title: string; ask: T.Ask }>();
  if (!g.data) return <Wrong error={g.error} />;
  const all = g.data.filter(p => p.needed), not = g.data.filter(p => !p.needed), change = me.can.includes("storage:change");
  const start = (p: T.Planned): (() => void) | undefined => {
    const go = (path: string, body?: unknown) => () => d.go(async () => { await call("POST", path, body); g.again(); });
    if (p.running) return;
    if (p.kind === "backup") return me.can.includes("backup:change") ? go(`/backup/jobs/${p.of}/start`) : undefined;
    if (p.kind === "script") return me.role === "admin" ? go(`/scripts/${p.of}/start`) : undefined;
    if (p.kind === "containers") return me.role === "admin" ? go("/docker/backup") : undefined;
    if (!change) return;
    if (p.kind === "mover") return go("/mover/start", {});
    if (p.kind === "parity") return array?.state === "started" ? () => plan({ title: "Check parity", ask: { command: "parity check" } }) : undefined;
    if (p.kind === "scrub") return () => plan({ title: `Check the pool ${p.of}`, ask: { command: "pool scrub", pool: p.of } });
    if (p.kind === "trim") return () => plan({ title: `Tell the SSDs of ${p.of} which space is free`, ask: { command: "pool trim", pool: p.of } });
    return;
  };
  return <><Day all={all} />
    <Wrong error={d.error ?? (c.x ? undefined : c.error)} />
    <Card flat title="What runs by itself" icon="table"><div class="over"><table class="plans"><thead><tr><th>What</th><th>How often</th><th>Next time</th><th>The last time</th><th /></tr></thead><tbody>
      {all.map(p => { const k = kinds[p.kind], at = key(p), run = start(p), on = open === at, Part = k?.part; return <Fragment key={at}><tr class={on ? "open" : ""}>
        <td><span class="what"><Icon name={k?.icon ?? "clock"} size={20} /><span>{Part ? <button type="button" class="link" aria-expanded={on} onClick={() => show(on ? "" : at)}><strong>{title(p)}</strong></button> : <Link to={k?.to?.(p) ?? "/"}><strong>{title(p)}</strong></Link>}<div class="small soft">{about(p)}</div></span></span></td>
        <td>{!p.on ? <Tag>off</Tag> : <Every p={p} />}</td>
        <td>{p.running ? <div class="going"><span class="good">running now{!!p.percent && `, ${number(p.percent)}%`}</span>{!!p.percent && <Meter part={p.percent} label={title(p)} />}</div> : !p.on ? <span class="soft">–</span> : <Next p={p} />}{p.why && p.needed && <div class="small warn">{sentence(p.why)}</div>}</td>
        <td><Last l={p.last} /></td>
        <td class="act"><div class="row">{run && <button type="button" disabled={d.busy} onClick={run}>Run now</button>}{Part && <button type="button" class="quiet" aria-label={`Settings of ${title(p)}`} title="Settings" onClick={() => show(on ? "" : at)}><Icon name={on ? "up" : "down"} size={18} /></button>}</div></td></tr>
        {on && Part && c.x && <tr class="more"><td colSpan={5}><fieldset disabled={!change} class="card bare"><div class="in"><Part x={c.x} put={c.put} /></div></fieldset></td></tr>}</Fragment>; })}</tbody></table></div></Card>
    {not.length > 0 && <details class="unneeded"><summary>Not needed on this server: {not.map(p => kinds[p.kind]?.name ?? p.kind).join(", ")}</summary><ul>{not.map(p => <li key={key(p)}><strong>{kinds[p.kind]?.name ?? p.kind}</strong>: {p.why}</li>)}</ul></details>}
    {change && c.changed.length > 0 && <SaveBar changes={c.changed.map(k => ({ mover: "Mover", parity_check: "Parity check", pools: "Pools", disks: "Health tests" } as Record<string, string>)[k] ?? k)} busy={c.busy} error={c.error} saved={c.saved} save={async () => { if (await c.save()) g.again(); }} undo={c.undo} />}
    {ask && <Plan {...ask} close={() => plan(undefined)} done={() => { again(); g.again(); }} />}</>;
}

function Every({ p }: { p: T.Planned }) {
  if (p.plan) return <span>{capital("")}<Told of={p.plan} /></span>;
  if (p.days) return <>{p.days === 1 ? "every day" : p.days === 7 ? "every week" : `every ${p.days} days`}</>;
  const said: Record<string, string> = { hour: "every hour", day: "every day", week: "every week", month: "every month", quarter: "every three months", year: "every year", hourly: "every hour", daily: "every day", weekly: "every week", monthly: "every month" };
  return <>{said[p.every ?? ""] ?? p.every}</>;
}

const Next = ({ p }: { p: T.Planned }) => { if (!p.next) return <span class="soft">–</span>; const t = new Date(p.next), soon = +t - Date.now(); return <>{soon < 60000 ? p.about ? "when nothing is in its way" : "now" : <>{p.about && "about "}{nice(t)}</>}{soon >= 60000 && <div class="small soft">in {spell(soon / 1000)}</div>}</>; };
const nice = (t: Date) => { const now = new Date(), days = Math.round((+new Date(t.getFullYear(), t.getMonth(), t.getDate()) - +new Date(now.getFullYear(), now.getMonth(), now.getDate())) / 864e5); return days === 0 ? `today, ${hour(t)}` : days === 1 ? `tomorrow, ${hour(t)}` : when(t.toISOString()); };

function Last({ l }: { l?: T.LastRan }) {
  if (!l) return <span class="soft">not yet</span>;
  const s = { done: ["good", "went well"], findings: ["warn", "with findings"], failed: ["bad", "didn't work"], stopped: ["", "was stopped"] }[l.state] ?? ["", l.state], t = took(l);
  return <><span class={"dot " + s[0]} /><span class={s[0]}>{s[1]}</span><div class="small soft" title={when(l.at)}>{ago(l.ended ?? l.at)}{t >= 1 && `, it took ${span(t)}`}</div>{l.text && <div class={"small " + (l.state === "done" ? "soft" : "")}>{sentence(l.text)}</div>}</>;
}

/** The next 24 hours as a strip. What would be in each other's way is marked. */
function Day({ all }: { all: T.Planned[] }) {
  const now = Date.now(), end = now + 864e5, pos = (t: number) => (t - now) / 864e5 * 100;
  const list = all.filter(p => p.running || p.on && p.next && +new Date(p.next) < end).map(p => { const from = p.running ? now : Math.max(now, +new Date(p.next!)), long = p.running && p.percent && p.last ? took(p.last) * (1 - p.percent / 100) : took(p.last); return { p, from, to: Math.min(end, from + long * 1000), long }; }).sort((a, b) => a.from - b.from);
  const hits = list.filter(a => kinds[a.p.kind]?.heavy).flatMap((a, i, l) => l.slice(i + 1).filter(b => b.from < a.to + 6e5 && (a.to - a.from > 6e5 || b.from - a.from < 6e5)).map(b => [a, b] as const));
  const bad = new Set(hits.flat().map(x => key(x.p))), first = new Date(now); first.setMinutes(0, 0, 0);
  const marks = Array.from({ length: 24 }, (_, i) => new Date(+first + (i + 1) * 36e5)).filter(t => t.getHours() % 3 === 0);
  return <Card title="The next 24 hours" icon="clock">{!list.length ? <p class="soft">Nothing is planned until this time tomorrow.</p> : <div class="day" role="list">
    <div class="hours" aria-hidden="true"><span /><div>{marks.map(t => <small key={+t} style={{ left: pos(+t) + "%" }} class={t.getHours() % 6 ? "between" : ""}>{hour(t)}</small>)}</div></div>
    {list.map(({ p, from, to, long }) => <div key={key(p)} role="listitem" class={bad.has(key(p)) ? "hit" : ""}><span><Icon name={kinds[p.kind]?.icon ?? "clock"} size={15} /> {title(p)}{p.of && p.kind !== "backup" && p.kind !== "script" && p.kind !== "snapshots" && ` (${p.of})`}</span>
      <div class="track">{marks.map(t => <i key={+t} style={{ left: pos(+t) + "%" }} />)}<b class={pos(to) - pos(from) > 25 ? "wide" : pos(to) > 72 ? "late" : ""} style={{ left: pos(from) + "%", width: `max(.5rem, ${pos(to) - pos(from)}%)` }}><em>{p.running ? "now" : hour(new Date(from))}{long >= 60 && `, about ${span(long)}`}</em></b></div></div>)}</div>}
    {hits.map(([a, b]) => <Note key={key(a.p) + key(b.p)} kind="warn">{title(a.p)} and {title(b.p)} would run at the same time. Both work, but both get slower. Another time for one of them helps.</Note>)}</Card>;
}

/** What the mover did the last times. */
function Moved() {
  const g = useGet<T.MoverRun[]>("/mover/runs", 10), l = g.data ?? [];
  return <div class="stack"><h3>The last times</h3><Wrong error={g.error} />{g.data && !l.length && <p class="soft">It hasn't moved anything yet.</p>}
    {l.map(r => <details key={r.began}><summary>{when(r.began)}: {r.files === 1 ? "1 file" : `${number(r.files)} files`}, {bytes(r.bytes)}{r.stayed > 0 && <>, <span class="warn">{number(r.stayed)} stayed</span></>}{r.state === "failed" && <>, <span class="bad">it was cut short</span></>}</summary>
      {r.why && <p>{sentence(r.why)}</p>}{!!r.moved_files?.length && <ul class="files mono small">{r.moved_files.map(f => <li key={f}>{f}</li>)}</ul>}{(r.moved_files?.length ?? 0) < r.files && <p class="small soft">and {number(r.files - (r.moved_files?.length ?? 0))} more</p>}
      {r.stayed_files.length > 0 && <><p><strong>These stayed:</strong></p><ul class="files small">{r.stayed_files.map(f => <li key={f.path}><span class="mono">{f.path}</span>: {f.why}</li>)}</ul></>}</details>)}</div>;
}
