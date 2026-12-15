// The server's date and time: how the clock is, its zone, and who sets it.
import type { Page } from "./main";
import { useEffect, useMemo, useState } from "preact/hooks";
import { call, day, number, style, useGet, when } from "./api";
import { clocks, dates } from "./display";
import { Icon } from "./icons";
import { choice, common } from "./look";
import type * as T from "./types";
import { language } from "./words";
import { Card, Choice, Field, Note, SaveBar, Select, Text, useDo, Wrong } from "./ui";

/** A moment as a date whose own hours and minutes are those of another zone. */
const there = (t: number, zone: string) => { try { return new Date(new Date(t).toLocaleString("sv-SE", { timeZone: zone }).replace(" ", "T")); } catch { return new Date(t); } };
const seconds = (d: Date) => d.toLocaleTimeString(language || [], { timeStyle: "medium", ...(style.clock ? { hourCycle: style.clock === "12" ? "h12" : "h23" } : {}) });
/** How far a zone is from UTC now, in minutes. */
const away = (zone: string) => { try { const m = /GMT(?:([+-])(\d\d):(\d\d))?/.exec(new Intl.DateTimeFormat("en", { timeZone: zone, timeZoneName: "longOffset" }).format()); return m ? (m[1] === "-" ? -1 : 1) * (+(m[2] ?? 0) * 60 + +(m[3] ?? 0)) : undefined; } catch { return undefined; } };
const two = (n: number) => String(n).padStart(2, "0");
const utc = (m: number) => `UTC${m < 0 ? "−" : "+"}${two(Math.floor(Math.abs(m) / 60))}:${two(Math.abs(m) % 60)}`;
const city = (z: string) => z.split("/").slice(1).reverse().join(", ").replace(/_/g, " ") || z;
const own = Intl.DateTimeFormat().resolvedOptions().timeZone;
/** How far a clock is off, in words: 12 milliseconds, or 3 minutes. */
const much = (ms: number) => { const n = Math.abs(ms); return n < 1 ? "less than a millisecond" : n < 1000 ? `${Math.round(n)} milliseconds` : n < 120000 ? `${number(n / 1000, n < 10000 ? 1 : 0)} seconds` : n < 7200000 ? `${Math.round(n / 60000)} minutes` : `${Math.round(n / 3600000)} hours`; };

export function Clock({ me, reload }: Page) {
  const g = useGet<T.ClockSeen>("/system/clock", 30), s = useGet<T.Machine>("/system/settings"), change = me.can.includes("settings:change"), z = useGet<string[]>(change ? "/system/zones" : null);
  const [off, set] = useState<number>(), [mine, put] = useState<Partial<T.Machine>>({}), [saved, mark] = useState(false), d = useDo();
  useEffect(() => { if (g.data) set(+new Date(g.data.now) - Date.now()); }, [g.data]);
  const c = g.data, x = s.data && { ...s.data, ...mine }, keep = (y: Partial<T.Machine>) => { const n = { ...mine, ...y }; for (const k of Object.keys(n) as (keyof T.Machine)[]) if (JSON.stringify(n[k]) === JSON.stringify(s.data![k])) delete n[k]; put(n); mark(false); };
  if (!c || !x || off === undefined) return <Wrong error={g.error ?? s.error} />;
  const changes = [mine.time_zone !== undefined && "time zone", mine.clock_by_hand !== undefined && "setting the clock", mine.time_servers !== undefined && "time servers"].filter(Boolean) as string[];
  return <><Now c={c} off={off} zone={x.time_zone} />
    <fieldset disabled={!change}>
      <Card title="Time zone"><Zone zones={z.data ?? []} value={x.time_zone} set={time_zone => keep({ time_zone })} /></Card>
      <Card title="Setting the clock"><div class="stack"><Choice label="The clock is set" value={x.clock_by_hand ? "hand" : "net"} set={v => keep({ clock_by_hand: v === "hand" })} of={[["net", "by time servers"], ["hand", "manually"]]} />
        {x.clock_by_hand && <Note kind="warn">A clock that is off by a minute or more breaks two-factor sign-in, certificates and schedules.</Note>}
        {c.by_hand && x.clock_by_hand && change && <Hand zone={c.time_zone} off={off} done={n => { g.set(n); }} />}
        {x.clock_by_hand && !c.by_hand && <p class="small soft">Save first, then set the date and time.</p>}</div></Card>
      {!x.clock_by_hand && <Servers c={c} list={x.time_servers} set={time_servers => keep({ time_servers })} change={change} />}
    </fieldset>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => put({})} save={() => d.go(async () => { s.set(await call<T.Machine>("PUT", "/system/settings", mine)); put({}); mark(true); g.again(); reload(); })} />}
    <Written admin={me.role === "admin"} now={there(Date.now() + off, c.time_zone)} /></>;
}

