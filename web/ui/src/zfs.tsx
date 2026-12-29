// Datasets of ZFS pools and their snapshots.
import type { Page } from "./main";
import { Fragment } from "preact";
import { useEffect, useState } from "preact/hooks";
import { ago, bytes, call, number, Refused, sentence, useGet, when } from "./api";
import { Space } from "./drives";
import { useTrial } from "./trial";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Check, type Choosable, Dialog, Field, Link, Menu, Meter, Note, SaveBar, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const deep = (n: string) => n.split("/").length - 1, last = (n: string) => n.slice(n.lastIndexOf("/") + 1);
const kinds: Record<string, string> = { off: "none", lz4: "LZ4 — fast, the usual one", zstd: "Zstandard — smaller, needs more of the processor", "zstd-fast": "Zstandard, fast", gzip: "gzip — slow" };
const gb = 1e9, many = (n: number, one: string, more: string) => `${n} ${n === 1 ? one : more}`;
const says = (r: T.ZfsRule) => [r.hours && many(r.hours, "hour", "hours"), r.days && many(r.days, "day", "days"), r.weeks && many(r.weeks, "week", "weeks"), r.months && many(r.months, "month", "months"), r.years && many(r.years, "year", "years")].filter(Boolean).join(", ");

const steps: Record<string, string> = { "Calculating its size": word("Calculating its size"), "Copying and comparing": word("Copying and comparing"), "Waiting until nothing is written": word("Waiting until nothing is written"), "Putting the dataset in the folder's place": word("Putting the dataset in the folder's place"), "Removing the old files": word("Removing the old files") };
type Kind = "new" | "edit" | "rule" | "remove" | "take" | "name" | "folder" | "remind" | "unlock" | "lock" | "free";
type Box = { kind: Kind; of: T.ZfsDataset; folder?: string };

