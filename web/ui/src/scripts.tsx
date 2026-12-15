// The owner's own scripts: by hand, by a plan, or when the server or its storage starts or stops.
import type { Page } from "./main";
import { useEffect, useRef, useState } from "preact/hooks";
import { ago, call, sentence, span, useGet, when, lasting } from "./api";
import { Often, read } from "./fields";
import { Icon } from "./icons";
import { Code, kindOf } from "./plugcode";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, go, Link, Menu, Note, SaveBar, Select, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";

const events: Record<string, string> = { hand: "only by hand", storage: "each time when storage is opened", first: "once, when storage is opened after the start", close: "when storage is being closed", boot: "when the server starts" };
const times: [string, string][] = [["0 * * * *", "every hour …"], ["40 4 * * *", "every day …"], ["40 4 * * 1", "every week …"], ["40 4 1 * *", "every month …"], ["own", "own plan …"]];
const every = 0; // stands for all runs
const kindNames: Record<string, string> = { shell: "Shell", python: "Python", other: "other" };

export function Scripts(p: Page) {
  const id = p.path[1];
  return id ? <Edit key={id} id={id === "new" ? "" : id} /> : <List />;
}

const Ended = ({ x }: { x: T.ScriptRun }) => x.cut ? <Tag kind="warn">was ended</Tag> : x.code ? <Tag kind="bad">failed with {x.code}</Tag> : <Tag kind="good">done</Tag>;
const ended = (x: T.ScriptRun) => !!x.ended && +new Date(x.ended) > 0;
const long = (x: T.ScriptRun) => { const s = Math.max(0, (+new Date(x.ended!) - +new Date(x.began)) / 1000); return s < 60 ? `${Math.round(s)} s` : span(s); };

