import { useEffect, useState } from "preact/hooks";
import { call } from "./api";
import type { Put } from "./display";
import type * as T from "./types";
import { days, today } from "./holidays";
import { built, choice, festive, isDark, patternColour, poor, save, show, usual, wear } from "./look";
import { tileOf } from "./patterns";
import { Card, Check, Choice, Field, Menu, Select, Text, useDo, Wrong } from "./ui";
import { language, word } from "./words";

const colours: [string, string][] = [["page", "Behind everything"], ["card", "Tiles and windows"], ["sunk", "Titles, lists and logs"], ["line", "Lines"], ["ink", "Text"], ["soft", "Quiet text"], ["bar", "The bar at the top"], ["bar-ink", "Text in it"], ["bar-soft", "Quiet text in it"], ["bar-accent", "Marks in it"], ["link", "Links"], ["accent", "Buttons"], ["accent-ink", "Text on main buttons"], ["accent-wash", "Chosen things"], ["good", "Good"], ["warn", "Warning"], ["bad", "Error"], ["good-wash", "Behind good"], ["warn-wash", "Behind warnings"], ["bad-wash", "Behind errors"]];

const Sample = ({ t, shapes }: { t: T.ThemeTheme; shapes?: string }) => <svg class="sample" viewBox="0 0 80 46" role="img" aria-label={`A sample of ${t.name}`}><rect width="80" height="46" fill={t.colours.page} />{shapes && <><defs><pattern id={"shapes-" + shapes + +t.dark} width="40" height="40" patternUnits="userSpaceOnUse"><image href={tileOf(shapes, patternColour(t))} width="40" height="40" /></pattern></defs><rect width="80" height="46" fill={`url(#shapes-${shapes}${+t.dark})`} /></>}<rect width="80" height="9" fill={t.colours.bar} /><rect x="5" y="7" width="12" height="2" fill={t.colours["bar-accent"]} /><rect x="5" y="14" width="70" height="27" rx={t.round / 3} fill={t.colours.card} stroke={t.colours.line} stroke-width=".7" /><rect x="10" y="19" width="32" height="3" fill={t.colours.ink} /><rect x="10" y="25" width="44" height="2" fill={t.colours.soft} /><rect x="10" y="31" width="16" height="6" rx={t.round / 4} fill={t.colours.accent} /><circle cx="64" cy="20" r="2.5" fill={t.colours.good} /><circle cx="64" cy="27" r="2.5" fill={t.colours.warn} /><circle cx="64" cy="34" r="2.5" fill={t.colours.bad} /></svg>;

