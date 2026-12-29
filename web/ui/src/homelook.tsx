// How the home page looks: ready-made looks, what they become on the page, and choosing one.
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "./icons";
import { built, choice, contrast, mix, values } from "./look";
import type * as T from "./types";
import { Check, Field, Select, useDo, Wrong } from "./ui";
import { word } from "./words";

type L = T.HomeLook;
const made = (name: string, dark: boolean, one: string, two: string, angle: number, accent: string, tiles: string, round: number, more: Partial<L> = {}): L => ({ on: true, name, dark, back: two ? "gradient" : "colour", one, two: two || undefined, angle, accent, tiles, round, ...more });
export const looks: L[] = [
  made("Harbour", true, "#0c2b33", "#0b1220", 150, "#4cc0ae", "glass", 14),
  made("Night sky", true, "#101533", "#2c1c4d", 160, "#9db4ff", "glass", 16),
  made("Dusk", true, "#33204a", "#8a3b4a", 165, "#ffb38a", "glass", 18),
  made("Forest", true, "#10241a", "#274032", 140, "#9fd58a", "card", 10),
  made("Slate", true, "#1a1d21", "", 0, "#7fb2ff", "card", 8),
  made("Black", true, "#000000", "", 0, "#e6e6e6", "none", 12),
  made("Paper", false, "#f6f4ef", "", 0, "#8a4b16", "card", 6),
  made("Morning", false, "#fdeee2", "#dbe8f8", 160, "#1f5fa8", "glass", 18),
  made("Meadow", false, "#eef5e6", "#cfe6dc", 150, "#1d6b45", "glass", 14),
  made("Sky", false, "#e9f2fb", "#c5dbf2", 180, "#17589c", "card", 12),
];

/** The colours of a look, as values for the page. Each is made from those that were checked on the server. */
export function dress(l: L | undefined, picture: string): { class: string; style: Record<string, string> } {
  if (!l?.on) return { class: "", style: {} };
  const t = built[l.dark ? 1 : 0]!, ink = l.dark ? "#f4f5f5" : "#17191a", solid = mix(l.one, "#ffffff", l.dark ? .08 : .72), style: Record<string, string> = {};
  for (const [k, v] of Object.entries(t.colours)) style["--" + k] = v;
  Object.assign(style, { "--page": l.one, "--card": solid, "--sunk": mix(l.one, l.dark ? "#ffffff" : "#000000", l.dark ? .13 : .05), "--line": mix(l.one, ink, .24), "--ink": ink, "--soft": mix(ink, l.one, .22), "--accent": l.accent, "--link": l.accent, "--bar-accent": l.accent, "--bar-ink": ink, "--bar-soft": mix(ink, l.one, .22),
    "--accent-ink": contrast(l.accent, "#000000") > contrast(l.accent, "#ffffff") ? "#000000" : "#ffffff", "--accent-wash": mix(solid, l.accent, .18), "--doors": l.round + "px",
    "--behind": l.back === "gradient" ? `linear-gradient(${l.angle ?? 0}deg, ${l.one}, ${l.two})` : l.back === "picture" && picture ? `url("${picture}")` : "none",
    "--veil": l.back === "picture" ? `${l.dark ? "rgb(0 0 0 / " : "rgb(255 255 255 / "}${l.dim ?? 0}%)` : "transparent", "--blur": (l.back === "picture" && l.blur || 0) + "px", "color-scheme": l.dark ? "dark" : "light" });
  return { class: `looked doors-${l.tiles} clock-${l.clock || "corner"} size-${l.size || "usual"}${l.middle ? " middle" : ""}${l.dark ? " dark" : ""}`, style };
}
export const pictureOf = (stamp?: string) => stamp ? "/api/v1/home/background?" + stamp : "";

/** What is hard to read with it. A picture can't be checked. */
const hard = (l: L) => { const ink = l.dark ? "#f4f5f5" : "#17191a"; return l.back !== "picture" && [l.one, ...(l.back === "gradient" ? [l.two!] : [])].some(c => contrast(ink, c) < 4.5) ? "Text is hard to read on this background. Take a darker or lighter one, or change the colour of the text." : contrast(l.accent, l.one) < 2.5 ? "The accent is hardly seen on this background." : ""; };

