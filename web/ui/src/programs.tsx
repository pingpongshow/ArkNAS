// How other programs use the server: whether they may, their keys, and what they can ask for.
import { useMemo, useState } from "preact/hooks";
import { ago, call, number, sentence, useGet, when } from "./api";
import { Copy, Given, Line } from "./netparts";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, Menu, Note, Select, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";
import { word } from "./words";

const groups: [string, string][] = [["system", "The server"], ["storage", "Storage"], ["shares", "Shares"], ["users", "Users"], ["docker", "Docker"], ["vms", "Virtual machines"], ["network", "Network"], ["settings", "Settings"], ["backup", "Backup"]];
const nameOf = (g: string) => groups.find(x => x[0] === g)?.[1] ?? g;
/** Rights with which somebody could take over the whole server. */
const strong = ["docker", "vms", "system", "settings", "network", "backup"];

/** Rights in words: "looks at Storage and Docker, and changes Virtual machines". */
function Rights({ can }: { can: string[] }) {
  const part = (what: string) => can.filter(c => c.endsWith(":" + what)).map(c => nameOf(c.split(":")[0]!)), look = part("read"), change = part("change");
  return <>{look.length > 0 && <div>Looks at: {look.join(", ")}</div>}{change.length > 0 && <div>Looks at and changes: <strong>{change.join(", ")}</strong></div>}</>;
}

/** What a program's link asks for. It only fills in the form: a person decides. */
function wished(): Wish | undefined {
  const q = new URLSearchParams(location.search), name = q.get("make");
  if (!name) return;
  const can: Record<string, string> = {};
  for (const c of (q.get("can") ?? "").split(",")) { const [g, w] = c.trim().split(":"); if (groups.some(x => x[0] === g) && (w === "read" || w === "change" && g !== "users")) can[g!] = w; }
  return { name: name.slice(0, 60), says: (q.get("description") ?? "").slice(0, 300), can, linked: true };
}
interface Wish { id?: string; name: string; says: string; can: Record<string, string>; linked?: boolean; expires?: string }

