// Bringing files back: choose a version, look for files, and take them home.
import { useEffect, useState } from "preact/hooks";
import type { Part } from "./backup";
import { ago, bytes, call, day, hour, number, useGet, when } from "./api";
import { Folder } from "./fields";
import { Icon } from "./icons";
import type * as T from "./types";
import { language } from "./words";
import { Card, Check, Choice, Dialog, go, Note, Select, Tag, useDo, Wrong } from "./ui";

const keyOf = (v: T.BackupVersionSeen) => v.name + "\n" + (v.drive ?? "");
const dayOf = (s: string) => s.slice(0, 10);

export function Restore(p: Part) {
  const { v, at } = p;
  const good = v.jobs.filter(j => j.kept.good || j.kept.last || j.taken_over), id = at[1] ?? good[0]?.id ?? v.jobs[0]?.id ?? "", j = v.jobs.find(x => x.id === id);
  if (!j) return <Card><div class="welcome"><p>Once a job has made a copy, you can bring files back here.</p></div></Card>;
  return <JobBack key={id} {...p} j={j} />;
}

function JobBack({ v, set, change, j }: Part & { j: T.BackupJobSeen }) {
  const l = useGet<T.BackupVersions>(`/backup/jobs/${j.id}/versions`), [at, pick] = useState(""), [seek, look] = useState(""), all = l.data?.versions ?? [], now = all.find(x => keyOf(x) === at) ?? all[0];
  const place = v.places.find(p => p.id === j.place)!;
  useEffect(() => { if (!j.now) l.again(); }, [!!j.now, j.kept.good]);
  return <>
    <div class="row tools"><Select class="auto" aria-label="Job" value={j.id} set={i => go("/backup/restore/" + i)} of={v.jobs.map(x => [x.id, x.name] as [string, string])} />
      {l.data?.search && all.length > 0 && <div class="finder"><Icon name="search" size={17} /><input type="search" aria-label="Look for files in all versions" placeholder="Look for files in all versions" value={seek} onInput={e => look(e.currentTarget.value)} /></div>}</div>
    {j.doing === "back" && j.now && <Note>Files are being brought back: {number(j.now.files)} so far, {bytes(j.now.copied_bytes)}. <button class="link" onClick={() => call<T.BackupView>("POST", `/backup/jobs/${j.id}/stop`).then(set, () => {})}>Stop</button></Note>}
    {l.error && <Note kind="warn">{l.error.message}{!place.here && place.drives && " Connect the drive, then its versions appear here."}<div><button onClick={l.again}>Look again</button></div></Note>}
    {!l.data && !l.error && <p class="soft">Looking for versions …</p>}
    {!!l.data?.away?.length && <Note>{`Not connected: ${l.data.away.join(", ")}. Connect a drive to see what is on it.`} <button class="link" onClick={l.again}>Look again</button></Note>}
    {l.data && !all.length && !l.data.away?.length && <Card><div class="welcome"><p>This job has no complete version yet.</p></div></Card>}
    {now && (seek.trim().length > 1 ? <Hits j={j} text={seek.trim()} all={all} change={change} set={set} /> : <div class="backs"><Card title="Versions" icon="clock"><Calendar all={all} now={now} pick={x => pick(keyOf(x))} /></Card><Files key={keyOf(now)} j={j} of={now} change={change} set={set} direct={l.data!.search} /></div>)}
  </>;
}

/** A month with the days on which there is a version. */
function Calendar({ all, now, pick }: { all: T.BackupVersionSeen[]; now: T.BackupVersionSeen; pick: (v: T.BackupVersionSeen) => void }) {
  const days = new Map<string, T.BackupVersionSeen[]>(); for (const x of all) days.set(dayOf(x.name), [...(days.get(dayOf(x.name)) ?? []), x]);
  const [month, turn] = useState(now.name.slice(0, 7)), y = +month.slice(0, 4), m = +month.slice(5, 7), lead = (new Date(y, m - 1, 1).getDay() + 6) % 7, size = new Date(y, m, 0).getDate();
  useEffect(() => turn(now.name.slice(0, 7)), [now.name]);
  const step = (n: number) => { const d = new Date(y, m - 1 + n, 1); turn(`${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`); }, months = all.map(x => x.name.slice(0, 7)), first = months[months.length - 1]!, last = months[0]!, today = days.get(dayOf(now.name)) ?? [];
  return <><div class="cal"><div class="row between"><button type="button" class="quiet" aria-label="The month before" title="The month before" disabled={month <= first} onClick={() => step(-1)}><Icon name="left" size={18} /></button><strong aria-live="polite">{new Date(y, m - 1, 1).toLocaleDateString(language || [], { month: "long", year: "numeric" })}</strong><button type="button" class="quiet" aria-label="The next month" title="The next month" disabled={month >= last} onClick={() => step(1)}><Icon name="right" size={18} /></button></div>
    <div class="grid7">{Array.from({ length: 7 }, (_, i) => <span key={i} class="soft small">{new Date(2023, 0, 2 + i).toLocaleDateString(language || [], { weekday: "narrow" })}</span>)}{Array.from({ length: lead }, (_, i) => <i key={"l" + i} />)}{Array.from({ length: size }, (_, i) => { const k = `${month}-${String(i + 1).padStart(2, "0")}`, has = days.get(k); return has ? <button type="button" key={k} class={k === dayOf(now.name) ? "on" : ""} aria-pressed={k === dayOf(now.name)} aria-label={`${day(new Date(y, m - 1, i + 1))}, ${has.length === 1 ? "1 version" : `${has.length} versions`}`} onClick={() => pick(has[0]!)}>{i + 1}</button> : <span key={k}>{i + 1}</span>; })}</div></div>
    <div class="times">{today.map(x => <button type="button" key={keyOf(x)} class={"choice slim" + (x === now ? " on" : "")} aria-pressed={x === now} onClick={() => pick(x)}><span><strong>{hour(new Date(x.made))}</strong>{x.on && <em>{x.on}</em>}<small>{x.files ? `${number(x.files)} files, ${bytes(x.bytes)}` : ago(x.made)}{!!x.copied_bytes && `, of which ${bytes(x.copied_bytes)} were new`}</small>{x.damaged ? <Tag kind="bad">{x.damaged === 1 ? "1 damaged copy" : `${x.damaged} damaged copies`}</Tag> : x.proved ? <Tag kind="good">checked completely</Tag> : null}</span></button>)}</div>
    <p class="small soft">{all.length === 1 ? "There is 1 version." : `${all.length} versions, back to ${day(new Date(all[all.length - 1]!.made))}`}</p></>;
}

