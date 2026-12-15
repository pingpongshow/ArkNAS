// Two fields that many pages need: one for a folder, and one for how often and when.
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { call, day, hour } from "./api";
import { Icon } from "./icons";
import { language } from "./words";
import type * as T from "./types";
import { Field, Select, Text, useDo, Wrong } from "./ui";

type Asks = "backup" | "docker" | "vms" | "shares" | "system" | "plugins";
let fields = 0;

/** A folder on storage: typed, or chosen from a list below the field. “of” says which settings need it. */
export function Folder({ label, help, value, set, of, placeholder = "/mnt/user/…", required, bare }: { label: string; help?: ComponentChildren; value: string; set: (s: string) => void; of: Asks; placeholder?: string; required?: boolean; bare?: boolean }) {
  const [id] = useState(() => "folder" + fields++), [open, show] = useState(false);
  const inside = <><div class="pick"><Text id={id} class="mono" value={value} set={set} placeholder={placeholder} required={required} aria-label={bare ? label : undefined} /><button type="button" aria-expanded={open} aria-controls={id + "-list"} onClick={() => show(!open)}><Icon name="folder" size={16} />{open ? "Close" : "Choose"}</button></div>
    {open && <Tree id={id + "-list"} at={value} set={set} of={of} />}</>;
  return bare ? inside : <div class="field"><span><label for={id}>{label}</label></span>{inside}{help && <small>{help}</small>}</div>;
}

export function Tree({ id, at, set, of }: { id: string; at: string; set: (s: string) => void; of: Asks }) {
  const [v, show] = useState<T.FilesFolders>(), [name, setName] = useState<string>(), d = useDo();
  const open = async (p: string) => show(await call<T.FilesFolders>("GET", `/folders?path=${encodeURIComponent(p)}&for=${of}`));
  // What was typed may not be there yet: then the closest folder around it is shown.
  useEffect(() => {
    d.go(async () => {
      for (let p = at.startsWith("/mnt/") ? at.replace(/\/+$/, "") : "/mnt/user"; ; p = p.slice(0, p.lastIndexOf("/"))) {
        try { return await open(p); } catch (e) { if (p === "/mnt" || !p.startsWith("/mnt/")) throw e; }
      }
    });
  }, []);
  const into = (p: string) => d.go(async () => { await open(p); set(p); setName(undefined); });
  const top = !v || v.path === "/mnt" || v.path === "/mnt/user" || v.path === "/mnt/disks" || v.path === "/mnt/remotes";
  const make = () => d.go(async () => { const n = name!.trim(); show(await call<T.FilesFolders>("POST", "/folders", { path: v!.path, name: n, for: of })); await into(`${v!.path}/${n}`); });
  return <div class="folders" id={id}><Wrong error={d.error} />
    {v && <><div class="row"><button type="button" class="quiet" disabled={!v.up || d.busy} onClick={() => d.go(async () => { const up = v.up!; await open(up); setName(undefined); if (up.split("/").length > 3) set(up); })}><Icon name="up" size={16} />Up</button><strong class="mono">{v.path}</strong>
      {!top && name === undefined && <button type="button" class="quiet" onClick={() => setName("")}><Icon name="add" size={16} />New folder</button>}</div>
      {name !== undefined && <div class="row"><input type="text" class="short" aria-label="Name of the new folder" placeholder="Name of the new folder" value={name} autofocus onInput={e => setName(e.currentTarget.value)} onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); if (name.trim()) make(); } }} /><button type="button" disabled={d.busy || !name.trim()} onClick={make}>Make it</button><button type="button" class="quiet" onClick={() => setName(undefined)}>Cancel</button></div>}
      <ul>{v.here.map(n => <li key={n}><button type="button" disabled={d.busy} onClick={() => into(`${v.path}/${n}`)}><Icon name="folder" size={16} />{n}</button></li>)}{!v.here.length && <li class="soft">There are no folders in it.</li>}{!!v.more && <li class="soft">{v.more} more aren't shown. Type the name instead.</li>}</ul></>}
  </div>;
}

