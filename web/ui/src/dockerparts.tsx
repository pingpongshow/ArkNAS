// What all pages about containers have in common.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { call, Refused, sentence } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";
import { Dialog, Link, Meter, Note, Sure, Text, Wrong } from "./ui";
import { word } from "./words";

export const at = (name: string, rest = "") => "/docker/apps/" + encodeURIComponent(name) + rest;
export const group = (name: string, rest = "") => "/docker/stacks/" + encodeURIComponent(name) + rest;
export const page = (name: string) => "/docker/app/" + encodeURIComponent(name);
export const looks: Record<string, string> = { running: "good", paused: "warn", waiting: "warn", restarting: "warn", partly: "warn", missing: "bad", failed: "bad" };
export const renewals: [string, string][] = [["", "as in Docker's settings"], ["yes", word("yes")], ["no", word("no")]];

/** The line above all of these pages. */
export const Subs = ({ now, children }: { now: string; children?: ComponentChildren }) => <div class="subtabs"><nav aria-label="Parts of Docker">{([["", "Containers"], ["images", "Images and volumes"], ["networks", "Networks"], ["backup", "Backup"]] as const).map(([k, n]) => <Link key={k} to={"/docker" + (k && "/" + k)} aria-current={k === now ? "page" : undefined}>{n}</Link>)}<Link to="/settings/docker">Settings</Link></nav>{children}</div>;

/** What something could do to the server. */
export const Risks = ({ of, many }: { of: string[]; many?: boolean }) => of.length ? <Note kind="warn"><p>{many ? "These containers can do more than usual:" : "This container can do more than usual:"}</p><ul>{of.map(n => <li key={n}>{sentence(n)}</li>)}</ul></Note> : null;

/** Puts a text where it can be pasted from. Browsers only allow it on safe pages, so there is an old way too. */
export async function copy(text: string) {
  try { await navigator.clipboard.writeText(text); return true; } catch { /* not over http */ }
  const t = document.createElement("textarea");
  t.value = text; t.style.position = "fixed"; t.style.opacity = "0";
  (document.querySelector("dialog[open]") ?? document.body).append(t); t.select();
  try { return document.execCommand("copy"); } finally { t.remove(); }
}
export function Copy({ text, children = "Copy" }: { text: string; children?: string }) {
  const [done, set] = useState(false);
  useEffect(() => { if (done) { const t = setTimeout(() => set(false), 2000); return () => clearTimeout(t); } }, [done]);
  return <button type="button" onClick={async () => set(await copy(text))}><Icon name={done ? "check" : "note"} size={16} /> {done ? "Copied" : children}</button>;
}
/** Lets the browser keep a text as a file. */
export function keep(name: string, text: string) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(new Blob([text], { type: "text/plain" })); a.download = name; a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 60000);
}

/** The server's text as it comes. Each change of the address begins anew. */
export function useStream(path: string) {
  const [text, set] = useState(""), [error, fail] = useState<Error>();
  useEffect(() => {
    const end = new AbortController();
    set(""); fail(undefined);
    (async () => {
      const r = await fetch("/api/v1" + path, { signal: end.signal });
      if (!r.ok) throw new Refused(sentence((await r.json()).error), "", r.status);
      const s = r.body!.pipeThrough(new TextDecoderStream()).getReader();
      for (let all = ""; ;) {
        const { done, value } = await s.read();
        if (done) return;
        all = (all + value).slice(-400000);
        set(all.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "")); // colours of terminals
      }
    })().catch(e => { if (!end.signal.aborted) fail(e); });
    return () => end.abort();
  }, [path]);
  return { text, error };
}

/** Text that grows. It stays at its end unless somebody reads further up. */
export function Lines({ text, none = "Nothing yet.", tall }: { text: string; none?: string; tall?: boolean }) {
  const box = useRef<HTMLPreElement>(null);
  useEffect(() => { const b = box.current; if (b && b.scrollHeight - b.scrollTop - b.clientHeight < 200) b.scrollTop = b.scrollHeight; }, [text]);
  return <pre class={"log" + (tall ? " tall" : "")} ref={box} tabIndex={0}>{text || none}</pre>;
}

export function Log({ name, stack, close }: { name: string; stack?: boolean; close: () => void }) {
  const s = useStream((stack ? group(name, "/log") : at(name, "/log")) + "?follow=1&lines=1000"), [find, set] = useState("");
  const text = find ? s.text.split("\n").filter(l => l.toLowerCase().includes(find.toLowerCase())).join("\n") : s.text;
  return <Dialog wide title={`What ${name} writes`} close={close}><Wrong error={s.error} /><div class="row logbar"><Text value={find} set={set} placeholder="Only lines with …" aria-label="Only lines with" /><button type="button" onClick={() => keep(name + ".log", s.text)}>Download</button></div><Lines text={text} none={find ? "No line has that." : undefined} /><footer><button type="button" class="main" onClick={close}>Close</button></footer></Dialog>;
}

