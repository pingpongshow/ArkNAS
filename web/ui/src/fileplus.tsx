// More for the files: tabs, typing a path, choosing by a pattern, what is in an archive, files
// that are there twice, who may use a folder over the network, and how fast work goes.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { bytes, call, number, useGet, when } from "./api";
import { above, base, brief, called, join, q } from "./filebox";
import { Icon } from "./icons";
import { address } from "./share";
import type * as T from "./types";
import { Dialog, Field, Link, Note, Select, Sides, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const archiveEnd = /\.(zip|7z|rar|tar|tar\.gz|tgz|tar\.bz2|tbz2?|tar\.xz|txz|tar\.zst|tzst|tar\.lz4|iso|cab|cpio|xar)$/i;
/** Archives that can be looked into and unpacked. */
export const archive = (name: string) => archiveEnd.test(name) && !/^\.[^.]+$/.test(name);
/** The name without the end that says what kind of archive it is. */
export const archiveBase = (name: string) => name.replace(archiveEnd, "") || name;

/** Kinds of archives that can be made. */
export const packKinds: [string, string][] = [[".zip", "ZIP"], [".7z", "7z"], [".tar.gz", "tar.gz"], [".tar.xz", "tar.xz"], [".tar.zst", "tar.zst"], [".tar", "tar"]];

/** Packs into an archive: a name, and which kind. */
export function Pack({ of, close, done }: { of: string[]; close: () => void; done: (j: T.FilesJob) => void }) {
  const first = of.length === 1 ? base(of[0]!) : base(above(of[0]!)), [kind, choose] = useState(() => localStorage.getItem("files-pack") ?? ".zip"), [name, set] = useState(archiveBase(first)), d = useDo();
  return <Dialog title="Pack as an archive" close={close} submit={() => d.go(async () => { try { localStorage.setItem("files-pack", kind); } catch { /* private window */ } done(await call<T.FilesJob>("POST", "/files/jobs", { what: "pack", from: of, to: above(of[0]!), name: name.trim() + kind })); close(); })}><div class="stack"><Wrong error={d.error} />
    <Field label="Name"><div class="row nowrap"><Text value={name} set={set} autofocus required /><span class="soft">{kind}</span></div></Field>
    <Field label="Kind"><Select value={kind} set={choose} of={packKinds} /></Field>
    <p class="small soft">{kind === ".zip" ? "Every computer can open ZIP archives." : kind === ".7z" ? "7z archives are smaller, but need a program such as 7-Zip on Windows." : kind === ".tar" ? "tar keeps files as they are, without making them smaller." : "This is usual on Linux and Macs, and smaller than ZIP."}</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !name.trim()}>Pack</button></footer></div></Dialog>;
}

const clash: [string, string][] = [["both", word("Keep both")], ["skip", word("Leave them out")], ["replace", word("Replace")]];

