// The files on storage, for administrators: places, one folder or two beside each other, and
// what is known about one thing. Choosing works as on a computer, and also with the keyboard.
import type { Page } from "./main";
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { bytes, call, number, sentence, useGet, when } from "./api";
import { above, Amount, base, brief, called, Carry, failure, film, former, inWords, join, music, Name, picture, q, Remove, Rights, roots, same, Show, small, Twice, Uses, Versions, Words, words } from "./filebox";
import { Icon } from "./icons";
import { upload } from "./send";
import type * as T from "./types";
import { type Choosable, Card, Check, Dialog, Menu, Meter, Note, Select, Sides, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const here = () => { try { return decodeURIComponent(location.hash.slice(1)) || "/mnt"; } catch { return "/mnt"; } };
const leadTo = (p: string) => { location.hash = p.split("/").map(encodeURIComponent).join("/"); };
const keep = (key: string, usual: string) => { try { return localStorage.getItem(key) ?? usual; } catch { return usual; } }, put = (key: string, v: string) => { try { localStorage.setItem(key, v); } catch { /* private window */ } };
const does: Record<string, (x: string, to: string) => string> = { copy: (x, to) => `Copy ${x} to ${to}`, move: (x, to) => `Move ${x} to ${to}`, remove: x => `Remove ${x}`, count: x => `Count ${x}`, look: x => `Look at the rights of ${x}`, repair: x => `Repair the rights of ${x}`, rights: x => `Change the rights of ${x}`, pack: (x, to) => `Pack ${x} into ${to}`, unpack: (x, to) => `Unpack ${x} to ${to}` };
const what = (j: T.FilesJob) => (does[j.what] ?? (x => x))(j.from.length === 1 ? called(j.from[0]!) : `${j.from.length} things`, j.to ? brief(j.to) : "");
const faces: [RegExp, string][] = [[picture, "screens"], [film, "screens"], [music, "wave"], [/\.(zip|rar|7z|tar|gz|tgz|xz|bz2|zst)$/i, "archive"], [/\.(iso|img|qcow2|raw)$/i, "disk"], [/\.pdf$/i, "book"]];
const face = (e: T.FilesEntry, at: string) => e.kind === "folder" ? e.share ? at === "/mnt/user" ? "share" : "disk" : "folder" : e.kind === "link" ? "link" : faces.find(f => f[0].test(e.name))?.[1] ?? "note";

interface Sending { name: string; part: number; why?: string; stop?: () => void }
interface Sent { file: File; name: string }
/** What is open in front of the page. Names are whole paths. */
type Box = { kind: "keys" } | { kind: "folder" | "text"; at: string } | { kind: "rename" | "rights" | "remove" | "pack" | "words" | "show"; of: string[]; entry?: T.FilesEntry; all?: string[] } | { kind: "carry"; of: string[]; at: string; to?: string; move?: boolean; ask?: boolean } | { kind: "send"; at: string; files: Sent[]; twice: T.FilesTwice[] };
let dragged: string[] = []; // what is being dragged on this page

const copyPath = (p: string) => { navigator.clipboard?.writeText(p).catch(() => {}); };
const fetchIt = (paths: string[]) => { const a = document.createElement("a"); a.href = "/api/v1/files/content?" + paths.map(p => "path=" + q(p)).join("&"); a.download = ""; a.click(); };

export function Files({ me }: Page) {
  const [at, set] = useState(here()), [two, split] = useState<string>(), [side, turn] = useState(0), [tick, step] = useState(0), again = () => step(x => x + 1), [jobs, every] = useJobs(again), d = useDo();
  const [view, look] = useState(keep("files-view", "list")), [more, tell] = useState(keep("files-more", "1") === "1"), [picked, pick] = useState<[string, T.FilesEntry[]]>(["", []]), [box, open] = useState<Box>(), [sends, send] = useState<Sending[]>([]);
  useEffect(() => { const f = () => set(here()); addEventListener("hashchange", f); return () => removeEventListener("hashchange", f); }, []);
  if (me.role !== "admin" || !me.can.includes("shares:change")) return <Note>Only administrators can use this page.</Note>;
  const now = side && two ? two : at, go = (p: string, to = side) => { if (to && two !== undefined) split(p); else leadTo(p); };
  const done = () => { open(undefined); pick(["", []]); every(); again(); };

  /** Dropped things: on the same storage they move at once, unless there's something to decide. */
  const bring = (from: string[], to: string) => {
    from = from.filter(f => f !== to && above(f) !== to);
    if (!from.length || roots.includes(to) || to === "/mnt/user" || former(to)) return;
    if (from.some(former) || !from.every(f => same(f, to))) return open({ kind: "carry", of: from, at, to, ask: !from.some(former) });
    d.go(async () => {
      const v = await call<T.FilesBefore>("POST", "/files/before", { from, to });
      if (v.twice.length || v.late || v.uses.length) return open({ kind: "carry", of: from, at, to, move: true });
      await call("POST", "/files/jobs", { what: "move", from, to, clash: "skip" }); every();
    });
  };
  const give = async (files: Sent[], at: string, all = "", each: Record<string, string> = {}) => {
    open(undefined);
    files = files.filter(f => (each[f.name] ?? all) !== "skip");
    const note = (f: Sent, y: Partial<Sending>) => send(l => l.map(x => x.name === f.name ? { ...x, ...y } : x)), stops = new Map(files.map(f => [f, new AbortController()]));
    send(files.map(f => ({ name: f.name, part: 0, stop: () => stops.get(f)!.abort() })));
    const made = new Set<string>();
    for (const f of files) {
      if (stops.get(f)!.signal.aborted) { note(f, { why: word("It was stopped."), stop: undefined }); continue; }
      try {
        const way = f.name.split("/").slice(0, -1);
        for (let i = 0; i < way.length; i++) { const p = way.slice(0, i + 1).join("/"); if (!made.has(p)) { made.add(p); await call("POST", "/files/folder", { path: join(at, way.slice(0, i).join("/")), name: way[i]! }).catch(() => {}); } }
        await upload(`/files/upload?path=${q(join(at, f.name))}&clash=${each[f.name] ?? all}`, f.file, part => note(f, { part }), stops.get(f)!.signal); note(f, { part: 100, stop: undefined });
      } catch (e) { note(f, { why: failure(e), stop: undefined }); }
    }
    send(l => l.filter(x => x.why)); again();
  };
  /** Files from this computer. Those that are there already are asked about first. */
  const take = (files: Sent[], at: string) => d.go(async () => {
    const there = new Map<string, T.FilesEntry[]>(), twice: T.FilesTwice[] = [];
    for (const f of files) {
      const folder = above("/" + f.name) === "/" ? at : join(at, above("/" + f.name).slice(1));
      if (!there.has(folder)) there.set(folder, (await call<T.FilesView>("GET", "/files?path=" + q(folder)).catch(() => undefined))?.entries ?? []);
      const e = there.get(folder)!.find(e => e.name === base("/" + f.name));
      if (e) twice.push({ name: f.name, kind: "file", bytes: f.file.size, time: new Date(f.file.lastModified).toISOString(), there_kind: e.kind, there_bytes: e.bytes, there_time: e.time });
    }
    if (twice.length) open({ kind: "send", at, files, twice }); else give(files, at);
  });
  const act: Acts = { go, open, bring, take, unpack: (p, at) => d.go(async () => { await call("POST", "/files/jobs", { what: "unpack", from: [p], to: at, name: base(p).replace(/\.zip$/i, ""), clash: "both" }); every(); }) };
  const pane = (i: number, p: string) => <Pane key={i} at={p} go={p => go(p, i)} active={two !== undefined && side === i} wake={() => side !== i && turn(i)} view={view} tick={tick} act={act} alone={two === undefined} picked={l => pick([p, l])} close={two === undefined ? undefined : () => { if (i) split(undefined); else { leadTo(two); split(undefined); } turn(0); }} />;
  const [from, chosen] = picked;
  return <div class={"fm" + (two !== undefined ? " two" : "") + (more ? " more" : "")}>
    <Wrong error={d.error} />
    <div class="row fmtop"><PlacesMenu go={go} at={now} /><span class="far" /><Sides label="How it's shown" value={view} set={v => { look(v); put("files-view", v); }} of={[["list", word("List")], ["pictures", word("Pictures")]]} />
      <button type="button" aria-pressed={two !== undefined} onClick={() => { split(two === undefined ? at : undefined); turn(0); }}><Icon name="windows" size={16} />Two folders</button><button type="button" class="wideonly" onClick={() => open({ kind: "keys" })}><Icon name="keyboard" size={16} />Keys</button><button type="button" class="wideonly" aria-pressed={more} onClick={() => { tell(!more); put("files-more", more ? "0" : "1"); }}><Icon name="info" size={16} />Details</button></div>
    <Column at={now} go={go} bring={bring} />
    <div class="panes">{pane(0, at)}{two !== undefined && pane(1, two)}</div>
    {more && <aside class="detail" aria-label="Details">{chosen.length === 0 ? <p class="soft">Choose something to see more about it.</p> : chosen.length === 1 ? <About key={join(from, chosen[0]!.name)} path={join(from, chosen[0]!.name)} e={chosen[0]!} act={act} tick={tick} /> : <Several key={chosen.map(e => e.name).join()} at={from} list={chosen} />}</aside>}
    <div class="below"><Sends list={sends} set={send} /><Jobs jobs={jobs} again={every} /></div>
    {box?.kind === "folder" && <Name title="New folder" yes="Make it" close={() => open(undefined)} save={async name => { await call("POST", "/files/folder", { path: box.at, name }); again(); }} />}
    {box?.kind === "text" && <Name title="New text file" yes="Write it" old="notes.txt" close={() => open(undefined)} save={async name => setTimeout(() => open({ kind: "words", of: [join(box.at, name)], all: [] }))} />}
    {box?.kind === "rename" && <Name title={`Rename ${base(box.of[0]!)}`} yes="Rename" label="New name" old={base(box.of[0]!)} path={box.of[0]} close={() => open(undefined)} save={async name => { await call("POST", "/files/rename", { path: box.of[0], name }); again(); }} />}
    {box?.kind === "pack" && <Name title="Pack as a ZIP archive" yes="Pack" old={(box.of.length === 1 ? base(box.of[0]!) : base(above(box.of[0]!))) + ".zip"} close={() => open(undefined)} save={async name => { await call("POST", "/files/jobs", { what: "pack", from: box.of, to: above(box.of[0]!), name: /\.zip$/i.test(name) ? name : name + ".zip" }); every(); }} />}
    {box?.kind === "remove" && <Remove paths={box.of} close={() => open(undefined)} done={done} />}
    {box?.kind === "rights" && <Rights paths={box.of} entry={box.entry} close={() => open(undefined)} done={done} />}
    {box?.kind === "carry" && <Carry from={box.of} at={box.at} to={box.to} move={box.move} ask={box.ask} close={() => open(undefined)} done={done} />}
    {box?.kind === "words" && <Words key={box.of[0]} path={box.of[0]!} fresh={!!box.all} locked={!!former(box.of[0]!)} close={() => { open(undefined); again(); }} />}
    {box?.kind === "show" && <Show paths={box.all ?? box.of} at={box.of[0]!} close={() => open(undefined)} take={p => fetchIt([p])} />}
    {box?.kind === "keys" && <Keys close={() => open(undefined)} />}
    {box?.kind === "send" && <SendBox box={box} close={() => open(undefined)} go={(all, each) => give(box.files, box.at, all, each)} />}
  </div>;
}

interface Acts { go: (p: string) => void; open: (b?: Box) => void; bring: (from: string[], to: string) => void; take: (f: Sent[], at: string) => void; unpack: (p: string, at: string) => void }

function SendBox({ box, close, go }: { box: Extract<Box, { kind: "send" }>; close: () => void; go: (all: string, each: Record<string, string>) => void }) {
  const [all, setAll] = useState("skip"), [each, setEach] = useState<Record<string, string>>({});
  // What isn't there yet is always sent.
  const start = () => { const there = new Set(box.twice.map(t => t.name)); go("", Object.fromEntries(box.files.filter(f => there.has(f.name)).map(f => [f.name, each[f.name] ?? all]))); };
  return <Dialog wide title={`Send ${number(box.files.length)} ${box.files.length === 1 ? "file" : "files"} to ${called(box.at)}`} close={close} submit={start}><Twice list={box.twice} all={all} setAll={setAll} each={each} setEach={setEach} /><footer><button type="button" onClick={close}>Cancel</button><button class="main">Send</button></footer></Dialog>;
}

/** Files and whole folders that were dropped. */
async function dropped(t: DataTransfer): Promise<Sent[]> {
  const out: Sent[] = [], first = [...t.items].map(i => i.webkitGetAsEntry?.()).filter(Boolean) as FileSystemEntry[];
  if (!first.length) return [...t.files].map(file => ({ file, name: file.name }));
  const walk = async (e: FileSystemEntry, way: string): Promise<void> => {
    if (e.isFile) return new Promise((yes, no) => (e as FileSystemFileEntry).file(f => { out.push({ file: f, name: way + f.name }); yes(); }, no));
    const r = (e as FileSystemDirectoryEntry).createReader();
    for (;;) { const l = await new Promise<FileSystemEntry[]>((yes, no) => r.readEntries(yes, no)); if (!l.length) return; for (const x of l) await walk(x, way + e.name + "/"); }
  };
  for (const e of first) await walk(e, "");
  return out;
}

/** Where everything begins: shares, disks and pools. */
/** Folders pinned to the places. They're kept in this browser only. */
const pins = (): string[] => { try { const l = JSON.parse(keep("files-pins", "[]")); return Array.isArray(l) ? l.filter(x => typeof x === "string") : []; } catch { return []; } };
const pin = (p: string, on: boolean) => { put("files-pins", JSON.stringify(on ? [...pins().filter(x => x !== p), p] : pins().filter(x => x !== p))); dispatchEvent(new Event("files-pins")); };

function usePlaces(): [string, [string, string, string][]][] {
  const [mine, renew] = useState(pins());
  useEffect(() => { const f = () => renew(pins()); addEventListener("files-pins", f); return () => removeEventListener("files-pins", f); }, []);
  const top = useGet<T.FilesView>("/files?path=/mnt", 60), names = top.data?.entries.map(e => e.name) ?? [], disks = useGet<T.FilesView>(names.includes("disks") ? "/files?path=/mnt/disks" : null, 60), far = useGet<T.FilesView>(names.includes("remotes") ? "/files?path=/mnt/remotes" : null, 60);
  const own = names.filter(n => !["user", "user0", "disks", "remotes"].includes(n)), p = (path: string, icon: string): [string, string, string] => [path, called(path), icon];
  return ([
    [word("Pinned"), mine.map(x => [x, base(x), "star"])],
    [word("Storage"), [...names.includes("user") ? [p("/mnt/user", "share")] : [], ...own.filter(n => /^disk\d+$/.test(n)).map(n => p("/mnt/" + n, "disk")), ...own.filter(n => !/^disk\d+$/.test(n)).map(n => p("/mnt/" + n, "disks"))]],
    [word("Other drives"), (disks.data?.entries ?? []).filter(e => e.kind === "folder").map(e => p("/mnt/disks/" + e.name, "disk"))],
    [word("Other computers"), (far.data?.entries ?? []).filter(e => e.kind === "folder").map(e => p("/mnt/remotes/" + e.name, "globe"))],
  ] as [string, [string, string, string][]][]).filter(g => g[1].length);
}

function Column({ at, go, bring }: { at: string; go: (p: string) => void; bring: (from: string[], to: string) => void }) {
  const gs = usePlaces(), [over, hover] = useState("");
  return <nav class="column" aria-label="Places">{gs.map(([title, l], i) => <div key={title}><h3>{title}</h3><ul>{l.map(([p, name, icon]) => <li key={p}><button type="button" title={p} aria-current={p === at ? "page" : undefined} class={over === i + p ? "over" : ""} onClick={() => go(p)}
    onDragOver={e => { if (dragged.length && p !== "/mnt/user") { e.preventDefault(); hover(i + p); } }} onDragLeave={() => hover("")} onDrop={e => { e.preventDefault(); hover(""); bring(dragged, p); }}><Icon name={icon} size={17} /><span>{name}</span></button></li>)}</ul></div>)}</nav>;
}
/** The same on narrow screens. */
const PlacesMenu = ({ at, go }: { at: string; go: (p: string) => void }) => { const gs = usePlaces(); return <div class="narrowonly"><Menu label="Places" items={gs.flatMap(([, l]) => ["-" as const, ...l.map(([p, name, icon]): Choosable => [name, () => go(p), icon])])} /></div>; };

/** One folder. */
function Pane({ at, go, active, wake, alone, view, tick, act, picked, close }: { at: string; go: (p: string) => void; active: boolean; wake: () => void; alone: boolean; view: string; tick: number; act: Acts; picked: (l: T.FilesEntry[]) => void; close?: () => void }) {
  const g = useGet<T.FilesView>("/files?path=" + q(at), 15), [chosen, choose] = useState<string[]>([]), [cursor, point] = useState<string>(), anchor = useRef<string>(), [by, sort] = useState<"name" | "bytes" | "time">("name"), [back, turn] = useState(false), [text, look] = useState(""), [all, hidden] = useState(false), [over, hover] = useState<string>(), [pop, menu] = useState<{ x: number; y: number }>(), [most, show] = useState(400);
  const [ask, find] = useState(false), [hits, found] = useState<T.FilesEntry[]>(), input = useRef<HTMLInputElement>(null), list = useRef<HTMLDivElement>(null), typed = useRef({ at: 0, s: "" });
  const was = useRef(at), cameFrom = useRef<string>();
  useEffect(() => { choose([]); point(undefined); look(""); find(false); found(undefined); show(400); anchor.current = undefined; cameFrom.current = was.current.startsWith(at + "/") ? was.current.slice(at.length + 1).split("/")[0] : undefined; was.current = at; }, [at]);
  useEffect(() => { if (tick) g.again(); }, [tick]);
  const v = g.data?.path === at ? g.data : undefined, old = former(at), only = roots.includes(at), shares = at === "/mnt/user", loose = !only && !shares && !old, places = at.split("/").slice(1), user = (at + "/").startsWith("/mnt/user/");
  const rows = useMemo(() => (hits ?? v?.entries ?? []).filter(e => (all || hits || !e.name.startsWith(".")) && e.name.toLowerCase().includes(text.toLowerCase())).sort((a, b) => {
    const f = +(b.kind === "folder") - +(a.kind === "folder"), n = a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
    return f || (back ? -1 : 1) * (by === "bytes" ? a.bytes - b.bytes || n : by === "time" ? +new Date(a.time) - +new Date(b.time) || n : n);
  }), [hits, v, all, text, by, back]), shown = rows.slice(0, most), secret = (v?.entries ?? []).filter(e => e.name.startsWith(".")).length;
  const set = (l: string[]) => { choose(l); picked(rows.filter(e => l.includes(e.name))); wake(); };
  const whole = (names: string[]) => names.map(n => join(at, n)), one = chosen.length === 1 ? rows.find(e => e.name === chosen[0]) : undefined;
  const open = (e: T.FilesEntry) => {
    const p = join(at, e.name);
    if (e.kind === "folder") return go(p);
    if (e.kind !== "file") return;
    if (picture.test(e.name)) return act.open({ kind: "show", of: [p], all: whole(rows.filter(x => x.kind === "file" && picture.test(x.name)).map(x => x.name)) });
    if (film.test(e.name) || music.test(e.name)) return act.open({ kind: "show", of: [p], all: whole(rows.filter(x => x.kind === "file" && (film.test(e.name) ? film : music).test(x.name)).map(x => x.name)) });
    if (/\.pdf$/i.test(e.name)) return void window.open("/api/v1/files/show?path=" + q(p), "_blank", "noopener");
    if (words.test(e.name) && e.bytes < 900 << 10) return act.open({ kind: "words", of: [p] });
    fetchIt([p]);
  };
  /** What can be done with the chosen ones. The same for the buttons, the menu and the keys. */
  const items = (names: string[]): Choosable[] => {
    const l = rows.filter(e => names.includes(e.name)), e = l.length === 1 ? l[0] : undefined, of = whole(names);
    if (!l.length) return [loose && [word("New folder …"), () => act.open({ kind: "folder", at }), "folder"], loose && [word("New text file …"), () => act.open({ kind: "text", at }), "note"], loose && [word("Send files here …"), () => input.current?.click(), "up"], "-", [word("Look again"), g.again, "restart"], !only && !shares && [pins().includes(at) ? word("Unpin this folder") : word("Pin this folder"), () => pin(at, !pins().includes(at)), "star"], !only && [word("Copy its path"), () => copyPath(at), "copy"], rows.length > 0 && !only && [word("Choose all"), () => set(rows.map(x => x.name)), "check"]];
    if (only) return [e && [word("Open"), () => open(e), "folder"]];
    return [e && e.kind !== "other" && e.kind !== "link" && [word("Open"), () => open(e), face(e, at)], hits && e && [word("Open its folder"), () => go(above(of[0]!)), "folder"], e?.kind === "file" && e.bytes < 900 << 10 && !words.test(e.name) && !old && [word("Edit its text …"), () => act.open({ kind: "words", of }), "note"], [word("Download"), () => fetchIt(of), "down"], e && [word("Copy its path"), () => copyPath(of[0]!), "copy"], e?.kind === "folder" && !hits && [pins().includes(of[0]!) ? word("Unpin") : word("Pin to places"), () => pin(of[0]!, !pins().includes(of[0]!)), "star"], "-",
      [word("Copy …"), () => act.open({ kind: "carry", of, at }), "arrow"], loose && [word("Move …"), () => act.open({ kind: "carry", of, at, move: true }), "move"], loose && e && [word("Rename …"), () => act.open({ kind: "rename", of }), "script"], "-",
      loose && e?.kind === "file" && /\.zip$/i.test(e.name) && [word("Unpack"), () => act.unpack(of[0]!, above(of[0]!)), "archive"], loose && [word("Pack as ZIP …"), () => act.open({ kind: "pack", of }), "archive"], !old && [word("Owner and rights …"), () => act.open({ kind: "rights", of, entry: e }), "users"], "-",
      loose && [word("Remove …"), () => act.open({ kind: "remove", of }), "trash"]];
  };
  const pick = (e: { shiftKey: boolean; metaKey: boolean; ctrlKey: boolean }, name: string) => {
    point(name);
    if (e.shiftKey && anchor.current) { const a = rows.findIndex(x => x.name === anchor.current), b = rows.findIndex(x => x.name === name); if (a >= 0) return set(rows.slice(Math.min(a, b), Math.max(a, b) + 1).map(x => x.name)); }
    anchor.current = name;
    set(e.metaKey || e.ctrlKey ? chosen.includes(name) ? chosen.filter(x => x !== name) : [...chosen, name] : [name]);
  };
  const keys = (e: KeyboardEvent) => {
    if ((e.target as HTMLElement).closest("input, select, textarea, .menu")) return;
    const i = rows.findIndex(x => x.name === cursor), wide = view === "pictures" ? Math.max(1, across(list.current)) : 1, to = ({ ArrowDown: wide, ArrowUp: -wide, ArrowRight: wide > 1 ? 1 : 0, ArrowLeft: wide > 1 ? -1 : 0, PageDown: 15, PageUp: -15, Home: -1e6, End: 1e6 } as Record<string, number>)[e.key], stop = () => e.preventDefault();
    if (to && !e.altKey && rows.length) { stop(); const n = i < 0 ? 0 : Math.min(shown.length - 1, Math.max(0, i + to)); pick({ shiftKey: e.shiftKey, metaKey: false, ctrlKey: false }, rows[n]!.name); }
    else if (e.key === "Backspace" || e.altKey && e.key === "ArrowUp") { stop(); if (at !== "/mnt") go(above(at)); }
    else if (e.key === "Enter" && one) { stop(); open(one); }
    else if (e.key === "Delete" && loose && chosen.length) { stop(); act.open({ kind: "remove", of: whole(chosen) }); }
    else if (e.key === "F2" && loose && one) { stop(); act.open({ kind: "rename", of: whole(chosen) }); }
    else if (e.key === " " && cursor) { stop(); set(chosen.includes(cursor) ? chosen.filter(x => x !== cursor) : [...chosen, cursor]); }
    else if (e.key.toLowerCase() === "a" && (e.metaKey || e.ctrlKey) && !only) { stop(); set(rows.map(x => x.name)); }
    else if (e.key === "Escape" && chosen.length) set([]);
    else if (e.key === "?") { stop(); act.open({ kind: "keys" }); }
    else if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) { const t = typed.current, now = Date.now(); t.s = now - t.at < 900 ? t.s + e.key.toLowerCase() : e.key.toLowerCase(); t.at = now; const x = shown.find(x => x.name.toLowerCase().startsWith(t.s)); if (x) pick({ shiftKey: false, metaKey: false, ctrlKey: false }, x.name); }
  };
  // Back in a folder, the one that was open is where one goes on, as in a file manager.
  useLayoutEffect(() => { const b = cameFrom.current; if (!b || !v || !rows.some(x => x.name === b)) return; cameFrom.current = undefined; point(b); anchor.current = b; list.current?.querySelector<HTMLElement>(`[data-n="${CSS.escape(b)}"]`)?.scrollIntoView({ block: "center" }); }, [v, rows]);
  useLayoutEffect(() => { if (cursor && list.current?.contains(document.activeElement)) { const x = list.current.querySelector<HTMLElement>(`[data-n="${CSS.escape(cursor)}"]`); x?.focus({ preventScroll: true }); x?.scrollIntoView({ block: "nearest" }); } }, [cursor]);
  const coarse = matchMedia("(pointer: coarse)").matches, take = async (t: DataTransfer) => { const l = await dropped(t); if (l.length) act.take(l, at); };
  const drop = (to: string) => ({
    onDragOver: (e: DragEvent) => { if (dragged.length ? !dragged.includes(to) : e.dataTransfer?.types.includes("Files") && to === at) { e.preventDefault(); e.stopPropagation(); hover(to); } },
    onDragLeave: (e: DragEvent) => { if (!(e.currentTarget as Node).contains(e.relatedTarget as Node)) hover(undefined); },
    onDrop: (e: DragEvent) => { e.preventDefault(); e.stopPropagation(); hover(undefined); if (dragged.length) act.bring(dragged, to); else if (e.dataTransfer?.files.length && to === at) take(e.dataTransfer); },
  });
  const line = (e: T.FilesEntry) => { const p = join(at, e.name), into = e.kind === "folder" && !old && !only; return {
    "data-n": e.name, tabIndex: e.name === cursor || !cursor && e === shown[0] ? 0 : -1, "aria-selected": chosen.includes(e.name), class: (chosen.includes(e.name) ? "on" : "") + (over === p ? " over" : ""), draggable: !only && !shares,
    onClick: (x: MouseEvent) => { if ((x.target as HTMLElement).closest("input, .menu")) return; if (coarse && (x.target as HTMLElement).closest(".its")) return open(e); if (x.shiftKey) getSelection()?.removeAllRanges(); pick(x, e.name); }, onDblClick: (x: MouseEvent) => { if (!(x.target as HTMLElement).closest("input, .menu")) open(e); },
    onContextMenu: (x: MouseEvent) => { x.preventDefault(); x.stopPropagation(); if (!chosen.includes(e.name)) { anchor.current = e.name; point(e.name); set([e.name]); } menu({ x: x.clientX, y: x.clientY }); },
    onDragStart: (x: DragEvent) => { const l = chosen.includes(e.name) ? chosen : [e.name]; if (!chosen.includes(e.name)) set(l); dragged = whole(l); x.dataTransfer!.setData("text/plain", dragged.join("\n")); x.dataTransfer!.effectAllowed = "copyMove"; }, onDragEnd: () => { dragged = []; hover(undefined); }, ...into ? drop(p) : {},
  }; };
  const tick1 = (e: T.FilesEntry) => !only && <input type="checkbox" tabIndex={-1} aria-label={`Choose ${e.name}`} checked={chosen.includes(e.name)} onChange={() => { anchor.current = e.name; point(e.name); set(chosen.includes(e.name) ? chosen.filter(x => x !== e.name) : [...chosen, e.name]); }} />;
  const head = (k: typeof by, title: string, right = false) => <th class={right ? "n" : ""} aria-sort={by === k ? back ? "descending" : "ascending" : undefined}><button type="button" class="link" onClick={() => { turn(by === k && !back); sort(k); }}>{title}{by === k && <Icon name={back ? "down" : "up"} size={13} thick={2.2} />}</button></th>;
  const label = (e: T.FilesEntry) => only ? called(join(at, e.name)) : hits ? base("/" + e.name) : e.name, name = (e: T.FilesEntry) => <><span class="its">{label(e)}</span>{e.to && <span class="small soft"> leads to {e.to}</span>}{hits && e.name.includes("/") && <div class="small soft wraps">{above("/" + e.name).slice(1).replace(/\//g, " / ")}</div>}</>;
  const n = chosen.length, acts = items(chosen), quick = acts.filter((x): x is [string, () => void, string?] => Array.isArray(x) && [word("Download"), word("Copy …"), word("Move …"), word("Rename …"), word("Remove …")].includes(x[0]));
  return <section class={"pane" + (active ? " active" : "") + (over === at ? " drop" : "")} aria-label={called(at)} onMouseDown={wake} onFocusIn={wake} {...loose ? drop(at) : {}}>
    <div class="row crumbline"><nav class="crumbs" aria-label="Where you are">{places.map((_, i) => { const p = "/" + places.slice(0, i + 1).join("/"); return <span key={p}>{i > 0 && <span class="soft" aria-hidden="true"> / </span>}{p === at ? <strong aria-current="page">{called(p)}</strong> : <button type="button" class="link" onClick={() => go(p)}>{called(p)}</button>}</span>; })}</nav>
      <span class="far" />{v?.free_bytes ? <span class="soft small nowrap">{bytes(v.free_bytes)} free</span> : null}{close && <button type="button" class="quiet" aria-label="Close this folder" title="Close this folder" onClick={close}><Icon name="cross" size={16} thick={2.2} /></button>}</div>
    {old && <Note>This is how it was in the snapshot <strong>{old}</strong>. Nothing can be changed here, but everything can be copied out of it.</Note>}<Wrong error={g.error} />
    {n === 0 || only ? <div class="row tools">{loose && <><Menu label="New" items={[[word("Folder …"), () => act.open({ kind: "folder", at }), "folder"], [word("Text file …"), () => act.open({ kind: "text", at }), "note"]]} /><button type="button" onClick={() => input.current?.click()}><Icon name="up" size={16} />Send files</button></>}
        <Text class="short" value={text} set={look} placeholder="Show only names with …" aria-label="Show only names with this text" />{!only && <button type="button" aria-pressed={ask} onClick={() => { find(!ask); found(undefined); }}><Icon name="search" size={16} />Search below</button>}{secret > 0 && !only && !hits && <Check on={all} set={hidden}>Hidden ones ({number(secret)})</Check>}</div>
      : <div class="row tools chosen" role="group" aria-label="What to do with the chosen ones"><strong class="wraps">{n === 1 ? base("/" + chosen[0]!) : `${number(n)} chosen`}</strong>{quick.map(([t, f, i]) => <button type="button" key={t} class={t === word("Remove …") ? "danger" : ""} onClick={f}><Icon name={i!} size={16} /><span>{t}</span></button>)}<Menu label="More" items={acts.filter(x => !quick.includes(x as never))} /><button type="button" class="quiet" aria-label="Choose none" title="Choose none" onClick={() => set([])}><Icon name="cross" size={16} thick={2.2} /></button></div>}
    <input ref={input} type="file" multiple hidden aria-label="Files to send" onChange={e => { const f = [...e.currentTarget.files ?? []]; e.currentTarget.value = ""; if (f.length) act.take(f.map(file => ({ file, name: file.name })), at); }} />
    {ask && <Search at={at} found={found} close={() => { find(false); found(undefined); }} />}
    <div ref={list} class="listing" onKeyDown={keys} onContextMenu={e => { e.preventDefault(); set([]); menu({ x: e.clientX, y: e.clientY }); }} onClick={e => { if (e.target === e.currentTarget) set([]); }}>{!v && !hits ? <div class="in soft">{g.error ? "Nothing can be shown." : "Looking …"}</div> : !rows.length ? <div class="in soft">{hits ? ask ? "Nothing was found so far." : "" : text ? "Nothing here has such a name." : only ? "No storage is open." : "This folder is empty."}{loose && !text && !hits && " You can drop files here."}</div>
      : view === "pictures" ? <div class="thumbs" role="listbox" aria-multiselectable="true" aria-label={called(at)}>{shown.map(e => <div key={e.name} role="option" {...line(e)}><div class="face"><Face e={e} at={at} /></div>{tick1(e)}<div class="name">{name(e)}</div></div>)}</div>
        : <table class="files" role="grid" aria-multiselectable="true"><thead><tr>{!only && <th class="pick"><input type="checkbox" aria-label="Choose all" checked={n > 0 && n === rows.length} onChange={e => set(e.currentTarget.checked ? rows.map(x => x.name) : [])} /></th>}{head("name", word("Name"))}{!only && <>{head("bytes", word("Size"), true)}{head("time", word("Changed"))}{user && alone && !hits && <th class="extra">On</th>}</>}<th /></tr></thead>
          <tbody>{shown.map(e => <tr key={e.name} {...line(e)}>{!only && <td class="pick">{tick1(e)}</td>}<td class="name"><span class="what"><Icon name={face(e, at)} size={18} /><span>{name(e)}</span></span></td>{!only && <><td class="n nowrap">{e.kind === "file" ? bytes(e.bytes) : ""}</td><td class="small nowrap">{when(e.time)}</td>{user && alone && !hits && <td class="small extra">{e.on ? called("/mnt/" + e.on) : ""}</td>}</>}<td class="act">{!only && <Menu dots label={`What to do with ${e.name}`} items={items([e.name])} />}</td></tr>)}</tbody></table>}
      {rows.length > most && <p class="in"><button type="button" onClick={() => show(most + 1000)}>Show more ({number(rows.length - most)})</button></p>}</div>
    {v?.more && !hits ? <p class="small soft">{number(v.more)} others aren't shown, because this folder is so large.</p> : null}
    {pop && <Popup at={pop} items={items(chosen)} close={() => { menu(undefined); list.current?.querySelector<HTMLElement>("[tabindex='0']")?.focus({ preventScroll: true }); }} />}
  </section>;
}
/** How many tiles are beside each other. */
const across = (box: HTMLElement | null) => { const l = [...box?.querySelectorAll<HTMLElement>("[data-n]") ?? []], y = l[0]?.offsetTop; const i = l.findIndex(x => x.offsetTop !== y); return i < 0 ? l.length : i; };

function Face({ e, at }: { e: T.FilesEntry; at: string }) {
  const [bad, fail] = useState(false);
  return e.kind === "file" && !bad && (small.test(e.name) || picture.test(e.name) && e.bytes < 3e6) ? <img loading="lazy" alt="" draggable={false} src={`/api/v1/files/${small.test(e.name) ? "small" : "picture"}?path=${q(join(at, e.name))}`} onError={() => fail(true)} /> : <Icon name={face(e, at)} size={46} thick={1.2} />;
}

/** The menu that a right click opens. */
function Popup({ at, items, close }: { at: { x: number; y: number }; items: Choosable[]; close: () => void }) {
  const box = useRef<HTMLDivElement>(null), l = items.filter(Boolean).filter((x, i, l) => x !== "-" || i > 0 && i < l.length - 1 && l[i + 1] !== "-") as ("-" | [string, () => void, string?])[];
  useLayoutEffect(() => { const b = box.current!, r = b.getBoundingClientRect(); b.style.left = Math.max(8, Math.min(at.x, innerWidth - r.width - 8)) + "px"; b.style.top = Math.max(8, Math.min(at.y, innerHeight - r.height - 40)) + "px"; b.querySelector("button")?.focus(); }, [at.x, at.y]);
  useEffect(() => {
    const away = (e: Event) => { if (e.type === "scroll" || !box.current?.contains(e.target as Node)) close(); };
    for (const t of ["mousedown", "scroll"]) addEventListener(t, away, true);
    return () => { for (const t of ["mousedown", "scroll"]) removeEventListener(t, away, true); };
  });
  const keys = (e: KeyboardEvent) => { e.stopPropagation(); const all = [...box.current!.querySelectorAll("button")], i = all.indexOf(document.activeElement as HTMLButtonElement); if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); close(); } else if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); all[(i + (e.key === "ArrowDown" ? 1 : all.length - 1)) % all.length]?.focus(); } };
  return l.length ? <div class="menu popup" ref={box} onKeyDown={keys} onContextMenu={e => e.preventDefault()}><div role="menu">{l.map((x, i) => x === "-" ? <hr key={i} /> : <button type="button" role="menuitem" key={x[0]} onClick={() => { close(); x[1](); }}>{x[2] && <Icon name={x[2]} size={18} thick={2} />}{x[0]}</button>)}</div></div> : null;
}