const url = (j: string, v: T.BackupVersionSeen, path: string, what = "files") => `/backup/jobs/${j}/${what}?version=${encodeURIComponent(v.name)}&drive=${encodeURIComponent(v.drive ?? "")}&path=${encodeURIComponent(path)}`;

function Files({ j, of, change, set, direct }: { j: T.BackupJobSeen; of: T.BackupVersionSeen; change: boolean; set: Part["set"]; direct: boolean }) {
  const [path, open] = useState(""), l = useGet<T.BackupItems>(url(j.id, of, path)), [on, mark] = useState<string[]>([]), [bring, ask] = useState<string[]>(), parts = path ? path.split("/") : [], full = (n: string) => path ? `${path}/${n}` : n;
  const into = (p: string) => { open(p); mark([]); }, list = l.data?.items ?? [];
  return <Card flat title={`Files of ${when(of.made)}`} icon="folder" right={change && <button disabled={!!j.now} onClick={() => ask([path])}>{path ? "Bring this folder back …" : "Bring everything back …"}</button>}>
    <div class="in"><nav class="crumbs" aria-label="Folder"><button type="button" class="link" onClick={() => into("")}>{j.name}</button>{parts.map((n, i) => <span key={i}> / {i < parts.length - 1 ? <button type="button" class="link" onClick={() => into(parts.slice(0, i + 1).join("/"))}>{n}</button> : <strong>{n}</strong>}</span>)}</nav>
      {(l.error as { code?: string } | undefined)?.code === "copy-locked" ? <Locked j={j} done={l.again} /> : <Wrong error={l.error} />}{on.length > 0 && change && <div class="row picked"><strong>{on.length === 1 ? "1 chosen" : `${on.length} chosen`}</strong><button class="main" disabled={!!j.now} onClick={() => ask(on.map(full))}>Bring back …</button><button class="quiet" onClick={() => mark([])}>None</button></div>}</div>
    {l.data && <div class="over"><table class="files"><thead><tr>{change && <th class="pick"><input type="checkbox" aria-label="All" checked={list.length > 0 && on.length === list.length} onChange={e => mark(e.currentTarget.checked ? list.map(x => x.name) : [])} /></th>}<th>Name</th><th class="n">Size</th><th>Changed</th><th /></tr></thead><tbody>
      {list.map(x => <tr key={x.name}>{change && <td class="pick"><input type="checkbox" aria-label={x.name} checked={on.includes(x.name)} onChange={e => mark(e.currentTarget.checked ? [...on, x.name] : on.filter(n => n !== x.name))} /></td>}
        <td class="name"><Icon name={x.kind === "folder" ? "folder" : x.kind === "link" ? "link" : "note"} size={17} /> {x.kind === "folder" ? <button type="button" class="link" onClick={() => into(full(x.name))}>{x.name}</button> : <span>{x.name}</span>}</td><td class="n">{x.kind === "file" ? bytes(x.bytes ?? 0) : ""}</td><td class="nowrap soft small">{when(x.time)}</td>
        <td class="act">{x.kind === "file" && direct && <a class="nowrap" href={"/api/v1" + url(j.id, of, full(x.name), "file")} download={x.name}>Save to this computer</a>}</td></tr>)}
      {!list.length && <tr><td colSpan={5} class="soft">This folder is empty.</td></tr>}{!!l.data.more && <tr><td colSpan={5} class="soft">{`${number(l.data.more)} more aren't shown. Bring back the whole folder, or look for them by name.`}</td></tr>}</tbody></table></div>}
    {!l.data && !l.error && <p class="in soft">Looking …</p>}
    {bring && <Bring j={j} of={of} paths={bring} close={() => ask(undefined)} set={v => { set(v); mark([]); }} />}</Card>;
}

