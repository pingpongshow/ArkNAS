// Smaller parts of a container's page: its template, its processor cores, and options of
// “docker run” that have a field of their own.
import { useState } from "preact/hooks";
import { useGet } from "./api";
import { at } from "./dockerparts";
import { list, nums } from "./cores";
import type * as T from "./types";
import { Field, go, Link, Text } from "./ui";
import { word } from "./words";

const split = (s: string) => s.match(/(?:'[^']*'|"(?:\\.|[^"\\])*"|\\.|[^\s'"\\])+/g) ?? [];
const plain = (w: string) => w.replace(/'([^']*)'|"((?:\\.|[^"\\])*)"|\\(.)/g, (_, a, b, c) => a ?? b?.replace(/\\(.)/g, "$1") ?? c);
const quoted = (w: string) => /^[\w@%+=:,./-]+$/.test(w) ? w : "'" + w.replace(/'/g, "'\\''") + "'";

/** One option of the line: its values, and the line without it. */
export function option(line: string | undefined, ...names: string[]): { values: string[]; rest: string } {
  const ws = split(line ?? ""), values: string[] = [], rest: string[] = [];
  for (let i = 0; i < ws.length; i++) {
    const w = plain(ws[i]!), n = names.find(x => w === x || w.startsWith(x + "="));
    if (!n) rest.push(ws[i]!); else if (w !== n) values.push(w.slice(n.length + 1)); else if (i + 1 < ws.length) values.push(plain(ws[++i]!));
  }
  return { values, rest: rest.join(" ") };
}
export const withOption = (line: string | undefined, name: string, values: string[], ...also: string[]) =>
  [option(line, name, ...also).rest, ...values.filter(Boolean).map(v => `${name}=${quoted(v)}`)].filter(Boolean).join(" ") || undefined;

/** Options that many programs need, as fields. They stay a part of the line below them. */
export function Options({ of: a, ch }: { of: T.DockerApp; ch: (y: Partial<T.DockerApp>) => void }) {
  const one = (name: string, ...also: string[]) => ({ value: option(a.options, name, ...also).values.join(", "), set: (v: string) => ch({ options: withOption(a.options, name, v ? [v] : [], ...also) }) });
  const many = (name: string, label: string, help: string, hold: string) => <Many key={name} label={label} help={help} hold={hold} values={option(a.options, name).values} set={v => ch({ options: withOption(a.options, name, v) })} />;
  const host = a.network === "host" || a.network.startsWith("container:");
  return <>{!host && <Field label="Host name" help="What the program thinks this computer is called. Empty for any."><Text class="short" {...one("--hostname", "-h")} pattern="[A-Za-z0-9]([A-Za-z0-9.\-]*[A-Za-z0-9])?" /></Field>}
    <Field label="Runs as" help="UID:GID, such as 99:100. Empty for the image's default. Many images use PUID and PGID instead."><Text class="short" {...one("--user", "-u")} placeholder="99:100" /></Field>
    <Field label="Shared memory" help="Such as 1g. Default 64m."><Text class="short" {...one("--shm-size")} placeholder="64m" pattern="[0-9]+[bkmgBKMG]?" /></Field>
    {!host && a.network !== "none" && many("--dns", "DNS servers", "Several with a comma. Empty for those of the server.", "192.168.1.1")}</>;
}
function Many({ label, help, hold, values, set }: { label: string; help: string; hold: string; values: string[]; set: (v: string[]) => void }) {
  const [text, type] = useState(values.join(", "));
  return <Field label={label} help={help}><Text value={text} set={v => { type(v); set(v.split(/[,\s]+/).filter(Boolean)); }} placeholder={hold} /></Field>;
}

/** The processor's cores to click on. */
export function Cores({ value, set }: { value?: string; set: (v?: string) => void }) {
  const g = useGet<T.CoreView>("/system/cores"), on = nums(value ?? ""), cores = g.data?.cores ?? [], held = nums(g.data?.reserved ?? ""), two = cores.some(c => c.slow) && cores.some(c => !c.slow);
  const flip = (ts: number[]) => set(list(ts.every(t => on.includes(t)) ? on.filter(t => !ts.includes(t)) : [...on, ...ts]) || undefined);
  return <div class="field"><span>CPU pinning</span><div class="stack tight"><div class="cores" role="group" aria-label="CPU pinning">{cores.map(c => { const n = c.threads.filter(t => on.includes(t)).length; return <button key={c.threads[0]} type="button" aria-pressed={n === c.threads.length ? "true" : n ? "mixed" : "false"} class={n ? "on" : ""} title={held.includes(c.threads[0]!) ? "Kept for machines" : two ? c.slow ? "An efficient core" : "A fast core" : undefined} onClick={() => flip(c.threads)}><strong>{c.threads[0]}</strong>{c.threads.slice(1).map(t => <span key={t}>{t}</span>)}</button>; })}</div>
    <small>{on.length ? <>{"It may use the threads "}<span class="mono">{value}</span>{". "}<button type="button" class="link" onClick={() => set(undefined)}>Use all</button></> : word("It may use all that aren't kept for machines. Click on cores to choose.")} <Link to="/settings/cores">All containers and machines side by side</Link></small></div></div>;
}

/** Where a new container begins: empty, or from a description that is there already. */
export function Templates({ now, apps, gone, open }: { now: string; apps: T.DockerSeen[]; gone?: T.DockerGone[]; open: (what: "template") => void }) {
  const s = useGet<T.AppstoreView>("/docker/store"), pick = (v: string) => { const [k, x] = [v.slice(0, v.indexOf(":")), v.slice(v.indexOf(":") + 1)]; if (v === "file") open("template"); else if (v === "line") go("/docker/line"); else if (k === "from") go("/docker/new/" + x); else if (k === "like") go("/docker/copy/" + encodeURIComponent(x)); else if (k === "gone") go("/docker/again/" + encodeURIComponent(x)); else go("/docker/new"); };
  const mine = apps.filter(a => a.app), old = gone?.filter(g => g.app) ?? [];
  return <Field label="Template" help="Fills in this page. Nothing is made before you save."><select value={now} onChange={e => { const v = e.currentTarget.value; if (v === "file") e.currentTarget.value = now; pick(v); }}><option value="">None, I fill it in myself</option><option value="file">From a file or an address …</option><option value="line">From a “docker run” line …</option>
    {!!s.data?.apps.length && <optgroup label={word("Apps of the list")}>{s.data.apps.filter(a => !a.group).map(a => <option key={a.id} value={"from:" + a.id}>{a.title}</option>)}</optgroup>}
    {mine.length > 0 && <optgroup label={word("Your containers")}>{mine.map(a => <option key={a.name} value={"like:" + a.name}>{a.name}</option>)}</optgroup>}
    {old.length > 0 && <optgroup label={word("Removed ones")}>{old.map(g => <option key={g.name} value={"gone:" + g.name}>{g.name}</option>)}</optgroup>}</select></Field>;
}
export { at };
