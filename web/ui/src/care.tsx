// The parts of the settings for disks, pools and the mover. Disk settings shows them all, and
// Schedules only those that are about times.
import { useState } from "preact/hooks";
import { call, capital, clock, useGet } from "./api";
import { Often } from "./fields";
import type * as T from "./types";
import { Check, Field, Select } from "./ui";
import { word } from "./words";

export const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const minutes = (s: string) => { const [h, m] = s.split(":").map(Number); return (h || 0) * 60 + (m || 0); };
export const Time = ({ value, set }: { value: number; set: (n: number) => void }) => <input type="time" class="short" value={clock(value)} onInput={e => e.currentTarget.value && set(minutes(e.currentTarget.value))} />;
export const Num = ({ value, set, ...p }: { value: number; set: (n: number) => void; min?: number; max?: number; "aria-label"?: string }) => <input type="number" class="short" value={value} {...p} onInput={e => set(Math.round(+e.currentTarget.value) || 0)} />;

/** Changes to the settings: whole values, or single ones of a group. */
export type Edits = { [K in keyof T.Settings]?: T.Settings[K] extends unknown[] | string | boolean ? T.Settings[K] : Partial<T.Settings[K]> };
export interface Care { x: T.Settings; put: (e: Edits) => void }

/** The settings with what was changed here and isn't saved yet. Only that is sent, so that two pages don't undo each other's work. */
export function useCare() {
  const g = useGet<T.Settings>("/array/settings"), [edits, edit] = useState<Edits>({}), [saved, mark] = useState(false), [busy, work] = useState(false), [error, fail] = useState<Error>();
  const list = (v: unknown) => Array.isArray(v) || typeof v !== "object" || v === null;
  const over = (a: object, b: object) => Object.fromEntries([...Object.entries(a), ...Object.entries(b).map(([k, v]) => [k, list(v) ? v : { ...(a as Record<string, object>)[k], ...v }])]);
  const x = g.data && over(g.data, edits) as unknown as T.Settings;
  return {
    x, error: error ?? g.error, saved, busy, changed: Object.keys(edits) as (keyof T.Settings)[], edits,
    put: (e: Edits) => { edit(was => over(was, e)); mark(false); }, undo: () => { edit({}); fail(undefined); },
    save: async () => { work(true); fail(undefined); try { g.set(await call<T.Settings>("PUT", "/array/settings", edits)); edit({}); mark(true); return true; } catch (e) { fail(e as Error); return false; } finally { work(false); } },
  };
}

export function ParityPart({ x, put }: Care) {
  const c = x.parity_check, check = (y: Partial<T.Schedule>) => put({ parity_check: { ...c, ...y } });
  return <div class="stack"><p class="soft">It reads every disk and compares it with parity. So hidden errors are found before a disk is lost.</p><div class="two">
    <Field label="How often"><Select value={c.every} set={every => check({ every, day: c.day || 1, month: c.month || 1 })} of={[["off", "Never"], ["week", "Every week"], ["month", "Every month"], ["quarter", "Every three months"], ["year", "Every year"]]} /></Field>
    {c.every === "week" && <Field label="On"><Select value={String(c.weekday ?? 0)} set={v => check({ weekday: +v })} of={days.map((n, i): [string, string] => [String(i), n])} /></Field>}
    {["month", "quarter", "year"].includes(c.every) && <Field label="On day" help="In shorter months, the last day."><Num value={c.day ?? 1} min={1} max={31} set={day => check({ day })} /></Field>}
    {["quarter", "year"].includes(c.every) && <Field label={c.every === "year" ? "Of" : "Beginning in"}><Select value={String(c.month ?? 1)} set={v => check({ month: +v })} of={months.map((n, i): [string, string] => [String(i + 1), n])} /></Field>}
    {c.every !== "off" && <Field label="From"><Time value={c.from} set={from => check({ from, ...(c.from === c.to ? { to: from } : {}) })} /></Field>}
    {c.every !== "off" && c.from !== c.to && <Field label="Until"><Time value={c.to} set={to => check({ to })} /></Field>}</div>
    {c.every !== "off" && <><Check on={c.from !== c.to} set={on => check({ to: on ? (c.from + 360) % 1440 : c.from })}>Pause in the morning, and go on the next night</Check>
      <Check on={!!c.correct} set={correct => check({ correct })} help="Off is safer: errors are reported and you decide.">Correct parity without asking</Check></>}</div>;
}

/** The mover's times, as a plan and back. */
const planOf = (m: T.MoverCare) => { const [h, n] = m.at.split(":").map(Number), d = days.findIndex(x => x.toLowerCase() === m.weekday.toLowerCase()); return m.every === "hour" ? `${n} * * * *` : m.every === "month" ? `${n} ${h} ${m.day || 1} * *` : `${n} ${h} * * ${m.every === "week" ? Math.max(0, d) : "*"}`; };
const careOf = (w: string): Partial<T.MoverCare> => { const [n, h, date, , d] = w.split(" "), at = `${h === "*" ? "00" : h!.padStart(2, "0")}:${n!.padStart(2, "0")}`; return h === "*" ? { every: "hour", at } : date !== "*" ? { every: "month", at, day: +date! } : d === "*" ? { every: "day", at } : { every: "week", at, weekday: days[+d![0]!]!.toLowerCase() }; };

