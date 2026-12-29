import { call, style } from "./api";
import type * as T from "./types";
import { language, spoken } from "./words";
import list from "./themes.json";
import seasonal from "./holidays.json";
import { today } from "./holidays";
import { share, tileOf } from "./patterns";

/** Themes that come with the system. */
export const built = list as T.ThemeTheme[];
/** Themes of the holidays and seasons, a light and a dark one of each. */
export const festive = seasonal as (T.ThemeTheme & { holiday: string })[];
export const usual: T.ThemeChoice = { mode: "auto", light: "ArkNAS light", dark: "ArkNAS dark", own: [], everybody: {}, holidays: { on: false, seasons: false, south: false, no_backgrounds: false } };
const still = matchMedia("(prefers-reduced-motion: reduce), (prefers-contrast: more), (forced-colors: active)");
const night = matchMedia("(prefers-color-scheme: dark)"), root = document.documentElement, calm = matchMedia("(prefers-reduced-transparency: reduce), (prefers-contrast: more), (forced-colors: active)");

const kept = (box: () => Storage, k: string): string | null => { try { return box().getItem(k); } catch { return null; /* private window */ } };
const keep = (box: () => Storage, k: string, v?: string) => { try { v === undefined ? box().removeItem(k) : box().setItem(k, v); } catch { /* as above */ } };

/** ?theme=default shows the standard look in this tab, for somebody whose theme can't be read. */
if (new URLSearchParams(location.search).get("theme") === "default") keep(() => sessionStorage, "plain", "1");
export const plain = () => kept(() => sessionStorage, "plain") === "1";
export const notPlain = () => { keep(() => sessionStorage, "plain"); history.replaceState(null, "", location.pathname); show(); };

let now: T.ThemeChoice = usual;
/** The size of text that somebody wants, on top of the theme's. */
const sizes: Record<string, number> = { small: .9, "": 1, large: 1.18 };
try { now = { ...usual, ...JSON.parse(kept(() => localStorage, "look") ?? "{}") }; } catch { /* the server knows it */ }

export const choice = () => now;
export const find = (c: T.ThemeChoice, name: string) => [...built, ...c.own].find(t => t.name === name);
export const isDark = (c: T.ThemeChoice) => c.mode === "dark" || c.mode === "auto" && night.matches;
/** The theme of a holiday or season today, if they're on. */
export const festal = (c: T.ThemeChoice, day = new Date()) => { const h = today(day, c.holidays); return h && festive.find(t => t.holiday === h.day.id && t.dark === isDark(c)); };
export const current = (c: T.ThemeChoice): T.ThemeTheme => festal(c) ?? find(c, isDark(c) ? c.dark : c.light) ?? built[isDark(c) ? 1 : 0]!;

/** The colour of the shapes behind the page of a holiday's theme. */
export const patternColour = (t: T.ThemeTheme) => mix(t.colours.page!, t.colours.accent!, t.dark ? share.dark : share.light);
/** Windows of their own, such as the terminal, have no picture behind them. */
const bare = () => /^\/(screen\/|log$|terminal)/.test(location.pathname);

