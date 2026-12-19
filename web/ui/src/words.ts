// The language of the pages. They are written in English. A language is a list in the folder
// "languages" of what each text is there. web/build finds the texts in the code, and puts a
// call of one or parts in their place. So names and what somebody wrote are never changed.

import { done, load, speech } from "languages";

const named = (of: string, by: string) => { try { const s = new Intl.DisplayNames([by], { type: "language" }).of(of) ?? of; return s[0]!.toLocaleUpperCase(by) + s.slice(1); } catch { return of; } };
/** The languages that there are: their code, how they call themselves, their name in English, and how much is translated. */
export const languages: [string, string, string, number][] = [["en", "English", "English", 100] as [string, string, string, number], ...Object.keys(load).map((l): [string, string, string, number] => [l, named(l, l), named(l, "en"), done[l] ?? 0])].sort((a, b) => a[1].localeCompare(b[1]));

/** The language that somebody reads: their own, or the server's. Nothing is English. */
export const spoken = (c: { language?: string; everybody?: { language?: string } }) => { const l = c.language || c.everybody?.language || ""; return load[l] ? l : ""; };
const kept = () => { try { return spoken(JSON.parse(localStorage.getItem("look") ?? "{}")); } catch { return ""; } };
/** The language that is shown, or nothing for English. It stays until the page is loaded again. */
export const language = new URLSearchParams(location.search).has("english") ? "" : kept();

// Everything else waits for this, as each module takes its words when it starts.
let list: Record<string, string> = {}, theirs: Record<string, string> = {};
const loader = load[language], other = speech[language];
try { if (loader) { [list, theirs] = await Promise.all([loader().then(x => x.default), other ? other().then(x => x.default) : {}]); document.documentElement.lang = language; } } catch { /* then it's English */ }

const back = new Map<string, string>();
/** What a text is in English, for what is found by its name. */
export const english = (s: string) => back.get(s) ?? s;

/** One text as a string. */
export const one = (key: string, ...of: unknown[]): string => { const s = list[key] || key; if (s !== key && !of.length) back.set(s, key); return of.length ? s.replace(/\{(\d+)\}/g, (_, n) => String(of[+n])) : s; };

/** Says that a small word is for people. */
export const word = (s: string) => s;
/** Things in a row, as the language writes them, such as "a, b and c", or with or "a, b or c". */
const row = (or: boolean) => new Intl.ListFormat(language || "en", { type: or ? "disjunction" : "conjunction" });
export const listed = (l: unknown[], or = false): string => row(or).format(l.map(String));
/** The same with parts of a page in the row. */
export const listedParts = <T,>(l: T[], or = false): (T | string)[] => row(or).formatToParts(l.map((_, i) => String(i))).map(p => p.type === "element" ? l[+p.value]! : p.value);

/** One text with elements in it, as a list. */
export const parts = (key: string, ...of: unknown[]): unknown[] => (list[key] || key).split(/(\{\d+\})/).map(s => { const m = /^\{(\d+)\}$/.exec(s); return m ? of[+m[1]!] : s; }).filter(s => s !== "");

// What the server writes itself is looked up here. It comes as a whole, with its names and
// numbers in it, so it's compared with each text of ours. internal/speech does the same for
// emails, with the same lists.
type Pattern = { re: RegExp; long: string; size: number; to: string };
let patterns: Pattern[] | undefined;
const learn = () => Object.entries(theirs).filter(([k]) => /\{\d+\}/.test(k)).map(([k, to]): Pattern => { const p = k.split(/\{\d+\}/); return { re: new RegExp(`^${p.map(s => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("(.+?)")}$`, "s"), long: p.reduce((a, b) => b.length > a.length ? b : a), size: p.join("").length, to }; }).sort((a, b) => b.size - a.size);
const told = new Map<string, string>();
function look(s: string, deep: number): string | undefined {
  if (theirs[s]) return theirs[s];
  if (!deep || s.length > 4000) return;
  if (s.endsWith(".")) { const t = look(s.slice(0, -1), deep - 1); if (t) return t.replace(/\.$/, "") + "."; }
  for (const p of patterns ??= learn()) { const m = s.includes(p.long) && p.re.exec(s); if (m) return p.to.replace(/\{(\d+)\}/g, (h, n) => { const x = m[+n + 1]; return x === undefined ? h : look(x, deep - 1) ?? x; }); }
  for (const m of s.matchAll(/[.!?] /g)) { const a = look(s.slice(0, m.index + 1), deep - 1), b = s.slice(m.index + 2); if (a) return `${a} ${look(b, deep - 1) ?? b}`; }
  for (let i = s.indexOf(": "); i >= 0; i = s.indexOf(": ", i + 2)) { const x = s.slice(0, i), y = s.slice(i + 2), a = look(x, deep - 1), b = look(y, deep - 1); if (a || b) return `${a ?? x}${language === "fr" ? "\u00a0" : ""}: ${b ?? y}`; }
  return;
}
// Many of them are written small, and begin with a capital letter only on their way here.
const turn = (s: string, up: boolean) => (up ? s[0]!.toUpperCase() : s[0]!.toLowerCase()) + s.slice(1);
/** A text of the server in the language of the pages. What isn't known stays as it is. */
export const said = (s: string): string => { if (!s || !other) return s; let t = told.get(s); if (t === undefined) { const up = s[0] !== s[0]!.toLowerCase(); t = look(s, 4); if (!t) { t = look(turn(s, !up), 4); if (t) t = turn(t, up); } t ??= s; if (told.size > 4000) told.clear(); told.set(s, t); } return t; };
/** The same for every text that the pages show, wherever it comes from. Names and what programs
 *  write stay as they are: only whole messages are looked for, and not in what looks like code. */
export function everywhere(options: { vnode?: (v: any) => void }) {
  if (!other) return;
  const before = options.vnode, raw = /^(pre|code|textarea|style|script|title)$/, one = (c: unknown): unknown => Array.isArray(c) ? c.map(one) : typeof c === "string" && c.length > 7 && c.length < 2000 && /[a-z] [a-z]/.test(c) ? said(c) : c;
  options.vnode = v => {
    if (v.type && !(typeof v.type === "string" && raw.test(v.type)) && !/\b(mono|log|name)\b/.test(String(v.props.class ?? ""))) { const c = v.props.children; if (typeof c === "string") v.props.children = one(c); else if (Array.isArray(c)) v.props.children = c.map(one); }
    before?.(v);
  };
}
/** A sensor's or fan's name from the server, such as "Processor core 4" or "Memory module 2 (2)". */
export const sensor = (s: string): string => { const m = /^(.*) \((\d+)\)$/.exec(s); return m ? `${said(m[1]!)} (${m[2]})` : said(s); };