/** The datasets of some pools, one below the other, with everything that can be done with them. */
function Sets({ me, pools, all }: { me: T.Me; pools?: T.Pool[]; all?: boolean }) {
  const g = useGet<T.ZFSView>("/zfs", 20), tasks = useGet<T.TaskTask[]>("/tasks", 3), [box, open] = useState<Box>(), [shown, show] = useState<string>(), [docker, system] = useState(false), [hidden, reveal] = useState(false), [turned, turn] = useState<Record<string, boolean>>({}), x = useDo(), [seen, close] = useState("");
  const change = me.role === "admin" && me.can.includes("storage:change"), list = g.data?.datasets ?? [], own = list.filter(d => d.system).length, away = list.filter(d => d.hidden && !d.system).length, at = list.find(d => d.name === shown);
  const isOpen = (n: string) => turned[n] ?? (!!all && !deep(n)), set = (v: T.ZFSView) => { g.set(v); open(undefined); }, put = (body: object) => x.go(async () => g.set(await call<T.ZFSView>("PUT", "/zfs/datasets", body)));
  const visible = list.filter(d => (docker || !d.system) && (hidden || !d.hidden) && list.every(o => !d.name.startsWith(o.name + "/") || isOpen(o.name)));
  const work = (tasks.data ?? []).filter(t => t.kind === "zfs folder"), now = work.filter(t => t.state === "running" || t.state === "waiting"), bad = work.filter(t => t.state === "failed").at(-1), key = now.map(t => t.id).join();
  useEffect(() => { g.again(); }, [key]);
  const menu = (d: T.ZfsDataset): Choosable[] => d.system ? [] : d.backup_of ? [d.snapshots > 0 && [word("Show its snapshots"), () => show(d.name)], change && (d.hidden ? [word("Show it as usual"), () => put({ name: d.name, hidden: false })] : [word("Hide this dataset"), () => put({ name: d.name, hidden: true })]), change && [word("Remove …"), () => open({ kind: "remove", of: d })]] : [change && !d.locked && [word("Make a snapshot …"), () => open({ kind: "take", of: d })], d.snapshots > 0 && [word("Show its snapshots"), () => show(d.name)], change && [word("Schedule …"), () => open({ kind: "rule", of: d })], change && [word("Reminder …"), () => open({ kind: "remind", of: d })], "-",
    change && d.locked && d.key_of === d.name && [word("Unlock …"), () => open({ kind: "unlock", of: d })], change && d.encrypted && !d.locked && d.key_of === d.name && deep(d.name) > 1 && [word("Lock …"), () => open({ kind: "lock", of: d })], change && [word("Compression and limit …"), () => open({ kind: "edit", of: d })],
    change && !d.volume && !!d.where && [word("New dataset in it …"), () => open({ kind: "new", of: d })], change && (d.volume ? deep(d.name) > 0 : deep(d.name) > 1) && [word("Rename …"), () => open({ kind: "name", of: d })], change && !!d.origin && [word("Make it independent …"), () => open({ kind: "free", of: d })], "-",
    change && (d.hidden ? [word("Show it as usual"), () => put({ name: d.name, hidden: false })] : [word("Hide this dataset"), () => put({ name: d.name, hidden: true })]), change && deep(d.name) > 0 && !d.share && [word("Remove …"), () => open({ kind: "remove", of: d })]];
  const pool = (n: string) => pools?.find(p => p.filesystem === "zfs" && (p.mounted === "/mnt/" + n || p.name === n)), size = (d: T.ZfsDataset) => d.used_bytes + d.free_bytes;
  return <><Wrong error={g.error ?? x.error} />
    {now.map(t => <div key={t.id} class="in"><strong>{t.about}</strong> becomes a dataset. {t.state === "waiting" ? "Waiting …" : steps[t.text ?? ""] ?? t.text}{!!t.total_bytes && <Meter part={100 * (t.done_bytes ?? 0) / t.total_bytes} label="Done" />} <button type="button" class="quiet" onClick={() => x.go(() => call("DELETE", "/tasks/" + t.id)).then(tasks.again)}>Cancel</button></div>)}
    {bad && bad.id !== seen && !now.length && <div class="in"><Note kind="warn"><strong>{bad.about}</strong> is still a folder, and nothing is missing in it: {bad.error} <button type="button" class="quiet" onClick={() => close(bad.id)}>Close</button></Note></div>}
    {g.data && !list.length ? <div class="in"><Note>No ZFS pool is open. You can make one on the page <Link to="/main">Main</Link>.</Note></div> : <div class="over"><table class="devices sets"><thead><tr><th>Dataset</th><th class="n">Snapshots</th><th>Schedule</th><th>Compression</th><th /><th class="n">Limit</th><th class="n">In it</th><th class="n">Used</th><th class="n">Free</th></tr></thead><tbody>
      {visible.map(d => { const p = deep(d.name) ? undefined : pool(d.name), many_ = !d.system && (!!d.where && !d.volume || list.some(o => o.name.startsWith(d.name + "/"))), on = isOpen(d.name); return <Fragment key={d.name}><tr class={(deep(d.name) ? "" : "whole ") + (d.name === shown ? "on" : "")}>
        <td class={"name at" + Math.min(6, deep(d.name))}>{many_ ? <button type="button" class="link fold" aria-expanded={on} aria-label={on ? `Hide what is in ${d.name}` : `Show what is in ${d.name}`} onClick={() => turn({ ...turned, [d.name]: !on })}><Icon name={on ? "down" : "right"} size={16} thick={2.4} /></button> : <span class="nofold" />}{p && <span class={"dot " + (p.trouble || p.problems.length ? "bad" : p.degraded || p.missing.length ? "warn" : "good")} />}<strong>{last(d.name)}</strong>
          {p && <span class="small soft"> {p.trouble ? sentence(p.trouble) : p.degraded || p.missing.length ? "A drive is missing" : p.health === "ONLINE" || !p.health ? "healthy" : p.health.toLowerCase()}{p.scrub_percent !== undefined && <>, checking files: {p.scrub_percent}%</>}</span>}{!deep(d.name) && !p && <> <Tag>pool</Tag></>}{d.share && <> <Tag>share</Tag></>}{d.backup_of && <> <Tag>backup</Tag></>}{d.volume && <> <Tag>disk for a machine</Tag></>}{d.locked ? <> <Tag kind="warn">locked</Tag></> : d.encrypted && <> <Tag>encrypted</Tag></>}{d.hidden && <> <Tag>hidden</Tag></>}{d.origin && <div class="small soft">made from {last(d.origin)}</div>}</td>
        <td class="n">{!!d.days_without && <button type="button" class="link sort soft" title={`No snapshot for ${d.days_without} days`} aria-label={`No snapshot for ${d.days_without} days`} onClick={() => open({ kind: "remind", of: d })}><Icon name="clock" size={15} /></button>} {d.system ? "" : d.snapshots ? <button type="button" class="link" title={`They need ${bytes(d.snapshot_bytes)}`} onClick={() => show(d.name === shown ? undefined : d.name)}>{number(d.snapshots)}</button> : <span class="soft">none</span>}</td>
        <td class="small">{d.rule ? <>the last {says(d.rule)}{d.rule.children && <span class="soft">, with all in it</span>}</> : d.from ? <span class="soft">with {last(d.from)}</span> : ""}{d.why && <div class="bad">{sentence(d.why)}</div>}</td>
        <td class="small">{kinds[d.settings.compression]?.split(" — ")[0] ?? d.settings.compression}{+d.ratio > 1 && <span class="soft">, {d.ratio} times smaller</span>}</td><td class="act">{!d.system && <Menu label={word("Settings")} says={`Settings of ${d.name}`} items={menu(d)} />}</td><td class="n">{d.settings.quota_bytes ? bytes(d.settings.quota_bytes) : ""}</td><td class="n">{bytes(d.own_bytes)}</td>
        <Space used={d.used_bytes} all={size(d)} what={d.name} /></tr>
        {on && many_ && !!d.where && <Folders d={d} sets={list} again={key} change={change} make={folder => open({ kind: "folder", of: d, folder })} />}</Fragment>; })}</tbody></table></div>}
    {(own > 0 || away > 0) && <div class="in row">{away > 0 && <Check on={hidden} set={reveal}>Show hidden ({away})</Check>}{own > 0 && <Check on={docker} set={system}>Show Docker's own ({own})</Check>}</div>}
    {at && <Snapshots d={at} sets={list} change={change && !at.backup_of} close={() => show(undefined)} again={g.again} />}
    {(box?.kind === "new" || box?.kind === "edit") && <Edit d={box.of} isNew={box.kind === "new"} of={g.data!.compressions} close={() => open(undefined)} done={set} />}
    {box?.kind === "rule" && <Plan d={box.of} close={() => open(undefined)} done={set} />}
    {box?.kind === "take" && <Take d={box.of} choices={g.data!.choices} close={() => open(undefined)} done={() => { show(box.of.name); open(undefined); g.again(); }} />}
    {box?.kind === "remove" && <Gone d={box.of} close={() => open(undefined)} done={set} />}
    {box?.kind === "remind" && <Remind d={box.of} choices={g.data!.choices} take={() => open({ kind: "take", of: box.of })} close={() => open(undefined)} done={set} />}
    {box?.kind === "name" && <Name d={box.of} close={() => open(undefined)} done={set} />}
    {box?.kind === "unlock" && <Unlock d={box.of} close={() => open(undefined)} done={set} />}
    {box?.kind === "lock" && <Sure title={`Lock ${last(box.of.name)}?`} yes="Lock" close={() => open(undefined)} go={async () => g.set(await call<T.ZFSView>("POST", "/zfs/datasets/lock", { name: box.of.name }))}><p>Nobody can read what is in it until somebody gives the password again. It's refused if files in it are open, or if a container or a machine uses it.</p></Sure>}
    {box?.kind === "free" && <Sure title={`Make ${last(box.of.name)} independent?`} yes="Make it independent" close={() => open(undefined)} go={async () => g.set(await call<T.ZFSView>("POST", "/zfs/datasets/promote", { name: box.of.name }))}><p>It was made from the snapshot {box.of.origin}, which can't be removed as long as it depends on it. Afterwards it's the other way round: the snapshots until then belong to {last(box.of.name)}, and {last(box.of.origin!.split("@")[0]!)} depends on them. No file is changed.</p></Sure>}
    {box?.kind === "folder" && <Sure title={`Turn ${box.folder} into a dataset?`} yes="Turn it into a dataset" close={() => open(undefined)} go={async () => { await call("POST", "/zfs/folders", { dataset: box.of.name, folder: box.folder }); tasks.again(); }}><p>Afterwards it can have snapshots, a limit and settings of its own. Its name and place stay the same.</p><p>Copied and verified first, so it needs room twice for a while.</p><p class="small soft">People can read and write in it meanwhile. Stop containers and machines that use it first.{box.of.snapshots > 0 && ` Snapshots of ${last(box.of.name)} keep the old files, so their room isn't free until those are gone.`}</p></Sure>}
  </>;
}

/** Folders that aren't datasets, below the dataset in which they are. */
function Folders({ d, sets, again, change, make }: { d: T.ZfsDataset; sets: T.ZfsDataset[]; again: string; change: boolean; make: (name: string) => void }) {
  const g = useGet<T.ZfsFolder[]>("/zfs/folders?dataset=" + encodeURIComponent(d.name) + "&n=" + sets.length + again), [all, show] = useState(false), list = g.data ?? [], some = all ? list : list.slice(0, 8);
  return <>{some.map(f => <tr key={f.name} class="plain"><td class={"name at" + Math.min(6, deep(d.name) + 1)}><span class="nofold" /><Icon name="folder" size={15} /> {f.name}</td><td colSpan={3} class="small soft">folder{f.why && <>. {sentence(f.why)}</>}</td><td class="act">{change && !f.why && <Menu label={word("Settings")} says={`Settings of ${f.name}`} items={[[word("Turn it into a dataset …"), () => make(f.name)]]} />}</td><td colSpan={4} /></tr>)}
    {list.length > some.length && <tr class="plain"><td class={"name at" + Math.min(6, deep(d.name) + 1)} colSpan={9}><span class="nofold" /><button type="button" class="link small" onClick={() => show(true)}>Show {list.length - some.length} more folders</button></td></tr>}</>;
}

/** The part on Main. It's there only if there is something to see. */
export function ZFSPart({ me, pools }: { me: T.Me; pools?: T.Pool[] }) {
  return pools?.some(p => p.filesystem === "zfs" && p.mounted) ? <Card title="ZFS" flat right={<Link to="/tools/zfs" class="small">More</Link>}><Sets me={me} pools={pools} /></Card> : null;
}

export function ZFS({ me }: Page) {
  const p = useGet<T.Pool[]>("/pools", 20), trying = useTrial()?.on;
  return <><p>Datasets and snapshots. Each share on a ZFS pool is a dataset.</p>
    {trying && <Note>Trial mode: snapshots can be made, but only ArkNAS's own can be removed or gone back to. Datasets can be made, but not encrypted, changed, renamed or removed.</Note>}
    <Card title="Datasets" flat><Sets me={me} pools={p.data} all /></Card><General change={me.role === "admin" && me.can.includes("storage:change")} /></>;
}

const dayList = (now: string): [string, string][] => [["0", word("never")], ...[...new Set([7, 14, 30, 60, 90, 180, 365, +now])].filter(n => n > 0).sort((a, b) => a - b).map(n => [String(n), word(`after ${n} days`)] as [string, string])];
/** What counts for all datasets. */
function General({ change }: { change: boolean }) {
  const g = useGet<T.ZFSView>("/zfs", 20), c = g.data?.choices, [mine, put] = useState<Partial<T.ZfsChoices>>({}), [saved, mark] = useState(false), x = useDo(), away = (g.data?.datasets ?? []).filter(d => d.hidden && !d.system);
  if (!c || !g.data?.datasets.length) return null;
  const now = { ...c, ...mine }, set = (y: Partial<T.ZfsChoices>) => { put({ ...mine, ...y }); mark(false); }, changes = [now.names_begin !== c.names_begin && "Beginning of the name", now.remind_days !== c.remind_days && "Show a reminder without a snapshot"].filter(Boolean) as string[];
  return <><Card title="Settings" icon="gear"><fieldset disabled={!change} class="stack">
    <Field label="Names of snapshots begin with" help={`The date and time follow, such as ${now.names_begin}2026-12-24-180000. A schedule has names of its own.`}><Text value={now.names_begin} set={names_begin => set({ names_begin })} placeholder="nothing" /></Field>
    <Field label="Show a reminder without a snapshot"><Select value={String(now.remind_days)} set={v => set({ remind_days: +v })} of={dayList(String(c.remind_days))} /></Field>
    <div class="field" role="group" aria-label="Hidden"><span>Hidden</span><div>{away.length ? <ul class="plugnets">{away.map(d => <li key={d.name}><span class="mono">{d.name}</span><button type="button" disabled={x.busy} onClick={() => x.go(async () => g.set(await call<T.ZFSView>("PUT", "/zfs/datasets", { name: d.name, hidden: false })))}>Show it as usual</button></li>)}</ul> : <span class="soft">None. A dataset is hidden in its menu.</span>}</div></div></fieldset></Card>
    {change && <SaveBar changes={changes} busy={x.busy} error={x.error} saved={saved} undo={() => put({})} save={() => x.go(async () => { g.set(await call<T.ZFSView>("PUT", "/zfs/choices", now)); put({}); mark(true); })} />}</>;
}

function Snapshots({ d, sets, change, close, again }: { d: T.ZfsDataset; sets: T.ZfsDataset[]; change: boolean; close: () => void; again: () => void }) {
  const g = useGet<T.ZfsSnapshot[]>("/zfs/snapshots?dataset=" + encodeURIComponent(d.name) + "&n=" + d.snapshots), [on, choose] = useState<string[]>([]), [back, ask] = useState<T.ZfsSnapshot>(), [drop, sure] = useState(false), [copy, clone] = useState<T.ZfsSnapshot>(), x = useDo();
  const list = g.data ?? [], name = (s: T.ZfsSnapshot) => s.name.slice(s.name.indexOf("@") + 1), newer = back ? list.indexOf(back) : 0, hold = (s: T.ZfsSnapshot, on: boolean) => x.go(() => call("POST", "/zfs/snapshots/hold", { names: [s.name], hold: on })).then(g.again);
  return <Card title={`Snapshots of ${last(d.name)}`} flat right={<div class="row">{on.length > 0 && <button type="button" class="danger" onClick={() => sure(true)}>Remove {on.length} …</button>}<button type="button" class="quiet" onClick={close}>Close</button></div>}><Wrong error={g.error ?? x.error} />
    <div class="over"><table class="files"><thead><tr>{change && <th class="pick"><input type="checkbox" aria-label="Choose all" checked={!!list.length && on.length === list.length} onChange={e => choose(e.currentTarget.checked ? list.map(s => s.name) : [])} /></th>}<th>Made</th><th>Name</th><th class="n">In it</th><th class="n">Free without it</th><th /></tr></thead><tbody>
      {list.map(s => <tr key={s.name} class={on.includes(s.name) ? "on" : ""}>{change && <td class="pick"><input type="checkbox" aria-label={`Choose ${name(s)}`} checked={on.includes(s.name)} onChange={() => choose(on.includes(s.name) ? on.filter(x => x !== s.name) : [...on, s.name])} /></td>}
        <td class="nowrap">{when(s.made)}<div class="small soft">{ago(s.made)}</div></td><td>{s.auto ? <span class="soft">by schedule</span> : s.backup ? <span class="soft">for a backup</span> : name(s)}{s.held && <> <Tag>protected</Tag></>}</td><td class="n">{bytes(s.bytes)}</td><td class="n">{bytes(s.alone_bytes)}</td>
        <td class="act">{change && s.where && <Link to={"/tools/files#" + s.where.split("/").map(encodeURIComponent).join("/")} class="button quiet">Files</Link>}{change && <Menu dots label={`Actions for ${name(s)}`} items={[[word("Go back to it …"), () => ask(s)], [word("Make a dataset from it …"), () => clone(s)], s.held ? [word("End its protection"), () => hold(s, false)] : [word("Protect it from being removed"), () => hold(s, true)]]} />}</td></tr>)}</tbody></table></div>
    <p class="in small soft">To get single files back, open “Files” and copy them into the share.</p>
    {copy && <Copy s={copy} d={d} sets={sets} close={() => clone(undefined)} done={again} />}
    {drop && <Sure danger title={on.length === 1 ? "Remove this snapshot?" : `Remove these ${on.length} snapshots?`} yes="Remove" close={() => sure(false)} go={async () => { await call("POST", "/zfs/snapshots/remove", { names: on }); choose([]); again(); g.again(); }}><p>What is in {last(d.name)} now stays. What was deleted since then can't be brought back from {on.length === 1 ? "it" : "them"} any more.</p></Sure>}
    {back && <Sure danger title={`Make ${last(d.name)} as it was?`} yes="Go back" close={() => ask(undefined)} go={async () => { await call("POST", "/zfs/snapshots/back", { name: back.name, newer: newer > 0 }); again(); g.again(); }}><p>Everything in it becomes as it was {ago(back.made)}, on {when(back.made)}. What was written or changed since then is gone for good{newer > 0 && <>, and also {newer === 1 ? "the newer snapshot" : `the ${newer} newer snapshots`}</>}.</p><p>Stop containers and machines that have files in it first. If you only need some files, copy them out of the snapshot instead.</p></Sure>}</Card>;
}

function Take({ d, choices, close, done }: { d: T.ZfsDataset; choices: T.ZfsChoices; close: () => void; done: () => void }) {
  const [name, set] = useState(""), [children, also] = useState(false), [begin, start] = useState(choices.names_begin), x = useDo();
  return <Dialog title={`Snapshot of ${last(d.name)}`} close={close} submit={() => x.go(async () => { if (begin !== choices.names_begin) await call("PUT", "/zfs/choices", { ...choices, names_begin: begin }); await call("POST", "/zfs/snapshots", { dataset: d.name, name, children }); done(); })}><div class="stack"><Wrong error={x.error} /><Field label="Name" help="If it's empty, it gets the date and time."><Text value={name} set={set} autofocus placeholder="before the update" /></Field>{!name && <Field label="Beginning of the name" help="It stands before the date and time, and stays for the next ones."><Text value={begin} set={start} placeholder="none" /></Field>}<Check on={children} set={also}>Also of all datasets in it, at the same moment</Check><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={x.busy}>Make it</button></footer></div></Dialog>;
}

function Plan({ d, close, done }: { d: T.ZfsDataset; close: () => void; done: (v: T.ZFSView) => void }) {
  const [r, set] = useState<T.ZfsRule>(d.rule ?? { hours: 24, days: 14, weeks: 8, months: 0, children: true }), x = useDo();
  const save = (rule: T.ZfsRule | null) => x.go(async () => done(await call<T.ZFSView>("PUT", "/zfs/datasets", { name: d.name, change_rule: true, rule }))), line = (k: "hours" | "days" | "weeks" | "months" | "years", label: string) => <Field label={label}><input type="number" class="short" min={0} max={500} value={r[k] ?? 0} onInput={e => set({ ...r, [k]: +e.currentTarget.value })} /></Field>;
  return <Dialog title={`Schedule for ${last(d.name)}`} close={close} submit={() => save(r)}><div class="stack"><Wrong error={x.error} /><p>How many snapshots to keep: one for each of the last …</p><div class="grid two">{line("hours", "Hours")}{line("days", "Days")}{line("weeks", "Weeks")}{line("months", "Months")}{line("years", "Years")}</div>
    <Check on={r.children} set={children => set({ ...r, children })}>Also for all datasets in it that have no schedule of their own</Check><p class="small soft">Older ones are removed. Snapshots that you made yourself always stay. Snapshots aren't a backup: they're gone if the pool is.</p>
    <footer><button type="button" onClick={close}>Cancel</button>{d.rule && <button type="button" disabled={x.busy} onClick={() => save(null)}>End the schedule</button>}<button class="main" disabled={x.busy}>Save</button></footer></div></Dialog>;
}

function Edit({ d, isNew, of, close, done }: { d: T.ZfsDataset; isNew: boolean; of: string[]; close: () => void; done: (v: T.ZFSView) => void }) {
  const [name, call_] = useState(""), [s, set] = useState<T.ZfsSettings>(isNew ? { ...d.settings, quota_bytes: 0 } : d.settings), [word_, type] = useState(""), [again, repeat] = useState(""), [secret, keep] = useState(false), [most, limit] = useState(s.quota_bytes ? String(+(s.quota_bytes / gb).toFixed(3)) : ""), x = useDo();
  const list = of.includes(s.compression) ? of : [s.compression, ...of], sizes = [4, 8, 16, 32, 64, 128, 256, 512, 1024], k = s.record_size_bytes / 1024;
  const save = () => x.go(async () => {
    if (isNew && secret && word_ !== again) throw new Refused("The two passwords aren't the same.", "invalid", 0);
    const n = most.trim() ? +most.replace(",", ".") : 0;
    if (!(n >= 0)) throw new Refused("The limit has to be a number.", "invalid", 0);
    const settings = { ...s, quota_bytes: most === String(+(s.quota_bytes / gb).toFixed(3)) ? s.quota_bytes : Math.round(n * gb) };
    done(isNew ? await call<T.ZFSView>("POST", "/zfs/datasets", { in: d.name, name, ...settings, password: secret ? word_ : undefined }) : await call<T.ZFSView>("PUT", "/zfs/datasets", { name: d.name, settings }));
  });
  return <Dialog title={isNew ? `New dataset in ${last(d.name)}` : `Settings of ${last(d.name)}`} close={close} submit={save}><div class="stack"><Wrong error={x.error} />
    {isNew && <Field label="Name" help={deep(d.name) ? undefined : "Directly in a pool, it's also a new share."}><Text value={name} set={call_} autofocus required /></Field>}
    <Field label="Compression"><Select value={s.compression} set={compression => set({ ...s, compression })} of={list.map(c => [c, kinds[c] ?? c] as [string, string])} /></Field>
    {!d.volume && <><Field label="Limit in GB" help="Empty means that it can use the whole pool."><Text class="short" value={most} set={limit} inputmode="decimal" /></Field>
      <Field label="Largest record" help="128 KB is default. 1024 KB for media, 16 KB for databases."><Select value={String(k)} set={v => set({ ...s, record_size_bytes: +v * 1024 })} of={(sizes.includes(k) ? sizes : [k, ...sizes]).map(n => [String(n), `${n} KB`] as [string, string])} /></Field></>}
    {isNew && deep(d.name) > 0 && <><Check on={secret} set={keep} help="Locked after each start until the password is given here.">Encrypt it with a password of its own</Check>{secret && <div class="two"><Field label="Password" help="At least 8 characters. Without it, nobody can get the files back."><Text type="password" value={word_} set={type} autocomplete="new-password" required minLength={8} /></Field><Field label="Once more"><Text type="password" value={again} set={repeat} autocomplete="new-password" required /></Field></div>}</>}
    {!isNew && <p class="small soft">This holds for what is written from now on. Files that are there already stay as they are.</p>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={x.busy || isNew && !name}>{isNew ? "Make it" : "Save"}</button></footer></div></Dialog>;
}

function Gone({ d, close, done }: { d: T.ZfsDataset; close: () => void; done: (v: T.ZFSView) => void }) {
  const [typed, type] = useState(""), x = useDo();
  return <Dialog title={`Remove ${last(d.name)}?`} close={close} submit={() => x.go(async () => done(await call<T.ZFSView>("POST", "/zfs/datasets/remove", { name: d.name })))}><div class="stack"><Wrong error={x.error} /><Note kind="bad"><Icon name="trash" size={16} /> {bytes(d.used_bytes)} in {d.name} are gone for good{d.snapshots > 0 && `, and its ${d.snapshots === 1 ? "snapshot" : `${d.snapshots} snapshots`} too`}.</Note><Field label={`Type ${last(d.name)} to confirm`}><Text value={typed} set={type} autofocus /></Field><footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={x.busy || typed !== last(d.name)}>Remove for good</button></footer></div></Dialog>;
}

function Name({ d, close, done }: { d: T.ZfsDataset; close: () => void; done: (v: T.ZFSView) => void }) {
  const [to, set] = useState(last(d.name)), x = useDo();
  return <Dialog title={`Rename ${last(d.name)}`} close={close} submit={() => x.go(async () => done(await call<T.ZFSView>("POST", "/zfs/datasets/rename", { name: d.name, to })))}><div class="stack"><Wrong error={x.error} /><Field label="New name"><Text value={to} set={set} autofocus required /></Field><p class="small soft">Its snapshots, its schedule and all datasets in it go with it. It's refused if a container, a machine or a setting knows it by the old name, or if files in it are open.</p><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={x.busy || !to || to === last(d.name)}>Rename</button></footer></div></Dialog>;
}

function Unlock({ d, close, done }: { d: T.ZfsDataset; close: () => void; done: (v: T.ZFSView) => void }) {
  const [key, set] = useState(""), [file, load] = useState<string>(), x = useDo(), raw = d.key_form === "raw";
  const read = (f?: File) => f && f.size <= 512 && f.arrayBuffer().then(b => load(btoa(String.fromCharCode(...new Uint8Array(b)))));
  return <Dialog title={`Unlock ${last(d.name)}`} close={close} submit={() => x.go(async () => done(await call<T.ZFSView>("POST", "/zfs/datasets/unlock", { name: d.name, ...(raw ? { file } : { key }) })))}><div class="stack"><Wrong error={x.error} />
    {raw ? <Field label="File with the key"><input type="file" onChange={e => read(e.currentTarget.files?.[0])} /></Field> : <Field label={d.key_form === "hex" ? "Key in hexadecimal digits" : "Password"} help="It's only kept in the server's memory, until it's locked or the server is switched off."><Text type="password" value={key} set={set} autofocus autocomplete="off" /></Field>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={x.busy || (raw ? !file : !key)}>Unlock</button></footer></div></Dialog>;
}

function Remind({ d, choices, take, close, done }: { d: T.ZfsDataset; choices: T.ZfsChoices; take: () => void; close: () => void; done: (v: T.ZFSView) => void }) {
  const [all, set] = useState(String(choices.remind_days)), [own, put] = useState(String(d.remind_days ?? -1)), x = useDo();
  const save = () => x.go(async () => { let v: T.ZFSView | undefined; if (+all !== choices.remind_days) v = await call<T.ZFSView>("PUT", "/zfs/choices", { ...choices, remind_days: +all }); if (+own !== (d.remind_days ?? -1)) v = await call<T.ZFSView>("PUT", "/zfs/datasets", { name: d.name, remind_days: +own }); if (v) done(v); else close(); });
  return <Dialog title={d.days_without ? `No snapshot for ${d.days_without} days` : word("Reminder of snapshots")} close={close} submit={save}><div class="stack"><Wrong error={x.error} /><p>A dataset without a snapshot for a long time gets a small sign in the list. Nobody gets a notice about it.</p>
    <Field label="For all datasets"><Select value={all} set={set} of={dayList(all)} /></Field><Field label={`For ${last(d.name)} and all in it`}><Select value={own} set={put} of={[["-1", word("as for all")], ...dayList(own)]} /></Field>
    <footer>{!!d.days_without && <button type="button" onClick={take}>Make a snapshot …</button>}<button type="button" onClick={close}>Cancel</button><button class="main" disabled={x.busy}>Save</button></footer></div></Dialog>;
}

function Copy({ s, d, sets, close, done }: { s: T.ZfsSnapshot; d: T.ZfsDataset; sets: T.ZfsDataset[]; close: () => void; done: () => void }) {
  const top = d.name.split("/")[0]!, of = sets.filter(o => !o.system && !o.volume && o.where === "/mnt/" + o.name && (o.name === top || o.name.startsWith(top + "/"))), outer = d.name.slice(0, d.name.lastIndexOf("/"));
  const [to, set] = useState(""), [where, put] = useState(of.some(o => o.name === outer) ? outer : top), x = useDo();
  return <Dialog title="Make a dataset from this snapshot" close={close} submit={() => x.go(async () => { await call("POST", "/zfs/snapshots/clone", { name: s.name, in: where, to }); done(); close(); })}><div class="stack"><Wrong error={x.error} /><p>The new one begins with the files as they were on {when(s.made)}. At first it needs no room of its own, and both can be changed without the other. The snapshot has to stay as long as the new one depends on it.</p>
    <Field label="Name"><Text value={to} set={set} autofocus required /></Field><Field label="In" help={deep(where) ? undefined : word("Directly in a pool, it's also a new share.")}><Select value={where} set={put} of={of.map(o => [o.name, o.name] as [string, string])} /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={x.busy || !to}>Make it</button></footer></div></Dialog>;
}