const day = 86400e3;
/** Looks below a folder. What is found comes in while it's still looking. */
function Search({ at, found, close }: { at: string; found: (l?: T.FilesEntry[]) => void; close: () => void }) {
  const [name, set] = useState(""), [kind, pick] = useState(""), [size, big] = useState(""), [time, late] = useState(""), [now, tell] = useState<T.FilesHits>(), d = useDo(), run = useRef(0), [n, count] = useState(0);
  const stop = () => { run.current++; if (now?.busy) call("POST", `/files/find/${now.id}/stop`).catch(() => {}); tell(x => x && { ...x, busy: false, why: x.busy ? "stopped" : x.why }); };
  useEffect(() => () => { run.current++; }, []);
  const start = () => d.go(async () => {
    const me = ++run.current, [least, most] = ({ big: [1e8, 0], huge: [1e9, 0], giant: [1e10, 0], tiny: [0, 1e6] } as Record<string, [number, number]>)[size] ?? [0, 0], ago = (n: number) => new Date(Date.now() - n * day).toISOString();
    if (now?.busy) call("POST", `/files/find/${now.id}/stop`).catch(() => {});
    let h = await call<T.FilesHits>("POST", "/files/find", { path: at, name: name.trim(), kind, ...least ? { least_bytes: least } : {}, ...most ? { most_bytes: most } : {}, ...time.startsWith("-") ? { until: ago(+time.slice(1)) } : time ? { since: ago(+time) } : {} });
    const list: T.FilesEntry[] = [];
    const add = () => { list.push(...h.list.map(x => ({ name: x.path.slice(at.length + 1), kind: x.kind, bytes: x.bytes, time: x.time, owner: "", group: "", mode: "" }))); found([...list]); tell(h); count(list.length); };
    add();
    void (async () => { try { while (h.busy && run.current === me) { await new Promise(r => setTimeout(r, 700)); if (run.current !== me) return; h = await call<T.FilesHits>("GET", `/files/find/${h.id}?from=${list.length}`); if (run.current === me) add(); } } catch { if (run.current === me) tell({ ...h, busy: false, why: "the server didn't answer any more" }); } })();
  });
  return <form class="lookfor" role="search" onSubmit={e => { e.preventDefault(); start(); }}><Wrong error={d.error} /><div class="row"><Text autofocus value={name} set={set} placeholder="Words in the name, or *.mkv" aria-label="Words in the name" />
    <Select aria-label="Kind" value={kind} set={pick} of={[["", word("any kind")], ["folder", word("folders")], ["picture", word("pictures")], ["film", word("films")], ["music", word("music")], ["text", word("documents")], ["archive", word("archives")]]} /><Select aria-label="Size" value={size} set={big} of={[["", word("any size")], ["tiny", word("less than 1 MB")], ["big", word("more than 100 MB")], ["huge", word("more than 1 GB")], ["giant", word("more than 10 GB")]]} /><Select aria-label="When it was changed" value={time} set={late} of={[["", word("changed at any time")], ["1", word("in the last day")], ["7", word("in the last week")], ["31", word("in the last month")], ["366", word("in the last year")], ["-366", word("more than a year ago")], ["-1830", word("more than five years ago")]]} />
    {now?.busy ? <button type="button" onClick={stop}>Stop</button> : <button class="main" disabled={d.busy || !name.trim() && !kind && !size && !time}>Search</button>}<button type="button" class="quiet" onClick={() => { stop(); close(); }}>Close</button></div>
    {now && <p class="small soft" role="status">{now.busy ? "Looking …" : now.why && now.why !== "stopped" ? sentence(now.why) : now.full ? "There are too many, so it stopped. Say more about what you look for." : now.why ? "Stopped." : "Done."} {number(n)} found, {number(now.seen)} looked at.</p>}</form>;
}

