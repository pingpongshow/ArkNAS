// What opens in front of the files: choosing a target, asking before something changes, owners
// and rights, and showing pictures, films, music and text.
import { useEffect, useState } from "preact/hooks";
import { bytes, call, number, Refused, sentence, useGet, when } from "./api";
import { Tree } from "./fields";
import { Icon } from "./icons";
import type * as T from "./types";
import { Check, Dialog, Field, Note, Select, Sides, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

export const q = (p: string) => encodeURIComponent(p), join = (a: string, b: string) => a.replace(/\/$/, "") + "/" + b, base = (p: string) => p.slice(p.lastIndexOf("/") + 1), above = (p: string) => p.slice(0, p.lastIndexOf("/")) || "/";
export const picture = /\.(png|jpe?g|gif|webp|bmp)$/i, small = /\.(png|jpe?g|gif)$/i, film = /\.(mp4|m4v|mov|webm|mkv)$/i, music = /\.(mp3|m4a|m4b|aac|flac|ogg|opus|wav)$/i, words = /\.(txt|md|log|conf|cfg|ini|json|ya?ml|toml|xml|csv|sh|py|js|ts|css|html?|env|nfo|srt|sub|service|properties)$|^[^.]+$|^\.[^.]+$/i;
/** How a place is called: "/mnt/user" are all shares together. */
export const called = (p: string) => p === "/mnt" ? word("Storage") : p === "/mnt/user" ? word("Shares") : p === "/mnt/disks" ? word("Other drives") : p === "/mnt/remotes" ? word("Other computers") : /^\/mnt\/disk\d+$/.test(p) ? word("Disk ") + p.slice(9) : base(p);
export const roots = ["/mnt", "/mnt/disks", "/mnt/remotes"];
/** The snapshot that a path is in, if it's a former state. */
export const former = (p: string) => /\/(?:\.zfs\/snapshot|\.snapshots|\.btrbk_snapshots)\/([^/]+)/.exec(p)?.[1];
/** Whether moving only gives something another name. */
export const same = (a: string, b: string) => { const at = (p: string) => p.split("/").slice(0, /^\/mnt\/(disks|remotes)\//.test(p) ? 4 : 3).join("/"); return at(a) === at(b); };
const things = (l: string[]) => l.length === 1 ? base(l[0]!) : `${number(l.length)} things`;

/** The folders that were used last, only in this browser. */
export const lately = (): string[] => { try { return JSON.parse(localStorage.getItem("files-last") ?? "[]"); } catch { return []; } };
export const used = (p: string) => { if (roots.includes(p) || p === "/mnt/user" || former(p)) return; try { localStorage.setItem("files-last", JSON.stringify([p, ...lately().filter(x => x !== p)].slice(0, 6))); } catch { /* private window */ } };
export const brief = (p: string) => p.replace(/^\/mnt\/user\//, "").replace(/^\/mnt\//, "").replace(/\//g, " / ");

const total = (s: T.FilesSize) => <>{s.part && "at least "}<strong>{bytes(s.bytes)}</strong> in {number(s.files)} {s.files === 1 ? "file" : "files"}{s.folders > 0 && <> and {number(s.folders)} {s.folders === 1 ? "folder" : "folders"}</>}</>;
export const Amount = ({ size }: { size: T.FilesSize }) => <>{total(size)}{size.on.length > 1 && <ul class="small soft bare">{size.on.map(p => <li key={p.name}>{called("/mnt/" + p.name)}: {bytes(p.bytes)}, {number(p.files)} {p.files === 1 ? "file" : "files"}</li>)}</ul>}</>;

/** Who uses these files, if anybody does. */
export const Uses = ({ uses }: { uses: T.FilesUse[] }) => uses.length === 0 ? null : <Note kind="warn"><ul class="bare">{uses.map(u => <li key={u.kind + u.name}>{u.kind === "container" ? <>The container <strong>{u.name}</strong> is running and uses {u.path}.</> : u.kind === "machine" ? <>The machine <strong>{u.name}</strong> is running and has its disk in {u.path}.</> : <>Backups are kept here: <strong>{u.name}</strong> in {u.path}.</>}</li>)}</ul>{uses.some(u => u.kind !== "backup") && <p>Stop what uses these files first, or it can lose data.</p>}</Note>;

const usual = (n: number): [string, string][] => [["skip", n === 1 ? word("Leave it out") : word("Leave them out")], ["both", word("Keep both")], ["replace", word("Replace")]];
/** What is there already, with both dates and sizes, and what to do with each. */
export function Twice({ list, more, late, all, setAll, each, setEach }: { list: T.FilesTwice[]; more?: number; late?: boolean; all: string; setAll: (s: string) => void; each: Record<string, string>; setEach: (e: Record<string, string>) => void }) {
  if (!list.length && !late) return null;
  const n = list.length + (more ?? 0), side = (kind: string, size: number, time: string, newer: boolean) => <span class={newer ? "" : "soft"}>{when(time)}{newer && <span class="tag">newer</span>}<br />{kind === "file" ? bytes(size) : kind === "folder" ? "a folder" : "a link"}</span>;
  return <div class="twice"><div class="row"><strong>{list.length ? n === 1 ? "One is there already" : `${number(n)} are there already` : "Some may be there already"}</strong><Sides label="What to do with all of them" value={Object.keys(each).length ? "" : all} set={x => { setAll(x); setEach({}); }} of={usual(n)} /></div>
    {list.length > 0 && <div class="over tall"><table><thead><tr><th>Name</th><th>There now</th><th>This one</th><th /></tr></thead><tbody>{list.map(t => { const a = +new Date(t.there_time), b = +new Date(t.time); return <tr key={t.name}><td class="wraps">{t.name}</td><td class="small">{side(t.there_kind, t.there_bytes, t.there_time, a > b)}</td><td class="small">{side(t.kind, t.bytes, t.time, b > a)}</td><td><Select aria-label={`What to do with ${t.name}`} value={each[t.name] ?? all} set={x => setEach({ ...each, [t.name]: x })} of={usual(1)} /></td></tr>; })}</tbody></table></div>}
    {(more ?? 0) > 0 && <p class="small soft">{number(more!)} others aren't listed. The choice for all counts for them.</p>}{late && <p class="small soft">There was no time to look at everything. The choice for all counts for what is found later.</p>}</div>;
}

/** Copies or moves: chooses the folder, if it isn't known yet, and shows what would happen. */
export function Carry({ from, at, to: first, move, ask, close, done }: { from: string[]; at: string; to?: string; move?: boolean; ask?: boolean; close: () => void; done: () => void }) {
  const [to, set] = useState(first ?? at), [v, see] = useState<T.FilesBefore>(), [all, setAll] = useState("skip"), [each, setEach] = useState<Record<string, string>>({}), d = useDo(), [why, say] = useState<Error>();
  const bad = roots.includes(to) || to === "/mnt/user" || !!former(to), stays = from.every(f => above(f) === to);
  useEffect(() => {
    if (bad) { see(undefined); return; }
    let on = true; see(undefined); say(undefined); setEach({});
    const t = setTimeout(() => call<T.FilesBefore>("POST", "/files/before", { from, to }).then(x => on && see(x), e => on && say(e)), first ? 0 : 350);
    return () => { on = false; clearTimeout(t); };
  }, [to]);
  const start = (m: boolean) => d.go(async () => { await call("POST", "/files/jobs", { what: m ? "move" : "copy", from, to, clash: all, each }); used(to); done(); close(); });
  const full = v && v.free_bytes && v.size.bytes > v.free_bytes && !from.every(f => same(f, to) && move), last = lately().filter(p => p !== at && p !== to && !from.includes(p)).slice(0, 4);
  return <Dialog wide title={ask ? `Copy or move ${things(from)}?` : `${move ? "Move" : "Copy"} ${things(from)}`} close={close} submit={() => start(!!move)}><div class="stack"><Wrong error={d.error ?? why} />
    {first ? <p>To <strong>{brief(to)}</strong>{ask && ". That's on other storage, so it can be there as well or instead."}</p> : <>{last.length > 0 && <div class="row"><span class="small soft">Used last:</span>{last.map(p => <button type="button" key={p} class="quiet" onClick={() => set(p)}>{brief(p)}</button>)}</div>}<Tree key={last.includes(to) ? to : ""} id="carry" at={to} set={set} of="shares" />{bad ? <p class="soft">Open the folder into which it should go.</p> : <p>It goes to <strong>{brief(to)}</strong>.</p>}</>}
    {v ? <><p>{total(v.size)}{v.free_bytes ? <span class="soft">. {bytes(v.free_bytes)} are free there.</span> : "."}</p>{full && <Note kind="warn">There isn't enough room for everything.</Note>}{(move || ask) && <Uses uses={v.uses} />}<Twice list={v.twice} more={v.more} late={v.late} all={all} setAll={setAll} each={each} setEach={setEach} /></> : !bad && !why && <p class="soft">Looking …</p>}
    <footer><button type="button" onClick={close}>Cancel</button>{ask && <button type="button" disabled={d.busy || !v} onClick={() => start(true)}>Move</button>}<button class="main" disabled={d.busy || bad || !v || !!move && stays}>{move && !ask ? "Move it here" : "Copy it here"}</button></footer></div></Dialog>;
}

export function Remove({ paths, close, done }: { paths: string[]; close: () => void; done: () => void }) {
  const [v, see] = useState<T.FilesBefore>(), d = useDo();
  useEffect(() => { d.go(async () => see(await call<T.FilesBefore>("POST", "/files/before", { from: paths }))); }, []);
  return <Dialog title={paths.length === 1 ? `Remove ${base(paths[0]!)}?` : `Remove these ${number(paths.length)} things?`} close={close} submit={() => d.go(async () => { await call("POST", "/files/jobs", { what: "remove", from: paths }); done(); close(); })}><div class="stack"><Wrong error={d.error} />
    {paths.length > 1 && <ul class="small">{paths.slice(0, 6).map(x => <li key={x}>{base(x)}</li>)}{paths.length > 6 && <li>and {number(paths.length - 6)} more</li>}</ul>}
    <p>{v ? <>It's {total(v.size)}.</> : <span class="soft">Counting …</span>} Removed files are gone for good. There is no recycle bin.</p>{v && <Uses uses={v.uses} />}
    <footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={d.busy}>Remove for good</button></footer></div></Dialog>;
}

/** Asks for a name: of something new, or another one for something that is there. */
export function Name({ title, yes, label = "Name", old = "", path, save, close }: { title: string; yes: string; label?: string; old?: string; path?: string; save: (n: string) => Promise<unknown>; close: () => void }) {
  const [n, set] = useState(old), d = useDo(), [uses, tell] = useState<T.FilesUse[]>([]);
  useEffect(() => { if (path) call<T.FilesDetail>("GET", "/files/detail?path=" + q(path)).then(x => tell(x.uses), () => {}); }, []);
  return <Dialog title={title} close={close} submit={() => d.go(async () => { await save(n.trim()); close(); })}><div class="stack"><Wrong error={d.error} /><Uses uses={uses} /><Field label={label}><Text value={n} set={set} autofocus required onFocus={e => { const i = n.lastIndexOf("."); e.currentTarget.setSelectionRange(0, i > 0 ? i : n.length); }} /></Field><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !n.trim() || !!path && n === old}>{yes}</button></footer></div></Dialog>;
}

/** A small file with text. With “fresh” it isn't there yet. */
export function Words({ path, fresh, locked, close }: { path: string; fresh?: boolean; locked?: boolean; close: () => void }) {
  const g = useGet<T.FileText>(fresh ? null : "/files/text?path=" + q(path)), [mine, set] = useState<string | undefined>(fresh ? "" : undefined), [saved, mark] = useState(false), d = useDo(), [sure, ask] = useState(false);
  const save = () => d.go(async () => { g.set(await call<T.FileText>("PUT", "/files/text", { path, text: mine ?? "", time: g.data?.time })); set(undefined); mark(true); });
  const leave = () => mine ? ask(true) : close();
  return <Dialog wide title={base(path)} close={leave} submit={save}><div class="stack"><Wrong error={d.error ?? g.error} />{g.data || fresh ? <textarea class="mono" rows={22} style={{ maxWidth: "none" }} readOnly={locked} spellcheck={false} autofocus aria-label="Its text" value={mine ?? g.data?.text ?? ""} onInput={e => { set(e.currentTarget.value); mark(false); ask(false); }} /> : !g.error && <p class="soft">Looking …</p>}
    <footer>{saved && mine === undefined && <span class="good" role="status">Saved</span>}{sure ? <><span class="warn">Your changes aren't saved.</span><button type="button" class="danger" onClick={close}>Throw them away</button></> : <button type="button" onClick={leave}>Close</button>}{!locked && <button class="main" disabled={d.busy || mine === undefined}>Save</button>}</footer></div></Dialog>;
}

/** Pictures, films and music. With the arrow keys it goes on to the next one in the folder. */
export function Show({ paths, at, close, take }: { paths: string[]; at: string; close: () => void; take: (p: string) => void }) {
  const [now, go] = useState(at), [bad, fail] = useState(false), i = paths.indexOf(now), step = (n: number) => { const p = paths[i + n]; if (p) { fail(false); go(p); } };
  useEffect(() => { const f = (e: KeyboardEvent) => { if (picture.test(now) && (e.key === "ArrowLeft" || e.key === "ArrowRight")) { e.preventDefault(); step(e.key === "ArrowLeft" ? -1 : 1); } }; addEventListener("keydown", f); return () => removeEventListener("keydown", f); });
  const src = "/api/v1/files/show?path=" + q(now);
  return <Dialog wide title={base(now)} close={close} cross>{bad ? <Note kind="warn">This browser can't play this kind of file. Download it, or open it with a program on your computer.</Note> : picture.test(now) ? <img key={now} class="photo" alt={base(now)} src={"/api/v1/files/picture?path=" + q(now)} onError={() => fail(true)} /> : film.test(now) ? <video key={now} class="photo" controls autoplay src={src} onError={() => fail(true)} /> : <audio key={now} class="sound" controls autoplay src={src} onError={() => fail(true)} />}
    <footer>{paths.length > 1 && <><button type="button" disabled={i < 1} onClick={() => step(-1)}><Icon name="left" size={16} />Previous</button><button type="button" disabled={i > paths.length - 2} onClick={() => step(1)}>Next<Icon name="right" size={16} /></button><span class="small soft num">{number(i + 1)} of {number(paths.length)}</span></>}<button type="button" onClick={() => take(now)}>Download</button></footer></Dialog>;
}

const can: [string, string][] = [["write", word("read and write")], ["read", word("read only")], ["none", word("nothing")]];
export const may = (three: string) => three.includes("w") ? "write" : three.includes("r") ? "read" : "none";
export const inWords = (three: string) => can.find(c => c[0] === may(three))![1];

/** Owner and rights, in words. Giving files the usual ones is the first choice. */
export function Rights({ paths, entry, close, done }: { paths: string[]; entry?: T.FilesEntry; close: () => void; done: () => void }) {
  const apps = paths.some(p => /^\/mnt\/[^/]+\/(appdata|system|domains)(\/|$)/.test(p)), odd = apps || paths.some(p => !/^\/mnt\/(?!disks\/|remotes\/)[^/]+\/[^/]+/.test(p));
  const [own, pick] = useState(odd ? "own" : "usual"), [x, set] = useState<T.FilesRights>(entry ? { owner: entry.owner, group: entry.group, own: may(entry.mode.slice(0, 3)), ours: may(entry.mode.slice(3, 6)), others: may(entry.mode.slice(6, 9)) } : {}), [inside, deep] = useState(false);
  const n = useGet<T.FilesNames>("/files/names"), [v, see] = useState<T.FilesBefore>(), d = useDo(), [why, say] = useState<Refused>(), y = (z: Partial<T.FilesRights>) => set({ ...x, ...z }), folder = !entry || entry.kind === "folder", asNow: [string, string][] = entry ? [] : [["", word("leave as it is")]];
  useEffect(() => { call<T.FilesBefore>("POST", "/files/before", { from: paths }).then(see, say); }, []);
  const who = (l: string[] | undefined, now?: string): [string, string][] => [...asNow, ...[...new Set([...now ? [now] : [], ...l ?? []])].map((s): [string, string] => [s, s])];
  return <Dialog title={`Owner and rights of ${things(paths)}`} close={close} submit={() => d.go(async () => { await call("POST", "/files/jobs", own === "usual" ? { what: "repair", from: paths } : { what: "rights", from: paths, rights: { ...x, inside: folder && inside } }); done(); close(); })}><div class="stack"><Wrong error={d.error ?? why ?? n.error} />
    <Sides label="What should happen" value={own} set={pick} of={[["usual", word("Repair the rights"), odd ? word("This is only for shares with files of people") : undefined], ["own", word("Choose them myself")]]} />
    {own === "usual" ? <p>Makes all files, including those in subfolders, usable by everyone who may use the share.</p> : <>
      {apps && <Note kind="warn">Apps may need their own owners and permissions here.</Note>}
      <div class="whose"><Field label="Owner"><Select value={x.owner ?? ""} set={owner => y({ owner })} of={who(n.data?.owners, entry?.owner)} /></Field><Field label="may"><Select aria-label="What the owner may do" value={x.own ?? ""} set={s => y({ own: s })} of={[...asNow, ...can]} /></Field>
        <Field label="Group"><Select value={x.group ?? ""} set={group => y({ group })} of={who(n.data?.groups, entry?.group)} /></Field><Field label="may"><Select aria-label="What the group may do" value={x.ours ?? ""} set={ours => y({ ours })} of={[...asNow, ...can]} /></Field>
        <span class="field">Everybody else</span><Field label="may"><Select aria-label="What everybody else may do" value={x.others ?? ""} set={others => y({ others })} of={[...asNow, ...can]} /></Field></div>
      {folder && <Check on={inside} set={deep}>Also everything in {paths.length === 1 ? "this folder" : "these folders"}</Check>}</>}
    <p class="small">{!v ? why ? "" : "Counting …" : own === "usual" || inside ? <>This is about {total(v.size)}.</> : `This is about ${things(paths)}.`}</p>{v && <Uses uses={v.uses} />}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !v}>{own === "usual" ? "Repair" : "Change"}</button></footer></div></Dialog>;
}

/** How something was before. */
export function Versions({ path, open, back }: { path: string; open: (v: T.FilesVersion) => void; back: (v: T.FilesVersion) => void }) {
  const g = useGet<T.FilesVersion[]>("/files/versions?path=" + q(path)), [all, show] = useState(false);
  if (!g.data) return <><Wrong error={g.error} />{!g.error && <p class="soft">Looking …</p>}</>;
  // Of files that didn't change between two snapshots, one is enough.
  const seen = new Set<string>(), l = g.data.filter(v => { if (v.kind !== "file") return true; const k = v.time + v.bytes; return !v.same && !seen.has(k) && !!seen.add(k); });
  return l.length === 0 ? <p class="soft">{g.data.length ? "It hasn't changed since the oldest snapshot." : "No snapshot has it. Snapshots are made on the page ZFS."}</p> : <ul class="former">{l.slice(0, all ? l.length : 8).map(v => <li key={v.path}><div><strong>{when(v.made ?? v.time) || v.snapshot}</strong><div class="small soft">{v.kind === "file" && `${bytes(v.bytes)} · `}{v.snapshot}</div></div><button type="button" class="quiet" onClick={() => open(v)}>{v.kind === "folder" ? "Open" : "Show"}</button>{base(v.path) === base(path) && <button type="button" class="quiet" onClick={() => back(v)}>Put back …</button>}</li>)}{l.length > 8 && !all && <li><button type="button" class="link" onClick={() => show(true)}>Show all {number(l.length)}</button></li>}</ul>;
}

export const failure = (e: unknown) => sentence((e as Refused).message);
