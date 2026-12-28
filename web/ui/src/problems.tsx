// "Audit": what isn't in order, why that matters, and where it can be settled.
import type { Page } from "./main";
import { call, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Check, Link, Note, useDo, Wrong } from "./ui";
import { word } from "./words";

const groups: [string, string, string, string][] = [["bad", "urgent", word("Settle this now"), "bad"], ["warn", "alert", word("Look at this"), "warn"], ["tip", "info", word("Could be better"), ""]];
const parts: Record<string, string> = { storage: word("storage"), shares: word("shares"), containers: word("containers"), hardware: word("hardware"), backups: word("backups"), network: word("the network") };
const list = (l: string[]) => l.length < 2 ? l.join("") : `${l.slice(0, -1).join(", ")} ${word("and")} ${l[l.length - 1]}`;

export function Problems({ me }: Page) {
  const admin = me.role === "admin", g = useGet<T.Problems>(admin ? "/system/problems" : null), d = useDo(), v = g.data, change = admin && me.can.includes("system:change");
  if (!admin) return <Note>Only administrators can see this.</Note>;
  const again = () => d.go(async () => g.set(await call<T.Problems>("GET", "/system/problems")));
  return <><Wrong error={g.error ?? d.error} />
    <section class="card"><div class="row"><button type="button" class="main" disabled={!v || d.busy} onClick={again}>Check now</button>{v && <Check on={v.weekly} set={x => { if (change) d.go(async () => g.set(await call<T.Problems>("PUT", "/system/problems", { weekly: x }))); }} disabled={!change}>Automatically check weekly</Check>}</div>
      {!v && !g.error || d.busy ? <p class="soft">Looking …</p> : v && !v.list.length && <p>Nothing was found</p>}
      {v && v.not.length > 0 && <p class="warn">{sentence(word(`These didn't answer: ${list(v.not.map(p => parts[p] ?? p))}`))}</p>}</section>
    {v && groups.map(([level, icon, title, kind]) => { const l = v.list.filter(p => p.level === level); return l.length > 0 && <Card key={level} flat title={title} icon={icon}><ul class="problems">{l.map(p => <li key={p.key}><span class={"stripe " + kind} /><div><strong>{p.title}</strong>{p.why && <p>{sentence(p.why)}</p>}{p.do && <p class="soft">{sentence(p.do)}</p>}</div><div class="row">{p.guide && <Link to={"/tools/guides/" + p.guide}>Guide</Link>}{p.page && p.page !== "/tools/problems" && <Link to={p.page} class="button">Open</Link>}</div></li>)}</ul></Card>; })}</>;
}
