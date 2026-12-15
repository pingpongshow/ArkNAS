// A field for the text of a program, with numbers for the lines, colours and signs at mistakes.
import { useMemo, useRef } from "preact/hooks";
import type * as T from "./types";

export type Kind = "shell" | "python" | "other";
/** The same as the server does it: by the first line. */
export function kindOf(text: string): Kind {
  const first = text.split("\n", 1)[0]!;
  if (!first.startsWith("#!")) return "shell";
  const w = first.slice(2).trim().split(/\s+/).map(x => x.slice(x.lastIndexOf("/") + 1)), n = w[0] === "env" ? w.slice(1).find(x => !x.startsWith("-")) ?? "" : w[0] ?? "";
  return n.startsWith("python") ? "python" : ["sh", "bash", "dash", "ash"].includes(n) ? "shell" : "other";
}

const rules: Record<Kind, RegExp | null> = {
  shell: /(?<com>(?<=^|[\s;(])#[^\n]*)|(?<str>'[^']*'|"(?:\\[^]|[^"\\])*")|(?<val>\$(?:\{[^}\n]*\}|\w+|[@#?$!*-]))|(?<key>(?<![\w./-])(?:if|then|elif|else|fi|for|in|do|done|while|until|case|esac|function|select|return|exit|local|export|readonly|set|shift|break|continue|trap|source|eval|exec)(?![\w./=-]))|(?<num>(?<![\w./-])\d+(?![\w./-]))/gm,
  python: /(?<com>#[^\n]*)|(?<str>[rbfuRBFU]{0,2}(?:"""[^]*?(?:"""|$(?![^]))|'''[^]*?(?:'''|$(?![^]))|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'))|(?<val>@[\w.]+|\b(?:self|None|True|False|print|len|range|open|str|int|float|list|dict|set|tuple|Exception)\b)|(?<key>\b(?:and|as|assert|async|await|break|case|class|continue|def|del|elif|else|except|finally|for|from|global|if|import|in|is|lambda|match|nonlocal|not|or|pass|raise|return|try|while|with|yield)\b)|(?<num>\b\d[\w.]*)/gm,
  other: null,
};

/** The text in pieces. Very long ones stay without colours, as typing would be slow. */
export function pieces(text: string, kind: Kind): [string, string][] {
  const r = rules[kind];
  if (!r || text.length > 60000) return [["", text]];
  const out: [string, string][] = [];
  let at = 0;
  for (const m of text.matchAll(r)) {
    if (m.index > at) out.push(["", text.slice(at, m.index)]);
    out.push([Object.entries(m.groups!).find(g => g[1] !== undefined)![0], m[0]]); at = m.index + m[0].length;
  }
  if (at < text.length) out.push(["", text.slice(at)]);
  return out;
}

export function Code({ label, value, set, faults = [], readonly }: { label: string; value: string; set?: (s: string) => void; faults?: T.ScriptFault[]; readonly?: boolean }) {
  const kind = kindOf(value), shown = useMemo(() => pieces(value, kind), [value, kind]), lines = value.split("\n").length, out = useRef(false);
  const type = (e: KeyboardEvent & { currentTarget: HTMLTextAreaElement }) => {
    const f = e.currentTarget;
    if (e.key === "Escape") { out.current = true; return; } // then Tab leaves the field
    const left = out.current; out.current = false;
    if (readonly || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Tab" && !e.shiftKey && !left) { e.preventDefault(); document.execCommand("insertText", false, kind === "python" ? "    " : "  "); }
    if (e.key === "Enter" && !e.shiftKey) {
      const line = value.slice(value.lastIndexOf("\n", f.selectionStart - 1) + 1, f.selectionStart), deep = /^[ \t]*/.exec(line)![0] + (kind === "python" && /:\s*$/.test(line) ? "    " : "");
      if (deep) { e.preventDefault(); document.execCommand("insertText", false, "\n" + deep); }
    }
  };
  return <div class="source"><div class="codein"><ol aria-hidden="true">{Array.from({ length: lines }, (_, i) => { const f = faults.find(x => x.line === i + 1); return <li key={i} class={f ? "fault" : ""} title={f?.text}>{i + 1}</li>; })}</ol>
    <div class="codetext"><pre aria-hidden="true">{shown.map(([k, s]) => k ? <span class={"c-" + k}>{s}</span> : s)}{"\n"}</pre>
      <textarea aria-label={label} value={value} readOnly={readonly} wrap="off" spellcheck={false} autocapitalize="off" autocomplete="off" onKeyDown={type} onInput={e => set?.(e.currentTarget.value)} /></div></div></div>;
}
