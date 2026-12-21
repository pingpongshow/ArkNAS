// Colours for text files, by what kind of file it is. Line by line, with what goes on over several
// lines (comments, long strings) carried over. Classes: c comment, k key or keyword, s string,
// n number or constant, p punctuation, v variable or heading, e error.
import { bits } from "./dockereditor";

export type Bit = [string, string];

/** Which colours a file gets, by its name. "" is none. */
export function langOf(name: string): string {
  const n = name.toLowerCase(), e = /\.([^.]+)$/.exec(n)?.[1] ?? "";
  if (/^(docker-?compose.*\.ya?ml|.*\.ya?ml)$/.test(n)) return "yaml";
  if (e === "env" || n === ".env" || /^\.env\./.test(n)) return "env";
  if (e === "json" || e === "json5" || e === "jsonc") return "json";
  if (["ini", "conf", "cfg", "toml", "properties", "service", "timer", "mount", "socket", "network", "desktop", "cnf"].includes(e)) return "ini";
  if (["sh", "bash", "zsh", "ksh", "bashrc", "zshrc", "profile", "bash_profile"].includes(e)) return "shell";
  if (e === "py" || e === "pyw") return "python";
  if (["js", "mjs", "cjs", "ts", "tsx", "jsx", "go", "c", "h", "cpp", "hpp", "java", "rs", "php", "cs", "swift", "kt"].includes(e)) return "clike";
  if (e === "css" || e === "scss" || e === "less") return "css";
  if (["html", "htm", "xml", "svg", "plist", "nfo_xml", "xsd", "xhtml", "vue"].includes(e)) return "markup";
  if (e === "md" || e === "markdown") return "md";
  if (e === "log" || e === "out" || e === "err") return "log";
  if (e === "srt" || e === "vtt") return "subtitles";
  if (e === "csv" || e === "tsv") return "csv";
  return "";
}