/** The time, large, and whether it's right. */
function Now({ c, off, zone }: { c: T.ClockSeen; off: number; zone: string }) {
  const [t, tick] = useState(Date.now());
  useEffect(() => { const i = setInterval(() => tick(Date.now()), 1000); return () => clearInterval(i); }, []);
  const d = there(t + off, zone), m = away(zone), far = Math.abs(off) > 60000;
  const [icon, kind] = c.by_hand ? ["info", ""] : c.right ? ["check", "good"] : ["alert", "warn"];
  return <section class="card nowtime"><div class="in"><div class="big num" role="timer" aria-live="off">{seconds(d)}</div>
    <div>{d.toLocaleDateString(language || [], { weekday: "long" })}, {day(d)}</div><div class="soft">{city(zone)}{m !== undefined && `, ${utc(m)}`}</div>
    <p class={"sure " + kind}><Icon name={icon!} thick={2.2} /><span>{c.by_hand ? "Set manually" : !c.right ? `Not in sync. ${c.why ?? ""}` : "In Sync"}</span></p>
    {far && <Note kind="warn">The clock of the computer or phone that you are using differs from the server's by {much(off)}. One of them is wrong.</Note>}</div></section>;
}

function Zone({ zones, value, set }: { zones: string[]; value: string; set: (z: string) => void }) {
  const [q, find] = useState("");
  const all = useMemo(() => zones.filter(z => z === value || z === "UTC" || z.includes("/") && !/^(Etc|US|SystemV|posix|right)\//.test(z)).map(z => ({ z, m: away(z), words: z.replace(/[/_]/g, " ").toLowerCase() })).filter(x => x.m !== undefined).sort((a, b) => a.m! - b.m! || city(a.z).localeCompare(city(b.z))), [zones, value]);
  const w = q.toLowerCase().split(/[\s,/]+/).filter(Boolean), hits = w.length ? all.filter(x => w.every(v => x.words.includes(v) || utc(x.m!).toLowerCase().includes(v))) : all, m = away(value);
  useEffect(() => { document.querySelector(".zones [aria-selected=true]")?.scrollIntoView({ block: "nearest" }); }, [all.length]);
  return <div class="stack"><p><strong>{city(value)}</strong>{m !== undefined && <span class="soft"> {utc(m)}</span>}{own !== value && zones.includes(own) && <> <button type="button" onClick={() => set(own)}>Use this computer's: {city(own)}</button></>}</p>
    <Field label="Search by City"><Text type="search" value={q} set={find} placeholder="For example: Berlin, New York, Tokyo" /></Field>
    <ul class="zones" role="listbox" aria-label="Time zones" tabIndex={0}>{hits.map(x => <li key={x.z} role="option" aria-selected={x.z === value}><button type="button" tabIndex={-1} onClick={() => set(x.z)}><span class="num soft">{utc(x.m!)}</span><span>{city(x.z)}</span><span class="soft small">{x.z.includes("/") && x.z.split("/")[0]}</span></button></li>)}{zones.length > 0 && !hits.length && <li class="soft in">There is no such city in the list. Take a large one in the same country.</li>}</ul></div>;
}

/** A date and a time that somebody gives. */
function Hand({ zone, off, done }: { zone: string; off: number; done: (c: T.ClockSeen) => void }) {
  const now = there(Date.now() + off, zone), iso = `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`, [date, setDate] = useState(iso), [time, setTime] = useState(`${two(now.getHours())}:${two(now.getMinutes())}`), d = useDo(), [ok, say] = useState(false);
  const send = (t: Date) => d.go(async () => { say(false); done(await call<T.ClockSeen>("PUT", "/system/clock", { time: t.toISOString() })); say(true); });
  // The same hour in the server's zone: what it shows at that moment is compared, twice, as summer time may end between.
  const at = () => { const want = +new Date(`${date}T${time}:00`); let t = want; for (let i = 0; i < 2; i++) t += want - +there(t, zone); return new Date(t); };
  return <div class="stack"><Wrong error={d.error} /><Field label="Date"><input type="date" class="short" value={date} min="2026-01-01" max="2099-12-31" onInput={e => setDate(e.currentTarget.value)} /></Field><Field label="Time"><input type="time" class="short" value={time} onInput={e => setTime(e.currentTarget.value)} /></Field>
    <div class="row pad"><button type="button" disabled={d.busy || !date || !time} onClick={() => send(at())}>Set the clock</button><button type="button" disabled={d.busy} onClick={() => send(new Date())}>Take the time of this computer</button>{ok && <span class="good" role="status">The clock is set.</span>}</div></div>;
}

function Servers({ c, list, set, change }: { c: T.ClockSeen; list: string[]; set: (l: string[]) => void; change: boolean }) {
  const [add, type] = useState(""), [said, tell] = useState<Record<string, T.ClockTried | "…">>({}), all = list.length ? list : c.usual_servers, name = add.trim(), ok = /^[A-Za-z0-9]([A-Za-z0-9.:-]*[A-Za-z0-9])?$/.test(name) && !list.includes(name) && list.length < 8;
  const ask = async (s: string) => { tell(o => ({ ...o, [s]: "…" })); const r = await call<T.ClockTried>("POST", "/system/clock/try", { server: s }).catch((e: Error): T.ClockTried => ({ server: s, good: false, off_ms: 0, took_ms: 0, why: e.message })); tell(o => ({ ...o, [s]: r })); };
  const put = () => { if (ok) { set([...list, name]); type(""); } };
  return <Card title="Time servers" right={change && all.length > 1 && <button type="button" onClick={() => all.forEach(ask)}>Try all</button>}><div class="stack"><p>{list.length ? "Only these are used. Remove all to go back to the defaults." : "Defaults. Servers you add replace them."}</p>
    <ul class="asked">{all.map(s => { const r = said[s]; return <li key={s}><span class="mono">{s}</span><span class="small">{r === "…" ? "Asking …" : r ? r.good ? <span class="good">It answers. This clock differs by {much(r.off_ms)}.</span> : <span class="bad">It can't be used: {r.why}.</span> : s === c.server ? <span class="good">in use now</span> : ""}</span><span class="row end">{change && <button type="button" disabled={r === "…"} onClick={() => ask(s)}>Try</button>}{change && list.length > 0 && <button type="button" onClick={() => set(list.filter(y => y !== s))}>Remove</button>}</span></li>; })}</ul>
    {change && list.length < 8 && <div class="row"><Text class="short" aria-label="Another time server" placeholder="ntp.example.org" value={add} set={type} onKeyDown={(e: KeyboardEvent) => { if (e.key === "Enter") { e.preventDefault(); put(); } }} /><button type="button" disabled={!ok} onClick={put}>Add</button></div>}</div></Card>;
}

/** How dates and times are written for all who haven't chosen it themselves. */
function Written({ admin, now }: { admin: boolean; now: Date }) {
  const [c, set] = useState(choice()), d = useDo(), all = c.everybody ?? {}, put = (x: T.ThemeCommon) => d.go(async () => { try { await common(x); } finally { set(choice()); } });
  if (!admin) return null;
  return <Card title="How dates and times are written"><div class="stack"><Wrong error={d.error} />
    <Field label="Dates"><Select value={all.dates ?? ""} disabled={d.busy} set={v => put({ dates: v })} of={[["", "As in each browser"], ...dates]} /></Field>
    <Field label="Time"><Select value={all.clock ?? ""} disabled={d.busy} set={v => put({ clock: v })} of={[["", "As in each browser"], ...clocks]} /></Field>
    <p class="small center">{`For example: ${when(now.toISOString())}`}</p></div></Card>;
}