export function Programs({ me }: { me: T.Me }) {
  const v = useGet<T.Programs>("/auth/programs", 15), t = useGet<T.AccessToken[]>("/auth/tokens", 30), [form, open] = useState<Wish | undefined>(wished), [gone, end] = useState<T.AccessToken>(), d = useDo(), admin = me.role === "admin", x = v.data;
  const close = () => { if (location.search) history.replaceState(history.state, "", location.pathname); open(undefined); t.again(); };
  const edit = (k: T.AccessToken) => open({ id: k.id, name: k.name, says: k.description ?? "", can: Object.fromEntries(k.can.map(c => c.split(":") as [string, string])), expires: k.expires });
  return <><Card title="API" icon="script" right={x && <Tag kind={x.on ? "good" : ""}>{x.on ? "on" : "off"}</Tag>}><div class="stack"><Wrong error={v.error ?? d.error} />
      <p>API keys for programs such as Home Assistant. Each can only do what you allow.</p>
      {x && <p class="soft">{!x.on ? "No program gets in now. The keys stay, for when you switch it on again." : <>It runs since {when(x.since)}. {x.today ? <>Programs asked {number(x.today)} times today, {x.refused ? `and ${number(x.refused)} of that was refused` : "and nothing was refused"}. The last time was {ago(x.last)}.</> : "No program has asked for anything today."}</>}</p>}
      {x && <Check on={x.on} disabled={!admin || d.busy} set={on => d.go(async () => v.set(await call<T.Programs>("PUT", "/auth/programs", { on })))} help="These pages don't need it.">Let programs in that have a key</Check>}
      <Given label="Address for programs"><Line text={location.origin + "/api/v1"} /></Given>
</div></Card>
    <Card flat title="Keys" right={<button type="button" onClick={() => open({ name: "", says: "", can: {} })}>Make a key …</button>}><Wrong error={t.error} />{t.data?.length ? <div class="over"><table><thead><tr><th>Name</th>{admin && <th>Whose</th>}<th>What it may do</th><th>Last used</th><th>Ends</th><th /></tr></thead><tbody>{t.data.map(k => <tr key={k.id}>
      <td><strong>{k.name}</strong>{k.description && <div class="small soft">{k.description}</div>}</td>{admin && <td>{k.user}</td>}<td class="small"><Rights can={k.can} /></td><td>{k.used ? <>{ago(k.used)}<div class="small soft">from {k.from || "this server"}</div></> : <span class="soft">not since the server started</span>}</td>
      <td>{Date.parse(k.expires) < Date.now() ? <Tag kind="bad">ended</Tag> : Date.parse(k.expires) - Date.now() < 14 * 864e5 ? <Tag kind="warn">{when(k.expires)}</Tag> : when(k.expires)}</td>
      <td class="act"><Menu label={`What to do with ${k.name}`} dots items={[k.user === me.user && ["Change …", () => edit(k), "note"], ["End it …", () => end(k), "cross"]]} /></td></tr>)}</tbody></table></div> : <div class="in soft">There are none.</div>}</Card>
    {x && x.tries.length > 0 && <Card flat title="Refused" icon="shield"><div class="over"><table><thead><tr><th>When</th><th>Key</th><th>From</th><th>Asked for</th><th>Why not</th></tr></thead><tbody>{x.tries.slice(0, 20).map((r, i) => <tr key={i}><td>{ago(r.time)}</td><td>{r.name || <span class="soft">unknown</span>}</td><td class="mono small">{r.from}</td><td class="mono small wraps">{r.request}</td><td class="small">{sentence(r.problem)}</td></tr>)}</tbody></table></div></Card>}
    <Asking />
    {form && <Key me={me} was={form} close={close} />}
    {gone && <Sure title={`End the key ${gone.name}?`} yes="End it" danger close={() => end(undefined)} go={async () => t.set(await call<T.AccessToken[]>("DELETE", "/auth/tokens/" + encodeURIComponent(gone.id)))}><p>The program that uses it can't reach the server any more.</p></Sure>}</>;
}

const ready: [string, string, string, Record<string, string>][] = [
  ["look", "Only look at everything", "It can't change anything.", Object.fromEntries(groups.map(([g]) => [g, "read"]))],
  ["monitor", "For a monitor", "It sees the server, its storage, containers and machines, and changes nothing.", { system: "read", storage: "read", shares: "read", docker: "read", vms: "read", network: "read" }],
  ["home", "For home automation", "It sees the same, and can start and stop containers and machines, and the server.", { system: "change", storage: "read", shares: "read", docker: "change", vms: "change" }],
  ["own", "Own choice", "", {}],
];

/** Makes a key, or changes one. */
function Key({ me, was, close }: { me: T.Me; was: Wish; close: () => void }) {
  const fits = (can: Record<string, string>) => Object.fromEntries(Object.entries(can).filter(([g, w]) => w && me.can.some(c => c === g + ":change" || c === g + ":read" && w === "read")));
  const [name, setName] = useState(was.name), [says, describe] = useState(was.says), [days, setDays] = useState(was.id ? "" : "365"), [kind, choose] = useState(was.id || was.linked ? "own" : "look"), [own, allow] = useState(fits(was.can)), [text, show] = useState(""), [step, go] = useState(1), [proof, ask] = useProof(), d = useDo(), [password, type] = useState("");
  const can = kind === "own" ? own : fits(ready.find(r => r[0] === kind)![3]), list = Object.entries(can).filter(([, w]) => w).map(([g, w]) => `${g}:${w}`), danger = list.filter(c => c.endsWith(":change") && strong.includes(c.split(":")[0]!)).map(c => nameOf(c.split(":")[0]!));
  if (text) return <Dialog title="The new key" close={() => {}}><div class="stack"><p>Copy it now. It isn't shown again.</p><p><Line text={text} /></p><p class="small soft">Programs send it as “Authorization: Bearer KEY”. A first try, on another computer:</p><p><Line text={`curl -k -H "Authorization: Bearer ${text}" ${location.origin}/api/v1/auth`} /></p></div><footer><button type="button" class="main" onClick={close}>Done</button></footer></Dialog>;
  const body = { name, description: says || undefined, can: list, days: +days || 0, keep_end: !days || undefined };
  const save = () => d.go(async () => {
    if (was.id) { await ask(own => call("PUT", "/auth/tokens/" + encodeURIComponent(was.id!), { ...body, password: own })); close(); }
    else show((await call<T.NewToken>("POST", "/auth/tokens", { ...body, password })).text);
  });
  return <><Dialog wide title={was.id ? `Change the key ${was.name}` : "Make a key for a program"} close={close} submit={() => step === 1 ? go(2) : save()}>
    {step === 1 ? <div class="stack">{was.linked && <Note kind="warn">Filled in by a link. Check what it asks for. If you didn't expect this, close it.</Note>}
      <Field label="What is it for"><Text value={name} set={setName} autofocus required maxLength={60} placeholder="Home Assistant" /></Field><Field label="Description" help="Only for yourself, such as where it runs."><Text value={says} set={describe} maxLength={300} /></Field>
      <Field label="It ends"><Select value={days} set={setDays} of={[...(was.id ? [["", `as before, ${when(was.expires)}`]] as [string, string][] : []), ["7", "in 7 days"], ["30", "in 30 days"], ["90", "in 90 days"], ["365", "in a year"]]} /></Field>
      <Choice label="What it may do" value={kind} set={choose} of={ready.map(([k, t, h]) => [k, t, h])} />
      {kind === "own" && <table class="keyrights"><thead><tr><th>Part</th><th>It may</th></tr></thead><tbody>{groups.filter(([g]) => me.can.some(c => c.startsWith(g + ":"))).map(([g, t]) => <tr key={g}><td>{t} {own[g] === "change" && strong.includes(g) && <Tag kind="warn">powerful</Tag>}</td><td><Select aria-label={t} value={own[g] ?? ""} set={w => allow({ ...own, [g]: w })} of={[["", word("nothing")], ["read", word("look")], ...(g !== "users" && me.can.includes(g + ":change") ? [["change", "look and change"]] as [string, string][] : [])]} /></td></tr>)}</tbody></table>}
      <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={!name.trim() || !list.length}>Go on</button></footer></div> :
    <div class="stack"><Wrong error={d.error} /><p>The key <strong>{name}</strong> {days ? `works for ${days === "365" ? "a year" : days + " days"}` : `works until ${when(was.expires)}`}. A program that has it:</p><div class="note"><Rights can={list} /></div>
      {danger.length > 0 ? <Note kind="warn">With the right to change {danger.join(", ")}, somebody who finds this key could take over the whole server. Give it only to a program that you trust.</Note> : !list.some(c => c.endsWith(":change")) ? <p class="soft">It can't change anything. It can't see passwords or the content of files either.</p> : null}
      {!was.id && <Field label="Your password" help="The one you sign in with."><Text type="password" value={password} set={type} autocomplete="current-password" autofocus required /></Field>}
      <footer><button type="button" onClick={() => go(1)}>Back</button><button class="main" disabled={d.busy || !was.id && !password}>{was.id ? "Save" : "Make it"}</button></footer></div>}</Dialog>{proof}</>;
}

// ---- what can be asked

interface Schema { $ref?: string; type?: string; format?: string; items?: Schema; properties?: Record<string, Schema>; additionalProperties?: Schema }
interface Op { summary: string; "x-right"?: string; parameters?: { name: string; in: string }[]; requestBody?: { content: Record<string, { schema: Schema }> }; responses: Record<string, { content?: Record<string, { schema?: Schema }> }> }
interface Api { paths: Record<string, Record<string, Op>>; components: { schemas: Record<string, Schema> } }

/** An example of something that fits a schema. */
function example(s: Schema | undefined, all: Record<string, Schema>, deep = 0): unknown {
  if (!s) return null;
  if (s.$ref) { const t = all[s.$ref.split("/").pop()!]; return deep > 3 ? {} : example(t, all, deep + 1); }
  if (s.type === "array") return deep > 3 ? [] : [example(s.items, all, deep)];
  if (s.type === "object") return Object.fromEntries(Object.entries(s.properties ?? {}).map(([k, v]) => [k, example(v, all, deep)]));
  return s.type === "boolean" ? true : s.type === "integer" || s.type === "number" ? 1 : s.format === "date-time" ? "2026-12-13T18:00:00Z" : "text";
}

function Asking() {
  const g = useGet<Api>("/openapi.json"), [q, seek] = useState(""), [at, open] = useState("");
  const all = useMemo(() => Object.entries(g.data?.paths ?? {}).flatMap(([path, ops]) => Object.entries(ops).filter(([, o]) => o["x-right"] && o["x-right"] !== "person").map(([method, o]) => ({ path, method: method.toUpperCase(), o, right: o["x-right"]! }))), [g.data]);
  const w = q.toLowerCase().split(/\s+/).filter(Boolean), found = all.filter(x => w.every(v => `${x.method} ${x.path} ${x.o.summary}`.toLowerCase().includes(v)));
  return <Card flat title="What can be asked" icon="book" right={<a href="/api/v1/openapi.json" target="_blank">As a file for programs (OpenAPI)</a>}><div class="in"><Wrong error={g.error} />
      <p>“Look” only reads. “Change” does something. Each request says which right the key needs.</p><Field label="Look for"><Text type="search" value={q} set={seek} placeholder="containers, shares, restart …" /></Field></div>
    {groups.map(([k, name]) => { const l = found.filter(x => x.right.startsWith(k + ":")); return l.length > 0 && <details class="netways" key={k + !!w.length} open={w.length > 0 && found.length < 40}><summary>{name} <span class="soft">({l.length})</span></summary><ul class="asks">{l.map(x => { const id = x.method + x.path, on = at === id; return <li key={id}>
      <button type="button" class="ask" aria-expanded={on} onClick={() => open(on ? "" : id)}><Tag kind={x.right.endsWith(":change") ? "warn" : "good"}>{x.right.endsWith(":change") ? "change" : "look"}</Tag><code>{x.method} {x.path}</code><span>{x.o.summary}</span></button>{on && g.data && <One {...x} types={g.data.components.schemas} />}</li>; })}</ul></details>; })}
    {g.data && !found.length && <p class="in soft">Nothing fits. Use other words.</p>}</Card>;
}

function One({ path, method, o, right, types }: { path: string; method: string; o: Op; right: string; types: Record<string, Schema> }) {
  const sends = o.requestBody?.content["application/json"]?.schema, back = o.responses["200"] ?? o.responses["202"], gets = back?.content?.["application/json"]?.schema;
  const at = path.replace(/\{(\w+)\}/g, (_, n: string) => n.toUpperCase()), send = sends && JSON.stringify(example(sends, types)), [g, w] = right.split(":");
  const line = `curl -k ${method === "GET" ? "" : `-X ${method} `}-H "Authorization: Bearer KEY" ${send ? `-H "Content-Type: application/json" -d '${send}' ` : ""}${location.origin}/api/v1${at}`;
  return <div class="one stack"><p class="small">Needs: {w === "change" ? `look and change ${nameOf(g!)}` : `look at ${nameOf(g!)}`}.{/\{/.test(path) && " What is written in capitals stands for a name or number of yours."}{o.parameters?.some(p => p.in === "query") && ` It also knows ${o.parameters.filter(p => p.in === "query").map(p => "?" + p.name + "=").join(", ")}.`}</p>
    <div class="snip"><pre>{line}</pre><Copy text={line} label="Copy the example" /></div>{gets && <><p class="small soft">The answer looks like this:</p><pre class="log small">{JSON.stringify(example(gets, types), null, 2)}</pre></>}</div>;
}