function List() {
  const v = useGet<T.Scripts>("/scripts", 4), d = useDo(), [watch, see] = useState<string>(), [runs, show] = useState<string>(), [gone, drop] = useState<T.ScriptSeen>(), [plan, time] = useState<{ x: T.ScriptSeen; when: string }>();
  if (!v.data) return <Wrong error={v.error} />;
  const of = (id?: string) => v.data!.scripts.find(x => x.id === id), start = (x: T.ScriptSeen, look: boolean) => d.go(async () => { await call("POST", `/scripts/${x.id}/start`); v.again(); if (look) see(x.id); });
  const set = async (x: T.ScriptSeen, to: T.ScriptPlan) => { await call("PUT", `/scripts/${x.id}/plan`, to); v.again(); };
  const choose = (x: T.ScriptSeen, w: string) => { if (w === "close" || !(w in events)) time({ x, when: w === "own" ? (x.when in events ? "40 4 * * *" : x.when) : w }); else d.go(() => set(x, { when: w, off: false })); };
  return <>
    <p class="soft">Scripts run as root. Only use ones you understand.</p>
    <Wrong error={d.error} />{v.data.problems.map(p => <Note kind="warn" key={p}>A script can't be used. {sentence(p)}</Note>)}
    <Card flat title="Scripts" right={<Link class="button main" to="/tools/scripts/new">Add a script</Link>}>
      {!v.data.scripts.length ? <p class="in soft">There are none yet.</p> : <div class="over"><table class="plugscripts plugstack"><thead><tr><th>Name</th><th>Runs</th><th>Last time</th><th /></tr></thead><tbody>{v.data.scripts.map(x => { const timed = !(x.when in events); return <tr key={x.id}>
        <td><Link to={"/tools/scripts/" + x.id}><strong>{x.name}</strong></Link> <span class="small soft">{kindNames[x.kind]}</span>{x.comment && <div class="small soft">{x.comment}</div>}</td>
        <td><Select aria-label={`When ${x.name} runs`} value={timed ? "now" : x.when} set={w => choose(x, w)} of={[...(timed ? [["now", planText(x.when)] as [string, string]] : []), ...Object.entries(events), ...times]} />
          <div class="small soft">{x.off && x.when !== "hand" ? <Tag kind="warn">plan is off</Tag> : x.next ? <>next {when(x.next)}</> : x.when === "close" && `for up to ${x.limit ?? 60} seconds`}{timed && <> <button type="button" class="link" onClick={() => time({ x, when: x.when })}>Change the time</button></>}</div>
          {x.why && <div class="small"><Tag kind="warn">didn't run</Tag> {sentence(x.why)}</div>}</td>
        <td>{x.running ? <button class="link" onClick={() => see(x.id)}><Tag kind="good">running for {lasting(x.last?.began)}</Tag></button> : !x.last ? <span class="soft">never</span> : <button type="button" class="link" onClick={() => show(x.id)} title="The last runs">{ago(x.last.ended)} <Ended x={x.last} /></button>}</td>
        <td class="act"><div class="row">{x.running ? <><button onClick={() => see(x.id)}>Watch</button><button disabled={d.busy} onClick={() => d.go(async () => { await call("POST", `/scripts/${x.id}/stop`); v.again(); })}>End it</button></> : <><button disabled={d.busy} onClick={() => start(x, true)}>Run</button><button disabled={d.busy} onClick={() => start(x, false)}>Run in background</button></>}
          {x.last && ended(x.last) && <span class="plugicons"><button type="button" class="quiet" aria-label={`Show the log of ${x.name}`} title="Show the log" onClick={() => see(x.id)}><Icon name="note" size={17} /></button><a class="button quiet" aria-label={`Download the log of ${x.name}`} title="Download the log" href={`/api/v1/scripts/${x.id}/runs/${x.last.number}/log?download`}><Icon name="download" size={17} /></a><button type="button" class="quiet" aria-label={`Delete the logs of ${x.name}`} title="Delete the logs" disabled={d.busy} onClick={() => d.go(async () => { await call("DELETE", `/scripts/${x.id}/runs/${every}`); v.again(); })}><Icon name="trash" size={17} /></button></span>}
          <Menu label="More" dots items={[["Change …", () => go("/tools/scripts/" + x.id), "note"], ["Last runs …", () => show(x.id), "history"], x.when !== "hand" && [x.off ? "Use its plan" : "Switch its plan off", () => d.go(() => set(x, { when: x.when, limit: x.limit, off: !x.off })), "clock"], "-", !x.running && ["Remove …", () => drop(x), "trash"]]} /></div></td></tr>; })}</tbody></table></div>}
    </Card>
    {of(watch) && <Watch x={of(watch)!} again={v.again} close={() => see(undefined)} />}
    {of(runs) && <Runs x={of(runs)!} again={v.again} close={() => show(undefined)} />}
    {plan && <When x={plan.x} from={plan.when} close={() => time(undefined)} save={to => set(plan.x, to)} />}
    {gone && <Sure title={`Remove ${gone.name}?`} yes="Remove" danger close={() => drop(undefined)} go={async () => { await call("DELETE", "/scripts/" + gone.id); v.again(); }}><p>Its text and its earlier texts are deleted too.</p></Sure>}
  </>;
}
/** The present plan in the list of choices, which can't have anything but text. */
const planText = (w: string) => ({ hour: "every hour or every few hours", day: "every day", week: "on certain weekdays", month: "on a day of the month", own: `plan ${w}` })[read(w).kind];

function When({ x, from, close, save }: { x: T.ScriptSeen; from: string; close: () => void; save: (p: T.ScriptPlan) => Promise<void> }) {
  const [w, set] = useState(from), [limit, wait] = useState(x.limit ?? 60), d = useDo(), end = from === "close";
  return <Dialog title={`When ${x.name} runs`} close={close} submit={() => d.go(async () => { await save({ when: w, off: false, ...(end ? { limit } : {}) }); close(); })}><div class="stack"><Wrong error={d.error} />{end ? <Closing limit={limit} set={wait} /> : <Often value={w} set={set} />}</div>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Save</button></footer></Dialog>;
}
const Closing = ({ limit, set }: { limit: number; set: (n: number) => void }) => <Field label="How long storage waits for it, in seconds" help="Runs before storage stops; ended after this time. Up to 300."><input type="number" class="short" min={1} max={300} required value={limit} onInput={e => set(+e.currentTarget.value)} /></Field>;

/** What a script says while it runs. It goes on when the window is closed. */
function Watch({ x, close, again }: { x: T.ScriptSeen; close: () => void; again: () => void }) {
  const t = useGet<string>(`/scripts/${x.id}/runs/0/log`, x.running ? 1 : 0), d = useDo(), box = useRef<HTMLPreElement>(null), low = useRef(true);
  useEffect(() => { t.again(); const n = setInterval(again, 1500); return () => clearInterval(n); }, [x.running]);
  useEffect(() => { const b = box.current; if (b && low.current) b.scrollTop = b.scrollHeight; }, [t.data]);
  return <Dialog wide title={x.name} close={close}><div class="stack"><div class="row">{x.running ? <Tag kind="good">running for {lasting(x.last?.began)}</Tag> : x.last && <><Ended x={x.last} /><span class="soft">{ended(x.last) && `It took ${long(x.last)}.`}</span></>}</div><Wrong error={d.error ?? t.error} />
    <pre class="log" ref={box} tabIndex={0} onScroll={e => { const b = e.currentTarget; low.current = b.scrollHeight - b.scrollTop - b.clientHeight < 30; }}>{t.data || (x.running ? "It hasn't said anything yet." : "It didn't say anything.")}</pre></div>
    <footer>{x.running && <><span class="soft small">It goes on when you close this window.</span><button type="button" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", `/scripts/${x.id}/stop`); again(); })}>End it</button></>}<button type="button" class="main" onClick={close}>Close</button></footer></Dialog>;
}

const by = (w: string) => w === "plan" ? "by its plan" : w;
function Runs({ x, close, again }: { x: T.ScriptSeen; close: () => void; again: () => void }) {
  const [n, show] = useState<number>(), d = useDo(), rs = x.runs ?? [], t = useGet<string>(n ? `/scripts/${x.id}/runs/${n}/log` : null);
  const forget = (of: number) => d.go(async () => { await call("DELETE", `/scripts/${x.id}/runs/${of}`); if (!of || of === n) show(undefined); again(); });
  return <Dialog wide title={`The last runs of ${x.name}`} close={close}><div class="stack"><Wrong error={d.error ?? t.error} />
    {!rs.length ? <p class="soft">It hasn't run yet, or its runs were deleted.</p> : <div class="over"><table class="plugstack"><thead><tr><th>Began</th><th>How it ended</th><th>Took</th><th>Started</th><th /></tr></thead><tbody>{rs.map(r => <tr key={r.number}><td>{when(r.began)}</td><td>{ended(r) ? <Ended x={r} /> : <Tag kind="good">running</Tag>}</td><td>{ended(r) && long(r)}</td><td>{by(r.by)}</td>
      <td class="act"><div class="row"><button type="button" aria-pressed={n === r.number} onClick={() => show(n === r.number ? undefined : r.number)}>{n === r.number ? "Hide the log" : "Show the log"}</button><Menu label="More" dots items={[["Download the log", () => { location.href = `/api/v1/scripts/${x.id}/runs/${r.number}/log?download`; }, "down"], ended(r) && ["Delete", () => forget(r.number), "trash"]]} /></div></td></tr>)}</tbody></table></div>}
    {n !== undefined && <pre class="log" tabIndex={0}>{t.data || "It didn't say anything, or the server was restarted since then."}</pre>}</div>
    <footer>{rs.some(ended) && <button type="button" disabled={d.busy} onClick={() => forget(0)}>Delete all</button>}<button type="button" class="main" onClick={close}>Close</button></footer></Dialog>;
}

const fresh = { shell: "#!/bin/bash\n\n", python: "#!/usr/bin/env python3\n\n" };
const fieldNames: [keyof T.ScriptScript, string][] = [["name", "Name"], ["comment", "Comment"], ["text", "Text"], ["when", "Plan"], ["limit", "Plan"], ["off", "Plan"], ["storage", "Only while storage is open"], ["tell", "Notice"], ["libraries", "Libraries"], ["set", "Libraries"]];
const plain = ({ name, comment, when, limit, off, storage, tell, libraries, set, text }: T.ScriptSeen): T.ScriptScript => ({ name, comment, when, limit, off, storage, tell, libraries, set, text });

/** A script on a page of its own. */
function Edit({ id }: { id: string }) {
  const old = useGet<T.ScriptSeen>(id ? "/scripts/" + id : null), py = useGet<T.PythonView>("/python", 10), d = useDo(), [proof, prove] = useProof();
  const [was, begin] = useState<T.ScriptScript | undefined>(id ? undefined : { name: "", when: "hand", storage: true, tell: true, text: fresh.shell }), [x, set] = useState(was), [saved, mark] = useState(false);
  const [found, tell] = useState<T.ScriptChecked>(), [sure, ask] = useState(false), [earlier, look] = useState(false), [libs, write] = useState<string>();
  useEffect(() => { if (old.data && !was) { const p = plain(old.data); begin(p); set(p); } }, [old.data]);
  if (!x || !was) return <><Back /><Wrong error={old.error} /></>;
  const put = (y: Partial<T.ScriptScript>) => { set({ ...x, ...y }); mark(false); }, text = x.text ?? "", kind = kindOf(text), plan = x.when in events ? x.when : "plan", mine = py.data?.sets.find(s => s.script === id);
  const changes = [...new Set(fieldNames.filter(([k]) => JSON.stringify(x[k] || "") !== JSON.stringify(was[k] || "")).map(f => f[1]))], from = x.set ? "set " + x.set : x.libraries || libs !== undefined ? "own" : "";
  const check = async () => { const r = await call<T.ScriptChecked>("POST", "/scripts/check", { text }); tell(r); return r; };
  const save = () => d.go(async () => {
    const body: T.OwnScript = { was: id, script: x, own_password: "" };
    const y = await prove(own => call<T.ScriptSeen>("PUT", "/scripts", { ...body, own_password: own ?? "" }));
    const p = { ...plain(y), text: y.text ?? text }; begin(p); set(p); write(undefined); mark(true); py.again();
    if (y.id !== id) setTimeout(() => go("/tools/scripts/" + y.id)); // after the page knows that nothing is left to save
  });
  const first = () => d.go(async () => { if (changes.includes("Text") && (await check()).faults.length) ask(true); else setTimeout(save); });
  return <><Back /><Wrong error={old.error} />
    <Card title="Script" icon="script" right={id && <Tag>{kindNames[kind]}</Tag>}><div class="stack"><div class="two"><Field label="Name"><Text value={x.name} set={name => put({ name })} autofocus={!id} required /></Field><Field label="Comment"><Text value={x.comment ?? ""} set={comment => put({ comment })} /></Field></div>
      {!id && <Choice label="Written in" value={kind} set={k => { const line = fresh[k as "shell"]; if (k !== kind) put({ text: Object.values(fresh).includes(text) || !text.trim() ? line : text.startsWith("#!") ? line.split("\n")[0] + text.slice((text + "\n").indexOf("\n")) : line + text }); }} of={[["shell", "Shell", "For commands one after another, as in the terminal."], ["python", "Python", "For more than that. It can use further libraries."]]} />}</div></Card>
    <Card title="Text" icon="lines" flat right={<>{id && <button type="button" onClick={() => look(true)}>Earlier texts …</button>}<button type="button" disabled={d.busy || kind === "other"} onClick={() => d.go(check)}>Check for mistakes</button></>}>
      <Code label="Text of the script" value={text} set={t => { put({ text: t }); if (found) tell(undefined); }} faults={found?.faults} />
      {found && <div class="in" role="status">{found.faults.length ? <ul class="plain">{found.faults.map(f => <li key={f.line + f.text} class="bad">{f.line > 0 && <strong>Line {f.line}: </strong>}{f.text}</li>)}</ul> : <span class="good">No mistakes were found. That doesn't say that it does what you want.</span>}</div>}
      <p class="in small soft">Its first line says what runs it. Tab moves the text, and Escape with Tab leaves the field.</p></Card>
    <div class="plugtwo"><Card title="When it runs" icon="clock"><div class="stack">
      <Choice label="It runs" value={plan} set={k => put({ when: k === "plan" ? "40 4 * * *" : k, limit: k === "close" ? x.limit ?? 60 : undefined })} of={[["hand", "Only by hand"], ["plan", "By a plan"], ["storage", "Each time when storage is opened"], ["first", "Once, when storage is opened after the start"], ["close", "When storage is being closed"], ["boot", "When the server starts", "Storage may not be there yet. That is the place for commands at the start."]]} />
      {plan === "plan" && <Often value={x.when} set={w => put({ when: w })} />}{plan === "close" && <Closing limit={x.limit ?? 60} set={limit => put({ limit })} />}
      {plan !== "hand" && <Check on={!x.off} set={b => put({ off: !b })} help="Otherwise it only runs by hand.">Use this plan</Check>}
      {plan !== "close" && <Check on={x.storage} set={storage => put({ storage })} help="Only runs while storage is started.">Only while storage is open</Check>}
      <Check on={x.tell} set={t => put({ tell: t })} help="A notice says so, and is sent as you have chosen for notices.">Tell me when it fails</Check></div></Card>
    {kind === "python" && <Card title="Libraries" icon="cubes"><div class="stack"><p class="soft">What Python doesn't have itself is kept in a folder on your storage, and never in the system.</p>
      <Field label="It uses"><Select value={from} set={k => { write(k === "own" ? "" : undefined); put(k === "own" ? { set: undefined, libraries: [] } : { libraries: undefined, set: k.slice(4) || undefined }); }} of={[["", "only what Python has"], ["own", "a list of its own"], ...(py.data?.sets ?? []).filter(s => !s.script).map((s): [string, string] => ["set " + s.name, `the shared set ${s.name}`])]} /></Field>
      {from === "own" && <Field label="Its list" help="One in each line, such as requests or requests>=2.32. They come from pypi.org."><textarea class="mono" rows={5} spellcheck={false} value={libs ?? x.libraries?.join("\n") ?? ""} onInput={e => { write(e.currentTarget.value); put({ libraries: e.currentTarget.value.split("\n").map(s => s.trim()).filter(Boolean) }); }} /></Field>}
      {mine && from === "own" && <p class="small">{mine.state === "ready" ? <Tag kind="good">installed</Tag> : mine.state === "failed" ? <><Tag kind="bad">not installed</Tag> {sentence(mine.why ?? "")}</> : <Tag kind="warn">{mine.state === "working" ? "being installed" : "waits for storage"}</Tag>}</p>}
      <p class="small"><Link to="/settings/python">All sets of libraries</Link></p></div></Card>}</div>
    <SaveBar changes={changes} busy={d.busy || !x.name.trim()} error={d.error} save={first} undo={() => { set(was); write(undefined); tell(undefined); }} saved={saved} />{proof}
    {sure && <Dialog title="There are mistakes in the text" close={() => ask(false)} submit={() => { ask(false); save(); }}><div class="stack"><ul class="plain">{found?.faults.map(f => <li key={f.line + f.text}>{f.line > 0 && <strong>Line {f.line}: </strong>}{f.text}</li>)}</ul><p>It probably doesn't run like this.</p></div><footer><button type="button" class="main" autofocus onClick={() => ask(false)}>Look at them</button><button>Save it anyway</button></footer></Dialog>}
    {earlier && <Earlier id={id} close={() => look(false)} take={t => { put({ text: t }); tell(undefined); look(false); }} />}</>;
}
const Back = () => <p><Link to="/tools/scripts">All scripts</Link></p>;

function Earlier({ id, close, take }: { id: string; close: () => void; take: (t: string) => void }) {
  const g = useGet<T.ScriptCopy[]>(`/scripts/${id}/copies`), [n, show] = useState(0), l = g.data, x = l?.[n];
  return <Dialog wide title="Earlier texts" close={close} submit={() => x && take(x.text)}><div class="stack"><Wrong error={g.error} />
    {l && !l.length && <p class="soft">There are none. The last texts are kept here each time when you save another one.</p>}
    {!!l?.length && <><Field label="Used until"><Select value={String(n)} set={v => show(+v)} of={l.map((c, i): [string, string] => [String(i), when(c.at)])} /></Field>{x && <Code label="Earlier text" value={x.text} readonly />}</>}</div>
    <footer><button type="button" onClick={close}>Close</button>{x && <button class="main">Put it back</button>}</footer></Dialog>;
}