/** Asks before a container or a group is removed. */
export function Removing({ app, group: g, close, done }: { app?: T.DockerSeen; group?: T.DockerStackSeen; close: () => void; done: () => void }) {
  const kept = <p class="small soft">Its description is kept for a year without its passwords, under <Link to="/apps/removed">Apps, Removed before</Link>.</p>;
  if (g) return <Sure title={`Remove the group ${g.name}?`} yes="Remove it" danger close={close} go={async () => { await call("DELETE", group(g.name)); done(); }}><p>Its containers and its Compose file are removed. Folders on the server and Docker's own volumes stay.</p>{kept}</Sure>;
  return app ? <Sure title={`Remove ${app.name}?`} yes="Remove it" danger close={close} go={async () => { await call("DELETE", at(app.name)); done(); }}><p>The container and its settings here are removed.</p>{app.folders.length > 0 && <p>These folders stay, with everything in them: <span class="mono small">{app.folders.map(f => f.outside).join(", ")}</span></p>}{app.app && kept}</Sure> : null;
}

/** Who made an image, and which version it is: "lscr.io/linuxserver/jellyfin:latest" is by linuxserver. */
export const maker = (image: string) => { const p = image.split("@")[0]!.split("/"); return p.length > 1 ? p[p.length - 2]! : "the Docker library"; };
export const version = (image: string) => /:([^:/@]+)(@|$)/.exec(image)?.[1] ?? "latest";
export const outside = (a: T.DockerSeen) => a.network === "host" ? location.hostname : a.address && a.network !== "bridge" ? a.address : location.hostname;

/** Containers that belong together: those of a Compose group, or those that somebody put together. */
export interface Bunch { key: string; name: string; apps: T.DockerSeen[]; stack?: T.DockerStackSeen; compose: boolean }
export function bunches(apps: T.DockerSeen[], stacks: T.DockerStackSeen[]): (T.DockerSeen | Bunch)[] {
  const all = new Map<string, Bunch>(), out: (T.DockerSeen | Bunch)[] = [];
  const of = (compose: boolean, name: string) => {
    const key = (compose ? "compose " : "own ") + name;
    if (!all.has(key)) { const b = { key, name, apps: [], compose, stack: compose ? stacks.find(s => s.name === name) : undefined }; all.set(key, b); out.push(b); }
    return all.get(key)!;
  };
  for (const s of stacks) of(true, s.name);
  for (const a of apps) if (a.stack) of(true, a.stack).apps.push(a); else if (a.group) of(false, a.group).apps.push(a); else out.push(a);
  const order = (x: T.DockerSeen | Bunch) => "key" in x ? x.stack?.order ?? Math.min(...x.apps.map(a => a.order)) : x.order;
  return out.sort((a, b) => order(a) - order(b) || a.name.localeCompare(b.name, undefined, { sensitivity: "base" }));
}
/** The container that people open, which stands for all of them. */
export const face = (b: Bunch) => b.apps.find(a => a.page && a.icon) ?? b.apps.find(a => a.page) ?? b.apps.find(a => a.icon) ?? b.apps[0];
export const Faces = ({ of }: { of: Bunch }) => { const a = face(of); return a?.icon ? <Picture of={a} /> : <span class="app" aria-hidden="true">{of.name[0]?.toUpperCase()}</span>; };
export const howMany = (b: Bunch) => { const n = b.apps.filter(a => a.state === "running").length; return { of: n && n === b.apps.length ? "running" : n ? "partly" : "stopped", text: n === b.apps.length && n ? `${n} started` : n ? `${n} of ${b.apps.length} started` : "stopped" }; };
/** "immich-database-1" of the group immich is its "database". */
export const short = (a: T.DockerSeen) => a.stack && a.name.startsWith(a.stack + "-") ? a.name.slice(a.stack.length + 1).replace(/-1$/, "") : a.name;

export const visit = (page?: string) => { if (/^https?:\/\//.test(page ?? "")) open(page, "_blank", "noreferrer"); };

const stamps = new Map<string, number>();
/** Somebody chose another picture, so browsers have to ask for it again. */
export const renewed = (name: string) => { stamps.set(name, (stamps.get(name) ?? 0) + 1); };
export const Picture = ({ of }: { of: T.DockerSeen }) => {
  const [bad, set] = useState(""), n = stamps.get(of.name), src = "/api/v1" + at(of.name, "/icon") + (n ? "?" + n : "");
  return of.icon && bad !== src ? <img class="app" alt="" src={src} onError={() => set(src)} /> : <span class="app" aria-hidden="true">{of.name[0]?.toUpperCase()}</span>;
};

export function Busy({ of }: { of?: T.TaskTask }) {
  if (!of) return null;
  if (of.state === "failed") return <div class="small bad">{sentence(of.error ?? "It didn't work")}</div>;
  return <div class="small soft">{of.text || (of.state === "waiting" ? "Waiting …" : "Working …")}{!!of.total_bytes && <Meter part={100 * (of.done_bytes ?? 0) / of.total_bytes} label="Loaded" />}</div>;
}

export const swap = <X,>(l: X[] | undefined, i: number, x?: X) => { const out = [...(l ?? [])]; if (x === undefined) out.splice(i, 1); else out[i] = x; return out; };

