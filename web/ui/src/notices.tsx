// What people should know, and the server's log. How else they are told is in notify.tsx.
import type { Page } from "./main";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { call, sentence, useGet, when } from "./api";
import type * as T from "./types";
import { Icon } from "./icons";
import { language } from "./words";
import { Card, Check, go, Link, Note, Select, Tag, Text, useDo, Wrong } from "./ui";

const signs: Record<string, [string, string, string]> = { urgent: ["urgent", "bad", "Alert"], warning: ["alert", "warn", "Warning"], note: ["info", "good", "Info"] };
export const Sign = ({ of }: { of: string }) => { const [icon, kind, name] = signs[of] ?? signs.note!; return <span class={"sort " + kind} role="img" aria-label={name} title={name}><Icon name={icon} size={18} thick={2} /></span>; };
export const changed = () => dispatchEvent(new Event("notices"));

/** Puts notices aside, or back. */
const aside = async (ids: number[], back = false) => { const v = await call<T.NotifyView>("POST", "/notices/archive", { ids, back }); changed(); return v; };

/** The bell. It says how many notices nobody has put aside yet, and opens them at the right. */
export function Bell({ open }: { open: () => void }) {
  const v = useGet<T.NotifyView>("/notices", 15);
  useEffect(() => { addEventListener("notices", v.again); return () => removeEventListener("notices", v.again); }, [v.again]);
  useEffect(() => { if (v.data) dispatchEvent(new CustomEvent("noticed", { detail: v.data })); }, [v.data]); // for pop-ups
  const fresh = (v.data?.notices ?? []).filter(n => !n.archived), n = fresh.length, worst = fresh.some(x => x.level === "urgent") ? "bad" : fresh.some(x => x.level === "warning") ? "warn" : "";
  return <><button type="button" class="quiet bell" aria-haspopup="dialog" onClick={open} aria-label={n ? `Notifications, ${n} unread` : "Notifications"}>
    <svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true"><path d="M6 17V11a6 6 0 0 1 12 0v6l1.5 2h-15zM10 21.5h4" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>
    {n > 0 && <span class={"count " + worst}>{n > 99 ? "99+" : n}</span>}</button></>;
}

/** The notices at the right, over the page. */
export function Notifications({ me, close }: { me: T.Me; close: () => void }) {
  const g = useGet<T.NotifyView>("/notices", 10), v = g.data, at = useRef<HTMLDialogElement>(null), [old, turn] = useState(false), [only, sift] = useState(""), d = useDo();
  useEffect(() => { at.current?.showModal(); }, []);
  const all = v?.notices ?? [], list = all.filter(n => n.archived === old && (!only || n.level === only)), may = me.can.includes("system:change"), count = (o: boolean) => all.filter(n => n.archived === o).length;
  const leave = (to: string) => { close(); go(to); }, tab = (o: boolean, text: string) => <button type="button" role="tab" aria-selected={old === o} onClick={() => turn(o)}>{text}</button>;
  return <dialog ref={at} class="side" aria-label="Notifications" onCancel={e => { e.preventDefault(); close(); }} onPointerDown={e => { if (e.target === at.current) close(); }}><div>
    <header><h2>Notifications</h2><button type="button" class="quiet cross" aria-label="Close" title="Close" onClick={close}><Icon name="cross" thick={2.2} /></button></header>
    <div class="row"><div class="pick" role="tablist">{tab(false, `Unread (${count(false)})`)}{tab(true, `Archived (${count(true)})`)}</div>{may && !old && <button type="button" class="link end" disabled={d.busy || !list.length} onClick={() => d.go(async () => g.set(await aside(list.map(n => n.id))))}>Archive all</button>}</div>
    <div class="row sift"><div class="row" role="group" aria-label="Only this kind">{([["", "All"], ["urgent", "Alerts"], ["note", "Infos"], ["warning", "Warnings"]] as [string, string][]).map(([k, t]) => <button type="button" key={k} class="chip" aria-pressed={only === k} onClick={() => sift(k)}>{t}</button>)}</div>
      <button type="button" class="quiet end" aria-label="Settings for messages" title="Settings for messages" onClick={() => leave("/settings/notices")}><Icon name="gear" /></button></div>
    <Wrong error={d.error ?? g.error} />{v?.faults.map(f => <Note key={f.way} kind="warn">No message can be sent by “{f.way}” since {when(f.since)}.</Note>)}
    <div class="flow" tabIndex={0}>{v && !list.length && <p class="soft">{only ? "There is none of this kind." : old ? "Nothing was archived yet." : "Everything was read."}</p>}
      {list.map(n => <article key={n.id}><Sign of={n.level} /><div><div class="row"><strong>{n.title}</strong><span class="small soft num end">{when(n.time)}</span></div>
        {n.text && <p>{sentence(n.text)}</p>}{n.do && n.lasts && <p>{sentence(n.do)}</p>}{n.over ? <p class="small soft">In order again since {when(n.over)}.</p> : old && n.lasts && n.level !== "note" && <p class="small warn">This is still so.</p>}
        <div class="row acts">{n.page && <button type="button" onClick={() => leave(n.page!)}>View</button>}{may && <button type="button" disabled={d.busy} onClick={() => d.go(async () => g.set(await aside([n.id], old)))}>{old ? "Unread again" : "Archive"}</button>}</div></div></article>)}</div>
    <footer><button type="button" class="link" onClick={() => leave("/tools/notices")}>All notices on a page</button></footer></div></dialog>;
}