const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const short = (n: number) => new Date(2023, 0, 1 + n).toLocaleDateString(language || [], { weekday: "short" });
const two = (s: string | number) => String(s).padStart(2, "0");

/** A plan as people say it. What can't be said this way stays five fields. */
export interface Said { kind: "hour" | "day" | "week" | "month" | "own"; at: string; every: string; on: string[]; date: string; months: string }
const usual: Said = { kind: "day", at: "03:00", every: "1", on: ["1"], date: "1", months: "1" };
export function read(plan: string): Said {
  const m = /^(\d+) (\*(?:\/(?:2|3|4|6|8|12))?|\d+) (\*|\d+) (\*(?:\/(?:2|3|4|6|12))?) (\*|[0-6](?:,[0-6])*)$/.exec(plan.trim());
  const own: Said = { ...usual, kind: "own" };
  if (!m || +m[1]! > 59) return own;
  const [, min, h, date, months, on] = m as unknown as string[];
  if (h!.startsWith("*")) return date === "*" && months === "*" && on === "*" ? { ...usual, kind: "hour", at: "00:" + two(min!), every: h!.slice(2) || "1" } : own;
  const at = `${two(h!)}:${two(min!)}`;
  if (+h! > 23) return own;
  if (date !== "*") return on === "*" && +date! > 0 && +date! < 32 ? { ...usual, kind: "month", at, date: date!, months: months!.slice(2) || "1" } : own;
  if (months !== "*") return own;
  return on === "*" ? { ...usual, at } : { ...usual, kind: "week", at, on: on!.split(",") };
}
export function write(x: Said): string {
  const [h, m] = x.at.split(":").map(Number), months = x.months === "1" ? "*" : "*/" + x.months;
  return x.kind === "hour" ? `${m} ${x.every === "1" ? "*" : "*/" + x.every} * * *` : x.kind === "week" ? `${m} ${h} * * ${[...x.on].sort().join(",")}` : x.kind === "month" ? `${m} ${h} ${x.date} ${months} *` : `${m} ${h} * * *`;
}

/** The server's own clock, also if this browser is in another place. */
const there = (s: string) => new Date(s.slice(0, 19));
const named = (s: string) => `${there(s).toLocaleDateString(language || [], { weekday: "long" })}, ${day(there(s))}, ${hour(there(s))}`;

/** How often and when. “only” are the kinds that this plan can have, “one” allows one weekday, and
    “steady” has no steps of several hours. “as” is for a page that asks for the kind itself. */