/** What is in an archive. Everything, or only what is chosen, can be taken out. */
export function Inside({ path, close, done }: { path: string; close: () => void; done: (j: T.FilesJob) => void }) {
  const g = useGet<T.FilesInside>("/files/inside?path=" + q(path)), [at, go] = useState(""), [chosen, choose] = useState<string[]>([]), [how, pick] = useState("both"), d = useDo();
  const all = g.data?.entries ?? [], up = (n: string) => n.includes("/") ? n.slice(0, n.lastIndexOf("/")) : "";
  const here = useMemo(() => all.filter(e => up(e.name) === at).sort((a, b) => +(b.kind === "folder") - +(a.kind === "folder") || a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" })), [g.data, at]);
  const size = (n: string) => all.filter(e => e.name === n || e.name.startsWith(n + "/")).reduce((s, e) => s + e.bytes, 0), files = all.filter(e => e.kind === "file").length;
  const into = archiveBase(base(path)), folder = above(path);
  const take = (only?: string[]) => d.go(async () => { done(await call<T.FilesJob>("POST", "/files/jobs", only ? { what: "unpack", from: [path], to: folder, only, inside: at, clash: how } : { what: "unpack", from: [path], to: folder, name: into, clash: how })); close(); });
  const places = at ? at.split("/") : [];
  return <Dialog wide title={base(path)} close={close} cross><div class="stack"><Wrong error={g.error ?? d.error} />
    {!g.data ? !g.error && <p class="soft">Looking …</p> : <>
      <p class="small soft">{number(files)} {files === 1 ? "file" : "files"}, {bytes(all.reduce((s, e) => s + e.bytes, 0))} when unpacked.{g.data.more ? ` ${number(g.data.more)} others aren't listed.` : ""}</p>
      {g.data.locked && <Note kind="warn">Some of it is protected with a password. That can't be unpacked here.</Note>}
      <nav class="crumbs" aria-label="Where in the archive">{at ? <button type="button" class="link" onClick={() => { go(""); choose([]); }}>{base(path)}</button> : <strong>{base(path)}</strong>}{places.map((p, i) => { const to = places.slice(0, i + 1).join("/"); return <span key={to}><span class="soft" aria-hidden="true"> / </span>{to === at ? <strong>{p}</strong> : <button type="button" class="link" onClick={() => { go(to); choose([]); }}>{p}</button>}</span>; })}</nav>
      <div class="over tallest"><table class="files"><thead><tr><th class="pick"><input type="checkbox" aria-label="Choose all" checked={here.length > 0 && chosen.length === here.length} onChange={e => choose(e.currentTarget.checked ? here.map(x => x.name) : [])} /></th><th>Name</th><th class="n">Size</th><th>Changed</th></tr></thead>
        <tbody>{here.map(e => <tr key={e.name} class={chosen.includes(e.name) ? "on" : ""}><td class="pick"><input type="checkbox" aria-label={`Choose ${base("/" + e.name)}`} checked={chosen.includes(e.name)} onChange={() => choose(chosen.includes(e.name) ? chosen.filter(x => x !== e.name) : [...chosen, e.name])} /></td>
          <td class="name"><span class="what"><Icon name={e.kind === "folder" ? "folder" : e.kind === "link" ? "link" : "note"} size={18} />{e.kind === "folder" ? <button type="button" class="link" onClick={() => { go(e.name); choose([]); }}>{base("/" + e.name)}</button> : <span>{base("/" + e.name)}{e.locked && <Icon name="lock" size={14} />}</span>}</span></td>
          <td class="n nowrap">{bytes(e.kind === "folder" ? size(e.name) : e.bytes)}</td><td class="small nowrap">{e.time ? when(e.time) : ""}</td></tr>)}</tbody></table></div>
      <div class="row"><span>If something is there already:</span><Select aria-label="If something is there already" value={how} set={pick} of={clash} /></div>
      <footer><button type="button" onClick={close}>Close</button><button type="button" disabled={d.busy || !chosen.length} onClick={() => take(chosen)}>{chosen.length ? `Take out ${number(chosen.length)} into ${called(folder)}` : "Take out the chosen ones"}</button><button type="button" class="main" disabled={d.busy || !all.length} onClick={() => take()}>Unpack all into {into}</button></footer></>}</div></Dialog>;
}

/** Chooses the names that fit to patterns such as *.mkv. */
export function Pattern({ close, set }: { close: () => void; set: (fits: (name: string) => boolean, how: string) => void }) {
  const [text, write] = useState(() => localStorage.getItem("files-pattern") ?? ""), [how, pick] = useState("only");
  const fits = (s: string) => { const l = s.split(/[\s,;]+/).filter(Boolean).map(p => new RegExp("^" + p.replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*").replace(/\?/g, ".") + "$", "i")); return (n: string) => l.some(r => r.test(n)); };
  return <Dialog title="Choose by a pattern" close={close} submit={() => { try { localStorage.setItem("files-pattern", text); } catch { /* private window */ } set(fits(text), how); close(); }}><div class="stack">
    <Field label="Names such as"><Text value={text} set={write} autofocus required placeholder="*.mkv *.mp4" /></Field>
    <p class="small soft">* stands for anything, ? for one letter. Several patterns are separated by spaces.</p>
    <Sides label="What happens with those that fit" value={how} set={pick} of={[["only", word("Choose only these")], ["add", word("Choose these too")], ["drop", word("Don't choose these")]]} />
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={!text.trim()}>Choose</button></footer></div></Dialog>;
}

/** Looks for files that are there twice. */
export function FindTwins({ of, close, done }: { of: string[]; close: () => void; done: (j: T.FilesJob) => void }) {
  const [least, set] = useState("1048576"), d = useDo();
  return <Dialog title="Find files that are there twice" close={close} submit={() => d.go(async () => { done(await call<T.FilesJob>("POST", "/files/jobs", { what: "twins", from: of, least_bytes: +least })); close(); })}><div class="stack"><Wrong error={d.error} />
    <p>Looks for files with the same content in {of.length === 1 ? <strong>{brief(of[0]!)}</strong> : `${number(of.length)} folders`}, also with other names. It reads files that are the same size, which can take long and wakes sleeping disks.</p>
    <Field label="Leave out files smaller than"><Select value={least} set={set} of={[["1", word("nothing: all files")], ["1048576", "1 MB"], ["104857600", "100 MB"], ["1073741824", "1 GB"]]} /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Look for them</button></footer></div></Dialog>;
}

/** Files that are there twice: which ones should go. */
export function Twins({ job, close, remove }: { job: T.FilesJob; close: () => void; remove: (paths: string[]) => void }) {
  const l = job.twins ?? [], [gone, choose] = useState<string[]>([]), [most, more] = useState(100);
  const keep = (newest: boolean) => choose(l.flatMap(t => { const i = t.times.reduce((k, x, j) => (newest ? x > t.times[k]! : x < t.times[k]!) ? j : k, 0); return t.paths.filter((_, j) => j !== i); }));
  const free = l.reduce((s, t) => s + t.bytes * t.paths.filter(p => gone.includes(p)).length, 0), could = l.reduce((s, t) => s + t.bytes * (t.paths.length - 1), 0);
  const flip = (p: string) => choose(gone.includes(p) ? gone.filter(x => x !== p) : [...gone, p]);
  return <Dialog wide title="Files that are there twice" close={close} cross><div class="stack">
    <p>{l.length === 1 ? `One file is there more than once. Without the copies, ${bytes(could)} would be free.` : `${number(l.length)} files are there more than once. Without the copies, ${bytes(could)} would be free.`}</p>
    <div class="row"><button type="button" onClick={() => keep(false)}>Choose all but the oldest</button><button type="button" onClick={() => keep(true)}>Choose all but the newest</button>{gone.length > 0 && <button type="button" class="quiet" onClick={() => choose([])}>Choose none</button>}</div>
    <div class="over tallest twins">{l.slice(0, most).map((t, i) => <div key={i} class="twin"><div class="small soft">{bytes(t.bytes)}{t.paths.every(p => gone.includes(p)) && <span class="bad"> · all of them are chosen</span>}</div>
      {t.paths.map((p, j) => <label key={p} class="check"><input type="checkbox" checked={gone.includes(p)} onChange={() => flip(p)} /><span class="wraps">{brief(p)} <span class="small soft">{when(t.times[j]!)}</span></span></label>)}</div>)}
      {l.length > most && <p><button type="button" onClick={() => more(most + 200)}>Show more ({number(l.length - most)})</button></p>}</div>
    <footer><span class="soft small">{gone.length ? `${number(gone.length)} chosen, ${bytes(free)}` : ""}</span><button type="button" onClick={close}>Close</button><button type="button" class="danger" disabled={!gone.length} onClick={() => remove(gone)}>Remove the chosen ones …</button></footer></div></Dialog>;
}

/** The share that a path is in, if it's in one. */
const shareOf = (p: string) => { const m = /^\/mnt\/([^/]+)\/([^/]+)/.exec(p); return m && !["disks", "remotes"].includes(m[1]!) && !m[2]!.startsWith(".") ? m[2]! : undefined; };

/** Who may use it over the network, as the share says. */
export function Reach({ path }: { path: string }) {
  const name = shareOf(path), s = useGet<T.Shares>(name ? "/shares" : null, 60), a = useGet<T.Settings>(name ? "/array/settings" : null, 120), x = s.data?.shares.find(v => v.name === name && v.set);
  if (!name || !x) return null;
  const people = (who: string[]) => who.length ? who.join(", ") : word("nobody");
  const smb = x.smb.export === "no" ? "Not shared" : x.smb.security === "public" ? "Everybody may change files" : x.smb.security === "secure" ? `Everybody may read. ${x.smb.write.length ? `May change: ${people(x.smb.write)}` : "Nobody may change files"}` : `May change: ${people(x.smb.write)}. May read: ${people(x.smb.read)}`;
  const nfs = x.nfs.export === "no" ? "Not shared" : x.nfs.security === "public" ? "Every computer may change files" : x.nfs.security === "secure" ? `Every computer may read. ${x.nfs.write.length ? `May change: ${x.nfs.write.join(", ")}` : "None may change files"}` : `May change: ${x.nfs.write.join(", ") || word("none")}. May read: ${x.nfs.read.join(", ") || word("none")}`;
  return <><dt>SMB</dt><dd>{smb}{x.smb.export === "hidden" && <span class="soft">. It isn't listed</span>}{a.data && !a.data.smb.enabled && x.smb.export !== "no" && <span class="warn">. SMB is switched off</span>}</dd>
    <dt>NFS</dt><dd>{nfs}{a.data && !a.data.nfs.enabled && x.nfs.export !== "no" && <span class="warn">. NFS is switched off</span>}</dd>
    <dt /><dd><Link to={address(name)} class="small">Settings of the share {name}</Link></dd></>;
}

/** A path that is typed. Folders are offered as it's typed; a file opens its folder. */
export function PathBar({ at, first, go, close }: { at: string; first?: string; go: (folder: string, choose?: string) => void; close: () => void }) {
  const [text, write] = useState(first ?? (at === "/mnt" ? "/mnt/" : at + "/")), [offer, show] = useState<string[]>([]), [i, point] = useState(-1), [why, say] = useState(""), input = useRef<HTMLInputElement>(null);
  // As in an address bar, what is typed replaces the path; a path without "/" in front is below this folder.
  const full = (t: string) => t.startsWith("/") ? t : join(at, t);
  useLayoutEffect(() => { input.current?.focus(); if (first) input.current?.setSelectionRange(first.length, first.length); else input.current?.select(); }, []);
  useEffect(() => {
    const f = full(text), dir = f.endsWith("/") ? f.replace(/\/+$/, "") || "/" : above(f), start = f.endsWith("/") ? "" : base(f).toLowerCase();
    if (!dir.startsWith("/mnt")) { show([]); return; }
    let on = true;
    const t = setTimeout(() => call<T.FilesView>("GET", "/files?path=" + q(dir)).then(v => { if (on) { show(v.entries.filter(e => e.kind === "folder" && e.name.toLowerCase().startsWith(start) && (start.startsWith(".") || !e.name.startsWith("."))).slice(0, 12).map(e => join(dir, e.name))); point(-1); } }, () => on && show([])), 120);
    return () => { on = false; clearTimeout(t); };
  }, [text]);
  const open = (p: string) => { const t = full(p.trim()).replace(/\/+$/, "") || "/mnt"; call<T.FilesView>("GET", "/files?path=" + q(t)).then(() => { go(t); close(); }, () => call<T.FilesView>("GET", "/files?path=" + q(above(t))).then(v => { if (v.entries.some(e => e.name === base(t))) { go(above(t), base(t)); close(); } else say(word("There is nothing with this name.")); }, () => say(word("There is no such folder.")))); };
  const keys = (e: KeyboardEvent) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); point(Math.max(-1, Math.min(offer.length - 1, i + (e.key === "ArrowDown" ? 1 : -1)))); }
    else if (e.key === "Tab" && offer.length && !e.shiftKey) { e.preventDefault(); write(offer[Math.max(0, i)]! + "/"); }
    else if (e.key === "Enter") { e.preventDefault(); if (i >= 0 && offer[i]) write(offer[i]! + "/"); else open(text); }
    else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); close(); }
  };
  return <div class="pathbar"><input ref={input} type="text" spellcheck={false} autocapitalize="off" autocomplete="off" aria-label="Path" role="combobox" aria-expanded={offer.length > 0} aria-autocomplete="list" value={text} onInput={e => { write(e.currentTarget.value); say(""); }} onKeyDown={keys} onBlur={() => setTimeout(close, 150)} />
    {why && <span class="small bad" role="alert">{why}</span>}
    {offer.length > 0 && <ul role="listbox" class="menu offer">{offer.map((p, j) => <li key={p} role="option" aria-selected={j === i}><button type="button" tabIndex={-1} onMouseDown={e => { e.preventDefault(); write(p + "/"); input.current?.focus(); }}><Icon name="folder" size={16} />{base(p)}</button></li>)}</ul>}</div>;
}

/** Folders open beside each other as tabs. They're kept in this browser. */
export function Tabs({ tabs, active, pick, close, add }: { tabs: string[]; active: number; pick: (i: number) => void; close: (i: number) => void; add: () => void }) {
  return <div class="fmtabs" role="tablist" aria-label="Tabs">{tabs.map((p, i) => <div key={i} role="tab" aria-selected={i === active} class={i === active ? "on" : ""} title={p} onMouseDown={e => { if (e.button === 1) { e.preventDefault(); close(i); } }}>
    <button type="button" class="its" onClick={() => pick(i)}><Icon name="folder" size={15} /><span>{called(p)}</span></button><button type="button" class="quiet" aria-label={`Close the tab ${called(p)}`} onClick={() => close(i)}><Icon name="cross" size={13} thick={2.2} /></button></div>)}
    <button type="button" class="quiet" aria-label="New tab" title="New tab" onClick={add}><Icon name="add" size={16} thick={2.2} /></button></div>;
}

/** How fast work goes, from what it did in the last few seconds. */
export function useSpeed(jobs: T.FilesJob[]) {
  const seen = useRef(new Map<string, [number, number][]>());
  const now = Date.now();
  for (const j of jobs) {
    if (j.state !== "running") { seen.current.delete(j.id); continue; }
    const l = seen.current.get(j.id) ?? [];
    if (!l.length || l[l.length - 1]![1] !== j.bytes || now - l[l.length - 1]![0] > 900) l.push([now, j.bytes]);
    while (l.length > 2 && now - l[0]![0] > 12000) l.shift();
    seen.current.set(j.id, l);
  }
  return (j: T.FilesJob) => {
    const l = seen.current.get(j.id);
    if (!l || l.length < 2) return "";
    const [t0, b0] = l[0]!, [t1, b1] = l[l.length - 1]!, s = (b1 - b0) / ((t1 - t0) / 1000);
    if (t1 - t0 < 2500 || s <= 0) return "";
    const left = j.all_bytes > j.bytes ? (j.all_bytes - j.bytes) / s : 0;
    return `${bytes(s)}/s` + (left ? ` · ${lasts(left)} left` : "");
  };
}

/** A time in words: seconds, minutes or hours. */
export const lasts = (s: number) => s < 60 ? `${Math.max(1, Math.round(s))} s` : s < 3600 ? `${Math.round(s / 60)} min` : `${Math.floor(s / 3600)} h ${Math.round(s % 3600 / 60)} min`;

/** How long finished work took, and how fast it was. */
export const took = (j: T.FilesJob) => {
  if (!j.began || !j.ended) return "";
  const s = (+new Date(j.ended) - +new Date(j.began)) / 1000;
  return s < 1 ? "" : `in ${lasts(s)}` + (j.bytes > 0 && s >= 2 && j.what !== "twins" && j.what !== "count" ? `, ${bytes(j.bytes / s)}/s` : "");
};

/** What can be undone: the last rename, or the last move. */
export type Last = { kind: "rename"; path: string; old: string } | { kind: "move"; id: string; what: string };

export function Undo({ last, jobs, undo, close }: { last?: Last; jobs: T.FilesJob[]; undo: () => void; close: () => void }) {
  if (!last) return null;
  const j = last.kind === "move" ? jobs.find(x => x.id === last.id) : undefined;
  if (last.kind === "move" && !j?.undo) return null;
  return <div class="undo row" role="status"><span class="wraps">{last.kind === "rename" ? <>{last.old} is now called <strong>{base(last.path)}</strong>.</> : <>{last.what}: done.</>}</span><button type="button" onClick={undo}><Icon name="undo" size={15} />Undo</button><button type="button" class="quiet" aria-label="Close" title="Close" onClick={close}><Icon name="cross" size={15} thick={2.2} /></button></div>;
}