export function Notices({ me }: Page) {
  const v = useGet<T.NotifyView>("/notices", 10), d = useDo(), may = me.can.includes("system:change");
  useEffect(() => { addEventListener("notices", v.again); return () => removeEventListener("notices", v.again); }, [v.again]);
  const on = v.data?.notices.filter(n => n.lasts) ?? [], old = v.data?.notices.filter(n => !n.lasts) ?? [];
  const row = (n: T.NotifyNotice) => <div class="notice" key={n.id}><div class="row"><Sign of={n.level} /><strong>{n.page && n.page !== "/tools/notices" ? <Link to={n.page}>{n.title}</Link> : n.title}</strong>{n.archived ? <Tag>archived</Tag> : <Tag kind="good">unread</Tag>}<span class="small soft num end">{when(n.time)}</span>{may && !n.archived && <button type="button" disabled={d.busy} onClick={() => d.go(() => aside([n.id]))}>Archive</button>}</div>
    {n.text && <p>{sentence(n.text)}</p>}{n.do && n.lasts && <p>{sentence(n.do)}</p>}{n.over && <p class="small soft">In order again since {when(n.over)}.</p>}</div>;
  return <><Wrong error={d.error ?? v.error} />
    {v.data?.faults.map(f => <Note key={f.way} kind="warn">No message can be sent by “{f.way}” since {when(f.since)}. {sentence(f.problem)} {f.waiting > 0 && "It's tried again."} {me.can.includes("settings:change") && <Link to="/settings/notices">Settings</Link>}</Note>)}
    {v.data && <><Card title="Now">{!on.some(n => n.level !== "note") && <p class="soft">Everything is in order.</p>}{on.map(row)}</Card>{old.length > 0 && <Card title="Earlier">{old.map(row)}</Card>}
      <p class="small soft">The newest 300 are kept. <Link to="/settings/notices">Messages can also be sent to you.</Link></p></>}</>;
}

const portions: [string, string][] = [["all", "Everything"], ["signs", "Sign-ins"], ["storage", "Storage"], ["pages", "These pages"], ["sharing", "Sharing in the network"], ["docker", "Docker"], ["vms", "Virtual machines"], ["network", "Network"], ["kernel", "Kernel and drives"]];

/** Opens the log in a window of its own. A second click brings the one that is there to the front. “of” is the part to show. */
export function logs(of?: unknown) {
  const w = open("", "arknas-log", "popup,width=1100,height=700");
  if (!w) return go("/tools/logs"); // windows are blocked
  let at = ""; try { at = w.location.pathname; } catch { /* it went elsewhere */ }
  if (at !== "/log" || typeof of === "string") w.location.href = "/log" + (typeof of === "string" ? "?of=" + of : "");
  w.focus();
}

const moment = (l: T.LogviewLine) => new Date(l.time).toLocaleString(language || [], { dateStyle: "short", timeStyle: "medium" });

/** The log and nothing else. The newest line is at the end, and the window follows it. */
export function LogWindow({ me }: { me: T.Me }) {
  const [of, choose] = useState(() => { const of = new URLSearchParams(location.search).get("of"); return portions.some(p => p[0] === of) ? of! : "all"; }), [find, set] = useState(""), [ask, put] = useState(""), [bad, only] = useState(false), [still, hold] = useState(false), [away, scrolled] = useState(false), d = useDo(), box = useRef<HTMLDivElement>(null);
  useEffect(() => { document.title = `${me.server} · Log`; }, []);
  useEffect(() => { const t = setTimeout(() => put(find.trim()), 400); return () => clearTimeout(t); }, [find]);
  const path = (n: number) => `/logs?of=${of}&lines=${n}${bad ? "&bad=1" : ""}${ask ? "&find=" + encodeURIComponent(ask) : ""}`, v = useGet<T.LogviewLine[]>(path(1000), still ? 0 : 3);
  const end = () => { const b = box.current; if (b) b.scrollTop = b.scrollHeight; };
  useLayoutEffect(() => { if (!away) end(); }, [v.data]);
  const keep = async () => {
    const lines = await call<T.LogviewLine[]>("GET", path(5000)), a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([lines.map(l => `${l.time} ${l.from}: ${l.text}\n`).join("")], { type: "text/plain" }));
    a.download = `${me.server}-log-${new Date().toISOString().slice(0, 16).replace(/[:T]/g, "-")}.txt`; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  };
  if (me.role !== "admin") return <div class="screen"><Note>Only administrators can see this.</Note></div>;
  return <div class="screen"><header><strong>{me.server}</strong><span class="soft small">Log</span>
    <Select class="short" aria-label="Part" value={of} set={choose} of={portions} /><Text class="short" value={find} set={set} placeholder="Look for …" aria-label="Look for" /><Check on={bad} set={only}>Only warnings and errors</Check>
    <div class="right"><button type="button" aria-pressed={still} onClick={() => { hold(!still); if (still) scrolled(false); }}>{still ? "Go on" : "Pause"}</button><button type="button" disabled={d.busy} onClick={() => d.go(keep)}>Download</button><button type="button" onClick={() => close()}>Close</button></div></header>
    <Wrong error={d.error ?? v.error} />
    <div class="tail" ref={box} tabIndex={0} role="log" aria-live="off" onScroll={e => { const b = e.currentTarget; scrolled(b.scrollHeight - b.scrollTop - b.clientHeight > 40); }}>{v.data?.map((l, i) => <div key={l.time + i} class={l.level <= 3 ? "bad" : l.level === 4 ? "warn" : ""}><time>{moment(l)}</time> <b>{l.from}</b> {l.text}</div>)}{v.data?.length === 0 && <p class="soft">There is nothing.</p>}</div>
    {(away || still) && <button type="button" class="main newest" onClick={() => { hold(false); scrolled(false); v.again(); end(); }}>{still ? "Paused. Go on" : "To the newest line"}</button>}</div>;
}