const Fact = ({ name, children }: { name: string; children: ComponentChildren }) => <><dt>{name}</dt><dd>{children}</dd></>;

/** Everything about one thing. */
function About({ path, e, act, tick }: { path: string; e: T.FilesEntry; act: Acts; tick: number }) {
  const place = roots.includes(above(path)), g = useGet<T.FilesDetail>(place ? null : "/files/detail?path=" + q(path)), [size, see] = useState<T.FilesSize>(), [past, look] = useState(false), d = useDo(), v = g.data, x = v?.entry ?? e, old = former(path);
  useEffect(() => { if (tick) g.again(); }, [tick]);
  if (place) return <><h3 class="wraps">{called(path)}</h3><p class="soft small">{path}</p></>;
  return <><div class="face"><Face e={{ ...e, name: base(path) }} at={above(path)} /></div><h3 class="wraps">{base(path)}</h3><Wrong error={g.error ?? d.error} />{v && <Uses uses={v.uses} />}
    <dl class="facts"><Fact name="Size">{e.kind === "file" ? bytes(e.bytes) : e.kind !== "folder" ? "–" : size ? <Amount size={size} /> : <button type="button" class="link" disabled={d.busy} onClick={() => d.go(async () => see((await call<T.FilesBefore>("POST", "/files/before", { from: [path] })).size))}>{d.busy ? "Counting …" : "Count what is in it"}</button>}</Fact>
      <Fact name="Changed">{when(x.time)}</Fact>{x.to && <Fact name="Leads to">{x.to}</Fact>}{v && v.on.length > 0 && <Fact name="On">{v.on.map(p => called("/mnt/" + p)).join(", ")}</Fact>}
      {v && <><Fact name="Owner">{x.owner}: {inWords(x.mode.slice(0, 3))}</Fact><Fact name="Group">{x.group}: {inWords(x.mode.slice(3, 6))}</Fact><Fact name="Others">{inWords(x.mode.slice(6, 9))}</Fact></>}</dl>
    {v && !old && x.kind !== "link" && <button type="button" onClick={() => act.open({ kind: "rights", of: [path], entry: x })}>Owner and rights …</button>}
    {!old && x.kind !== "link" && <div class="past"><h4>Versions before</h4>{past ? <Versions path={path} open={v => v.kind === "folder" ? act.go(v.path) : picture.test(v.path) || film.test(v.path) || music.test(v.path) ? act.open({ kind: "show", of: [v.path] }) : words.test(base(v.path)) && v.bytes < 900 << 10 ? act.open({ kind: "words", of: [v.path] }) : fetchIt([v.path])} back={v => act.open({ kind: "carry", of: [v.path], at: above(path), to: above(path) })} /> : <button type="button" class="link" onClick={() => look(true)}>Look in the snapshots</button>}</div>}</>;
}

