// Widgets of the home page: boxes above the programs, such as the storage or the weather. The
// administrator chooses them, for each page, and their order.
import { useEffect, useRef, useState } from "preact/hooks";
import { ago, bytes, degrees, hour, lasting, number, useGet } from "./api";
import "./home.css";
import { Icon } from "./icons";
import type * as T from "./types";
import { Check, Dialog, Field, Meter, Select, Text, Wrong } from "./ui";
import { language, word } from "./words";

// What each kind shows. They come as they are from the server, so they're written out here.
interface Status { since: string; version?: string; level: string; count: number; running: number; apps: number; array?: string; checking?: number }
interface Space { name: string; bytes: number; used: number; state: string }
interface Load { cpu: (number | null)[]; celsius?: number; memory: number; memory_used: number; percent?: number }
interface Net { in: number; out: number; cards: { name: string; up: boolean; mbit?: number; addresses?: string[] }[]; public?: string }
interface Item { title: string; says?: string; level?: string; time?: string; page?: string }
interface List { count: number; levels?: string[]; items?: Item[] }
interface Backups { jobs: number; failed: number; good?: string; next?: string; items?: Item[] }
interface Drives { good: number; watch: number; bad: number; items?: Item[] }
interface Weather { celsius: number; code: number; high: number; low: number }
interface Today { queries: number; blocked: number; percent: number }
interface Media { count: number; playing?: { title: string; who?: string; kind?: string; percent: number; paused?: boolean }[] }
interface Transfers { down: number; up: number; active: number; items?: { name: string; percent: number }[] }

/** The kinds, in the order they're offered, with their names. */
export const kinds: [string, string][] = [["status", word("Server status")], ["storage", word("Storage")], ["load", word("System load")], ["network", word("Network")], ["apps", word("Apps that need attention")], ["notices", word("Notifications")], ["backups", word("Backups")],
  ["drives", word("Drive health")], ["clock", word("Clock and weather")], ["search", word("Search")], ["bookmarks", word("Bookmarks")], ["pihole", word("Pi-hole")], ["media", word("Now playing")], ["downloads", word("Downloads")]];
export const kindName = (k: string) => kinds.find(x => x[0] === k)?.[1] ?? k;
/** Those that can show names on the page for everybody, or only how many. */
export const detailed = ["apps", "notices", "backups", "drives", "media", "downloads"];
export const services: Record<string, [string, string][]> = { media: [["jellyfin", "Jellyfin"], ["plex", "Plex"]], downloads: [["qbittorrent", "qBittorrent"], ["transmission", "Transmission"], ["sabnzbd", "SABnzbd"]] };

const rate = (b: number) => bytes(b) + "/s";
const sky = (c: number) => c === 0 ? word("Clear") : c <= 2 ? word("Partly cloudy") : c === 3 ? word("Cloudy") : c <= 48 ? word("Fog") : c <= 57 ? word("Drizzle") : c <= 67 ? word("Rain") : c <= 77 ? word("Snow") : c <= 82 ? word("Showers") : c <= 86 ? word("Snow showers") : word("Thunderstorm");
// what the server says of an item
const saying: Record<string, string> = { "doesn't start": word("doesn't start"), stopped: word("stopped"), "update available": word("update available"), failed: word("failed"), good: word("good"), watch: word("watch"), bad: word("bad") };
const Level = ({ of }: { of?: string }) => <span class={"dot " + (of === "urgent" ? "bad" : of === "warning" ? "warn" : of ? "note" : "good")} aria-hidden="true" />;

/** A line of the last hour. Missing values leave a gap. */
function Spark({ of }: { of: (number | null)[] }) {
  const n = of.length;
  if (n < 2) return null;
  const ps = of.map((v, i) => v === null ? null : `${(i / (n - 1) * 100).toFixed(1)},${(30 - Math.min(100, Math.max(0, v)) * .3).toFixed(1)}`);
  let d = "", pen = false;
  for (const p of ps) { if (p) { d += (pen ? "L" : "M") + p; pen = true; } else pen = false; }
  return <svg class="spark" viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden="true"><path d={d} vector-effect="non-scaling-stroke" /></svg>;
}

