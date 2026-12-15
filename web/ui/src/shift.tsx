// Moving files between disks of the array, for example to empty one.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, capital, number, sentence, useGet, when } from "./api";
import type * as T from "./types";
import { Card, Check, Choice, Field, Meter, Note, Text, useDo, Wrong } from "./ui";

const nice = (n: string) => capital(n.replace(/(\d+)$/, " $1"));

export function Shift({ me, array }: Page) {
  const g = useGet<T.Shifting>("/shift", 2), shares = useGet<T.Shares>("/shares"), d = useDo(), change = me.can.includes("storage:change");
  const [kind, set] = useState("empty"), [one, pick] = useState(""), [others, also] = useState<string[]>([]), [some, choose] = useState<string[]>([]), [folder, name] = useState("");
  const disks = (array?.slots ?? []).filter(s => !s.parity && s.mounted).map(s => ({ ...s, key: s.name.replace(" ", "") }));
  if (!g.data) return <Wrong error={g.error} />;
  const now = g.data.now, plan = g.data.plan, last = g.data.last, start = () => d.go(async () => {
    const paths = folder.trim() ? [folder.trim().replace(/^\/mnt\/user\//, "").replace(/\/$/, "")] : some;
    g.set(await call<T.Shifting>("POST", "/shift/plan", kind === "empty" ? { from: [one], into: others, paths } : { from: disks.map(x => x.key).filter(k => k !== one), into: [one], paths }));
  });
  const flip = (l: string[], k: string, on: boolean) => on ? [...l, k] : l.filter(x => x !== k);
  if (now) return <><Wrong error={d.error} /><Card title={now.what === "plan" ? "Looking at the files" : now.what === "disks" ? "Files are being moved" : "The mover is running"}><div class="stack">
    {now.what === "plan" ? <p>Nothing is moved yet. This can take some minutes with many files.</p> : now.what === "disks" ? <><Meter part={now.total ? Math.min(100, now.bytes / now.total * 100) : 0} label="Moved" /><p class="num">{bytes(now.bytes)} of {bytes(now.total)}, {number(now.files)} files</p>{now.file && <p class="mono small">{now.file}</p>}{now.state === "waiting" && <Note>It's waiting: {now.why}.</Note>}</> : <p>Its turn comes first.</p>}
    {change && !!now.what && <div><button disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/mover/stop"); g.again(); })}>Stop</button></div>}</div></Card></>;
  if (plan) return <><Wrong error={d.error} /><Card title="This would be moved"><div class="stack">
    {plan.parts.length ? <p><strong>{bytes(plan.bytes)}, {number(plan.files)} files.</strong> Nothing has been moved yet. A file is removed only when its copy is complete and safe on the other disk.</p> : <Note>There is nothing to move.</Note>}
    {plan.notes.map(n => <Note key={n} kind="warn">{sentence(n)}</Note>)}
    <div class="over"><table><thead><tr><th>Disk</th><th>Now</th><th>Afterwards</th></tr></thead><tbody>{plan.disks.filter(x => x.used !== x.then).map(x => <tr key={x.name}><td>{nice(x.name)}</td>{[x.used, x.then].map((n, i) => <td key={i}><Meter part={n / x.bytes * 100} label={`${nice(x.name)} ${i ? "afterwards" : "now"}`} /><span class="small num">{bytes(n)} of {bytes(x.bytes)}</span></td>)}</tr>)}</tbody></table></div>
    {plan.parts.length > 0 && <details><summary>What goes where</summary><div class="over"><table><thead><tr><th>Folder or file</th><th>From</th><th>To</th><th class="n">Files</th><th class="n">Size</th></tr></thead><tbody>{plan.parts.map(b => <tr key={b.from + b.path + b.to}><td class="mono">{b.path}</td><td>{nice(b.from)}</td><td>{nice(b.to)}</td><td class="n num">{number(b.files)}</td><td class="n num">{bytes(b.bytes)}</td></tr>)}</tbody></table></div>{plan.more > 0 && <p class="small soft">and {number(plan.more)} more</p>}</details>}
    {plan.stay.length > 0 && <Stayed list={plan.stay} count={plan.stay.length} />}
    <p class="small soft">Files that a program has open stay where they are. Stop containers and virtual machines that use these folders first.</p>
    <footer class="row">{change && plan.parts.length > 0 && <button class="main" disabled={d.busy} onClick={() => d.go(async () => g.set(await call<T.Shifting>("POST", "/shift/start", { plan: plan.id })))}>Move them</button>}<button disabled={d.busy} onClick={() => d.go(async () => g.set(await call<T.Shifting>("DELETE", "/shift/plan")))}>Back</button></footer></div></Card></>;
  return <><Wrong error={d.error} />{g.data.error && <Note kind="bad">{sentence(g.data.error)}</Note>}
    {last && <Card title="The last time"><p>{when(last.ended)}: {number(last.files)} files, {bytes(last.bytes)}. {last.state === "finished" ? last.stayed ? "" : "All of them were moved." : sentence(last.why || last.state)}</p>{last.stayed > 0 && <Stayed list={last.stayed_files} count={last.stayed} />}</Card>}
    <Card title="Move files between disks"><div class="stack"><p class="soft">Every file of the array is on one disk. Its share looks the same, whichever disk that is.</p>
      {disks.length < 2 ? <Note>The array has to be started and have at least two disks with files.</Note> : <fieldset disabled={!change} class="stack">
        <Choice label="What for" value={kind} set={k => { set(k); also([]); }} of={[["empty", "Empty a disk, or make room on it", "Its files go to the other disks."], ["gather", "Have a folder on a single disk", "So only this one has to be awake when it's used."]]} />
        <Choice label={kind === "empty" ? "Which disk" : "On which disk"} value={one} set={k => { pick(k); also(others.filter(o => o !== k)); }} of={disks.map((x): [string, string, string] => [x.key, capital(x.name), `${bytes((x.room_bytes ?? 0) - (x.used_bytes ?? 0))} free`])} />
        {kind === "empty" && one && <fieldset class="picks"><legend>Where to. Without a choice, all disks that the shares may use</legend>{disks.filter(x => x.key !== one).map(x => <Check key={x.key} on={others.includes(x.key)} set={on => also(flip(others, x.key, on))}>{capital(x.name)}, {bytes((x.room_bytes ?? 0) - (x.used_bytes ?? 0))} free</Check>)}</fieldset>}
        {!folder.trim() && <fieldset class="picks"><legend>{kind === "empty" ? "Which shares. Without a choice, all" : "Which shares"}</legend>{shares.data?.shares.map(s => <Check key={s.name} on={some.includes(s.name)} set={on => choose(flip(some, s.name, on))}>{s.name}</Check>)}</fieldset>}
        <Field label="Or a single folder" help="For example Films/Alien, if Films is the share."><Text value={folder} set={name} placeholder="Films/Alien" /></Field>
        {change && <div><button class="main" disabled={d.busy || !one || kind === "gather" && !some.length && !folder.trim()} onClick={start}>Show what would be moved</button></div>}</fieldset>}</div></Card></>;
}

const Stayed = ({ list, count }: { list: T.MoverStayed[]; count: number }) => <details><summary>{number(count)} {count === 1 ? "thing stays" : "things stay"} where they are</summary><ul class="small">{list.map(s => <li key={s.path}><span class="mono">{s.path}</span>: {s.why}</li>)}</ul></details>;