function Several({ at, list }: { at: string; list: T.FilesEntry[] }) {
  const [size, see] = useState<T.FilesSize>(), d = useDo(), folders = list.some(e => e.kind === "folder");
  return <><h3>{number(list.length)} chosen</h3><Wrong error={d.error} /><p>{size ? <Amount size={size} /> : <>{bytes(list.reduce((n, e) => n + (e.kind === "file" ? e.bytes : 0), 0))} in files{folders && <>, and what is in the folders. <button type="button" class="link" disabled={d.busy} onClick={() => d.go(async () => see((await call<T.FilesBefore>("POST", "/files/before", { from: list.map(e => join(at, e.name)) })).size))}>{d.busy ? "Counting …" : "Count it"}</button></>}</>}</p></>;
}

/** The work in the background. It's asked for more often while something is going on. */
function useJobs(ended: () => void): [T.FilesJob[], () => void] {
  const [busy, set] = useState(false), g = useGet<T.FilesJob[]>("/files/jobs", busy ? 1 : 10), now = !!g.data?.some(j => !j.ended);
  useEffect(() => { if (busy && !now) ended(); set(now); }, [now, g.data]);
  return [g.data ?? [], () => { set(true); g.again(); }];
}

const Sends = ({ list, set }: { list: Sending[]; set: (f: (l: Sending[]) => Sending[]) => void }) => list.length === 0 ? null : <Card title={`Sending ${number(list.length)} ${list.length === 1 ? "file" : "files"}`}><div class="stack tall">{[...list].sort((a, b) => +!!b.why - +!!a.why || +(b.part > 0) - +(a.part > 0)).slice(0, 12).map(s => <div key={s.name} class="row"><span class="wraps">{s.name}</span>{s.why ? <><span class="small bad">{s.why}</span><button type="button" class="quiet" onClick={() => set(l => l.filter(x => x !== s))}>All right</button></> : <><div class="far"><Meter part={s.part} label={`Progress of ${s.name}`} /></div><span class="num small">{Math.floor(s.part)}%</span>{s.stop && <button type="button" class="quiet" onClick={s.stop}>Stop</button>}</>}</div>)}</div></Card>;

