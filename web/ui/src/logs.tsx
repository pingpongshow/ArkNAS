// "Log viewer": what happened on the server, in words as far as possible.
import type { Page } from "./main";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { copy } from "./about";
import { capital, day, hour, number, sentence, span, useGet } from "./api";
import { logs } from "./notices";
import type * as T from "./types";
import { Card, Field, Link, Menu, Note, Text, Wrong } from "./ui";
import { language, word } from "./words";

const portions: Record<string, string> = { all: word("Everything"), signs: word("Sign-ins"), storage: word("Storage"), pages: word("These pages"), sharing: word("Sharing in the network"), docker: "Docker", vms: word("Virtual machines"), network: word("Network"), kernel: word("Kernel and drives") };
const groups: Record<string, string> = { server: word("The server"), container: word("Containers"), machine: word("Machines"), plugin: word("Plugins") };
const kinds: [string, string][] = [["error", word("Errors")], ["warning", word("Warnings")], ["sign", word("Sign-ins")], ["storage", word("Storage")], ["system", word("System")], ["rest", word("The rest")]];
const one: Record<string, string> = { error: word("Error"), warning: word("Warning"), sign: word("Sign-in"), storage: word("Storage"), system: word("System"), rest: word("Other") };

const exact = (s: string) => new Date(s).toLocaleTimeString(language || [], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const date = (s: string) => { const d = new Date(s), now = new Date(), before = new Date(now); before.setDate(now.getDate() - 1); return d.toDateString() === now.toDateString() ? word("Today") : d.toDateString() === before.toDateString() ? word("Yesterday") : day(d); };

/** Who signed in, as a sentence. */
function says(e: T.LogviewEntry): string {
  const s = e.sign!, who = s.user || word("Somebody"), from = s.from || word("the server's own screen");
  if (!s.good) return (s.user ? word(`${who} couldn't sign in from ${from}`) : word(`Somebody from ${from} couldn't sign in`)) + (s.why ? `: ${s.why}` : "");
  const long = s.off ? span((+new Date(s.off) - +new Date(e.time)) / 1000) : "";
  if (s.page) return word(`${who} signed in on these pages from ${from}`);
  return (s.how === "key" ? word(`${who} signed in from ${from} with a key`) : s.how === "password" ? word(`${who} signed in from ${from} with a password`) : word(`${who} signed in from ${from}`)) + (long ? `, ${long}` : "");
}

const plain = (e: T.LogviewEntry) => (e.lines?.length ? e.lines : [e]).map(l => `${l.time} ${l.from}${l.pid ? `[${l.pid}]` : ""}: ${l.text}\n`).join("");

export function Logs({ me }: Page) {
  const asked = useMemo(() => new URLSearchParams(location.search), []), [of, choose] = useState(asked.get("of") ?? "all"), [find, set] = useState(asked.get("find") ?? ""), [ask, put] = useState(find), [from, only] = useState(asked.get("from") ?? ""), [on, turn] = useState<string[]>(kinds.map(k => k[0])), [lines, more] = useState(500), [boot, run] = useState(""), [at, jump] = useState(""), [seek, seeking] = useState(false), [open, show] = useState<string>();
  useEffect(() => { const t = setTimeout(() => put(find.trim()), 400); return () => clearTimeout(t); }, [find]);
  // Errors can be far back. If only they are wanted, the server looks for them.
  const level = on.every(k => k === "error") ? 3 : on.every(k => k === "error" || k === "warning") ? 4 : 7, admin = me.role === "admin";
  const parts = useGet<T.LogParts>(admin ? "/logs/parts" : null, 30), q = new URLSearchParams({ of, lines: String(lines), ...(level < 7 ? { level: String(level) } : {}), ...(ask ? { find: ask } : {}), ...(from ? { from } : {}), ...(boot ? { boot } : {}), ...(at ? { at: new Date(at).toISOString() } : {}) }).toString();
  const g = useGet<T.LogView>(admin ? `/logs/view?${q}` : null, at || boot ? 0 : 4), all = g.data?.entries ?? [], list = all.filter(e => on.includes(e.kind)).reverse(), marked = at ? list.find(e => +new Date(e.time) <= +new Date(at)) : undefined, mark = useRef<HTMLLIElement>(null);
  useEffect(() => { if (marked) mark.current?.scrollIntoView({ block: "center" }); }, [marked && marked.time, at]);
  if (!admin) return <Note>Only administrators can see this.</Note>;
  const boots = parts.data?.boots ?? [], few = on.length < kinds.length, n = (k: string) => all.filter(e => e.kind === k).length;
  const tap = (k: string) => turn(!few ? [k] : on.includes(k) ? on.length === 1 ? kinds.map(x => x[0]) : on.filter(x => x !== k) : [...on, k]);
  const keep = () => { const a = document.createElement("a"); a.href = URL.createObjectURL(new Blob([...list].reverse().map(plain), { type: "text/plain" })); a.download = `${me.server}-log-${new Date().toISOString().slice(0, 16).replace(/[:T]/g, "-")}.txt`; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000); };
  let last = "";
  return <>
    <div class="row tools"><select class="auto" aria-label="Whose lines" value={of} onChange={e => { choose(e.currentTarget.value); only(""); more(500); }}>{Object.keys(groups).map(k => { const l = parts.data?.parts.filter(p => p.group === k) ?? (k === "server" ? Object.keys(portions).map((id): T.LogPart => ({ id, group: k })) : []); return l.length > 0 && <optgroup key={k} label={groups[k]}>{l.map(p => <option key={p.id} value={p.id} disabled={p.none && p.id !== of}>{p.name || portions[p.id]}{p.none ? ` (${word("nothing yet")})` : ""}</option>)}</optgroup>; })}</select>
      {boots.length > 1 && !of.includes(":") && <select class="auto" aria-label="Which run" value={boot} onChange={e => { run(e.currentTarget.value); jump(""); }}><option value="">This run</option><optgroup label={word("Earlier runs")}>{boots.filter(b => !b.now).map(b => <option key={b.id} value={b.id}>{day(new Date(b.from))}, {hour(new Date(b.from))} – {day(new Date(b.from)) === day(new Date(b.to)) ? "" : `${day(new Date(b.to))}, `}{hour(new Date(b.to))}</option>)}</optgroup></select>}
      <Text class="short" value={find} set={set} placeholder="Look for …" aria-label="Look for" />
      <button type="button" aria-expanded={seek} onClick={() => { seeking(!seek); if (seek) jump(""); }}>Go to a time</button>
      <span class="end"><Menu dots label="More" items={[["Save what is shown", keep, "down"], ["Open in its own window", logs, "out"]]} /></span></div>
    {seek && <div class="row tools"><Field label="Time"><input type="datetime-local" value={at} onChange={e => jump(e.currentTarget.value)} /></Field>{at && <button type="button" onClick={() => { jump(""); seeking(false); }}>Back to now</button>}</div>}
    <div class="chiprow kinds" role="group" aria-label="Kinds of lines">{kinds.map(([k, t]) => <button type="button" key={k} class="chip" aria-pressed={few && on.includes(k)} onClick={() => tap(k)}><i class={"spot of-" + k} />{t} <span class="num">{number(n(k))}</span></button>)}{few && <button type="button" class="link" onClick={() => turn(kinds.map(k => k[0]))}>Show everything</button>}</div>
    {from && <p class="row">Only lines of <strong class="mono">{from}</strong> <button type="button" class="link" onClick={() => only("")}>Show all programs</button></p>}
    <Wrong error={g.error} />
    <Card flat>{!g.data ? !g.error && <p class="in soft">Looking …</p> : !list.length ? <p class="in soft">{all.length ? "There is nothing of this kind." : ask || at || from ? "Nothing was found." : "There is nothing yet."}</p> :
      <ol class="said">{list.map((e, i) => {
        const d = date(e.time), key = e.time + e.from + i, head = d !== last, is = open === e.time + e.from + e.text; last = d;
        return <>{head && <li key={d} class="date"><h3>{d}</h3></li>}
          <li key={key} class={e === marked ? "here" : ""} ref={e === marked ? mark : undefined}><button type="button" class="quiet" aria-expanded={is} onClick={() => show(is ? undefined : e.time + e.from + e.text)}>
            <time class="num">{exact(e.time)}</time><i class={"spot of-" + e.kind} role="img" aria-label={one[e.kind]} title={one[e.kind]} /><span class="what">{e.sign ? <span class={e.sign.good ? "" : "warn"}>{capital(says(e))}</span> : <><b>{e.from}</b> <span class={e.kind === "error" ? "bad" : e.kind === "warning" ? "warn" : ""}>{e.text.split("\n")[0]}</span></>}</span>{!!e.count && <span class="tag">{number(e.count)} times</span>}</button>
            {is && <About e={e} only={f => { only(f); choose("all"); show(undefined); }} />}</li></>;
      })}</ol>}</Card>
    {g.data?.more && lines < 20000 && <button type="button" onClick={() => more(Math.min(lines * 4, 20000))}>Show older lines</button>}
    <p class="small soft">The newest line is at the top, and new ones come by themselves. {boots.length < 2 && "Lines from before the last restart aren't kept. "}<Link to="/settings/logs">Keep the log, or send it elsewhere</Link></p></>;
}