/** The part of "Display" about themes, for each person. */
export function Looks({ me, c, put: keep, busy, editing }: { me: T.Me; c: T.ThemeChoice; put: Put; busy: boolean; editing: (on: boolean) => void }) {
  const [edit, change] = useState<{ t: T.ThemeTheme; was?: string }>(), [said, say] = useState(""), d = useDo(), open = (x?: { t: T.ThemeTheme; was?: string }) => { change(x); editing(!!x); };
  useEffect(() => show, []); // a theme that was only tried is gone with the page
  const put = (x: Partial<T.ThemeChoice>) => { say(""); keep(x); };
  const all = [...built, ...c.own], names = (dark: boolean): [string, string][] => [...all].sort((a, b) => +(b.dark === dark) - +(a.dark === dark)).map(t => [t.name, t.name]);
  const name = (n: string) => { let x = n.slice(0, 36), i = 2; while (all.some(t => t.name.toLowerCase() === x.toLowerCase())) x = `${n.slice(0, 36)} ${i++}`; return x; };
  const copy = (t: T.ThemeTheme) => open({ t: { ...t, colours: { ...t.colours }, name: name("My " + t.name.replace(/^My /, "")) } });
  const bring = async (f?: File) => {
    if (!f) return;
    d.go(async () => {
      if (f.size > 20000) throw new Error("This file is too large for a theme.");
      let x: { arknas_theme?: number; theme?: T.ThemeTheme };
      try { x = JSON.parse(await f.text()); } catch { throw new Error("This file isn't a theme."); }
      if (x.arknas_theme !== 1 || !x.theme) throw new Error("This file isn't a theme of ArkNAS.");
      const t = { ...x.theme, name: name(String(x.theme.name ?? "Theme")) };
      await save({ ...choice(), own: [...c.own, t] }); await keep({}); say(`${t.name} is here now. Choose it above to use it.`);
    });
  };
  if (edit) return <Editor {...edit} taken={all.map(t => t.name).filter(n => n !== edit.was)} close={() => { open(); show(); }} done={async t => {
    const n = { ...c, own: [...c.own.filter(o => o.name !== edit.was), t], [t.dark ? "dark" : "light"]: t.name } as T.ThemeChoice;
    for (const k of ["light", "dark"] as const) if (n[k] === edit.was) n[k] = t.name;
    await save({ ...n, mode: n.mode === "auto" ? "auto" : t.dark ? "dark" : "light" }); await keep({}); open();
  }} />;
  return <>
    <Card title="Light and dark"><div class="stack">
      <Choice label="Light or dark" value={c.mode} set={mode => put({ mode })} of={[["auto", "As on this device"], ["light", "Always light"], ["dark", "Always dark"]]} />
      <div class="two"><Field label="Theme when it's light"><Select value={c.light} set={light => put({ light })} of={names(false)} /></Field><Field label="Theme when it's dark"><Select value={c.dark} set={dark => put({ dark })} of={names(true)} /></Field></div>
      <p class="small soft">This is for you alone, on every device where you sign in.</p><Wrong error={d.error} />{said && <p class="good" role="status">{said}</p>}</div></Card>
    <Festive c={c} put={put} />
    <Card title="Themes" right={<label class="button">Bring one from a file<input type="file" accept=".json,application/json" hidden onChange={e => { bring(e.currentTarget.files?.[0]); e.currentTarget.value = ""; }} /></label>}>
      <div class="themes">{all.map(t => { const mine = c.own.includes(t); return <div key={t.name}><Sample t={t} /><div class="row"><strong>{t.name}</strong><Menu quiet label="Actions" items={[
        ["Use it", () => put({ [t.dark ? "dark" : "light"]: t.name, mode: c.mode === "auto" && isDark(c) === t.dark ? "auto" : t.dark ? "dark" : "light" })],
        mine && ["Change it …", () => open({ t: { ...t, colours: { ...t.colours } }, was: t.name })],
        ["Make my own from it …", () => copy(t)],
        ["Save it as a file", () => { const a = document.createElement("a"); a.download = t.name.replace(/[^\p{L}\p{N}]+/gu, "-") + ".json"; a.href = "data:application/json;charset=utf-8," + encodeURIComponent(JSON.stringify({ arknas_theme: 1, theme: t }, null, 1)); a.click(); }],
        mine && ["Remove it", () => put({ own: c.own.filter(o => o !== t), light: c.light === t.name ? built[0]!.name : c.light, dark: c.dark === t.name ? built[1]!.name : c.dark })]]} /></div></div>; })}</div>
      <p class="small soft">A theme is only a list of colours and sizes, so one from somebody else can't do any harm.</p></Card>
    {me.role === "admin" && <Card title="Global theme"><p>The page to sign in, and people who haven't chosen anything, can look like this too.</p><button disabled={d.busy || busy} onClick={() => d.go(async () => { await call("PUT", "/auth/look/everybody", c); await keep({}); say("Everybody gets this look now, until they choose their own."); })}>Use my choice for everybody</button></Card>}
  </>;
}

/** Themes that change with holidays and seasons. */
function Festive({ c, put }: { c: T.ThemeChoice; put: (x: Partial<T.ThemeChoice>) => void }) {
  const h = c.holidays ?? usual.holidays, off = h.off ?? [], set = (x: Partial<T.ThemeHolidays>) => put({ holidays: { ...h, ...x } });
  const now = today(new Date(), h), span = (a: Date, b: Date) => new Intl.DateTimeFormat(language || "en", { month: "short", day: "numeric" }).formatRange(a, b);
  const one = (x: (typeof days)[number]) => <Check key={x.id} on={!off.includes(x.id)} set={v => set({ off: v ? off.filter(o => o !== x.id) : [...off, x.id] })}>{x.name}</Check>;
  const shown = festive.filter(t => t.dark === isDark(c) && !off.includes(t.holiday) && (h.seasons || days.find(x => x.id === t.holiday)?.window));
  return <Card title="Holiday themes"><div class="stack">
    <Check on={h.on} set={on => set(on && !h.on && !h.off ? { on, seasons: true } : { on })} help="The theme changes by the date. Light or dark stays as chosen.">Holiday themes</Check>
    {h.on && <>
      <div class="festive">{days.filter(x => x.window).map(one)}</div>
      <Check on={h.seasons} set={seasons => set({ seasons })} help="Between the holidays. Otherwise your own themes.">Seasons</Check>
      {h.seasons && <><div class="festive">{days.filter(x => !x.window).map(one)}</div>
        <Choice label="Hemisphere" value={h.south ? "south" : "north"} set={v => set({ south: v === "south" })} of={[["north", "Northern"], ["south", "Southern"]]} /></>}
      <Check on={!h.no_backgrounds} set={v => set({ no_backgrounds: !v })} help="Faint shapes behind the pages and the home page, if it has no background of its own.">Backgrounds</Check>
      <p role="status">{now ? `Today: ${now.day.name} (${span(now.from, now.to)})` : "Today: your own themes"}</p>
      {shown.length > 0 && <div class="themes small-themes">{shown.map(t => <div key={t.name}><Sample t={t} shapes={h.no_backgrounds ? undefined : t.holiday} /><span class="small">{days.find(x => x.id === t.holiday)?.name}</span></div>)}</div>}
    </>}
  </div></Card>;
}

function Editor({ t, was, taken, close, done }: { t: T.ThemeTheme; was?: string; taken: string[]; close: () => void; done: (t: T.ThemeTheme) => Promise<void> }) {
  const [x, set] = useState(t), d = useDo(), bad = poor(x), used = taken.some(n => n.toLowerCase() === x.name.trim().toLowerCase());
  useEffect(() => wear(x), [x]);
  const number = (label: string, k: "round" | "space" | "text" | "glass", min: number, max: number, after: string) => <Field label={`${label}: ${x[k] || 0} ${after}`}><input type="range" min={min} max={max} value={x[k] || 0} onInput={e => set({ ...x, [k]: +e.currentTarget.value })} /></Field>;
  return <form onSubmit={e => { e.preventDefault(); d.go(() => done({ ...x, name: x.name.trim() })); }}>
    <div class="head"><h2>{was ? `Change ${was}` : "A theme of your own"}</h2><div class="right"><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || used || !x.name.trim()}>Save and use it</button></div></div>
    <Wrong error={d.error} />
    {bad.length > 0 && <div class="always" role="status"><strong>Some text would be hard to read:</strong><ul>{bad.map(p => <li key={p[2]}>{p[2]}</li>)}</ul></div>}
    <Card title="Name and sizes"><div class="two"><Field label="Name" help={used && <span class="bad">There is one with this name.</span>}><Text value={x.name} set={name => set({ ...x, name })} maxLength={40} required /></Field>
      <Field label="It's a"><Select value={x.dark ? "dark" : "light"} set={v => set({ ...x, dark: v === "dark" })} of={[["light", "light theme"], ["dark", "dark theme"]]} /></Field>
      {number("Text", "text", 12, 22, "pixels")}{number("Room between things", "space", 50, 150, word("percent"))}{number("Round corners", "round", 0, 20, "pixels")}{number("Frosted glass", "glass", 0, 100, word("percent"))}
      <Field label="Width of the page"><Select value={String(x.width)} set={w => set({ ...x, width: +w })} of={[...new Map<string, string>([["1000", word("narrow")], ["1320", word("usual")], ["1700", word("wide")], ["0", "the whole window"], ...([1000, 1320, 1700, 0].includes(x.width) ? [] : [[String(x.width), `${x.width} pixels`] as [string, string]])])]} /></Field>
      <Field label="Bars of use"><Select value={x.bars ?? ""} set={bars => set({ ...x, bars: bars || undefined })} of={[["", "coloured by how full they are"], ["grey", word("grey")]]} /></Field></div></Card>
    <Card title="Colours"><div class="colours">{colours.map(([k, label]) => <label key={k}><input type="color" value={x.colours[k]} onInput={e => set({ ...x, colours: { ...x.colours, [k]: e.currentTarget.value.toLowerCase() } })} /><span>{label}</span></label>)}</div></Card>
    <p class="small soft">The page shows the theme while you change it. Nothing is kept until you save.</p>
  </form>;
}
