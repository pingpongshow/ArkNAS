// The tables of the array and the pools: each is one line, and its drives are below it.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { bytes, capital, degrees, sentence, useGet, when } from "./api";
import { fullness, tone } from "./dashboard";
import { Icon } from "./icons";
import { choice, named } from "./look";
import { stateOf } from "./main";
import type * as T from "./types";
import { Card, Choosable, Link, Menu, Meter, Note, Tag } from "./ui";
import { word } from "./words";

export type Wish = { ask: T.Ask; title: string; yes?: string };
export type Do = (w: Wish) => void;
export type Turn = (drives: string[], asleep: boolean) => void;
export type Open = (f: { kind: string; slot?: T.Slot; pool?: T.Pool }) => void;

const condition: Record<string, string> = { ok: "good", "being rebuilt": "warn", missing: "bad", "out of use": "bad", wrong: "bad", new: "" };
/** The whole drive, if a part of one is named. */
const whole = (d = "") => d.replace(/^\/dev\//, "").replace(/^((?:nvme\d+n|mmcblk)\d+)p\d+$/, "$1").replace(/^([a-z]+)\d+$/, "$1");

type Flow = { read: number; written: number };
export type Traffic = (device?: string) => { now?: Flow; all?: Flow };

/** What goes to and from each drive. The speed comes from two looks. */
export function useTraffic(): Traffic {
  const g = useGet<T.Traffic[]>("/drives/traffic", 2), last = useRef<[number, T.Traffic[]]>(undefined), [two, set] = useState<{ time: number; was: T.Traffic[]; now: T.Traffic[] }>();
  useEffect(() => { if (g.data) { const t = performance.now(); if (last.current) set({ time: (t - last.current[0]) / 1000, was: last.current[1], now: g.data }); last.current = [t, g.data]; } }, [g.data]);
  return device => {
    const n = whole(device), x = g.data?.find(t => t.device === n), a = two?.was.find(t => t.device === n), b = two?.now.find(t => t.device === n);
    return { all: x && { read: x.read_bytes, written: x.written_bytes }, now: a && b && two!.time > 0 && b.read_bytes >= a.read_bytes && b.written_bytes >= a.written_bytes ? { read: (b.read_bytes - a.read_bytes) / two!.time, written: (b.written_bytes - a.written_bytes) / two!.time } : undefined };
  };
}

const keep = (k: string, v: string) => { try { localStorage.setItem(k, v); } catch { /* private window */ } };
const kept = (k: string) => { try { return localStorage.getItem(k) ?? ""; } catch { return ""; } };

/** A bar with its number inside. */
const Bar = ({ part, text, label, kind = "" }: { part: number; text: string; label: string; kind?: string }) =>
  <div class={"amount " + kind} role="meter" aria-label={label} aria-valuenow={Math.round(part)} aria-valuemin={0} aria-valuemax={100} aria-valuetext={text} title={text}><i style={{ width: Math.max(0, Math.min(100, part)) + "%" }} /><span>{text}</span></div>;

export const Space = ({ used, all, what }: { used?: number; all?: number; what: string }) => !all ? <><td /><td /></> : <>
  <td class="bars"><Bar part={fullness(used, all)} text={bytes(used)} label={`Space used on ${what}`} kind={tone(fullness(used, all))} /></td>
  <td class="bars"><Bar part={100 - fullness(used, all)} text={bytes(all - (used ?? 0))} label={`Free space on ${what}`} /></td></>;

/** How well a drive is, as a sign. More is in its window. */
const Health = ({ d, look }: { d?: T.Drive; look: (d: T.Drive) => void }) => {
  if (!d || d.silent) return null;
  const [icon, kind, text] = d.failing ? ["urgent", "bad", "It's failing"] : d.alerts.length ? ["alert", "warn", "Look at it"] : ["shield", "good", "It's healthy"];
  return <button type="button" class={"link sort " + kind} title={text} aria-label={text} onClick={() => look(d)}><Icon name={icon!} size={16} thick={2} /></button>;
};

type Line = { key: string; name: string; dot: string; title: string; id: string; device?: string; bytes: number; d?: T.Drive; errors: number; fs?: string; used?: number; room?: number; more?: ComponentChildren; menu: Choosable[] };

const Fold = ({ off, turn, what }: { off: boolean; turn: () => void; what: string }) => <button type="button" class="link fold" aria-expanded={!off} aria-label={off ? `Show the drives of ${what}` : `Hide the drives of ${what}`} title={off ? "Show the drives" : "Hide the drives"} onClick={turn}><Icon name={off ? "right" : "down"} size={16} thick={2.4} /></button>;

/** One array or pool: itself, its drives, and what they are together. */
function Group({ name, to, what, dot, about, notes, fs, size, used, menu, lines, sum, flow, total, look }: {
  name: string; to?: string; what: string; dot: string; about: ComponentChildren; notes?: ComponentChildren; fs?: string; size?: number; used?: number; menu: Choosable[]; lines: Line[]; sum: string; flow: Traffic; total: boolean; look: (d: T.Drive) => void;
}) {
  const key = "folded " + name, [off, fold] = useState(() => kept(key) === "1"), turn = () => { fold(!off); keep(key, off ? "" : "1"); };
  const rate = (x: { now?: Flow; all?: Flow }) => total ? x.all : x.now, show = (n?: number) => n === undefined ? "–" : total ? bytes(n) : `${bytes(n)}/s`;
  const warm = lines.flatMap(l => l.d?.celsius !== undefined && l.d.power !== "asleep" ? [l.d.celsius] : []), flows = lines.map(l => rate(flow(l.device))), add = (k: keyof Flow) => flows.some(Boolean) ? flows.reduce((n, f) => n + (f?.[k] ?? 0), 0) : undefined, wrong = lines.reduce((n, l) => n + l.errors, 0);
  const together = <><td class="n">{warm.length ? degrees(warm.reduce((a, b) => a + b, 0) / warm.length) : "–"}</td><td class="n">{show(add("read"))}</td><td class="n">{show(add("written"))}</td><td class={"n " + (wrong ? "bad" : "")}>{wrong}</td></>;
  return <tbody class="group">
    <tr class="whole"><td class="name"><Fold off={off} turn={turn} what={what} /><span class={"dot " + dot} />{to ? <Link to={to}><strong>{name}</strong></Link> : <strong>{name}</strong>}</td><td class="ident"><Icon name="disks" size={16} />{about}</td>
      {off ? together : <><td /><td /><td /><td /></>}<td class="fs">{fs}</td><td class="n">{!!size && bytes(size)}</td><Space used={used} all={size} what={what} /><td class="act"><Menu dots label={`Actions for ${what}`} items={menu} /></td></tr>
    {notes && <tr class="notes"><td colSpan={11}>{notes}</td></tr>}
    {!off && lines.map(l => <tr key={l.key}><td class="name in"><span class={"dot " + l.dot} title={l.title} />{l.d ? <button type="button" class="link" onClick={() => look(l.d!)}>{l.name}</button> : l.name}</td>
      <td class="ident"><Icon name="disk" size={16} /><span class="mono">{l.id || "none"}{choice().wwn && l.d?.wwn && ` ${l.d.wwn}`}</span>{l.id && <span class="nowrap"> - {bytes(l.bytes)}{l.device && ` (${whole(l.device)})`}</span>} <Health d={l.d} look={look} />{l.more}</td>
      <td class={"n " + ((l.d?.celsius ?? 0) >= 60 ? "bad" : (l.d?.celsius ?? 0) >= 50 ? "warn" : "")}>{l.d?.power === "asleep" ? <span class="soft">asleep</span> : degrees(l.d?.celsius) || "–"}</td>
      <td class="n">{show(rate(flow(l.device))?.read)}</td><td class="n">{show(rate(flow(l.device))?.written)}</td><td class={"n " + (l.errors ? "bad" : "")}>{l.errors}</td><td class="fs">{l.fs}</td><td class="n">{!!l.room && bytes(l.room)}</td><Space used={l.used} all={l.room} what={l.name} /><td class="act"><Menu dots label={`Actions for ${l.name}`} items={l.menu} /></td></tr>)}
    {!off && lines.length > 1 && !choice().no_totals && <tr class="sum"><td /><td class="ident"><Icon name="server" size={16} />{sum}</td>{together}<td /><td /><td /><td /><td /></tr>}
  </tbody>;
}

const Table = ({ children, total }: { children: ComponentChildren; total: boolean }) => <div class="over"><table class="devices"><thead><tr><th>Device</th><th>Identification</th><th class="n">Temp</th><th class="n" title={total ? "Since the server started" : "Right now"}>Reads</th><th class="n" title={total ? "Since the server started" : "Right now"}>Writes</th><th class="n">Errors</th><th>FS</th><th class="n">Size</th><th class="n">Used</th><th class="n">Free</th><th /></tr></thead>{children}</table></div>;

/** Whether totals are shown instead of the speed. Both tables follow one choice. */
export function useTotal(): [boolean, preact.JSX.Element] {
  const [total, set] = useState(() => kept("traffic") === "total"), text = total ? "Show the speed right now" : "Show totals since the server started";
  return [total, <button type="button" class="quiet" title={text} aria-label={text} aria-pressed={total} onClick={() => { set(!total); keep("traffic", total ? "" : "total"); }}><Icon name={total ? "sum" : "speed"} /></button>];
}

export const guarded = (n: number) => n > 1 ? "two drives may fail" : n ? "one drive may fail" : "no protection";

export function ArrayTable({ array, pools, d, can, plan, look, show, change, turn, flow, total, right, alone }: { alone?: boolean; array: T.Array; pools?: T.Pool[]; d: (id?: string) => T.Drive | undefined; can: (c: string) => boolean; plan: Do; look: (d: T.Drive) => void; show: Open; change: boolean; turn: Turn; flow: Traffic; total: boolean; right: [ComponentChildren, Choosable[]] }) {
  const data = array.slots.filter(s => !s.parity), all = data.reduce((n, s) => n + (s.room_bytes ?? 0), 0), used = data.reduce((n, s) => n + (s.used_bytes ?? 0), 0);
  const lines = [...array.slots.filter(s => s.parity), ...data].map((s): Line => {
    const x = d(s.disk), ask = (command: string, title: string, yes?: string): Choosable => can(command) && [title, () => plan({ title: `${title.replace(" …", "")}: ${s.name}`, yes, ask: { command, slot: s.name } })];
    return {
      key: s.name, name: named(s.name), dot: condition[s.condition] ?? "", title: s.condition, id: s.disk, device: s.device, bytes: s.bytes, d: x, errors: s.errors, fs: s.filesystem, used: s.used_bytes, room: s.parity ? undefined : s.room_bytes,
      more: <>{s.condition !== "ok" && <Tag kind={condition[s.condition]}>{s.condition}</Tag>} {s.locked ? <Tag kind="warn">locked</Tag> : s.encrypted && <Tag>encrypted</Tag>} {s.from_parity && <Tag kind="warn">from parity</Tag>}{s.found && <span class="small bad"> Found instead: {s.found}</span>}{!s.parity && !s.mounted && s.detail && <span class="small soft"> {s.detail}</span>}</>,
      menu: !change ? [] : [
        x && ["All about the drive", () => look(x)],
        x?.kind === "hdd" && x.power === "awake" && ["Let it sleep now", () => turn([x.id], true)], x?.power === "asleep" && ["Wake it", () => turn([x.id], false)], "-",
        can("disk replace") && ["Replace it with another drive …", () => show({ kind: "replace", slot: s })],
        !s.parity && can("parity swap") && ["Replace it with a larger one than parity …", () => show({ kind: "swap", slot: s })],
        ask("disk unassign", "Take it out of use …"),
        s.condition === "being rebuilt" && ask("disk rebuild", "Begin the rebuild again …"),
        !s.parity && ask("disk check", "Check its filesystem"), !s.parity && ask("disk repair", "Repair its filesystem …"),
        !s.parity && !s.mounted && can("disk repair") && ["Repair it, and give up its last changes …", () => plan({ title: `Repair ${s.name}, and give up its last changes`, ask: { command: "disk repair", slot: s.name, discard: true } })],
        !s.parity && !s.filesystem && can("disk format") && ["Prepare it for files …", () => show({ kind: "format", slot: s })],
        !s.parity && !s.encrypted && !!s.mounted && can("disk encrypt") && ["Encrypt it with everything on it …", () => show({ kind: "disk encrypt", slot: s })], !s.parity && !!s.encrypted && !!s.mounted && ask("disk decrypt", "Take its encryption away …"),
        !s.parity && can("disk remove") && ["Empty it and take it out …", () => plan({ title: `Empty ${s.name} and take it out`, ask: { command: "disk remove", slot: s.name, erase: s.disk } })],
        !!s.encrypted && ["Save a backup of its header", () => { location.href = "/api/v1/array/header/" + encodeURIComponent(s.name); }],
        can("disk test") && ["Test the drive …", () => plan({ title: `Test the drive of ${s.name}`, yes: "Start the test", ask: { command: "disk test", slot: s.name } })],
      ],
    };
  });
  const [kind, text] = stateOf(array, pools);
  return <Card flat title={alone ? "Disks" : "Array"} right={<>{array.work && <span class="row small"><span>{capital(array.work.what)}</span><Meter part={array.work.percent} label={array.work.what} /><span class="num">{array.work.percent}%</span>{!!array.work.errors && <Tag kind="bad">{array.work.errors} errors</Tag>}</span>}{right[0]}</>}>
    <Table total={total}><Group name="Array" to={alone ? undefined : "/main/array"} what="the array" dot={kind} about={<>{text} <span class="soft">({guarded(array.slots.length - data.length)})</span></>} size={all} used={used} menu={right[1]} lines={lines} sum={`Array of ${lines.length} devices`} flow={flow} total={total} look={look} /></Table></Card>;
}

export const poolState: Record<string, [string, string]> = { open: ["good", word("open")], closed: ["", word("closed")], locked: ["warn", word("locked")], unusable: ["bad", "can't be opened"] };
export const kinds: Record<string, string> = { single: "no protection", raid0: "no protection", raid1: word("two copies"), raid1c3: "three copies", raid1c4: "four copies", raid10: "two copies, striped", mirror: "mirror", raidz1: "one drive may fail", raidz2: "two drives may fail", raidz3: "three drives may fail" };

export function PoolTable({ pools, d, plan, look, show, change, turn, flow, total, right, make, alone }: { alone?: boolean; pools: T.Pool[]; d: (id?: string) => T.Drive | undefined; plan: Do; look: (d: T.Drive) => void; show: Open; change: boolean; turn: Turn; flow: Traffic; total: boolean; right: ComponentChildren; make: () => void }) {
  if (!pools.length) return !change ? null : <Card title="Pools"><p>A pool is for fast drives, such as SSDs, or for drives that should work together.</p><button type="button" onClick={make}>Make a pool</button></Card>;
  return <Card flat title={alone ? "Drives" : "Pools"} right={<>{change && !alone && <button type="button" class="quiet" onClick={make}>Make a pool</button>}{right}</>}><Table total={total}>{pools.map(p => {
    const [kind, text] = poolState[p.state] ?? ["", p.state], open = p.state === "open", many = p.filesystem !== "xfs", done = p.scrub?.ended ? p.scrub : undefined;
    const ask = (command: string, title: string, yes?: string): Choosable => [title, () => plan({ title: `${title.replace(" …", "")}: ${p.name}`, yes, ask: { command, pool: p.name } })];
    const bad = [p.trouble, p.why, ...p.problems].filter(Boolean) as string[];
    const checked = done && <span class="soft">Files last checked {when(done.ended)}: {done.lost ? <span class="bad">{done.lost} damaged</span> : done.fixed_bytes ? `${bytes(done.fixed_bytes)} repaired` : "all right"}</span>;
    return <Group key={p.name + p.uuid} name={p.name} to={alone || !p.name ? undefined : "/main/pool:" + encodeURIComponent(p.name)} what={p.name} dot={p.degraded || p.health === "failed" ? "bad" : kind} fs={p.filesystem} size={p.bytes} used={p.used_bytes} flow={flow} total={total} look={look} sum={`Pool of ${p.drives.length} devices`}
      about={<>{text} <span class="soft">({p.profile && many ? kinds[p.profile] ?? p.profile : "no protection"}{p.encrypted ? ", encrypted" : ""})</span> {p.health && !/^online$/i.test(p.health) && <Tag kind="bad">{p.health.toLowerCase()}</Tag>}
        {p.work || p.scrub_percent !== undefined ? <span class="row small progress">{p.work ?? "Checking files"}<Meter part={p.work_percent ?? p.scrub_percent ?? 0} label="Progress" /><span class="num">{p.work_percent ?? p.scrub_percent}%</span></span> : checked}
        {change && !open && p.known && <button type="button" onClick={() => plan({ title: `Open the pool ${p.name}`, yes: "Open", ask: { command: "pool open", pool: p.name, degraded: p.missing.length > 0 || undefined } })}>Open</button>}
        {change && !open && !p.known && !!p.name && <button type="button" onClick={() => plan({ title: `Use the pool ${p.name}`, yes: "Use it", ask: { command: "pool import", pool: p.name, degraded: p.missing.length > 0 || undefined } })}>Use this pool …</button>}</>}
      notes={(bad.length > 0 || p.missing.length > 0) && <>{p.missing.length > 0 && <Note kind="bad">Missing: <span class="mono">{p.missing.join(", ")}</span></Note>}{bad.map(x => <Note key={x} kind="warn">{sentence(x)}</Note>)}{p.do && <p class="small">{sentence(p.do)}</p>}</>}
      menu={!change ? [] : [
        open && many && (p.scrub_percent === undefined ? ask("pool scrub", "Check every file") : ask("pool scrub --stop", "End the check")),
        open && ask("pool trim", "Tell its SSDs which space is free"),
        open && many && ["Add drives …", () => show({ kind: "pool add", pool: p })], open && many && ["Replace a drive …", () => show({ kind: "pool replace", pool: p })],
        open && p.filesystem === "btrfs" && p.drives.length > 1 && ["Remove a drive …", () => show({ kind: "pool remove", pool: p })],
        open && p.filesystem === "btrfs" && ["Change its protection …", () => show({ kind: "pool convert", pool: p })],
        open && (p.encrypted ? ask("pool decrypt", "Take its encryption away …") : ["Encrypt it with everything on it …", () => show({ kind: "pool encrypt", pool: p })]),
        open && !!p.encrypted && ["Change its passphrase …", () => show({ kind: "pool key", pool: p })],
        open && ask("pool close", "Close it …", "Close"), !open && p.known && ask("pool forget", "Forget it …", "Forget"),
      ]}
      lines={p.drives.map((x, i): Line => { const s = d(x.id), gone = p.missing.includes(x.id); return {
        key: x.id + i, name: `Device ${i + 1}`, dot: gone || s?.failing ? "bad" : x.errors ? "warn" : open ? "good" : "", title: gone ? "missing" : text, id: x.id, device: x.device, bytes: x.bytes, d: s, errors: x.errors ?? 0, more: x.role && <Tag>{x.role}</Tag>,
        menu: !change || !s ? [] : [["All about the drive", () => look(s)], s.kind === "hdd" && s.power === "awake" && ["Let it sleep now", () => turn([s.id], true)], s.power === "asleep" && ["Wake it", () => turn([s.id], false)], ["Test its health …", () => plan({ title: "Test the drive", ask: { command: "disk test", disk: s.id } })]],
      }; })} />;
  })}</Table></Card>;
}
