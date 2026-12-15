// How the pages look and how things are written: the theme, and what is the same in each theme.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, degrees, number, when } from "./api";
import { tone, fullness } from "./dashboard";
import { choice, named, notPlain, plain, save, usual } from "./look";
import { Looks } from "./looks";
import type * as T from "./types";
import { languages, word } from "./words";
import { Card, Check, Field, Link, Meter, Note, Select, Sides, Sure, useDo, Wrong } from "./ui";

export type Put = (x: Partial<T.ThemeChoice>) => Promise<unknown>;
export const dates: [string, string][] = [["iso", "2026-12-31"], ["dots", "31.12.2026"], ["day", "31/12/2026"], ["month", "12/31/2026"]];
export const clocks: [string, string][] = [["24", "18:30"], ["12", "6:30 PM"]];

/** The page "Display". */
export function Display({ me }: Page) {
  const [c, set] = useState(choice()), d = useDo(), [edit, open] = useState(false), [back, ask] = useState(false);
  const put: Put = x => d.go(async () => { try { await save({ ...choice(), ...x }); } finally { set(choice()); } });
  return <>
    {plain() && <Note>This tab shows the standard look. <button onClick={() => { notPlain(); set({ ...choice() }); }}>Use my theme again</button></Note>}
    <Wrong error={d.error} />
    <Looks me={me} c={c} put={put} busy={d.busy} editing={open} />
    {!edit && <><hr class="part" /><Own me={me} c={c} put={put} busy={d.busy} />
      <div class="row"><button type="button" onClick={() => ask(true)}>As it came …</button><span class="small soft">If a theme ever makes the pages unreadable, add <span class="mono">?theme=default</span> to the address.</span></div></>}
    {back && <Sure title="Everything as it came?" yes="As it came" close={() => ask(false)} go={() => save({ ...usual, own: choice().own }).then(() => set(choice()))}><p>Every choice on this page becomes what a new server has. Your own themes stay.</p></Sure>}
  </>;
}

/** What somebody reads stays the same in every theme. */
function Own({ me, c, put, busy }: { me: T.Me; c: T.ThemeChoice; put: Put; busy: boolean }) {
  const one = (k: "dates" | "clock" | "numbers" | "degrees" | "start" | "size" | "units" | "gauge" | "devices" | "users_in", label: string, of: [string, string][], help?: preact.ComponentChildren) => <Field label={label} help={help}><Select value={c[k] ?? ""} disabled={busy} set={v => put({ [k]: v || undefined })} of={of} /></Field>;
  const sides = (k: "size" | "units" | "devices" | "users_in" | "degrees", label: string, of: [string, string][]) => <div class="field"><span>{label}</span><Sides label={label} value={c[k] ?? ""} off={busy} set={v => put({ [k]: v || undefined })} of={of} /></div>;
  const yes = (k: "wwn" | "no_totals" | "top_full" | "top_description", text: string, help?: string) => <Check on={!!c[k]} disabled={busy} set={v => put({ [k]: v || undefined })} help={help}>{text}</Check>;
  const server = <Link to="/settings/time">How dates are written for everybody</Link>, all = c.everybody ?? {}, says = (of: [string, string][], k?: string) => of.find(x => x[0] === k)?.[1];
  return <div class="beside"><div>
    <Card title="How things are written"><div class="stack">
      <Field label="Language" help={me.role === "admin" && <><Link to="/tools/language">The language of the whole server</Link></>}><Select value={c.language ?? ""} disabled={busy} set={v => put({ language: v || undefined })} of={[["", `As the server: ${languages.find(l => l[0] === (all.language || "en"))?.[1] ?? "English"}`], ...languages.map((l): [string, string] => [l[0], l[1]])]} /></Field>
      {sides("size", "Size of text", [["small", word("small")], ["", word("usual")], ["large", word("large")]])}
      {one("dates", "Dates", [["", says(dates, all.dates) ? `As the server: ${says(dates, all.dates)}` : "As in this browser"], ...dates], me.role === "admin" && server)}
      {one("clock", "Time", [["", says(clocks, all.clock) ? `As the server: ${says(clocks, all.clock)}` : "As in this browser"], ...clocks])}
      {one("numbers", "Numbers", [["", "As in this browser"], ["point", "1,234.5"], ["comma", "1.234,5"], ["space", "1 234,5"]])}
      {one("units", "Sizes of files and drives", [["", "TB, GB and MB, as on drives"], ["1024", "TiB, GiB and MiB, in steps of 1024"]])}
      {sides("degrees", "Temperatures", [["", "Celsius"], ["f", "Fahrenheit"]])}</div></Card>
    <Card title="What is shown"><div class="stack">
      {one("gauge", "Bars of use", [["", "the number, then the bar"], ["after", "the bar, then the number"], ["none", "only the bar"]])}
      {sides("devices", "Names of drives", [["", "Disk 1"], ["system", "disk1"]])}
      {yes("wwn", "Show the worldwide name of each drive", "It's printed on many drives, and helps to find one in the case.")}
      <Check on={!c.no_totals} disabled={busy} set={v => put({ no_totals: !v || undefined })}>Show a line with totals in Main</Check>
      {yes("top_full", "Show how full storage is at the top of each page")}
      {yes("top_description", "Show the description of the server at the top", me.description ? undefined : "It has none yet. An administrator can give one on the page Server.")}
      {sides("users_in", "The page Users is", [["", "at the top"], ["settings", "in Settings"]])}
      {one("start", "First page", [["", "Dashboard"], ["main", "Main"], ["shares", "Shares"], ["docker", "Docker"], ["vms", "VMs"]])}</div></Card>
  </div><Preview /></div>;
}