const Colour = ({ label, help, value, set }: { label: string; help?: string; value: string; set: (s: string) => void }) => <Field label={label} help={help}><span class="colour"><input type="color" value={value} onInput={e => set(e.currentTarget.value.toLowerCase())} /><span class="mono">{value}</span></span></Field>;
const Range = ({ label, help, value, most, unit, step = 1, set }: { label: string; help?: string; value: number; most: number; unit: string; step?: number; set: (n: number) => void }) => <Field label={label} help={help}><span class="ranged"><input type="range" min={0} max={most} step={step} value={value} onInput={e => set(+e.currentTarget.value)} /><output>{value}{unit}</output></span></Field>;

/** The larger side of a screen is enough, and a server can't read every kind of picture. */
async function fit(f: File): Promise<{ file: Blob; shown: string }> {
  const p = new Image(), wrong = () => new Error(word("This file can't be read as a picture."));
  const data = await new Promise<string>((yes, no) => { const r = new FileReader(); r.onload = () => yes(String(r.result)); r.onerror = () => no(wrong()); r.readAsDataURL(f); });
  await new Promise((yes, no) => { p.onload = yes; p.onerror = () => no(wrong()); p.src = data; });
  const w = p.naturalWidth || 2560, h = p.naturalHeight || 1440, k = Math.min(1, 2560 / Math.max(w, h)), c = document.createElement("canvas"); c.width = Math.round(w * k); c.height = Math.round(h * k);
  const g = c.getContext("2d")!; g.imageSmoothingQuality = "high"; g.drawImage(p, 0, 0, c.width, c.height);
  const file = await new Promise<Blob>((yes, no) => c.toBlob(b => b ? yes(b) : no(wrong()), "image/jpeg", .9));
  return { file, shown: c.toDataURL("image/jpeg", .85) };
}
export type Back = { file: Blob; shown: string };

