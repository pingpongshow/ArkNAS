// Every change to storage goes the same way: the server says what it would do, a person
// agrees, and then it's done.
import { useEffect, useState } from "preact/hooks";
import { Going } from "./going";
import { bytes, call, capital, sentence, span } from "./api";
import type * as T from "./types";
import { DangerLine } from "./terms";
import { Dialog, Field, Meter, Note, Text, useDo, Wrong } from "./ui";

/** Asks for a plan, shows it, and carries it out. */
export function Plan({ ask, title, close, done, yes }: { ask: T.Ask; title: string; yes?: string; close: () => void; done: () => void }) {
  const d = useDo();
  const [plan, set] = useState<T.Plan>(), [op, follow] = useState<T.Operation>(), [typed, type] = useState(""), [key, setKey] = useState(""), [wantsKey, needKey] = useState(false);
  const load = (k?: string) => d.go(async () => {
    try { set(await call<T.Plan>("POST", "/array/plans", k ? { ...ask, key: k } : ask)); needKey(false); }
    catch (e) { if (!ask.key && /key is needed|passphrase/i.test((e as Error).message)) { needKey(true); if (!k) return; } throw e; }
  });
  useEffect(() => { load(); }, []);
  useEffect(() => {
    if (!op || op.state !== "running") return;
    let over = false;
    call<T.Operation>("GET", `/array/operations/${op.id}?wait=20`).then(o => { if (!over) { follow(o); done(); } }, () => { if (!over) setTimeout(() => !over && follow({ ...op }), 2000); });
    return () => { over = true; };
  }, [op]);
  useEffect(() => { if (op?.state === "done") { done(); close(); } }, [op?.state]);

  if (op) return <Dialog title={title} close={close}>
    {op.state === "failed" ? <Note kind="bad">{sentence(op.error ?? "It failed")}</Note> : <p>It's being done. You can close this window: the work goes on without it.</p>}
    <footer><button type="button" onClick={close} autofocus>Close</button></footer>
  </Dialog>;
  if (wantsKey) return <Dialog title={title} close={close} submit={() => load(key)}>
    <Wrong error={d.error} />
    <Field label="Passphrase of the encrypted storage" help="It's only kept in the server's memory."><Text type="password" value={key} set={setKey} autofocus autocomplete="off" /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !key}>Continue</button></footer>
  </Dialog>;
  if (!plan) return <Dialog title={title} close={close}><Wrong error={d.error} />{!d.error && <p class="soft">The server is working out what has to be done …</p>}<footer><button type="button" onClick={close}>Close</button></footer></Dialog>;
  const word = "ERASE", erases = plan.erases.length > 0;
  return <Dialog title={title} close={close} submit={() => d.go(async () => follow(await call<T.Operation>("POST", "/array/plans/" + encodeURIComponent(plan.token))))}>
    <Wrong error={d.error} />
    {ask.command === "array stop" && <Going />}
    <ol>{plan.steps.map(s => <li key={s}>{sentence(s)}</li>)}</ol>
    {erases && <Note kind="bad"><strong>This will be lost for good:</strong><ul>{plan.erases.map(s => <li key={s}>{sentence(s)}</li>)}</ul></Note>}
    {erases && <DangerLine />}
    {plan.risks.length > 0 && <Note kind="warn"><strong>Good to know</strong><ul>{plan.risks.map(s => <li key={s}>{sentence(s)}</li>)}</ul></Note>}
    {!!plan.estimate_seconds && <p>It will take about {span(plan.estimate_seconds)}.</p>}
    {erases && <Field label={`Type ${word} to agree`}><Text value={typed} set={type} autocomplete="off" /></Field>}
    <footer><button type="button" onClick={close}>Cancel</button><button class={erases ? "danger" : "main"} disabled={d.busy || erases && typed.trim().toUpperCase() !== word}>{yes ?? "Do it"}</button></footer>
  </Dialog>;
}

/** What storage is doing now, for the line at the bottom. */
export function Working({ array, pools }: { array?: T.Array; pools?: T.Pool[] }) {
  const all: [string, number, boolean][] = [];
  if (array?.work) all.push([array.work.what, array.work.percent, !!array.work.paused]);
  for (const j of array?.jobs ?? []) if (!j.ended) all.push([j.what, j.percent, !!j.paused]);
  for (const p of pools ?? []) if (p.work) all.push([`${p.name}: ${p.work}`, p.work_percent ?? 0, false]); else if (p.scrub_percent !== undefined) all.push([`checking every file of ${p.name}`, p.scrub_percent, false]);
  if (!all.length) return <div class="work">{array?.busy && <span class="soft">A change is being carried out …</span>}</div>;
  const [what, percent, paused] = all[0]!;
  return <div class="work"><span>{capital(what)}{paused ? " (paused)" : ""}</span><Meter part={percent} label={what} /><span class="num">{percent}%</span>{all.length > 1 && <span class="soft">and {all.length - 1} more</span>}</div>;
}

export const progress = (w: T.Work) => `${bytes(w.done_bytes)} of ${bytes(w.total_bytes)}`;