function Items({ of, empty }: { of?: Item[]; empty: string }) {
  if (!of) return null;
  if (!of.length) return <p class="soft small">{empty}</p>;
  return <ul class="wlist">{of.slice(0, 6).map((x, i) => <li key={i}><Level of={x.level} /><span class="wgrow">{x.title}</span>{x.says && <span class="small soft">{saying[x.says] ?? x.says}</span>}{x.time && !x.says && <span class="small soft">{ago(x.time)}</span>}</li>)}</ul>;
}

/** The count of troubles, the worst first, as on the page for everybody. */
const Count = ({ of, none, some }: { of: List; none: string; some: (n: number) => string }) => <p class="wbig"><Level of={of.levels?.[0]} />{of.count ? some(of.count) : none}</p>;

function Clock({ w, data }: { w: T.WidgetSeen; data?: Weather }) {
  const [now, tick] = useState(() => new Date());
  useEffect(() => { const t = setInterval(() => tick(new Date()), 10000); return () => clearInterval(t); }, []);
  return <><p class="wtime">{now.toLocaleTimeString(language || [], { hour: "numeric", minute: "2-digit" })}</p><p class="soft">{now.toLocaleDateString(language || [], { weekday: "long", day: "numeric", month: "long" })}</p>
    {data && <p class="weather">{data.code === 0 && <Icon name="sun" size={18} />}<strong>{degrees(data.celsius)}</strong> {sky(data.code)}<span class="soft small"> {word("High")} {degrees(data.high)}, {word("low")} {degrees(data.low)}{w.place ? " · " + w.place : ""}</span></p>}</>;
}

function Search({ w, apps }: { w: T.WidgetSeen; apps: T.HomeShown[] }) {
  const [q, set] = useState(""), t = q.trim().toLowerCase(), hits = w.engine || !t ? [] : apps.filter(a => a.page && `${a.title} ${a.name} ${a.comment ?? ""}`.toLowerCase().includes(t)).slice(0, 5);
  return <form role="search" onSubmit={e => { e.preventDefault(); if (!t) return; const to = w.engine ? w.engine.replace("%s", encodeURIComponent(q.trim())) : hits[0]?.page; if (to) open(to, "_blank", "noreferrer"); }}>
    <div class="seek"><Icon name="search" /><Text type="search" aria-label={w.engine ? word("Search the web") : word("Search the apps")} placeholder={w.engine ? word("Search the web") : word("Search the apps")} value={q} set={set} /></div>
    {hits.length > 0 && <ul class="wlist">{hits.map(a => <li key={a.name}><a href={a.page} target="_blank" rel="noreferrer">{a.title}</a></li>)}</ul>}</form>;
}

