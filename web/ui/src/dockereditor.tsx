// A small editor for Compose files: numbers, colours, indents, search, and faults at their line.
// What is typed goes into a usual text field above the colours, so that the browser's own undo,
// spelling of other languages and screen readers work.
import type { JSX } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { Icon } from "./icons";

type Bit = [string, string];
/** A text with ${NAME} in it. */
const inner = (s: string, kind: string): Bit[] => s.split(/(\$\{[^}]*\}|\$[A-Za-z_]\w*)/).filter(Boolean).map(p => [p[0] === "$" && p.length > 1 && p[1] !== "$" ? "v" : kind, p]);

/** Takes one line apart: what it is, and the text. */
export function bits(line: string, lang: string): Bit[] {
  const c = /^(\s*)(#.*)$/.exec(line);
  if (c) return [["", c[1]!], ["c", c[2]!]];
  if (lang === "env") { const m = /^(\s*(?:export\s+)?)([A-Za-z_]\w*)(=)(.*)$/.exec(line); return m ? [["", m[1]!], ["k", m[2]!], ["p", "="], ...inner(m[4]!, "s")] : [["", line]]; }
  const out: Bit[] = [];
  let rest = line, m = /^(\s*)((?:- +)*)/.exec(rest)!;
  out.push(["", m[1]!]);
  if (m[2]) out.push(["p", m[2]]);
  rest = rest.slice(m[0].length);
  const k = /^("[^"]*"|'[^']*'|[^\s:#"'\[{][^:#]*?)(\s*:)(?=\s|$)/.exec(rest);
  if (k) { out.push(["k", k[1]!], ["p", k[2]!]); rest = rest.slice(k[0].length); }
  const note = /(^|\s)#.*$/.exec(rest), quoted = /^\s*("(?:[^"\\]|\\.)*"|'(?:[^']|'')*')/.exec(rest);
  let tail = "";
  if (note && !(quoted && note.index < quoted[0].length)) { tail = rest.slice(note.index); rest = rest.slice(0, note.index); }
  const w = rest.trim();
  if (rest) out.push(...inner(rest, /^(true|false|null|yes|no|-?\d+(\.\d+)?)$/.test(w) ? "n" : /^["']/.test(w) ? "s" : /^[|>&*]/.test(w) ? "p" : ""));
  if (tail) out.push(["c", tail]);
  return out;
}

export interface Fault { line?: number; text: string }

export function Code({ value, set, lang, label, faults = [], rows = 18, read, at }: { value: string; set?: (s: string) => void; lang: "yaml" | "env"; label: string; faults?: Fault[]; rows?: number; read?: boolean; at?: { line: number } }) {
  const field = useRef<HTMLTextAreaElement>(null), box = useRef<HTMLDivElement>(null), [find, seek] = useState<string>(), [hit, go] = useState(0), look = useRef<HTMLInputElement>(null);
  const lines = value.split("\n"), wrong = new Map(faults.filter(f => f.line).map(f => [f.line!, f.text]));
  const colours = useMemo(() => lines.map((l, i) => <div key={i} class={wrong.has(i + 1) ? "bad" : undefined}>{bits(l, lang).map(([k, t], j) => k ? <span key={j} class={k}>{t}</span> : t)}{!l && "\n"}</div>), [value, lang, [...wrong.keys()].join()]);
  const hits = useMemo(() => { const out: number[] = [], q = (find ?? "").toLowerCase(), t = value.toLowerCase(); if (q) for (let i = t.indexOf(q); i >= 0 && out.length < 2000; i = t.indexOf(q, i + q.length)) out.push(i); return out; }, [find, value]);
  const show = (line: number) => { const b = box.current, f = field.current; if (!b || !f) return; const h = f.scrollHeight / lines.length; b.scrollTop = Math.max(0, (line - 1) * h - b.clientHeight / 3); };
  const jump = (n: number) => { if (!hits.length) return; const i = (n + hits.length) % hits.length, from = hits[i]!; go(i); field.current?.setSelectionRange(from, from + find!.length); show(value.slice(0, from).split("\n").length); };
  useEffect(() => { if (hits.length) jump(0); }, [find]);
  useEffect(() => { if (at) { const from = lines.slice(0, at.line - 1).join("\n").length + (at.line > 1 ? 1 : 0); field.current?.focus(); field.current?.setSelectionRange(from, from + (lines[at.line - 1]?.length ?? 0)); show(at.line); } }, [at]);
  // execCommand is old, but it's the only way that the browser's own undo knows about.
  const put = (from: number, to: number, text: string) => { const f = field.current!; f.setSelectionRange(from, to); if (!document.execCommand(text ? "insertText" : "delete", false, text)) { f.setRangeText(text, from, to, "end"); set?.(f.value); } };
  const keys = (e: JSX.TargetedKeyboardEvent<HTMLTextAreaElement>) => {
    const f = e.currentTarget, a = f.selectionStart, b = f.selectionEnd, first = value.lastIndexOf("\n", a - 1) + 1;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") { e.preventDefault(); seek(value.slice(a, b).split("\n")[0] || (find ?? "")); setTimeout(() => look.current?.select()); return; }
    if (read || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Escape") { f.blur(); return; } // so that Tab leads away again
    if (e.key === "Tab") {
      e.preventDefault();
      if (a === b && !e.shiftKey) return put(a, b, " ".repeat(2 - (a - first) % 2));
      const end = value.indexOf("\n", Math.max(a, b - 1)), to = end < 0 ? value.length : end, was = value.slice(first, to), now = was.split("\n").map(l => e.shiftKey ? l.replace(/^ {1,2}/, "") : l && "  " + l).join("\n");
      if (now === was) return;
      put(first, to, now);
      if (a === b) f.setSelectionRange(Math.max(first, a - (was.length - now.length)), Math.max(first, a - (was.length - now.length))); else f.setSelectionRange(first, first + now.length);
    } else if (e.key === "Enter" && lang === "yaml") {
      e.preventDefault();
      const l = value.slice(first, a), indent = /^\s*/.exec(l)![0];
      put(a, b, "\n" + indent + (/:\s*$/.test(l) && !l.trim().startsWith("#") ? "  " : "") + (/^\s*- +\S/.test(l) && !/^\s*- +[\w.-]+:(\s|$)/.test(l) ? "- " : ""));
    } else if (e.key === "Backspace" && a === b && a > first && (a - first) % 2 === 0 && !value.slice(first, a).trim()) { e.preventDefault(); put(a - 2, a, ""); }
  };
  return <div class={"code" + (read ? " read" : "")}>
    {find !== undefined ? <div class="seek" role="search"><input ref={look} type="text" value={find} aria-label="Look for" placeholder="Look for …" spellcheck={false} onInput={e => seek(e.currentTarget.value)} onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); jump(hit + (e.shiftKey ? -1 : 1)); } else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); seek(undefined); field.current?.focus(); } }} /><span class="small soft" role="status">{find ? hits.length ? `${hit + 1} of ${hits.length}` : "nothing" : ""}</span>
      <button type="button" class="quiet" aria-label="The one before" title="The one before" onClick={() => jump(hit - 1)}><Icon name="up" size={16} thick={2.2} /></button><button type="button" class="quiet" aria-label="The next one" title="The next one" onClick={() => jump(hit + 1)}><Icon name="down" size={16} thick={2.2} /></button><button type="button" class="quiet" aria-label="Close the search" title="Close the search" onClick={() => seek(undefined)}><Icon name="cross" size={16} thick={2.2} /></button></div>
      : <button type="button" class="quiet glass" aria-label="Look for something in the file" title="Look for something (Ctrl F)" onClick={() => { seek(""); setTimeout(() => look.current?.focus()); }}><Icon name="search" size={16} thick={2} /></button>}
    <div class="sheet" ref={box} style={{ maxHeight: `${rows * 1.5 + 1.4}em`, minHeight: `${Math.min(rows, Math.max(4, lines.length)) * 1.5 + 1.4}em` }}>
      <div class="numbers" aria-hidden="true">{lines.map((_, i) => <div key={i} class={wrong.has(i + 1) ? "bad" : ""} title={wrong.get(i + 1)}>{i + 1}</div>)}</div>
      <div class="text"><pre aria-hidden="true">{colours}</pre>
        <textarea ref={field} aria-label={label} value={value} readOnly={read} spellcheck={false} autocapitalize="off" autocomplete="off" wrap="off" onInput={e => set?.(e.currentTarget.value)} onKeyDown={keys} /></div></div>
    {faults.map((f, i) => <div key={i} class="fault" role="alert">{f.line ? <button type="button" class="link" onClick={() => { const from = lines.slice(0, f.line! - 1).join("\n").length + (f.line! > 1 ? 1 : 0); field.current?.focus(); field.current?.setSelectionRange(from, from); show(f.line!); }}>Line {f.line}</button> : null} {f.text}</div>)}
  </div>;
}

