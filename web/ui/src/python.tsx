// Python for scripts: what is there, and the libraries that scripts use.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Dialog, Field, Link, Menu, Note, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";
import { word } from "./words";

const states: Record<string, [string, string]> = { waiting: ["warn", "waits for storage"], working: ["warn", "being installed"], ready: ["good", word("installed")], failed: ["bad", "not installed"] };

export function PythonSettings({ me }: Page) {
  const g = useGet<T.PythonView>("/python", 4), d = useDo(), [edit, change] = useState<T.PythonSeen | "new">(), [gone, drop] = useState<T.PythonSeen>(), v = g.data;
  if (me.role !== "admin") return <Note>Only administrators can see this.</Note>;
  if (!v) return <Wrong error={g.error} />;
  const act = (f: () => Promise<T.PythonView>) => d.go(async () => g.set(await f()));
  return <><p class="soft">Scripts can be written in Python, and it's there in the terminal too. It's a part of the system and gets its updates with it. Commands at the start of the server are <Link to="/tools/scripts/new">a script</Link> with the plan "When the server starts".</p>
    <Wrong error={d.error} />{v.why && <Note kind="warn">{sentence(v.why)}</Note>}
    <Card title="Python" icon="script"><dl class="plugfacts"><dt>Version</dt><dd>{v.version || <span class="bad">not there</span>}</dd><dt>pip</dt><dd>{v.pip ? <>{v.pip} <span class="soft">(gets the libraries for scripts)</span></> : <span class="soft">not there</span>}</dd><dt>Further libraries</dt><dd>{v.tool ? "can be installed for scripts, in folders of their own" : <span class="warn">This system lacks the tools for them.</span>}</dd><dt>Folder for them</dt><dd class="mono">{v.place}</dd></dl></Card>
    <Card flat title="Sets of libraries" icon="cubes" right={<button class="main" disabled={!v.tool} onClick={() => change("new")}>Add a shared set</button>}>
      {!v.sets.length ? <p class="in soft">None. A script gets one when you list its libraries.</p> : <div class="plugsets">{v.sets.map(s => <section key={s.id}>
        <header><h3>{s.script ? <Link to={"/tools/scripts/" + s.script}>{s.name}</Link> : s.name}</h3><span class="small soft">{s.script ? "only for this script" : "shared"}</span><Tag kind={states[s.state]?.[0]}>{states[s.state]?.[1] ?? s.state}</Tag>
          <div class="right">{s.state === "ready" && <button disabled={d.busy} onClick={() => act(() => call<T.PythonView>("POST", `/python/sets/${s.id}/look`))}>Look for updates</button>}{s.state === "ready" && s.has.some(h => h.newer) && <button class="main" disabled={d.busy} onClick={() => act(() => call<T.PythonView>("POST", `/python/sets/${s.id}/update`))}>Update</button>}{s.state === "failed" && <button disabled={d.busy} onClick={() => act(() => call<T.PythonView>("POST", `/python/sets/${s.id}/again`))}>Try again</button>}
            {!s.script && <Menu label="More" dots items={[["Change the list …", () => change(s), "note"], "-", ["Remove …", () => drop(s), "trash"]]} />}</div></header>
        {s.why && <p class={s.state === "failed" ? "bad" : "soft"}>{sentence(s.why)}</p>}
        <dl class="plugfacts small"><dt>List</dt><dd class="mono">{s.libraries.join(", ")}</dd><dt>Used by</dt><dd>{s.users.length ? s.users.join(", ") : "no script"}</dd>{s.state === "ready" && <><dt>Place</dt><dd><span class="mono">{s.place}</span>{s.pool && ` on ${s.pool}`}, {bytes(s.size)}</dd><dt>In the terminal</dt><dd class="mono">{`source ${s.place}/bin/activate`}</dd></>}</dl>
        {s.has.length > 0 && <details open={s.has.some(h => h.newer)}><summary>{s.has.length === 1 ? "1 library" : `${s.has.length} libraries, with what they need`}{s.looked && new Date(s.looked).getFullYear() > 1980 && !s.has.some(h => h.newer) && <span class="soft"> – none was newer {ago(s.looked)}</span>}</summary><ul class="pluglibs">{s.has.map(h => <li key={h.name}><span class="mono">{h.name} {h.version}</span>{h.newer && <Tag kind="warn">{h.newer} is available</Tag>}</li>)}</ul></details>}</section>)}</div>}</Card>
    {edit && <Change of={edit === "new" ? undefined : edit} close={() => change(undefined)} done={x => { g.set(x); change(undefined); }} />}
    {gone && <Sure title={`Remove the set ${gone.name}?`} yes="Remove" danger off={gone.users.length > 0} close={() => drop(undefined)} go={async () => g.set(await call<T.PythonView>("DELETE", `/python/sets/${gone.id}`))}><p>{gone.users.length ? `These scripts still use it: ${gone.users.join(", ")}.` : "Its folder is deleted too."}</p></Sure>}</>;
}

function Change({ of, close, done }: { of?: T.PythonSeen; close: () => void; done: (v: T.PythonView) => void }) {
  const [name, call_] = useState(of?.name ?? ""), [list, write] = useState(of?.libraries.join("\n") ?? ""), d = useDo(), [proof, prove] = useProof();
  return <><Dialog title={of ? `The set ${of.name}` : "Add a shared set"} close={close} submit={() => d.go(async () => done(await prove(own => call<T.PythonView>("PUT", "/python/sets", { name, libraries: list.split("\n").map(s => s.trim()).filter(Boolean), own_password: own ?? "" }))))}><div class="stack"><Wrong error={d.error} />
    {!of && <Field label="Name" help="Small letters, digits and hyphens."><Text value={name} set={call_} required autofocus pattern="[a-z0-9][a-z0-9-]*" /></Field>}
    <Field label="Libraries" help="One per line, such as requests>=2.32, from pypi.org. Scripts run them as root."><textarea class="mono" rows={7} spellcheck={false} required value={list} onInput={e => write(e.currentTarget.value)} /></Field></div>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !name || !list.trim()}>Save</button></footer></Dialog>{proof}</>;
}