/** What one widget shows. */
function Body({ w, apps }: { w: T.WidgetSeen; apps: T.HomeShown[] }) {
  const d = w.data as unknown;
  switch (w.kind) {
    case "clock": return <Clock w={w} data={d as Weather | undefined} />;
    case "search": return <Search w={w} apps={apps} />;
    case "bookmarks": return w.links?.length ? <ul class="marks">{w.links.map((l, i) => <li key={i}><a href={l.to} target="_blank" rel="noreferrer">{l.title}</a></li>)}</ul> : <p class="soft small">No bookmarks yet.</p>;
  }
  if (!d) return w.why ? <p class="soft small">{w.why}</p> : <p class="soft small">Looking …</p>;
  switch (w.kind) {
    case "status": {
      const x = d as Status;
      return <><p class="wbig"><Level of={x.level} />{x.level ? (x.count === 1 ? word("1 thing needs attention") : word(`${x.count} things need attention`)) : word("All is well")}</p>
        <p class="small soft">{word("Running for")} {lasting(x.since)}{x.version ? " · ArkNAS " + x.version : ""}</p>
        <p class="small">{word(`${x.running} of ${x.apps} apps run`)}{x.array === "started" ? " · " + word("Array started") : x.array && x.array !== "empty" ? " · " + word("Array not started") : ""}{x.checking ? " · " + word(`Parity check ${x.checking} %`) : ""}</p></>;
    }
    case "storage": {
      const l = (d as { places: Space[] }).places;
      return l.length ? <ul class="wlist">{l.map(p => <li key={p.name} class="meterRow"><span class="wgrow"><strong>{p.name}</strong> <span class="small soft">{p.bytes ? word(`${bytes(p.bytes - p.used)} free of ${bytes(p.bytes)}`) : ""}</span>{p.bytes > 0 && <Meter part={p.used / p.bytes * 100} kind={p.used / p.bytes > .9 ? "bad" : p.used / p.bytes > .8 ? "warn" : ""} label={p.name} />}</span></li>)}</ul> : <p class="soft small">There is no storage yet.</p>;
    }
    case "load": {
      const x = d as Load;
      return <><p class="wbig">{x.percent !== undefined ? number(x.percent) + " %" : "–"} <span class="small soft">{word("processor")}{x.celsius !== undefined && ", " + degrees(x.celsius)}</span></p><Spark of={x.cpu} />
        <p class="small">{word("Memory")} {bytes(x.memory_used)} / {bytes(x.memory)}</p></>;
    }
    case "network": {
      const x = d as Net;
      return <><p class="wbig"><Icon name="down" size={16} /> {rate(x.in)} <Icon name="up" size={16} /> {rate(x.out)}</p>
        <ul class="wlist small">{x.cards.map(c => <li key={c.name}><span class="mono">{c.name}</span>{c.mbit ? <span class="soft">{number(c.mbit)} Mbit/s</span> : null}{c.addresses && <span class="soft mono">{c.addresses[0]?.replace(/\/\d+$/, "")}</span>}</li>)}</ul>
        {x.public && <p class="small">{word("Public address")} <span class="mono">{x.public}</span></p>}</>;
    }
    case "apps": { const x = d as List; return <><Count of={x} none={word("All apps are fine")} some={n => n === 1 ? word("1 app needs attention") : word(`${n} apps need attention`)} /><Items of={x.items} empty="" /></>; }
    case "notices": { const x = d as List; return <><Count of={x} none={word("No new notifications")} some={n => n === 1 ? word("1 new notification") : word(`${n} new notifications`)} /><Items of={x.items} empty="" /></>; }
    case "backups": {
      const x = d as Backups;
      return <><p class="wbig"><Level of={x.failed ? "warning" : x.jobs ? "" : "note"} />{!x.jobs ? word("No backups are planned") : x.failed ? word(`${x.failed} of ${x.jobs} failed`) : word("Backups are fine")}</p>
        <p class="small soft">{x.good && word("Last good") + " " + ago(x.good)}{x.good && x.next && " · "}{x.next && word("next") + " " + hour(new Date(x.next))}</p><Items of={x.items} empty="" /></>;
    }
    case "drives": {
      const x = d as Drives;
      return <><p class="wbig"><Level of={x.bad ? "urgent" : x.watch ? "warning" : ""} />{x.bad ? word(`${x.bad} drives look bad`) : x.watch ? word(`${x.watch} drives to watch`) : x.good ? word(`${x.good} drives are healthy`) : word("No readings yet")}</p><Items of={x.items} empty="" /></>;
    }
    case "pihole": {
      const x = d as Today;
      return <><p class="wbig">{number(x.percent, 1)} % <span class="small soft">{word("blocked")}</span></p><p class="small">{word(`${number(x.blocked)} of ${number(x.queries)} requests in 24 hours`)}</p></>;
    }
    case "media": {
      const x = d as Media;
      return <><p class="wbig">{!x.count ? word("Nothing plays") : x.count === 1 ? word("1 stream") : word(`${x.count} streams`)}</p>{x.playing && <ul class="wlist">{x.playing.map((p, i) => <li key={i} class="meterRow"><span class="wgrow"><strong>{p.title}</strong> <span class="small soft">{p.who}{p.paused && " · " + word("paused")}</span><Meter part={p.percent} label={p.title} /></span></li>)}</ul>}</>;
    }
    case "downloads": {
      const x = d as Transfers;
      return <><p class="wbig"><Icon name="down" size={16} /> {rate(x.down)} <Icon name="up" size={16} /> {rate(x.up)}</p><p class="small soft">{x.active === 1 ? word("1 active") : word(`${x.active} active`)}</p>
        {x.items && <ul class="wlist">{x.items.map((t, i) => <li key={i} class="meterRow"><span class="wgrow"><span class="small">{t.name}</span><Meter part={t.percent} label={t.name} /></span></li>)}</ul>}</>;
    }
  }
  return null;
}