function Jobs({ jobs, again }: { jobs: T.FilesJob[]; again: () => void }) {
  const d = useDo(), [away, hide] = useState<string[]>([]), list = jobs.filter(j => !away.includes(j.id) && (!j.ended || Date.now() - +new Date(j.ended) < 15 * 60000)), stop = (j: T.FilesJob) => d.go(async () => { await call("POST", `/files/jobs/${j.id}/stop`); again(); });
  if (!list.length) return null;
  return <Card title="In the background"><div class="stack tall"><Wrong error={d.error} />{list.map(j => <div key={j.id} class="job"><div class="row"><strong class="wraps">{what(j)}</strong>{j.state === "running" ? <button type="button" class="quiet" disabled={d.busy} onClick={() => stop(j)}>Stop</button> : j.state === "waiting" ? <><Tag>waiting</Tag><button type="button" class="quiet" onClick={() => stop(j)}>Don't do it</button></> : <button type="button" class="quiet" onClick={() => hide([...away, j.id])}>All right</button>}</div>
    {j.state === "running" && <><Meter part={j.all_bytes ? 100 * j.bytes / j.all_bytes : j.all_files ? 100 * j.files / j.all_files : 0} label={`Progress: ${what(j)}`} /><div class="small soft wraps">{number(j.files)} of {number(j.all_files)}{j.all_bytes ? `, ${bytes(j.bytes)} of ${bytes(j.all_bytes)}` : ""}{j.now && ` · ${j.now}`}</div></>}
    {j.ended && <div class="small"><Result j={j} /></div>}</div>)}</div></Card>;
}

const Result = ({ j }: { j: T.FilesJob }) => <>{j.state === "stopped" ? <span class="warn">{sentence(j.why || word("stopped"))} {number(j.files)} of {number(j.all_files)} were done. </span> : j.what === "count" ? `${number(j.files)} files and folders, ${bytes(j.bytes)}. ` : j.what === "look" ? j.changed ? `${number(j.changed)} of ${number(j.files)} have other owners or rights. ` : `All ${number(j.files)} are as they should be. ` : j.what === "repair" || j.what === "rights" ? `${number(j.changed)} were changed. ` : <span class="good">Done: {number(j.files - j.skipped)}{j.bytes ? `, ${bytes(j.bytes)}` : ""}. </span>}
  {j.skipped > 0 && `${number(j.skipped)} were there already and were left out. `}{j.bad > 0 && <details><summary class="bad">{number(j.bad)} didn't work</summary><ul>{j.problems.map(p => <li key={p} class="wraps">{p}</li>)}</ul></details>}</>;

/** The keys that work in a folder. */
const Keys = ({ close }: { close: () => void }) => <Dialog title="Keys" close={close}><table><tbody>
  {([["↑ ↓ ← →", "Go to the next one"], ["Shift + ↑ ↓", "Choose several in a row"], ["Ctrl or ⌘ + click", "Choose one more, or one less"], ["Space", "Choose it, or not"], ["Ctrl or ⌘ + A", "Choose all"], ["Enter", "Open"], ["Backspace, Alt + ↑", "Go up one folder"],
    ["F2", "Rename"], ["Delete", "Remove …"], ["Escape", "Choose none"], ["Letters", "Go to a name that begins with them"], ["?", "Show these keys"]] as [string, string][]).map(([k, t]) => <tr key={k}><td class="nowrap"><kbd>{k}</kbd></td><td>{word(t)}</td></tr>)}</tbody></table></Dialog>;