/** Everything about one entry. */
function About({ e, only }: { e: T.LogviewEntry; only: (from: string) => void }) {
  const [done, did] = useState(false), ls = e.lines?.length ? e.lines : [e], journal = !e.sign?.page && (!!e.unit || !!e.pid || e.from === "kernel");
  return <div class="whole"><dl class="facts"><dt>When</dt><dd>{day(new Date(e.time))}, {exact(e.time)}{e.first && e.count ? <>, for the first time {date(e.first)}, {exact(e.first)}</> : null}</dd><dt>Program</dt><dd class="mono">{e.from}{e.pid ? ` (${e.pid})` : ""}</dd>{e.unit && <><dt>Service</dt><dd class="mono">{e.unit}</dd></>}<dt>Kind</dt><dd>{one[e.kind]}</dd>{e.sign?.why && <><dt>Why it was refused</dt><dd>{sentence(e.sign.why)}</dd></>}</dl>
    {!e.sign?.page && <pre class="mono small">{ls.map(l => <div key={l.time + l.text}>{ls.length > 1 && <time class="soft">{exact(l.time)} </time>}{l.from !== e.from && <b>{l.from} </b>}{l.text}</div>)}</pre>}
    <div class="row"><button type="button" onClick={ev => { copy(plain(e), ev.currentTarget.parentElement!).then(did); }}>{done ? "Copied" : "Copy"}</button>{journal && <button type="button" onClick={() => only(e.from)}>Only this program</button>}</div></div>;
}