/** The widgets of a page, if it has any. They ask again every 30 seconds while the page is seen. */
export function Widgets({ admin, apps }: { admin: boolean; apps: T.HomeShown[] }) {
  const g = useGet<T.HomeWidgets>(admin ? "/home/widgets?admin=1" : "/home/widgets", 30), l = g.data?.widgets ?? [];
  if (!l.length) return null;
  return <section class="widgets" aria-label={word("Widgets")}>{l.map(w => <article key={w.id} class={"widget " + w.kind + (w.wide ? " wide" : "")}><h2>{w.kind === "clock" && w.place && !w.data ? w.place : kindName(w.kind)}</h2><Body w={w} apps={apps} /></article>)}</section>;
}

let made = 0;
const fresh = (kind: string, everyone: boolean): T.HomeWidget => ({ id: (Date.now().toString(36) + (made++).toString(36)).slice(-12), kind, admin: !everyone, everyone, wide: kind === "storage" || kind === "media" || kind === "downloads" ? true : undefined, ...(services[kind] ? { service: services[kind]![0]![0] } : {}) });

/** The list of widgets, for one page, to change and put in order. Dragging or the arrows change it. */
export function WidgetList({ value, set, everyone }: { value: T.HomeWidget[]; set: (l: T.HomeWidget[]) => void; everyone: boolean }) {
  const mine = value.filter(w => everyone ? w.everyone : w.admin), [edit, open] = useState<string>(), [held, hold] = useState<string>(), [add, choose] = useState("");
  const latest = useRef(value);
  latest.current = value;
  const change = (id: string, y: Partial<T.HomeWidget>) => set(value.map(w => w.id === id ? { ...w, ...y } : w));
  // puts a widget at another place on this page, also when widgets of the other page are between
  const move = (id: string, to: number) => {
    const all = latest.current, here = all.filter(w => everyone ? w.everyone : w.admin), from = here.findIndex(w => w.id === id);
    if (from < 0 || to < 0 || to >= here.length || to === from) return;
    const order = here.map(w => w.id); order.splice(from, 1); order.splice(to, 0, id);
    const slots = all.map((w, i) => here.includes(w) ? i : -1).filter(i => i >= 0), next = [...all];
    slots.forEach((at, i) => { next[at] = all.find(w => w.id === order[i])!; });
    latest.current = next;
    set(next);
  };
  const grab = (id: string) => (e: PointerEvent) => {
    if (e.button) return;
    e.preventDefault(); hold(id);
    const box = (e.currentTarget as HTMLElement).closest(".widgetList")!;
    const on = (m: PointerEvent) => {
      const over = document.elementFromPoint(m.clientX, m.clientY)?.closest<HTMLElement>("[data-widget]"), list = [...box.querySelectorAll<HTMLElement>("[data-widget]")];
      if (over && !box.contains(over)) return;
      if (over && over.dataset.widget !== id) move(id, list.indexOf(over));
    };
    const off = () => { hold(undefined); removeEventListener("pointermove", on); removeEventListener("pointerup", off); removeEventListener("pointercancel", off); };
    addEventListener("pointermove", on); addEventListener("pointerup", off); addEventListener("pointercancel", off);
  };
  const keys = (id: string, i: number) => (e: KeyboardEvent) => {
    const to = e.key === "ArrowUp" ? i - 1 : e.key === "ArrowDown" ? i + 1 : -2;
    if (to === -2 || e.target !== e.currentTarget) return;
    e.preventDefault(); move(id, to); requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-widget="${CSS.escape(id)}"]`)?.focus());
  };
  const one = value.find(w => w.id === edit);
  return <div class="widgetList">{mine.length ? <ul class="plainList">{mine.map((w, i) => <li key={w.id} data-widget={w.id} tabIndex={0} class={held === w.id ? "wheld" : ""} onKeyDown={keys(w.id, i)} aria-label={kindName(w.kind) + ", " + word(`place ${i + 1}`)}>
    <span class="wgrip" onPointerDown={grab(w.id)} title={word("Drag to move it")} aria-hidden="true"><Icon name="grip" size={18} /></span><strong class="wgrow">{kindName(w.kind)}{w.kind === "clock" && w.place ? ": " + w.place : ""}{services[w.kind] ? ": " + (services[w.kind]!.find(s => s[0] === w.service)?.[1] ?? "") : ""}</strong>
    <span class="does"><button type="button" class="quiet" disabled={!i} aria-label={word("Up")} title={word("Up")} onClick={() => move(w.id, i - 1)}><Icon name="up" size={18} thick={2.2} /></button><button type="button" class="quiet" disabled={i === mine.length - 1} aria-label={word("Down")} title={word("Down")} onClick={() => move(w.id, i + 1)}><Icon name="down" size={18} thick={2.2} /></button>
      <button type="button" class="quiet" aria-pressed={!!w.wide} onClick={() => change(w.id, { wide: !w.wide || undefined })}>{w.wide ? word("Wide") : word("Small")}</button><button type="button" onClick={() => open(w.id)}>Edit</button></span></li>)}</ul> : <p class="soft small">No widgets on this page.</p>}
    <div class="row"><Select aria-label={word("Widget to add")} value={add} set={choose} of={[["", word("Add a widget …")], ...kinds]} /><button type="button" disabled={!add} onClick={() => { set([...value, fresh(add, everyone)]); choose(""); }}>Add</button></div>
    {one && <WidgetEdit of={one} close={() => open(undefined)} done={x => { set(value.map(w => w.id === x.id ? x : w)); open(undefined); }} remove={() => { set(value.filter(w => w.id !== one.id)); open(undefined); }} />}</div>;
}

/** The settings of one widget. */
function WidgetEdit({ of, done, close, remove }: { of: T.HomeWidget; done: (w: T.HomeWidget) => void; close: () => void; remove: () => void }) {
  const [w, set] = useState(of), [lat, sLat] = useState(of.lat ? String(of.lat) : ""), [lon, sLon] = useState(of.lon ? String(of.lon) : ""), [bad, fail] = useState<Error>(), put = (y: Partial<T.HomeWidget>) => set({ ...w, ...y });
  const ok = () => {
    const a = +lat.replace(",", "."), b = +lon.replace(",", ".");
    if (w.kind === "clock" && w.weather && (!lat || !lon || isNaN(a) || isNaN(b) || Math.abs(a) > 90 || Math.abs(b) > 180)) { fail(new Error(word("The weather needs the place's latitude and longitude, such as 52.52 and 13.41."))); return; }
    done({ ...w, lat: w.kind === "clock" && lat ? a : undefined, lon: w.kind === "clock" && lon ? b : undefined });
  };
  const links = w.links ?? [];
  return <Dialog title={kindName(w.kind)} close={close} submit={ok}><div class="stack">
    <Check on={!!w.admin} set={admin => put({ admin: admin || undefined })}>On the administrator's page</Check><Check on={!!w.everyone} set={everyone => put({ everyone: everyone || undefined })}>On the page for everybody</Check>
    {detailed.includes(w.kind) && <Check on={!!w.details} set={details => put({ details: details || undefined })} help={word("Otherwise it says only how many. Addresses and the names of people are never shown there.")}>Everybody sees the names in it</Check>}
    {w.kind === "network" && <Check on={!!w.public_address} set={x => put({ public_address: x || undefined })} help={word("Only on the administrator's page. It's known if Dynamic DNS is on.")}>Show the public address</Check>}
    {w.kind === "clock" && <><Check on={!!w.weather} set={weather => put({ weather: weather || undefined })} help={word("The server asks open-meteo.com every 30 minutes for the weather at this place. Only the latitude and longitude are sent.")}>Show the weather</Check>
      <Field label="Place"><Text value={w.place ?? ""} maxLength={80} placeholder={word("Such as Berlin")} set={place => put({ place: place || undefined })} /></Field>
      {w.weather && <div class="row"><Field label="Latitude"><Text class="short" inputMode="decimal" value={lat} placeholder="52.52" set={sLat} /></Field><Field label="Longitude"><Text class="short" inputMode="decimal" value={lon} placeholder="13.41" set={sLon} /></Field></div>}</>}
    {w.kind === "search" && <Field label="Search address" help={word("Empty searches the apps on the home page. Otherwise %s stands for the words, such as https://duckduckgo.com/?q=%s")}><Text class="mono" value={w.engine ?? ""} placeholder="https://duckduckgo.com/?q=%s" set={engine => put({ engine: engine || undefined })} /></Field>}
    {w.kind === "bookmarks" && <><ul class="plainList">{links.map((l, i) => <li key={i} class="row"><Text aria-label={word("Title")} placeholder={word("Title")} value={l.title} maxLength={60} set={title => put({ links: links.map((x, j) => j === i ? { ...x, title } : x) })} /><Text class="mono" aria-label={word("Address")} placeholder="https://" value={l.to} set={to => put({ links: links.map((x, j) => j === i ? { ...x, to } : x) })} /><button type="button" class="quiet" aria-label={word("Remove")} onClick={() => put({ links: links.filter((_, j) => j !== i) })}><Icon name="cross" size={16} /></button></li>)}</ul>
      <div><button type="button" disabled={links.length >= 40} onClick={() => put({ links: [...links, { title: "", to: "" }] })}>Add a bookmark</button></div></>}
    {w.kind === "pihole" && <p class="small soft">It uses Pi-hole as linked under Settings, Local names.</p>}
    {services[w.kind] && <><Field label="Program"><Select value={w.service ?? ""} set={service => put({ service })} of={services[w.kind]!} /></Field>
      <Field label="Its address" help={word("Such as http://192.168.1.20:8096. The server asks it every 20 seconds while a page with this widget is open.")}><Text class="mono" value={w.to ?? ""} placeholder="http://" set={to => put({ to: to || undefined })} /></Field>
      {(w.service === "qbittorrent" || w.service === "transmission") && <Field label="User"><Text value={w.user ?? ""} autoComplete="off" set={user => put({ user: user || undefined })} /></Field>}
      <Field label={w.service === "jellyfin" || w.service === "plex" || w.service === "sabnzbd" ? word("API key") : word("Password")} help={w.kept ? word("One is kept. Empty keeps it.") : word("It is kept on the server, readable only by the system, and never shown again.")}><input type="password" autoComplete="new-password" value={w.secret ?? ""} onInput={e => put({ secret: e.currentTarget.value || undefined })} /></Field></>}
    <Wrong error={bad} />
    <footer><button type="button" class="danger" onClick={remove}>Remove</button><span class="wgrow" /><button type="button" onClick={close}>Cancel</button><button class="main">OK</button></footer></div></Dialog>;
}