export function Often({ value, set, only = ["hour", "day", "week", "month", "own"], one, steady, as, label = "How often" }: { value: string; set: (s: string) => void; only?: Said["kind"][]; one?: boolean; steady?: boolean; as?: Said["kind"]; label?: string }) {
  const r = read(value), [own, hold] = useState(r.kind === "own"), x: Said = as ? { ...r, kind: as } : own ? { ...r, kind: "own" } : r, put = (y: Partial<Said>) => set(write({ ...r, ...y }));
  const [next, tell] = useState<T.PlanNext>(), [why, say] = useState("");
  useEffect(() => {
    let over = false;
    const t = setTimeout(() => call<T.PlanNext>("POST", "/plan", { plan: value }).then(n => { if (!over) { tell(n); say(""); } }, e => { if (!over) { tell(undefined); say(e.message); } }), 250);
    return () => { over = true; clearTimeout(t); };
  }, [value]);
  const kinds = ([["hour", "Every hour, or every few hours"], ["day", "Every day"], ["week", "On certain weekdays"], ["month", "On a day of the month"], ["own", "Own plan"]] as [string, string][]).filter(k => only.includes(k[0] as Said["kind"]));
  const away = next && next.zone !== zone(new Date());
  return <>{!as && <Field label={label}><Select value={x.kind} set={k => { if (k === "own") return hold(true); hold(false); put({ kind: k as Said["kind"] }); }} of={kinds} /></Field>}
    {x.kind === "hour" && <>{!steady && <Field label="Every"><Select value={x.every} set={every => put({ every })} of={[["1", "hour"], ...["2", "3", "4", "6", "8", "12"].map((n): [string, string] => [n, `${n} hours`])]} /></Field>}
      <Field label="Minute"><input type="number" class="short" min={0} max={59} value={+x.at.slice(3)} onInput={e => { const n = +e.currentTarget.value; if (e.currentTarget.value && n >= 0 && n < 60) put({ at: "00:" + two(n) }); }} /></Field></>}
    {x.kind === "week" && (one ? <Field label="On"><Select value={x.on[0]!} set={d => put({ on: [d] })} of={[1, 2, 3, 4, 5, 6, 0].map((n): [string, string] => [String(n), days[n]!])} /></Field>
      : <div class="field" role="group" aria-label="Weekdays"><span>On</span><div class="chips">{[1, 2, 3, 4, 5, 6, 0].map(n => { const is = x.on.includes(String(n)); return <label key={n} class={is ? "on" : ""}><input type="checkbox" checked={is} disabled={is && x.on.length === 1} onChange={() => put({ on: is ? x.on.filter(y => y !== String(n)) : [...x.on, String(n)] })} />{short(n)}</label>; })}</div></div>)}
    {x.kind === "month" && <><Field label="Day of the month" help={+x.date > 28 ? "Months without this day are left out." : undefined}><Select value={x.date} set={date => put({ date })} of={Array.from({ length: 31 }, (_, i) => String(i + 1))} /></Field>
      <Field label="Months"><Select value={x.months} set={months => put({ months })} of={[["1", "every month"], ["2", "every second month"], ["3", "every third month"], ["6", "twice a year"], ["12", "once a year"]]} /></Field></>}
    {x.kind !== "own" && x.kind !== "hour" && <Field label="At"><input type="time" class="short" required value={x.at} onInput={e => e.currentTarget.value && put({ at: e.currentTarget.value })} /></Field>}
    {x.kind === "own" && <Field label="Minute, hour, day, month, weekday" help="Such as 30 4 * * 1 for every Monday at 04:30. */15 means every 15."><Text class="mono" value={value} set={set} required /></Field>}
    <p class="small soft next" aria-live="polite">{why ? <span class="bad">{why}</span> : next?.next.length ? <>Next time: <strong>{named(next.next[0]!)}</strong>{next.next[1] && <>, then {named(next.next[1]!)}</>}{away && " (by the server's clock)"}</> : next ? "This plan never comes." : "…"}</p></>;
}
const zone = (d: Date) => { const m = -d.getTimezoneOffset(); return (m < 0 ? "-" : "+") + two(Math.floor(Math.abs(m) / 60)) + ":" + two(Math.abs(m) % 60); };

/** A plan in a few words, for lists. */
export function Plan({ of }: { of: string }) {
  const x = read(of), h = hour(new Date(2023, 0, 1, +x.at.slice(0, 2), +x.at.slice(3)));
  switch (x.kind) {
    case "hour": return <>{x.every === "1" ? "every hour" : `every ${x.every} hours`}</>;
    case "day": return <>{`every day at ${h}`}</>;
    case "week": return <>{`${[...x.on].sort((a, b) => (+a || 7) - (+b || 7)).map(n => short(+n)).join(", ")} at ${h}`}</>;
    case "month": return <>{x.months === "1" ? `on day ${x.date} of each month at ${h}` : x.months === "12" ? `once a year, on day ${x.date} of the month, at ${h}` : `every ${x.months} months, on day ${x.date}, at ${h}`}</>;
  }
  return <>plan <span class="mono">{of}</span></>;
}