/** The colours and shapes of what somebody uses, as values for a part of a page: the preview of the home page. */
export function values(c: T.ThemeChoice): Record<string, string> {
  const t = current(c), style: Record<string, string> = { "--round": (+t.round || 0) + "px", "color-scheme": t.dark ? "dark" : "light" }, p = shapesOf(t, c);
  for (const [k, v] of Object.entries(t.colours)) if (/^[a-z-]+$/.test(k) && /^#[0-9a-f]{6}$/.test(v)) style["--" + k] = v;
  const glass = calm.matches ? 0 : Math.min(100, Math.max(0, +t.glass || 0));
  for (const k of ["--card", "--sunk"]) if (style[k]) { style[k.replace("--", "--solid-")] = style[k]; if (glass) style[k] = `color-mix(in srgb, ${style[k]} ${100 - glass / 2}%, transparent)`; }
  return { ...style, "--glass": String(glass / 100), "--shine": t.dark ? "28%" : "16%", "--pattern": p || "none" };
}
/** The faint shapes behind the page of a holiday's theme. */
function shapesOf(t: T.ThemeTheme, c: T.ThemeChoice) {
  const id = (t as { holiday?: string }).holiday;
  return id && !c.holidays?.no_backgrounds && !still.matches && /^#[0-9a-f]{6}$/.test(t.colours.page ?? "") && /^#[0-9a-f]{6}$/.test(t.colours.accent ?? "") ? `url("${tileOf(id, patternColour(t))}")` : "";
}

/** Only plain values are set, one by one, so a theme can't bring anything else into the page. */
export function wear(t: T.ThemeTheme, c = now) {
  for (const [k, v] of Object.entries(t.colours)) if (/^[a-z-]+$/.test(k) && /^#[0-9a-f]{6}$/.test(v)) root.style.setProperty("--" + k, v);
  root.style.setProperty("--round", (+t.round || 0) + "px");
  root.style.setProperty("--space", String((+t.space || 100) / 100));
  root.style.setProperty("--text", (+t.text || 14) * sizes[now.size ?? ""]! + "px");
  root.style.setProperty("--width", +t.width ? +t.width + "px" : "none");
  const glass = calm.matches ? 0 : Math.min(100, Math.max(0, +t.glass || 0));
  root.style.setProperty("--glass", String(glass / 100));
  for (const k of ["card", "sunk"]) root.style.setProperty("--solid-" + k, root.style.getPropertyValue("--" + k));
  root.toggleAttribute("data-glass", glass > 0);
  root.dataset.bars = t.bars || "full";
  root.dataset.gauge = now.gauge || "before";
  root.style.setProperty("color-scheme", t.dark ? "dark" : "light");
  const p = bare() ? "" : shapesOf(t, c);
  root.style.setProperty("--pattern", p || "none");
  root.toggleAttribute("data-pattern", !!p);
}

const write = () => Object.assign(style, { dates: now.dates || now.everybody?.dates, clock: now.clock || now.everybody?.clock, numbers: now.numbers, degrees: now.degrees, units: now.units });
write();
/** The home page can follow the server's theme instead of that of who looks at it. It's remembered, so the page doesn't begin in another one. */
let led: T.ThemeChoice | undefined;
export const follow = (c?: T.ThemeChoice) => { led = c; keep(() => localStorage, "home look", c && JSON.stringify(c)); show(); };
export const followed = (): T.ThemeChoice | undefined => { try { return JSON.parse(kept(() => localStorage, "home look") ?? "null") ?? undefined; } catch { return undefined; } };
let midnight: ReturnType<typeof setTimeout> | undefined;
/** Wears the theme, and again after midnight, when a holiday may begin. */
export const show = () => {
  const c = plain() ? usual : led ?? now; wear(current(c), c);
  const d = new Date(); clearTimeout(midnight); midnight = setTimeout(show, new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1).getTime() - d.getTime() + 1000);
};
export function take(c: T.ThemeChoice) { now = c; write(); keep(() => localStorage, "look", JSON.stringify(c)); show(); dispatchEvent(new Event("look")); if (spoken(c) !== language && kept(() => localStorage, "look") === JSON.stringify(c) && !location.search.includes("english")) location.reload(); }
export const learn = () => call<T.ThemeChoice>("GET", "/auth/look").then(take, () => {});
/** What applies to the whole server, and to all who haven't chosen it themselves. */
export const common = async (c: T.ThemeCommon) => take(await call<T.ThemeChoice>("PUT", "/auth/look/common", c));
/** A name of the server's for a part of the storage, such as "disk 1", as somebody wants to see it. */
export const named = (s: string) => now.devices === "system" ? s.replace(/ /g, "") : s ? s[0]!.toUpperCase() + s.slice(1) : s;
export const save = async (c: T.ThemeChoice) => take(await call<T.ThemeChoice>("PUT", "/auth/look", c));

/** Text and what is behind it, with what they are for. */
export const pairs: [string, string, string][] = [["ink", "page", "Text on the page"], ["ink", "card", "Text on cards"], ["ink", "sunk", "Text in fields and logs"], ["soft", "page", "Quiet text on the page"], ["soft", "card", "Quiet text on cards"], ["bar-ink", "bar", "Text at the top"], ["bar-soft", "bar", "Quiet text at the top"], ["link", "page", "Links on the page"], ["link", "card", "Links on tiles"], ["link", "sunk", "Links on grey"], ["accent", "page", "Buttons on the page"], ["accent", "card", "Buttons on tiles"], ["good", "page", "Good news on the page"], ["warn", "page", "Warnings on the page"], ["bad", "page", "Errors on the page"], ["good", "sunk", "Good news on grey"], ["accent-ink", "accent", "Main buttons"], ["ink", "accent-wash", "Chosen things"], ["good", "card", "Good news"], ["warn", "card", "Warnings"], ["bad", "card", "Errors"], ["good", "good-wash", "Good news on its own colour"], ["warn", "warn-wash", "Warnings on their own colour"], ["bad", "bad-wash", "Errors on their own colour"], ["ink", "good-wash", "Text in good news"], ["ink", "warn-wash", "Text in warnings"], ["ink", "bad-wash", "Text in errors"]];

const light = (c: string) => { const n = parseInt(c.slice(1), 16), f = (x: number) => { const v = (x & 255) / 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(n >> 16) + 0.7152 * f(n >> 8) + 0.0722 * f(n); };
export const contrast = (a: string, b: string) => { const x = light(a), y = light(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
export const mix = (a: string, b: string, share: number) => { const x = parseInt(a.slice(1), 16), y = parseInt(b.slice(1), 16); return "#" + [16, 8, 0].map(s => Math.round((x >> s & 255) * (1 - share) + (y >> s & 255) * share).toString(16).padStart(2, "0")).join(""); };
/** The colours a surface can have, because what is behind glass shines through. As Behind in internal/theme. */
const behind = (t: T.ThemeTheme, name: string): string[] => {
  const c = (n: string) => t.colours[n]!, g = (+t.glass || 0) / 100, shine = (t.dark ? .28 : .16) * g, glow = [c("page"), mix(c("page"), c("accent"), shine), mix(c("page"), c("link"), shine)];
  if (!g) return [c(name)];
  return name === "page" ? glow : name === "card" || name === "sunk" ? glow.map(x => mix(c(name), x, .5 * g)).flatMap(x => [x, mix(x, "#ffffff", .06 * g)]) : name === "bar" ? [c("bar"), mix(c("bar"), c("page"), .16 * g), mix(c("bar"), c("ink"), .16 * g)] : [c(name)];
};
export const poor = (t: T.ThemeTheme) => pairs.filter(([a, b]) => behind(t, b).some(x => contrast(t.colours[a]!, x) < 4.5));

night.addEventListener("change", show); calm.addEventListener("change", show); still.addEventListener("change", show);
show();

/** Programs' icons that are nearly black or nearly white, and see-through around it, get a ground on which they can be seen. */
function inked(i: HTMLImageElement): "" | "inky" | "pale" {
  const c = document.createElement("canvas"), g = c.getContext("2d", { willReadFrequently: true }), side = 32; if (!g) return "";
  c.width = c.height = side; g.drawImage(i, 0, 0, side, side); let light = 0, seen = 0;
  const d = g.getImageData(0, 0, side, side).data; for (let k = 0; k < d.length; k += 4) { const a = d[k + 3]! / 255; seen += a; light += a * (.3 * d[k]! + .59 * d[k + 1]! + .11 * d[k + 2]!); }
  return seen < 5 || seen > .85 * side * side ? "" : light / seen < 48 ? "inky" : light / seen > 225 ? "pale" : "";
}
document.addEventListener("load", e => { const i = e.target; if (!(i instanceof HTMLImageElement) || !i.matches(".app, .sign-of")) return;
  let x = ""; try { x = inked(i); } catch { /* it stays as it is */ } i.classList.toggle("inky", x === "inky"); i.classList.toggle("pale", x === "pale");
  // A margin of a tenth of the icon's own side. A percentage in CSS would be of the row around it, and on a phone eat the whole picture.
  if (x && i.offsetWidth) i.style.setProperty("--plate", Math.max(2, Math.round(i.offsetWidth / 10)) + "px"); }, true);