/** A first line such as #!/bin/sh says it too. */
export const langOfText = (name: string, text: string) => langOf(name) || (/^#!.*\b(ba|z|k|da)?sh\b/.test(text) ? "shell" : /^#!.*python/.test(text) ? "python" : "");

const words = (l: string[]) => new RegExp(`\\b(?:${l.join("|")})\\b`, "y");
const clikeKeys = words(["break", "case", "catch", "class", "const", "continue", "default", "defer", "delete", "do", "else", "enum", "export", "extends", "false", "finally", "for", "func", "function", "go", "if", "import", "in", "instanceof", "interface", "let", "new", "nil", "null", "package", "private", "protected", "public", "range", "return", "static", "struct", "super", "switch", "this", "throw", "true", "try", "type", "typeof", "var", "void", "while", "with", "yield", "async", "await", "of", "as", "from", "impl", "fn", "mut", "pub", "use", "mod", "match", "loop", "where", "self"]);
const pyKeys = words(["and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield", "match", "case", "self"]);
const shKeys = words(["if", "then", "elif", "else", "fi", "for", "in", "do", "done", "while", "until", "case", "esac", "function", "select", "return", "exit", "local", "export", "readonly", "set", "shift", "break", "continue", "trap", "source", "eval", "exec", "unset", "declare"]);

/** One rule: what it matches, and its colour. */
type Rule = [RegExp, string | ((m: RegExpExecArray) => Bit[])];
const num: Rule = [/-?\b(?:0x[\da-f]+|\d+(?:\.\d+)?(?:e[+-]?\d+)?)\b/iy, "n"];

const rules: Record<string, Rule[]> = {
  json: [[/"(?:[^"\\]|\\.)*"(?=\s*:)/y, "k"], [/"(?:[^"\\]|\\.)*"?/y, "s"], [/\b(?:true|false|null)\b/y, "n"], num, [/[{}[\]:,]/y, "p"]],
  ini: [[/^\s*[#;].*/y, "c"], [/^\s*\[[^\]]*\]?/y, "v"], [/^(\s*)([^=:\s][^=:]*?)(\s*[=:])/y, m => [["", m[1]!], ["k", m[2]!], ["p", m[3]!]]], [/"(?:[^"\\]|\\.)*"?|'[^']*'?/y, "s"], [/\b(?:true|false|yes|no|on|off)\b/iy, "n"], num, [/\$\{[^}]*\}|%[\w]+%?/y, "v"]],
  shell: [[/(?:^|(?<=\s))#.*/y, "c"], [/'[^']*'?|"(?:[^"\\]|\\.)*"?/y, "s"], [/\$(?:\{[^}]*\}|\w+|[@#?$!*-])/y, "v"], [shKeys, "k"], num, [/[|&;<>()]+/y, "p"]],
  python: [[/#.*/y, "c"], [/\b(?:True|False|None)\b/y, "n"], [/[rbfu]{0,2}(?:'''|""")/iy, "s"], [/[rbfu]{0,2}(?:'(?:[^'\\]|\\.)*'?|"(?:[^"\\]|\\.)*"?)/iy, "s"], [/@[\w.]+/y, "v"], [pyKeys, "k"], num],
  clike: [[/\/\/.*/y, "c"], [/\/\*/y, "c"], [/`(?:[^`\\]|\\.)*`?|'(?:[^'\\]|\\.)*'?|"(?:[^"\\]|\\.)*"?/y, "s"], [clikeKeys, "k"], num, [/[{}()[\];,.]/y, "p"]],
  css: [[/\/\*/y, "c"], [/"(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?/y, "s"], [/#[\da-f]{3,8}\b/iy, "n"], [/(-?[a-z-]+)(\s*:)(?!:)/iy, m => [["k", m[1]!], ["p", m[2]!]]], [/@[\w-]+/y, "v"], [/-?\d+(?:\.\d+)?(?:px|r?em|%|vh|vw|s|ms|deg|fr)?/y, "n"], [/[{}();,]/y, "p"]],
  markup: [[/<!--/y, "c"], [/<\/?[\w:.-]+/y, "k"], [/\/?>/y, "k"], [/[\w:.-]+(?==)/y, "v"], [/"[^"]*"?|'[^']*'?/y, "s"], [/&[#\w]+;/y, "n"]],
  md: [[/^#{1,6}\s.*/y, "v"], [/^\s*(?:[-*+]|\d+\.)\s/y, "p"], [/^\s*>.*/y, "c"], [/`[^`]*`?/y, "s"], [/\*\*[^*]+\*\*|__[^_]+__/y, "k"], [/!?\[[^\]]*\]\([^)]*\)/y, "n"]],
  log: [[/\b\d{4}-\d\d-\d\d[T ]\d\d:\d\d(?::\d\d(?:[.,]\d+)?)?(?:Z|[+-]\d\d:?\d\d)?|\b\d\d:\d\d:\d\d(?:[.,]\d+)?\b|^[A-Z][a-z]{2} [ \d]\d \d\d:\d\d:\d\d/y, "p"], [/\b(?:ERROR|ERR|FATAL|CRIT(?:ICAL)?|FAIL(?:ED|URE)?|PANIC|EMERG|ALERT)\b/y, "e"], [/\b(?:WARN(?:ING)?)\b/y, "n"], [/\b(?:INFO|NOTICE|DEBUG|TRACE)\b/y, "k"], [/"(?:[^"\\]|\\.)*"/y, "s"]],
  subtitles: [[/^\d+$/y, "p"], [/^\d\d:\d\d:\d\d[,.]\d+\s*-->\s*\d\d:\d\d:\d\d[,.]\d+.*/y, "k"], [/<\/?[ibu]>|\{\\[^}]*\}/y, "p"]],
  csv: [[/"(?:[^"]|"")*"?/y, "s"], [/[,;\t]/y, "p"], num],
};

// What goes on over several lines, and where it ends.
const opens: Record<string, [RegExp, string][]> = { clike: [[/\/\*/y, "*/"]], css: [[/\/\*/y, "*/"]], markup: [[/<!--/y, "-->"]], python: [[/[rbfu]{0,2}'''/iy, "'''"], [/[rbfu]{0,2}"""/iy, '"""']] };

/** Colours for all lines. */
export function paint(lines: string[], lang: string): Bit[][] {
  if (lang === "yaml" || lang === "env") return lines.map(l => bits(l, lang));
  const rs = rules[lang];
  if (!rs) return lines.map(l => [["", l]]);
  let open = "", kind = "";
  return lines.map(line => {
    const out: Bit[] = [];
    let i = 0, plain = "";
    const add = (k: string, s: string) => { if (!s) return; if (!k) { plain += s; return; } if (plain) { out.push(["", plain]); plain = ""; } out.push([k, s]); };
    if (open) {
      const end = line.indexOf(open);
      if (end < 0) return [[kind, line]];
      add(kind, line.slice(0, end + open.length)); i = end + open.length; open = "";
    }
    outer: while (i < line.length) {
      for (const [r, c] of rs) {
        r.lastIndex = i;
        const m = r.exec(line);
        if (!m || !m[0]) continue;
        const long = (opens[lang] ?? []).find(([o]) => { o.lastIndex = i; const x = o.exec(line); return x && x.index === i && x[0] === m[0]; });
        if (long) { // a comment or string that may go on in the next lines
          const end = line.indexOf(long[1], i + m[0].length);
          const k = typeof c === "string" ? c : "c";
          if (end < 0) { add(k, line.slice(i)); open = long[1]; kind = k; return flush(); }
          add(k, line.slice(i, end + long[1].length)); i = end + long[1].length; continue outer;
        }
        if (typeof c === "string") add(c, m[0]); else for (const [k, s] of c(m)) add(k, s);
        i += m[0].length;
        continue outer;
      }
      add("", line[i]!); i++;
    }
    return flush();
    function flush() { if (plain) out.push(["", plain]); return out; }
  });
}
