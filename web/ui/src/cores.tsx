// CPU pinning: one table for all containers and machines, with one square for each core.
import type { Page } from "./main";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { call, useGet } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";
import { Check, Link, Note, SaveBar, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

export const nums = (s: string) => s.split(",").flatMap(p => { const [a, b] = p.split("-").map(Number); return p.trim() === "" || Number.isNaN(a) ? [] : Array.from({ length: (b ?? a!) - a! + 1 }, (_, i) => a! + i); });
export const list = (ts: number[]) => { const s = [...new Set(ts)].sort((a, b) => a - b), out: string[] = []; for (let i = 0; i < s.length; i++) { let j = i; while (s[j + 1] === s[j]! + 1) j++; out.push(i === j ? `${s[i]}` : `${s[i]}-${s[j]}`); i = j; } return out.join(","); };

/** How busy each thread is, from 0 to 100, between the last two readings. */
function useLoad() {
  const g = useGet<T.System>("/system", 3), was = useRef<T.Busy[]>(), now = useRef<number[]>([]);
  return useMemo(() => {
    const l = g.data?.cpu.load.slice(1), old = was.current;
    if (l && old && l.length === old.length) now.current = l.map((x, i) => { const all = x.total - old[i]!.total; return all > 0 ? 100 * (x.busy - old[i]!.busy) / all : now.current[i] ?? 0; });
    was.current = l; return now.current;
  }, [g.data]);
}

const kept = "kept:";
const inWords = (on: number[], all: number) => !on.length ? word("All cores") : on.length === all ? word("All, chosen one by one") : `Cores ${list(on).replace(/-/g, " to ").replace(/,/g, ", ")}`;

/** One row for each container and machine, one column for each core. */
export function CoreGrid({ me }: Page) {
  const g = useGet<T.CoreView>("/system/cores"), load = useLoad(), [mine, edit] = useState<Record<string, number[]>>({}), d = useDo(), v = g.data, [find, look] = useState(""), [saved, done] = useState(false);
  const asked = decodeURIComponent(location.hash.slice(1)), [all, show] = useState(!!asked), row = useRef<HTMLTableRowElement>(null);
  useEffect(() => { if (v && row.current) { row.current.scrollIntoView({ block: "center" }); row.current.querySelector("button")?.focus({ preventScroll: true }); } }, [!!v]);
  if (!v) return <Wrong error={g.error} />;
  const change = me.role === "admin" && me.can.includes("system:change"), threads = v.cores.flatMap(c => c.threads), key = (r: T.CoreRow) => r.kind + ":" + r.id, was = (k: string) => k === kept ? nums(v.coming) : nums(v.rows.find(r => key(r) === k)?.threads ?? ""), of = (k: string) => mine[k] ?? was(k), held = nums(v.reserved);
  const put = (y: Record<string, number[]>) => { edit({ ...mine, ...y }); done(false); }, has = (on: number[], c: T.BootoptCore) => c.threads.every(t => on.includes(t)), flipped = (k: string, c: T.BootoptCore) => { const on = of(k); return has(on, c) ? on.filter(t => !c.threads.includes(t)) : [...on, ...c.threads]; };
  const differs = (k: string) => !!mine[k] && list(mine[k]!) !== list(was(k)), changed = v.rows.filter(r => differs(key(r))), keeps = differs(kept);
  const fits = (r: T.CoreRow) => !find.trim() || r.name.toLowerCase().includes(find.trim().toLowerCase()), vms = v.rows.filter(r => r.kind === "vm" && fits(r)), boxes = v.rows.filter(r => r.kind === "container" && fits(r)), few = boxes.filter(r => all || find.trim() || r.running || r.threads || mine[key(r)]), more = boxes.length - few.length;
  const users = (c: T.BootoptCore) => v.rows.filter(r => r.kind === "vm" && c.threads.some(t => of(key(r)).includes(t))).length, two = v.cores.some(c => c.slow) && v.cores.some(c => !c.slow), cols = v.cores.length + 1;
  const column = (c: T.BootoptCore) => { const ks = few.map(key), on = ks.every(k => has(of(k), c)); put(Object.fromEntries(ks.map(k => [k, on ? of(k).filter(t => !c.threads.includes(t)) : [...new Set([...of(k), ...c.threads])]]))); };
  const restart = changed.filter(r => r.kind === "container" && r.running).map(r => r.name), later = changed.filter(r => r.kind === "vm" && r.running).map(r => r.name);
  const line = (k: string, name: string, r?: T.CoreRow) => { const on = of(k), wrong = r?.cpus && on.length > 0 && on.length !== r.cpus; return <tr key={k} ref={k === asked ? row : undefined} class={(k === asked ? "asked " : "") + (differs(k) ? "new" : "")}><th scope="row"><div class="corename"><strong>{name}</strong>{r && <span class={"dot " + (r.running ? "good" : "")} title={r.running ? "It runs" : "It doesn't run"} />}</div><div class="small soft">{k === kept ? on.length ? inWords(on, 0) : word("None") : on.length || !held.length ? inWords(on, threads.length) : word("All that aren't kept")}{!!r?.cpus && <>, {r.cpus === 1 ? "1 processor" : `${r.cpus} processors`}</>}</div>
      {wrong && <div class="small warn">{on.length < r.cpus! ? `It has more processors than these ${on.length} threads, so they wait for each other.` : `It has ${r.cpus} processors, so it can't use all of these ${on.length} threads.`}</div>}
      {change && <div class="row corepick">{k !== kept && <button type="button" class="link small" disabled={on.length === threads.length} aria-label={`All cores for ${name}`} onClick={() => put({ [k]: threads })}>All</button>}<button type="button" class="link small" disabled={!on.length} aria-label={`No choice for ${name}`} onClick={() => put({ [k]: [] })}>None</button></div>}</th>
    {v.cores.map((c, i) => { const yes = has(on, c), half = !yes && c.threads.some(t => on.includes(t)), first = k === kept && i === 0; return <td key={c.threads[0]} class={(held.includes(c.threads[0]!) && k !== kept ? "held " : "") + (two && c.slow && !v.cores[i - 1]?.slow ? "turn" : "")}><button type="button" disabled={!change || first} title={first ? "The first core always stays for the server" : undefined} aria-pressed={yes ? "true" : half ? "mixed" : "false"} aria-label={`${name}: core ${c.threads.join(" and ")}`} class={yes ? "on" : half ? "half" : ""} onClick={() => put({ [k]: flipped(k, c) })}>{yes && <Icon name="check" size={18} thick={2.4} />}</button></td>; })}</tr>; };
  const part = (title: string, rows: T.CoreRow[], none: string) => <tbody><tr class="corepart"><th colSpan={cols} scope="colgroup"><span>{title}</span></th></tr>{rows.map(r => line(key(r), r.name, r))}{!rows.length && <tr><td colSpan={cols} class="soft corenone"><span>{none}</span></td></tr>}</tbody>;
  return <><p>Which cores each container and VM may use. Without a choice, all cores not reserved for VMs.</p><Wrong error={g.error} />
    {v.coming !== v.reserved && <Note>{v.coming ? `The cores ${v.coming} are kept for machines from the next start on.` : "No cores are kept for machines from the next start on."}</Note>}
    <div class="row tools"><Text class="short" value={find} set={look} placeholder="Look for …" aria-label="Look for" />{(more > 0 || all) && <Check on={all} set={show}>{all ? "Show all containers" : `Show all containers (${more} more)`}</Check>}</div>
    <div class="card"><div class="corebox"><table class="coregrid"><thead>{two && <tr class="kinds"><th /><th colSpan={v.cores.filter(c => !c.slow).length}>Fast cores</th><th class="turn" colSpan={v.cores.filter(c => c.slow).length}>Efficient cores</th></tr>}
      <tr><th>Core</th>{v.cores.map((c, i) => { const busy = Math.max(0, ...c.threads.map(t => load[t] ?? 0)), n = users(c); return <th key={c.threads[0]} class={(n > 1 ? "twice " : "") + (two && c.slow && !v.cores[i - 1]?.slow ? "turn" : "")}><button type="button" disabled={!change || !few.length} aria-label={`Core ${c.threads.join(" and ")} for all containers shown, now ${Math.round(busy)} % busy`} title={`${Math.round(busy)} % busy now. ${n > 1 ? "More than one machine uses this core. " : ""}Click to choose it for all containers shown.`} onClick={() => column(c)}><strong>{c.threads[0]}</strong>{c.threads.slice(1).map(t => <span key={t}>{t}</span>)}<i class={busy > 85 ? "bad" : busy > 60 ? "warn" : ""} style={{ height: Math.max(4, busy) + "%" }} /></button></th>; })}</tr></thead>
      <tbody>{line(kept, word("Kept for machines"))}<tr><td colSpan={cols} class="small soft corenone"><span>The server itself and its containers don't use these, so a machine gets them alone and doesn't stutter. Give them to a machine below. This counts from the next start of the server on. The next start only tries it, so it can't lock you out.</span></td></tr></tbody>
      {part(word("Virtual machines"), vms, find ? word("No machine has such a name.") : word("There are no machines."))}{part(word("Containers"), few, boxes.length ? word("None is running or has a choice.") : find ? word("No container has such a name.") : word("There are no containers."))}</table></div></div>
    <p class="small soft">{v.cores.some(c => c.threads.length > 1) && "Two numbers are the two threads of one core. They share it, so they're chosen together. "}The bar below a number shows how busy the core is now.{held.length > 0 && " Shaded columns are kept for machines."}{v.cores.some(c => users(c) > 1) && " Orange numbers are used by more than one machine."}</p>
    {restart.length > 0 && <Note kind="warn">Saving restarts {restart.length === 1 ? "this container" : "these containers"}: <strong>{restart.join(", ")}</strong></Note>}{later.length > 0 && <Note>{later.join(", ")} {later.length === 1 ? "uses" : "use"} the new choice from the next start on.</Note>}{keeps && <Note>What is kept for machines changes with the next start of the server. <Link to="/settings/boot">Boot options</Link></Note>}
    {change && <SaveBar changes={[...(keeps ? [word("cores kept for machines")] : []), ...changed.map(r => r.name)]} busy={d.busy} error={d.error} saved={saved} yes={!restart.length ? "Save" : restart.length === 1 ? `Save and restart ${restart[0]}` : `Save and restart ${restart.length} containers`} undo={() => { edit({}); d.clear(); }} save={() => d.go(async () => { g.set(await call<T.CoreView>("PUT", "/system/cores", { rows: changed.map(r => ({ ...r, threads: list(mine[key(r)]!) })), ...(keeps ? { kept: list(mine[kept]!) } : {}) })); edit({}); done(true); })} />}</>;
}