/** A small piece of the pages, as it looks with these choices. */
function Preview() {
  const c = choice(), row = (name: string, id: string, used: number, all: number, warm: number) => <tr><td>{named(name)}</td><td class="mono small">{id}{c.wwn && <div class="soft">5000c500a1b2c3d4</div>}</td><td class="num">{degrees(warm)}</td><td><div class="gauge"><span class="num small">{Math.round(fullness(used, all))}%</span><Meter part={fullness(used, all)} kind={tone(fullness(used, all))} label={`Space used on ${name}`} /></div></td></tr>;
  return <section class="card preview" aria-label="A sample"><header><h2>A sample</h2></header><div class="in"><div class="top"><strong>tower</strong>{c.top_description && <span>In the cellar</span>}{c.top_full && <span class="num">{bytes(13.4e12)} of {bytes(20e12)}</span>}</div>
    <table><tbody>{row("disk 1", "ST8000", 4.1e12, 8e12, 34)}{row("disk 2", "ST12000", 11.5e12, 12e12, 38)}</tbody>{!c.no_totals && <tfoot><tr><td /><td>Two drives</td><td class="num">{degrees(36)}</td><td class="num">{bytes(15.6e12)}</td></tr></tfoot>}</table>
    <p class="small">{when("2026-12-31T18:30:00")}<br />{number(1234.5, 1)} files, {bytes(1234500000)}</p></div></section>;
}

/** How full storage is, at the top of each page, for those who want it there. */
export function TopUse({ array, pools, description }: { array?: T.Array; pools?: T.Pool[]; description?: string }) {
  const c = choice(), data = array?.slots.filter(s => !s.parity && s.room_bytes) ?? [], open = data.length ? [] : pools?.filter(p => p.bytes) ?? [];
  const all = data.reduce((n, s) => n + s.room_bytes!, 0) || open.reduce((n, p) => n + p.bytes!, 0), used = data.length ? data.reduce((n, s) => n + (s.used_bytes ?? 0), 0) : open.reduce((n, p) => n + (p.used_bytes ?? 0), 0);
  return <>{c.top_description && description && <small class="says">{description}</small>}
    {c.top_full && all > 0 && <small class="topuse" title={`${bytes(used)} of ${bytes(all)}`}><span class="gauge"><span class="num">{Math.round(fullness(used, all))}%</span><Meter part={fullness(used, all)} kind={tone(fullness(used, all))} label={data.length ? "Space used on the array" : "Space used on the pools"} /></span></small>}</>;
}