/** A copy on a pool is encrypted like its original. */
function Locked({ j, done }: { j: T.BackupJobSeen; done: () => void }) {
  const [key, type] = useState(""), d = useDo();
  return <div class="stack"><p>Encrypted like the original. Enter its password or key; it stays open until restart.</p><Wrong error={d.error} />
    <div class="row"><input type="password" class="short" autocomplete="off" aria-label="Password or key of the original" placeholder="Password or key" value={key} onInput={e => type(e.currentTarget.value)} onKeyDown={e => { if (e.key === "Enter" && key) e.currentTarget.nextElementSibling instanceof HTMLButtonElement && e.currentTarget.nextElementSibling.click(); }} /><button type="button" class="main" disabled={d.busy || !key} onClick={() => d.go(async () => { await call("POST", `/backup/jobs/${j.id}/unlock`, { key }); done(); })}>Unlock</button></div></div>;
}

function Bring({ j, of, paths, close, set }: { j: T.BackupJobSeen; of: T.BackupVersionSeen; paths: string[]; close: () => void; set: Part["set"] }) {
  const all = paths.length === 1 && paths[0] === "", [to, where] = useState("other"), [folder, choose] = useState(""), [replace, over] = useState(false), d = useDo();
  return <Dialog title="Bring files back" close={close} submit={() => d.go(async () => { set(await call<T.BackupView>("POST", `/backup/jobs/${j.id}/restore`, { version: of.name, drive: of.drive, paths, to: to === "other" ? folder : "", replace })); close(); })}><div class="stack"><Wrong error={d.error} />
    <p>{all ? "Everything" : paths.length === 1 ? <strong>{paths[0]!.split("/").pop()}</strong> : `${paths.length} files and folders`} as of {when(of.made)}.</p>
    {!all && paths.length > 1 && <ul class="small soft">{paths.slice(0, 5).map(x => <li key={x}>{x}</li>)}{paths.length > 5 && <li>{`and ${paths.length - 5} more`}</li>}</ul>}
    <Choice label="Where to" value={to} set={where} of={[["other", "Into another folder", "So that you can look first. Nothing that is there now changes."], ["old", "To its old place", "Where it was when the copy was made."]]} />
    {to === "other" ? <Folder label="Folder" value={folder} set={choose} of="backup" required /> : <Check on={replace} set={over} help="Otherwise only missing files come back.">Replace files that are different now</Check>}
    {to === "old" && replace && <Note kind="warn">What was changed since then is lost, if it isn't in a newer version.</Note>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || to === "other" && !folder.startsWith("/mnt/")}>Bring back</button></footer></div></Dialog>;
}

/** Files with this name in any version. */
function Hits({ j, text, all, change, set }: { j: T.BackupJobSeen; text: string; all: T.BackupVersionSeen[]; change: boolean; set: Part["set"] }) {
  const [typed, wait] = useState(text), l = useGet<T.BackupFinds>(`/backup/jobs/${j.id}/find?text=${encodeURIComponent(typed)}`), [bring, ask] = useState<{ of: T.BackupVersionSeen; path: string }>(), [chosen, pick] = useState<Record<string, string>>({});
  useEffect(() => { const t = setTimeout(() => wait(text), 400); return () => clearTimeout(t); }, [text]);
  const seen = (name: string, drive?: string) => all.find(x => x.name === name && (x.drive ?? "") === (drive ?? ""));
  return <Card flat title="Found" icon="search"><Wrong error={l.error} />{!l.data ? !l.error && <p class="in soft">Looks through all versions …</p> : !l.data.files.length ? <p class="in soft">No file has this in its name.</p> : <div class="over"><table class="files"><thead><tr><th>Name</th><th>Folder</th><th>Version</th><th /></tr></thead><tbody>{l.data.files.map(f => { const k = f.path + (f.drive ?? ""), cut = f.path.lastIndexOf("/"), name = chosen[k] ?? f.in[0]!, x = seen(name, f.drive); return <tr key={k}>
    <td class="name"><Icon name="note" size={17} /> {f.path.slice(cut + 1)}</td><td class="small soft wraps">{f.path.slice(0, Math.max(0, cut))}</td><td>{f.in.length > 1 ? <Select class="auto" aria-label={`Version of ${f.path.slice(cut + 1)}`} value={name} set={n => pick({ ...chosen, [k]: n })} of={f.in.map(n => [n, when(seen(n, f.drive)?.made) || n] as [string, string])} /> : when(x?.made)}</td>
    <td class="act"><div class="row nowrap">{x && <a href={"/api/v1" + url(j.id, x, f.path, "file")} download={f.path.slice(cut + 1)}>Save to this computer</a>}{x && change && <button disabled={!!j.now} onClick={() => ask({ of: x, path: f.path })}>Bring back …</button>}</div></td></tr>; })}</tbody></table></div>}
    {l.data?.more && <p class="in small soft">There are more. Type more of the name.</p>}{bring && <Bring j={j} of={bring.of} paths={[bring.path]} close={() => ask(undefined)} set={set} />}</Card>;
}