export function MoverPart({ x, put }: Care) {
  const m = x.mover, mover = (y: Partial<T.MoverCare>) => put({ mover: y });
  return <div class="stack"><p class="soft">It moves files between the two places of a share, usually from a fast pool to the array.</p>
    <Check on={m.every !== "never"} set={on => mover({ every: on ? "day" : "never" })} help="Otherwise it only runs when you start it.">Move files by a plan</Check>
    <div class="two">{m.every !== "never" && <Often one steady value={planOf(m)} set={w => mover(careOf(w))} only={["hour", "day", "week", "month"]} />}
      <Field label="Only from pools that are fuller than, in percent" help="0 always moves."><Num value={m.only_above_percent} min={0} max={99} set={only_above_percent => mover({ only_above_percent })} /></Field>
      <Field label="Only files older than, in days" help="0 moves all."><Num value={m.older_than_days} min={0} set={older_than_days => mover({ older_than_days })} /></Field></div>
    <Check on={m.compare} set={compare => mover({ compare })} help="Slower, but a file that was copied wrongly is noticed while the original still exists.">Read every copy again before the original is deleted</Check>
    <Check on={m.during_parity_check} set={during_parity_check => mover({ during_parity_check })} help="Both get slower.">Also move files while parity is checked</Check></div>;
}

export const ScrubPart = ({ x, put }: Care) => <div class="two"><Field label="Compare every file with its checksum" help="Btrfs and ZFS pools. Finds and repairs silent corruption from a second copy."><Select value={String(x.pools.scrub_days)} set={v => put({ pools: { scrub_days: +v } })} of={[["0", word("never")], ["7", "every week"], ["14", "every two weeks"], ["30", "every 30 days"], ["90", "every 90 days"]]} /></Field><FromPart x={x} put={put} /></div>;
export const TrimPart = ({ x, put }: Care) => <div class="two"><Field label="Tell SSDs which space is free" help="It keeps them fast, and they last longer."><Select value={String(x.pools.trim_days)} set={v => put({ pools: { trim_days: +v } })} of={[["0", word("never")], ["1", "every day"], ["7", "every week"], ["30", "every 30 days"]]} /></Field><FromPart x={x} put={put} /></div>;
export const FromPart = ({ x, put }: Care) => <Field label="Not before" help="Both begin within three hours after this time."><Time value={x.pools.from} set={from => put({ pools: { from } })} /></Field>;

export const TestPart = ({ x, put }: Care) => <div class="two">
  <Field label="Short health test" help="It takes two minutes."><Select value={String(x.disks.short_test_days)} set={v => put({ disks: { short_test_days: +v } })} of={[["0", word("never")], ["1", "every day"], ["7", "every week"], ["14", "every two weeks"], ["30", "every 30 days"]]} /></Field>
  <Field label="Long health test" help="It takes hours. The drive can be used meanwhile."><Select value={String(x.disks.extended_test_days)} set={v => put({ disks: { extended_test_days: +v } })} of={[["0", word("never")], ["30", "every 30 days"], ["60", "every 60 days"], ["91", "every three months"], ["182", "every six months"]]} /></Field></div>;

/** Drives that wake up together. */
export function Together({ x, put }: { x: T.Care; put: (g: string[][]) => void }) {
  const g = useGet<T.Drive[]>("/drives"), ds = (g.data ?? []).filter(d => d.kind === "hdd" && !d.silent), groups = x.groups ?? [], at = (id: string) => groups.findIndex(q => q.includes(id));
  const move = (id: string, to: number) => { const next = groups.map(q => q.filter(i => i !== id)); if (to >= next.length) next.push([id]); else if (to >= 0) next[to]!.push(id); put(next.filter(q => q.length)); };
  if (ds.length < 2) return null;
  const label = (i: number) => "Group " + (i + 1);
  return <div class="stack"><h3>Drives that wake up together</h3><p class="soft">Disks in a group spin up together.</p>
    <details open={groups.length > 0}><summary>{groups.length ? `${groups.length} ${groups.length === 1 ? "group" : "groups"}` : "No groups"}</summary><table><tbody>{ds.map(d => <tr key={d.id}><td><strong>{capital(d.name ?? d.device)}</strong> <span class="small soft mono">{d.id}</span></td><td><Select aria-label={`Group of ${d.name ?? d.device}`} value={String(at(d.id))} set={v => move(d.id, +v)} of={[["-1", "by itself"], ...groups.map((_, i): [string, string] => [String(i), label(i)]), ...(at(d.id) >= 0 && groups[at(d.id)]!.length === 1 ? [] : [[String(groups.length), "a new group"] as [string, string]])]} /></td></tr>)}</tbody></table></details></div>;
}