/** Which lines are new, gone or the same between two texts. */
export function differ(a: string, b: string): ["" | "+" | "-", string][] {
  const x = a.split("\n"), y = b.split("\n"), out: ["" | "+" | "-", string][] = [];
  let i = 0, p = x.length, q = y.length;
  while (i < p && i < q && x[i] === y[i]) out.push(["", x[i++]!]);
  const end: ["", string][] = [];
  while (p > i && q > i && x[p - 1] === y[q - 1]) { end.unshift(["", x[--p]!]); q--; }
  const m = x.slice(i, p), n = y.slice(i, q);
  if (m.length * n.length > 4e6) return [...out, ...m.map(l => ["-", l] as ["-", string]), ...n.map(l => ["+", l] as ["+", string]), ...end];
  const t = Array.from({ length: m.length + 1 }, () => new Uint16Array(n.length + 1));
  for (let r = m.length - 1; r >= 0; r--) for (let c = n.length - 1; c >= 0; c--) t[r]![c] = m[r] === n[c] ? t[r + 1]![c + 1]! + 1 : Math.max(t[r + 1]![c]!, t[r]![c + 1]!);
  for (let r = 0, c = 0; r < m.length || c < n.length;) {
    if (r < m.length && c < n.length && m[r] === n[c]) { out.push(["", m[r]!]); r++; c++; }
    else if (c >= n.length || r < m.length && t[r + 1]![c]! >= t[r]![c + 1]!) out.push(["-", m[r++]!]);
    else out.push(["+", n[c++]!]);
  }
  return [...out, ...end];
}
export const Differ = ({ was, now }: { was: string; now: string }) => <pre class="log differ">{differ(was, now).map(([k, l], i) => <div key={i} class={k === "+" ? "in_" : k === "-" ? "out_" : ""}>{k || " "} {l}</div>)}</pre>;
