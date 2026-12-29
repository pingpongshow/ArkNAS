// Talking to the server, and what several pages have to know.
import { useEffect, useState } from "preact/hooks";
import type * as T from "./types";
import { language, said, word } from "./words";

export class Refused extends Error {
  constructor(message: string, public code: string, public status: number) { super(message); }
}

let left = () => {};
/** Says what happens when the server doesn't know us any more. */
export const onLeft = (f: () => void) => { left = f; };

/** When the server last answered, and whether it does now. */
export const heard = { at: Date.now(), ok: true };
const hear = (ok: boolean) => { if (ok) heard.at = Date.now(); if (heard.ok !== ok) { heard.ok = ok; dispatchEvent(new Event("heard")); } };

export async function call<X = unknown>(method: string, path: string, body?: unknown): Promise<X> {
  let r: Response;
  try {
    r = await fetch("/api/v1" + path, { method, headers: body === undefined ? {} : { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch {
    hear(false);
    throw new Refused("The server doesn't answer. Is it switched on, and are you in the same network?", "away", 0);
  }
  hear(true);
  const text = await r.text();
  if (!r.ok) {
    let p = { error: r.statusText, code: "failed" };
    try { p = JSON.parse(text); } catch { /* not from us */ }
    if (r.status === 401 && p.code === "sign-in" && !path.startsWith("/auth/")) left();
    throw new Refused(sentence(p.error), p.code, r.status);
  }
  return text && r.headers.get("Content-Type")?.includes("json") ? JSON.parse(text) : (text as X);
}

/** Asks for a file, and lets the browser keep it. */
export async function download(path: string, body: unknown) {
  const r = await fetch("/api/v1" + path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  if (!r.ok) {
    const p = await r.json().catch(() => ({ error: r.statusText, code: "failed" }));
    throw new Refused(sentence(p.error), p.code, r.status);
  }
  const a = document.createElement("a");
  a.href = URL.createObjectURL(await r.blob());
  a.download = /filename="([^"]+)"/.exec(r.headers.get("Content-Disposition") ?? "")?.[1] ?? "settings.arknas";
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  return r.headers;
}

/** The server's words begin small, because they also follow a command's name in a terminal. */
export const sentence = (of: string) => { const s = said(of); return s ? s[0]!.toUpperCase() + s.slice(1) + (/[.!?:)]$/.test(s) ? "" : ".") : s; };

export interface Got<X> { data?: X; error?: Refused; again: () => void; set: (x: X) => void }

/** Loads something, and again every so many seconds while the page can be seen. */
export function useGet<X>(path: string | null, every = 0): Got<X> {
  const [data, set] = useState<X>();
  const [error, fail] = useState<Refused>();
  const [n, count] = useState(0);
  useEffect(() => {
    if (!path) return;
    // In a hidden tab nothing is asked. It's made up for as soon as somebody looks at it.
    let over = false, timer = 0, missed = false;
    const go = async () => {
      if (missed = document.hidden) return;
      try { const x = await call<X>("GET", path); if (!over) { set(() => x); fail(undefined); } }
      catch (e) { if (!over) fail(e as Refused); }
      if (every && !over) timer = window.setTimeout(go, every * 1000);
    };
    const seen = () => { if (missed && !document.hidden) go(); };
    document.addEventListener("visibilitychange", seen);
    go();
    return () => { over = true; clearTimeout(timer); document.removeEventListener("visibilitychange", seen); };
  }, [path, n, every]);
  return { data, error, again: () => count(n + 1), set: x => set(() => x) };
}

export const may = (me: T.Me, right: string) => me.can.includes(right) || me.can.includes(right.replace(":read", ":change"));

// ---- how things are written

/** How somebody wants things to be written. look.ts sets it. Nothing means as the browser does it. */
export const style: { dates?: string; clock?: string; numbers?: string; degrees?: string; units?: string } = {};
const locale = () => ({ point: "en-US", comma: "de-DE", space: "fr-FR" } as Record<string, string>)[style.numbers ?? ""] ?? (language || undefined);
export const number = (n: number, digits = 0) => n.toLocaleString(locale(), { minimumFractionDigits: digits, maximumFractionDigits: digits });

/** A share of the whole processor. On a server with many cores that can be little, so small ones have more digits. */
export const percent = (n: number) => n >= .005 ? `${number(n, n < .1 ? 2 : n < 10 ? 1 : 0)} %` : "0 %";

export function bytes(n?: number): string {
  if (n === undefined) return "";
  const two = style.units === "1024", u = two ? ["B", "KiB", "MiB", "GiB", "TiB", "PiB"] : ["B", "KB", "MB", "GB", "TB", "PB"], step = two ? 1024 : 1000;
  let i = 0;
  while (n >= step - .5 && i < u.length - 1) { n /= step; i++; }
  return `${number(n, n >= 100 || i === 0 ? 0 : n >= 10 ? 1 : 2)} ${u[i]}`;
}

export const degrees = (c?: number) => c === undefined ? "" : style.degrees === "f" ? `${number(c * 1.8 + 32)} °F` : `${number(c)} °C`;

export function span(seconds: number): string {
  seconds = Math.max(0, seconds); // the server's clock may be ahead of ours
  const d = Math.floor(seconds / 86400), h = Math.floor(seconds / 3600) % 24, m = Math.floor(seconds / 60) % 60;
  const days = word(`${d} day${d === 1 ? "" : "s"}`), hours = word(`${h} hour${h === 1 ? "" : "s"}`), minutes = word(`${m} minute${m === 1 ? "" : "s"}`), s = Math.round(seconds);
  if (d) return days + (h && d < 10 ? " " + hours : "");
  if (h) return hours + (m ? " " + minutes : "");
  return m ? minutes : word(`${s} second${s === 1 ? "" : "s"}`);
}

const year = (s?: string) => s ? new Date(s).getFullYear() : 0;
const two = (n: number) => String(n).padStart(2, "0");
export const day = (d: Date) => ({ iso: `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`, dots: `${two(d.getDate())}.${two(d.getMonth() + 1)}.${d.getFullYear()}`, day: `${two(d.getDate())}/${two(d.getMonth() + 1)}/${d.getFullYear()}`, month: `${two(d.getMonth() + 1)}/${two(d.getDate())}/${d.getFullYear()}` } as Record<string, string>)[style.dates ?? ""] ?? d.toLocaleDateString(language || [], { dateStyle: "medium" });
export const hour = (d: Date) => d.toLocaleTimeString(language || [], { timeStyle: "short", ...(style.clock ? { hourCycle: style.clock === "12" ? "h12" : "h23" } : {}) });
export const when = (s?: string) => year(s) < 1980 ? "" : `${day(new Date(s!))}, ${hour(new Date(s!))}`;
/** A time after words such as "after", "for" or "ago". German has another form for days there. */
export const spell = (seconds: number) => language === "de" ? span(seconds).replace(/\bTage\b/, "$&n") : span(seconds);
/** How long something has lasted. */
export const lasting = (s?: string) => year(s) < 1980 ? "" : spell((Date.now() - +new Date(s!)) / 1000);
export const ago = (s?: string) => year(s) < 1980 ? "" : word(`${lasting(s)} ago`);
export const clock = (minutes: number) => `${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
export const capital = (s: string) => s ? s[0]!.toUpperCase() + s.slice(1) : s;