/** Chooses a look. The picture is kept here until everything is saved. */
export function Looks({ value, set, own, stamp, back, take }: { value?: L; set: (l: L | undefined, server?: boolean) => void; own?: T.ThemeChoice; stamp?: string; back?: Back; take: (b: Back) => void }) {
  const l = value?.on ? value : undefined, file = useRef<HTMLInputElement>(null), d = useDo(), [over, drag] = useState(false), ch = (y: Partial<L>) => l && set({ ...l, ...y });
  // With a new background, the text takes the colour that is easier to read.
  const ground = (y: Partial<L>) => { if (!l) return; const n = { ...l, ...y }, least = (ink: string) => Math.min(contrast(ink, n.one), n.back === "gradient" && n.two ? contrast(ink, n.two) : 21); set({ ...n, dark: n.back === "picture" ? n.dark : least("#f4f5f5") >= least("#17191a") }); };
  const bring = (f?: File | null) => f && d.go(async () => { take(await fit(f)); if (l) set({ ...l, back: "picture", dim: l.back === "picture" ? l.dim : 35 }); });
  const server = values(own ?? choice()), picture = back?.shown ?? pictureOf(stamp), warn = l && hard(l);
  return <div class="stack">
    <div class="looks" role="radiogroup" aria-label="Ready-made looks"><button type="button" role="radio" aria-checked={!l && !!own} class="serverlook" onClick={() => set(undefined, true)}><span class="swatch" style={server}><i /><i /><i /></span><strong>Server's theme</strong></button>
      <button type="button" role="radio" aria-checked={!l && !own} class="plainlook" onClick={() => set(undefined)}><span class="swatch"><i /><i /></span><strong>Each person's own</strong></button>
      {looks.map(x => { const w = dress(x, ""); return <button key={x.name} type="button" role="radio" aria-checked={l?.name === x.name} onClick={() => set(x)}><span class={"swatch " + w.class} style={w.style}><i /><i /><i /></span><strong>{x.name}</strong></button>; })}</div>
    {!l && <p class="small soft">{own ? "The page looks like these pages do for you: colours, light or dark, holidays and seasons with their backgrounds. Everybody sees it so, also without signing in." : "Whoever is signed in sees their own theme, and everybody else the Global theme."}</p>}
    {!l ? null : <div class="lookform">
      <Field label="Background"><Select value={l.back} set={b => b === "picture" ? picture ? set({ ...l, back: b, dim: l.dim ?? 35 }) : file.current?.click() : ground({ back: b, two: b === "gradient" ? l.two ?? mix(l.one, l.dark ? "#000000" : l.accent, .35) : l.two })} of={[["colour", "One colour"], ["gradient", "Gradient"], ["picture", "Picture"]]} /></Field>
      {l.back !== "picture" ? <Colour label={l.back === "gradient" ? "From" : "Colour"} value={l.one} set={one => ground({ one })} /> : <Field label="Picture" help="PNG, JPEG, WebP, GIF or AVIF, or drop one here. Location and camera data are removed."><span class={"backpick" + (over ? " over" : "")} onDragOver={e => { e.preventDefault(); drag(true); }} onDragLeave={() => drag(false)} onDrop={e => { e.preventDefault(); drag(false); bring(e.dataTransfer?.files[0]); }}>{picture && <img src={picture} alt="" />}<button type="button" disabled={d.busy} onClick={() => file.current?.click()}><Icon name="arrive" size={16} /> {picture ? "Another one …" : "Choose …"}</button></span></Field>}
      {l.back === "gradient" && <><Colour label="To" value={l.two ?? l.one} set={two => ground({ two })} /><Range label="Direction" value={l.angle ?? 0} most={360} step={5} unit="°" set={angle => ch({ angle })} /></>}
      {l.back === "picture" && <><Range label={l.dark ? "Darken" : "Lighten"} value={l.dim ?? 0} most={90} step={5} unit=" %" set={dim => ch({ dim })} /><Range label="Blur" value={l.blur ?? 0} most={40} unit=" px" set={blur => ch({ blur })} /></>}
      <Field label="Text"><Select value={l.dark ? "light" : "dark"} set={v => ch({ dark: v === "light" })} of={[["light", "Light"], ["dark", "Dark"]]} /></Field>
      <Colour label="Accent" help="For what you point at, and buttons." value={l.accent} set={accent => ch({ accent })} />
      <Field label="Icons on"><Select value={l.tiles} set={tiles => ch({ tiles })} of={[["card", "Tiles"], ["glass", "Glass"], ["none", "Nothing"]]} /></Field>
      <Range label="Corners" value={l.round} most={48} unit=" px" set={round => ch({ round })} />
      <Field label="Size of icons"><Select value={l.size ?? ""} set={v => ch({ size: v || undefined })} of={[["small", "Small"], ["", "Medium"], ["large", "Large"]]} /></Field>
      <Field label="Clock"><Select value={l.clock ?? ""} set={v => ch({ clock: v || undefined })} of={[["", "In the corner"], ["large", "Large, in the middle"], ["none", "None"]]} /></Field>
      <Check on={!!l.middle} set={middle => ch({ middle: middle || undefined })}>Icons in the middle of the page</Check></div>}
    {warn && <p class="small hint" role="status">{word(warn)}</p>}<Wrong error={d.error} />
    <input ref={file} type="file" aria-label="Picture" accept="image/*" hidden onChange={e => { bring(e.currentTarget.files?.[0]); e.currentTarget.value = ""; }} /></div>;
}

/** The page as it will be, at its true size and drawn smaller. On a phone it's as on a phone. */
export function Preview({ look, theme, picture, title, children }: { look?: L; theme?: T.ThemeChoice; picture: string; title: string; children: preact.ComponentChildren }) {
  const w = dress(look, picture), own = look?.on || !theme ? undefined : values(theme), now = new Date().toLocaleTimeString([], { hour: "numeric", minute: "2-digit" }), out = useRef<HTMLDivElement>(null), page = useRef<HTMLDivElement>(null), [size, set] = useState({ wide: 0, high: 0 });
  useLayoutEffect(() => {
    const look = () => set(o => { const wide = out.current!.clientWidth, high = page.current!.offsetHeight; return o.wide === wide && o.high === high ? o : { wide, high }; }), r = new ResizeObserver(look);
    look(); r.observe(out.current!); r.observe(page.current!); return () => r.disconnect();
  }, []);
  const true_ = size.wide < 700 ? size.wide : Math.max(1280, size.wide), k = size.wide ? Math.min(1, size.wide / true_) : 1;
  return <div ref={out} class="homeframe" style={{ height: size.high * k + "px" }} role="group" aria-label={word("Preview of the home page")}><div ref={page} class={"homeview hearth " + w.class + (own ? " ofserver" : "")} style={{ ...own, ...w.style, width: size.wide ? true_ + "px" : "100%", transform: k < 1 ? `scale(${k})` : "none" }}><div class="viewbar"><strong>{title}</strong><span class="clock">{now}</span></div><div class="greatclock">{now}</div>{children}</div></div>;
}
