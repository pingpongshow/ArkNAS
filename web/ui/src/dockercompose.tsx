// Groups of containers that are described in a Compose file: a new one, and the page of each.
import { SetupNote } from "./appsetup";
import { portName } from "./dockerform";
import type { Page } from "./main";
import { useEffect, useRef, useState } from "preact/hooks";
import { ago, call, capital, sentence, useGet, when } from "./api";
import { Code, Differ, type Fault } from "./dockereditor";
import { Busy, group, keep, Lines, outside, Picture, Removing, renewals, short, Subs, useStream, visit } from "./dockerparts";
import { Folder } from "./fields";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Check, Dialog, Field, go, Link, Menu, Note, SaveBar, says, Select, State, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** NAME="" # empty: a group from a list passes it even when it's empty. */
const emptyMark = /^(""|'')\s+#\s*empty$/;
/** The values of a file such as "PORT=80", and the same text with one of them changed. */
export const envOf = (env = "") => new Map(env.split("\n").map(l => /^\s*(?:export\s+)?([A-Za-z_]\w*)\s*=(.*)$/.exec(l)).filter(m => !!m).map(m => [m![1]!, m![2]!.trim().replace(emptyMark, "").replace(/^(["'])(.*)\1$/, "$2")]));
const needs = (v: string) => /[\s#"'$]/.test(v) ? v.includes("'") ? `"${v.replace(/(["\\$])/g, "\\$1")}"` : `'${v}'` : v;
export function putEnv(env = "", name: string, value: string) {
  let done = false;
  const ls = env.split("\n").map(l => { if (done || !new RegExp(`^\\s*(export\\s+)?${name}\\s*=`).test(l)) return l; done = true; return value === "" && emptyMark.test(l.replace(/^[^=]*=\s*/, "").trim()) ? l : `${name}=${needs(value)}`; });
  return done ? ls.join("\n") : `${env.replace(/\n*$/, "")}${env.trim() ? "\n" : ""}${name}=${needs(value)}\n`;
}

/** The lines of one service, so that only these are changed. */
function within(text: string, service: string): [number, number] {
  const ls = text.split("\n"), top = ls.findIndex(l => /^services:/.test(l));
  let from = -1, depth = 0;
  for (let i = top + 1; i < ls.length; i++) {
    const l = ls[i]!, t = l.trim(), d = l.length - l.trimStart().length;
    if (!t || t[0] === "#") continue;
    if (from >= 0 && d <= depth) return [from, i];
    if (from < 0 && new RegExp(`^["']?${service.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}["']?\\s*:`).test(t)) { from = i; depth = d; }
  }
  return from < 0 ? [0, 0] : [from, ls.length];
}
/** Changes something in the lines of one service, the first time that it's there. */
function change(text: string, service: string, what: RegExp, to: string) {
  const [a, b] = within(text, service), ls = text.split("\n");
  for (let i = a; i < b; i++) if (what.test(ls[i]!)) { ls[i] = ls[i]!.replace(what, to); return ls.join("\n"); }
}
type Files = Pick<T.DockerStack, "compose" | "override" | "env">;
/** Another port of the server, in the file or among its values. */
export function movePort(x: Files, service: string, was: number, now: number): Partial<Files> | undefined {
  const at = new RegExp(`((?:^|[\\s"':-]))${was}(?=:\\d|:\\$)`), long = new RegExp(`(published:\\s*["']?)${was}\\b`);
  for (const k of ["override", "compose"] as const) for (const r of [at, long]) { const y = x[k] && change(x[k]!, service, r, `$1${now}`); if (y) return { [k]: y }; }
  for (const [n, v] of envOf(x.env)) if (v === String(was) && [x.compose, x.override ?? ""].some(f => new RegExp(`\\$\\{?${n}\\b`).test(f))) return { env: putEnv(x.env, n, String(now)) };
}
/** A folder on a share instead of one beside the file. */
export function moveFolder(x: Files, service: string, was: string, now: string): Partial<Files> | undefined {
  const w = was.replace(/\/$/, "").replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), at = new RegExp(`((?:^|[\\s"'=]))${w}/?(?=:|["']?\\s*$)`);
  for (const k of ["override", "compose"] as const) { const y = x[k] && change(x[k]!, service, at, `$1${now}`); if (y) return { [k]: y }; }
}

const blank = "services:\n";
const isBlank = (s: string) => !s.trim() || s.trim() === "services:";

export function Compose(p: Page) {
  const [, b, c] = p.path;
  return !b || b === "new" ? <New from={c} {...p} /> : b === "copy" && c ? <New like={c} {...p} /> : b === "again" && c ? <New gone={c} {...p} /> : <One name={b} tab={c} {...p} />;
}

/** Looks at what is typed, a moment after the last key. */
function useLook(x: T.DockerStack, base: string | undefined, on: boolean) {
  const [v, set] = useState<T.DockerStackLook>(), [busy, work] = useState(false), [error, fail] = useState<Error>(), run = useRef(0), text = JSON.stringify([x.name, x.compose, x.override, x.env, x.home, base]);
  const look = async () => {
    const n = ++run.current;
    work(true);
    try { const y = await call<T.DockerStackLook>("POST", "/docker/compose/look", { name: x.name, compose: x.compose, override: x.override, env: x.env, start: x.start, home: x.home, base }); if (n === run.current) { set(y); fail(undefined); } return y; }
    catch (e) { if (n === run.current) fail(e as Error); } finally { if (n === run.current) work(false); }
  };
  useEffect(() => { if (!on || isBlank(x.compose)) { run.current++; set(undefined); work(false); return; } const t = setTimeout(look, v ? 700 : 50); return () => clearTimeout(t); }, [text, on]);
  return { v, busy, error, look };
}

/** What the file makes, beside it. */
function Makes({ x, v, busy, error, put, name }: { x: T.DockerStack; v?: T.DockerStackLook; busy: boolean; error?: Error; put: (y: Partial<T.DockerStack>) => void; name: string }) {
  const [stuck, say] = useState(""), fix = (y?: Partial<Files>) => { if (y) { put(y); say(""); } else say("This couldn't be changed by itself, because it's written in an unusual way. Please change it in the file."); };
  return <Card title="What it makes" icon="eye" right={busy ? <span class="small soft">Looking …</span> : v && (v.problems.length ? <Tag kind="bad">faulty</Tag> : <Tag kind="good">can be used</Tag>)}><div class="makes"><Wrong error={error} />
    {!v ? <p class="soft">{isBlank(x.compose) ? "As soon as there is a file, its containers, ports and folders are here." : "Looking …"}</p> : v.problems.length ? <><p>The file can't be used yet:</p><ul>{v.problems.map(q => <li key={q.text}>{q.line ? `Line ${q.line}${q.file === "override" ? " of the changes" : q.file === "env" ? " of the values" : ""}: ` : ""}{sentence(q.text)}</li>)}</ul></> : <>
      {stuck && <Note kind="warn">{stuck}</Note>}
      {v.containers.map(b => <section key={b.name}><h3><Icon name="box" size={17} />{b.name}</h3><p class="small soft mono cutoff" title={b.image}>{b.build ? `made here from ${b.build}` : b.image}</p>
        <ul>{b.ports.map(q => <li key={q.outside + q.protocol + q.inside}><Icon name="globe" size={15} /><span class={q.by ? "bad" : ""}>{q.outside ? <>Port <strong>{q.outside}</strong></> : "Any free port"} <span class="soft">→ {q.inside}{q.protocol === "udp" && " UDP"}</span>{q.by && <> is in use by {q.by}. {!!q.free && <button type="button" class="link" onClick={() => fix(movePort(x, b.name, q.outside, q.free!))}>Take {q.free}</button>}</>}</span></li>)}
          {b.folders.map(f => <li key={f.inside}><Icon name="folder" size={15} /><span class={f.instead || f.why ? "bad" : ""}><span class="mono">{f.outside}</span> <span class="soft">→ {f.inside}{f.read_only && ", only to read"}</span>{f.volume && <span class="soft">, kept by Docker itself</span>}{f.missing && <span class="soft">. It's made at the start</span>}{f.why && <>. {sentence(f.why)}</>}
            {f.instead && <>. A folder beside the file isn't possible, because the file is kept with the server's settings. <button type="button" class="link" onClick={() => fix(moveFolder(x, b.name, f.outside, f.instead!))}>Take {f.instead}</button></>}</span></li>)}
          {b.networks.some(n => n !== "default") && <li><Icon name="mesh" size={15} /><span>{b.networks.map(n => n === "host" ? "The server's own network" : n === "default" ? "its own network" : `network ${n}`).map((s, i) => i ? s : capital(s)).join(", ")}</span></li>}</ul></section>)}
      {v.networks.filter(n => n.missing).map(n => <Note key={n.name} kind="bad">The network {n.name} has to be there before this can start. <Link to="/settings/docker">Make it in Docker's settings</Link>, or start the group that makes it.</Note>)}
      {v.risks.length > 0 && <Note kind="warn"><p>These containers can do more than usual:</p><ul>{v.risks.map(n => <li key={n}>{sentence(n)}</li>)}</ul></Note>}
      {v.blank.length > 0 && <p class="small soft">Not passed, as they're empty: <span class="mono">{v.blank.join(", ")}</span></p>}
      <p class="small soft">{name ? `They are in a network of their own, ${name}_default, and reach each other by these names.` : ""}</p></>}</div></Card>;
}

/** What the file asks for. Without it, the file can't be used, or something is empty. */
function Values({ x, v, put, asks = [] }: { x: T.DockerStack; v?: T.DockerStackLook; put: (y: Partial<T.DockerStack>) => void; asks?: T.AppstoreAsk[] }) {
  const env = envOf(x.env), [seen, show] = useState<string[]>([]), all = v?.values ?? [], titles = new Map(asks.map(a => [a.name, a])), order = (n: string) => { const i = asks.findIndex(a => a.name === n); return i < 0 ? 99 : i; };
  // What was empty when it was first seen stays a field while it's typed.
  const mine = [...all].sort((a, b) => order(a.name) - order(b.name));
  if (!mine.length) return <p class="soft">The file asks for no values. If it has <span class="mono">{"${NAME}"}</span> somewhere, a field for it is here.</p>;
  return <>{mine.map(a => { const t = titles.get(a.name), now = env.get(a.name) ?? "", miss = !now && !a.usual; const set = (s: string) => put({ env: putEnv(x.env, a.name, s) });
    return t?.kind === "folder" ? <Folder key={a.name} label={t.title} help={t.help} value={now} set={set} of="docker" required /> : <Field key={a.name} label={t?.title ?? a.name} help={<>{t?.help}{t?.help && " "}{miss && <span class={a.must ? "bad" : "warn"}>{a.must ? "The file needs it." : "Nobody gave it, so it's empty."}</span>}</>}><span class="value"><Text type={a.secret && !seen.includes(a.name) ? "password" : "text"} class={a.secret ? "mono" : ""} value={now} set={set} placeholder={a.usual} required={a.must} autocomplete="off" />{a.secret && <button type="button" onClick={() => show(seen.includes(a.name) ? seen.filter(n => n !== a.name) : [...seen, a.name])}>{seen.includes(a.name) ? "Hide" : "Show"}</button>}</span></Field>; })}</>;
}

/** The three files, one at a time. */
function Files_({ x, put, v, read }: { x: T.DockerStack; put: (y: Partial<T.DockerStack>) => void; v?: T.DockerStackLook; read?: boolean }) {
  const [now, set] = useState<"compose" | "override" | "env">("compose"), of = (f: string): Fault[] => (v?.problems ?? []).filter(q => q.file === f).map(q => ({ line: q.line || undefined, text: sentence(q.text) }));
  const tabs = [["compose", "Compose file"], ["override", "Changes to it"], ["env", "Values"]] as const;
  const help = { compose: null, override: <>A second file. What it says is added to the first, or replaces it there. So the first can stay as its makers wrote it. Compose calls this <span class="mono">compose.override.yaml</span>.</>, env: <>One <span class="mono">NAME=value</span> in each line. In the files, <span class="mono">{"${NAME}"}</span> is replaced by it. Compose calls this <span class="mono">.env</span>.</> };
  return <div class="files3"><div class="sides" role="tablist" aria-label="Files">{tabs.map(([k, n]) => <button key={k} type="button" role="tab" aria-selected={now === k} aria-checked={now === k} onClick={() => set(k)}>{n}{of(k).length > 0 ? <span class="bad"> ●</span> : k !== "compose" && x[k]?.trim() ? <span class="soft"> ●</span> : null}</button>)}</div>
    {help[now] && <p class="small soft">{help[now]}</p>}
    <Code key={now} lang={now === "env" ? "env" : "yaml"} label={tabs.find(t => t[0] === now)![1]} value={x[now] ?? ""} set={s => put({ [now]: s })} faults={of(now)} rows={now === "compose" ? 30 : 18} read={read} /></div>;
}

/** When it starts and is updated. */
const Habits = ({ x, put }: { x: T.DockerStack; put: (y: Partial<T.DockerStack>) => void }) => <><Check on={x.start} set={start => put({ start })} help="It waits until its folders are there.">Start it with the server</Check>
  <Field label="Order" help="Smaller numbers start first."><input type="number" class="short" value={x.order ?? 0} onInput={e => put({ order: +e.currentTarget.value })} /></Field>
  <Field label="Updates by themselves"><Select value={x.updates ?? ""} set={v => put({ updates: v || undefined })} of={renewals} /></Field></>;

const nameIt = (s: string) => s.toLowerCase().replace(/[^a-z0-9_-]+/g, "-").replace(/^[-_]+|[-_]+$/g, "").slice(0, 60);

export function New({ from, like, gone, given, me }: Page & { from?: string; like?: string; gone?: string; given?: T.DockerStack }) {
  const ready = useGet<T.AppstoreReady>(from ? "/docker/store/" + from : null), old = useGet<T.DockerStack>(like ? group(like) : null), was = useGet<T.DockerGone[]>(gone ? "/docker/gone" : null), about = useGet<T.DockerView>("/docker");
  const [x, set] = useState<T.DockerStack | undefined>(given), [base, root] = useState<string>(), [named, call_] = useState(!!given), [take, ask] = useState<"folder" | "address">(), [over, drag] = useState(false), [agreed, agree] = useState(false), d = useDo(), choose = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const s = ready.data?.stack ?? old.data ?? was.data?.find(g => g.stack && g.name === gone)?.stack;
    if (s && !x) { set({ ...s, name: like ? s.name + "-2" : s.name, risks: undefined }); call_(true); } else if (!from && !like && !gone && !x) set({ name: "", compose: blank, start: true });
  }, [ready.data, old.data, was.data]);
  const y = x ?? { name: "", compose: blank, start: true }, { v, busy, error, look } = useLook(y, base, !!x), put = (z: Partial<T.DockerStack>) => { set({ ...y, ...z }); agree(false); };
  useEffect(() => { if (!named && v && !y.name) { const n = v.name || (v.containers[0] ? nameIt(v.containers[0].name) : ""); if (n) set({ ...y, name: n }); } }, [v]);
  if (!x) return <><Subs now="" /><Wrong error={ready.error ?? old.error ?? was.error} />{was.data && !was.data.some(g => g.stack && g.name === gone) && <Note kind="warn">The description of {gone} isn't kept any more.</Note>}</>;
  const there = about.data?.stacks.some(s => s.name === y.name), risks = v?.risks ?? [], lacking = v?.values.some(a => a.must && !a.given);
  const got = (s: T.DockerLooking) => { set({ ...y, compose: s.compose, override: s.override, env: s.env, name: named ? y.name : s.name }); root(s.base); ask(undefined); agree(false); };
  /** Several files are told apart by their names. */
  const files = (l: FileList | File[]) => d.go(async () => {
    const out: Partial<T.DockerStack> = {};
    for (const f of [...l]) {
      if (f.size > 262144) throw new Error(`${f.name} is too long for a Compose file.`);
      const s = (await f.text()).replace(/\r\n/g, "\n"), n = f.name.toLowerCase();
      if (/\.env$|^env|\.env\./.test(n)) out.env = s; else if (/override/.test(n)) out.override = s; else if (/\.ya?ml$/.test(n)) out.compose = s; else throw new Error(`${f.name} isn't a Compose file. They end in .yaml or .yml, and the values are called .env.`);
    }
    set({ ...y, ...out });
  });
  const save = (go_: boolean) => d.go(async () => {
    const l = await look();
    if (!l || l.problems.length) return;
    if (l.risks.length && !agreed) { agree(true); throw new Error("Please read what these containers can do. Do it again if that's what you want."); }
    if (there) throw new Error(`There is a group ${y.name} already. Choose another name.`);
    await call("PUT", group(y.name), { ...y, go: go_ }); go("/docker/group/" + y.name + (go_ ? "/said" : ""));
  });
  return <><Subs now="" /><div class="head"><h1><Icon name="lines" />{ready.data ? `Install ${ready.data.title}` : like ? `A copy of ${like}` : gone ? `Install ${gone} again` : "Add a Compose file"}</h1></div>
    {!from && !like && !gone && <p class="soft">Paste or drop a Compose file, or take one from:</p>}
    {ready.data?.note && <Note>{ready.data.note}</Note>}
    {ready.data && ready.data.taken.length > 0 && <Note kind="warn"><p><strong>A port is in use.</strong> Choose another one in its values before you save.</p>{ready.data.taken.map(t => <p key={t.protocol + t.outside}>{portName(t.outside, t.protocol)} is used by {t.by}. Free is {t.free}, for example.</p>)}</Note>}
    {gone && <Note>Its old file is reused. Passwords weren't kept; databases need their old password.</Note>}
    {like && <Note kind="warn">A copy must not use the same folders and ports as {like}, as long as both run. Change them below.</Note>}
    <form class="compose" onSubmit={e => { e.preventDefault(); save(true); }}><fieldset disabled={!me.can.includes("docker:change")} class="plain">
      <div class={"editing" + (over ? " drop" : "")} onDragOver={e => { if (e.dataTransfer?.types.includes("Files")) { e.preventDefault(); drag(true); } }} onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node)) drag(false); }} onDrop={e => { drag(false); if (e.dataTransfer?.files.length) { e.preventDefault(); files(e.dataTransfer.files); } }}>
        <div><Card title="File" icon="lines" right={<div class="row tight"><input ref={choose} type="file" multiple hidden accept=".yaml,.yml,.env" onChange={e => { if (e.currentTarget.files?.length) files(e.currentTarget.files); e.currentTarget.value = ""; }} /><button type="button" onClick={() => choose.current?.click()}>Choose files</button><Menu label="From …" items={[["A folder of the server", () => ask("folder"), "folder"], ["An address", () => ask("address"), "globe"]]} /></div>}><Files_ x={y} put={put} v={v} /></Card></div>
        <div><Card title="Name and values" icon="note"><div class="stack narrow"><Field label="Name" help={there ? <span class="bad">There is a group with this name already.</span> : "Small letters, digits, - and _."}><Text value={y.name} set={name => { call_(true); put({ name }); }} pattern="[a-z0-9][a-z0-9_\-]*" required /></Field>
          <Values x={y} v={v} put={put} asks={ready.data?.asks} /></div></Card>
          <Makes x={y} v={v} busy={busy} error={error} put={put} name={y.name} />
          <Card title="Start and updates" icon="start"><div class="stack narrow"><Habits x={y} put={put} /></div></Card></div></div>
      <Wrong error={d.error} /><div class="save"><button class="main" disabled={d.busy || !y.name || there || !!v?.problems.length || lacking || isBlank(y.compose)}>{agreed && risks.length ? "Start it anyway" : from || gone ? "Install" : "Save and start"}</button><button type="button" disabled={d.busy || !y.name || there || !!v?.problems.length || isBlank(y.compose)} onClick={() => save(false)}>Only save</button><button type="button" disabled={busy || isBlank(y.compose)} onClick={look}>Check</button><button type="button" class="quiet" onClick={() => go(from ? "/apps" : gone ? "/apps/removed" : "/docker")}>Cancel</button></div></fieldset></form>
    {take && <Fetch what={take} close={() => ask(undefined)} done={got} />}</>;
}

/** Gets the files from elsewhere. An address is shown before it's used. */
function Fetch({ what, close, done }: { what: "folder" | "address"; close: () => void; done: (x: T.DockerLooking) => void }) {
  const [at, set] = useState(""), [x, show] = useState<T.DockerLooking>(), d = useDo(), get = () => d.go(async () => show(what === "folder" ? await call<T.DockerLooking>("GET", "/docker/compose/folder?path=" + encodeURIComponent(at)) : await call<T.DockerLooking>("POST", "/docker/compose/fetch", { address: at })));
  return <Dialog wide title={what === "folder" ? "From a folder of the server" : "From an address"} close={close} submit={() => x ? done(x) : get()}><div class="stack"><Wrong error={d.error} />
    {what === "folder" ? <Folder label="Folder with the file" help="The files are copied from there. Folders beside them can go on being used." value={at} set={s => { set(s); show(undefined); }} of="docker" required /> : <Field label="Address" help="Of the file itself, or of its page at GitHub or GitLab."><Text value={at} set={s => { set(s); show(undefined); }} placeholder="https://" required autofocus /></Field>}
    {x && <><p class="small soft">This is the file{x.override ? ", with a second one that changes it" : ""}{x.env ? `, and ${envOf(x.env).size} values` : ""}. Nothing has started yet.</p><Code read lang="yaml" label="The file" value={x.compose} rows={16} /></>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !at}>{x ? "Use it" : "Show it"}</button></footer></div></Dialog>;
}

const parts = [["file", "File"], ["values", "Values"], ["containers", "Containers"], ["log", "Log"], ["earlier", "Earlier versions"], ["said", "What Docker said"]] as const;

function One({ name, tab, me }: Page & { name: string; tab?: string }) {
  const old = useGet<T.DockerStack>(group(name)), all = useGet<T.DockerView>("/docker", 3), newer = tab === "newer";
  const [mine, set] = useState<Partial<T.DockerStack>>({}), [now, turn] = useState(parts.some(p => p[0] === tab) ? tab! : "file"), [differs, tell] = useState<string[]>(), [saved, mark] = useState(false), [gone, drop] = useState(false), [agreed, agree] = useState(false), d = useDo();
  const [goes, follow] = useState(tab === "said"), said = useGet<T.DockerSaid>(group(name, "/said"), goes ? 1 : 0), s = all.data?.stacks.find(k => k.name === name), busy_ = !!s?.task && s.task.state !== "failed";
  useEffect(() => { if (newer && old.data) call<T.Merged>("POST", "/docker/newer", { name, stack: true }).then(m => { if (m.stack) { set({ compose: m.stack.compose, env: m.stack.env, recipe: m.stack.recipe, from: m.stack.from }); tell(m.differs); } }, () => {}); }, [!!old.data]);
  useEffect(() => { if (busy_) follow(true); }, [busy_]);
  useEffect(() => { if (goes && said.data && !said.data.goes && !busy_ && said.data.lines.length) { const t = setTimeout(() => follow(false), 3000); return () => clearTimeout(t); } }, [goes, said.data, busy_]);
  const x: T.DockerStack = { name, compose: blank, start: true, ...old.data, ...mine }, { v, busy, error, look } = useLook(x, undefined, !!old.data);
  if (!old.data) return <><Subs now="" /><Wrong error={old.error} /></>;
  const was = old.data, can = me.can.includes("docker:change"), boxes = all.data?.apps.filter(a => a.stack === name) ?? [], up = all.data?.state === "running", runs = boxes.filter(a => a.state === "running").length;
  const put = (y: Partial<T.DockerStack>) => { set({ ...mine, ...y }); mark(false); agree(false); }, show = (k: string) => { turn(k); history.replaceState(history.state, "", "/docker/group/" + encodeURIComponent(name) + (k === "file" ? "" : "/" + k)); };
  const names: Record<string, string> = { compose: "Compose file", override: "changes to it", env: word("values"), comment: "comment", start: word("start"), order: word("order"), updates: word("updates"), recipe: "new description", web: "web pages" };
  const changes = (Object.keys(mine) as (keyof T.DockerStack)[]).filter(k => (mine[k] ?? "") !== (was[k] ?? "") && names[k]).map(k => names[k]!), text = ["compose", "override", "env"].some(k => changes.includes(names[k]!));
  const act = (what: string) => d.go(async () => { await call("POST", group(name, "/" + what)); follow(true); said.again(); show("said"); all.again(); });
  const save = (go_: boolean) => d.go(async () => {
    const l = await look();
    if (!l || l.problems.length) { show("file"); throw new Error("The file has a fault. Correct it first."); }
    if (text && l.risks.length && !agreed) { agree(true); throw new Error("Please read what these containers can do, under “File”. Save it again if that's what you want."); }
    await call("PUT", group(name), { ...x, go: go_ }); old.set({ ...x, go: undefined }); set({}); tell(undefined); mark(true); all.again();
    if (go_) { follow(true); said.again(); show("said"); }
  });
  const first = boxes.find(a => a.page && a.state === "running");
  return <><Subs now="" /><div class="head"><h1>{first?.icon ? <Picture of={first} /> : <Icon name="lines" />}{name}</h1>{s && <span><State of={s.state} text={s.state === "partly" ? `${runs} of ${boxes.length} started` : undefined} /></span>}<div class="right">{first && <button type="button" onClick={() => visit(first.page)}>Open its page</button>}{can && up && (runs ? <button type="button" disabled={d.busy || busy_} onClick={() => act("stop")}>Stop</button> : <button type="button" class="main" disabled={d.busy || busy_} onClick={() => act("start")}>Start</button>)}
      <Menu label="More" items={[can && up && runs > 0 && runs < boxes.length && ["Start the others", () => act("start"), "start"], can && up && runs > 0 && ["Restart", () => act("restart"), "restart"], can && up && ["Load new versions", () => act("update"), "arrive"], can && up && !!said.data?.made.length && ["Build again", () => act("build"), "tools"], "-",
        can && ["Make a copy …", () => go("/docker/group/copy/" + encodeURIComponent(name)), "add"], ["Download the file", () => keep("compose.yaml", was.compose), "arrive"], !!was.override?.trim() && ["Download the changes", () => keep("compose.override.yaml", was.override!), "arrive"], !!was.env?.trim() && ["Download the values", () => keep(name + ".env", was.env!), "arrive"], "-", can && !!s && ["Remove …", () => drop(true), "trash"]]} /></div></div>
    {was.comment && <p class="soft">{was.comment}</p>}{s?.why && <Note kind="warn">{sentence(s.why)}</Note>}
    {!!was.home && <p class="soft">Paths such as ./data lead to <span class="mono">{was.home}</span>.</p>}
    {!!was.from && <SetupNote name={name} stack boxes={boxes.filter(a => a.state === "running").map(a => a.name)} me={me} />}
    <div class="subtabs inner"><nav aria-label="Parts of the group">{parts.map(([k, n]) => k === "said" && !said.data?.lines.length && !goes ? null : <a key={k} href={"/docker/group/" + encodeURIComponent(name) + "/" + k} aria-current={now === k ? "page" : undefined} onClick={e => { e.preventDefault(); show(k); }}>{n}{k === "containers" && boxes.length > 0 && <span class="soft"> {boxes.length}</span>}{k === "said" && said.data?.goes && <span class="soft"> …</span>}</a>)}</nav></div>
    {differs && <Note><p>The list has a newer description. It's in the file below, and nothing is saved yet:</p><ul>{differs.map(l => <li key={l}>{l}</li>)}</ul><details><summary>What changes in the file</summary><Differ was={was.compose} now={x.compose} /></details></Note>}
    <form class="compose" onSubmit={e => { e.preventDefault(); }}><fieldset disabled={!can} class="plain">
      {now === "file" && <div class="editing"><div><Card title="File" icon="lines" right={<button type="button" disabled={busy} onClick={look}>Check</button>}><Files_ x={x} put={put} v={v} read={!can} /></Card></div><div><Makes x={x} v={v} busy={busy} error={error} put={put} name={name} /></div></div>}
      {now === "values" && <div class="pair"><Card title="Values" icon="key"><div class="stack narrow"><Values x={x} v={v} put={put} /></div></Card><Card title="Start and updates" icon="start"><div class="stack narrow"><Field label="Comment"><Text value={x.comment ?? ""} set={comment => put({ comment })} /></Field><Habits x={x} put={put} /></div></Card></div>}
      {now === "values" && boxes.some(a => a.service) && <Card title="Web pages" icon="globe"><div class="stack narrow"><p class="small soft">Where a container's page is, for its icon and menu. This wins over a label in the file. Empty: the label, or the only port if it answers as a page.</p>
        {boxes.filter(a => a.service).map(a => <Field key={a.name} label={short(a)}><Text value={x.web?.[a.service!] ?? ""} set={w => put({ web: { ...x.web, [a.service!]: w } })} placeholder={a.page ? a.page + (a.guess ? " (found)" : "") : "http://[IP]:[PORT:8080]/"} /></Field>)}</div></Card>}
    </fieldset></form>
    {now === "containers" && (boxes.length ? <div class="cards boxcards">{boxes.map(a => <div class="choice" key={a.name}><Picture of={a} /><span><strong>{short(a)}</strong><em><State of={a.state === "running" ? "started" : a.state} text={says(a.state === "running" ? "started" : a.state)} /></em><small class="mono">{a.image.replace(/@sha256:.*/, "")}</small>{a.ports.length > 0 && <small class="mono">{a.ports.map(q => `${outside(a)}:${q.outside}`).join(", ")}</small>}{a.status && <small>{a.status}</small>}{a.update && <small class="warn">A newer version is ready</small>}<Busy of={a.task} /></span></div>)}</div> : <p class="soft">It has no containers yet. They're made when you start it.</p>)}
    {now === "log" && (boxes.length ? <All name={name} /> : <p class="soft">It has no containers yet, so nothing is written.</p>)}
    {now === "earlier" && <Earlier name={name} now={was} can={can} back={y => { put({ compose: y.compose, override: y.override ?? "", env: y.env ?? "" }); show("file"); }} />}
    {now === "said" && <Card title={goes && (said.data?.goes || busy_) ? "Docker is working" : "What Docker said"} icon="script"><Lines tall text={said.data?.lines.join("\n") ?? ""} none="Waiting for Docker …" />{!said.data?.goes && !busy_ && first && <div class="save"><button type="button" class="main" onClick={() => visit(first.page)}>Open its page</button></div>}</Card>}
    {can && (changes.length > 0 || now === "file" || now === "values") && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => { set({}); tell(undefined); agree(false); d.clear(); }} save={() => save(true)} yes={agreed ? "Start it anyway" : up ? "Save and start" : "Save"} more={up && changes.length > 0 && <button type="button" disabled={d.busy} onClick={() => save(false)}>Only save</button>} />}{!(now === "file" || now === "values") && !changes.length && <Wrong error={d.error} />}
    {gone && <Removing group={s} close={() => drop(false)} done={() => go("/docker")} />}</>;
}

function All({ name }: { name: string }) {
  const s = useStream(group(name, "/log?follow=1&lines=500")), [only, set] = useState(""), [find, seek] = useState(""), ls = s.text.split("\n").filter(Boolean), who = [...new Set(ls.map(l => l.split(" | ")[0]!))].sort();
  const shown = ls.filter(l => (!only || l.startsWith(only + " | ")) && (!find || l.toLowerCase().includes(find.toLowerCase())));
  return <Card title="What all of them write" icon="lines" right={<button type="button" onClick={() => keep(name + ".log", s.text)}>Download</button>}><Wrong error={s.error} /><div class="row logbar"><Select aria-label="Container" value={only} set={set} of={[["", "All containers"], ...who.map((w): [string, string] => [w, w])]} /><Text value={find} set={seek} placeholder="Only lines with …" aria-label="Only lines with" /></div><Lines tall text={shown.join("\n")} /></Card>;
}

function Earlier({ name, now, can, back }: { name: string; now: T.DockerStack; can: boolean; back: (v: T.DockerVersion) => void }) {
  const g = useGet<T.DockerVersion[]>(group(name, "/versions")), [one, show] = useState<string>();
  const whole = (x: Files) => [x.compose.trimEnd(), x.override?.trim() && "# ---- Changes to it\n" + x.override.trimEnd(), x.env?.trim() && "# ---- Values\n" + x.env.trimEnd().replace(/^(\s*(?:export\s+)?\w*(?:PASS|SECRET|TOKEN|KEY)\w*=).+$/gim, "$1••••")].filter(Boolean).join("\n");
  return <><Wrong error={g.error} />{g.data && !g.data.length ? <p class="soft">There are none. Each time that the file is changed, the one before it is kept here. <Link to="/settings/docker">How many</Link> is said in Docker's settings.</p> : g.data?.map((v, i) => <Card key={v.id} title={`Until ${when(v.when)}`} icon="history" right={<><span class="small soft">{ago(v.when)}{v.by && `, changed by ${v.by}`}</span><button type="button" aria-expanded={one === v.id} onClick={() => show(one === v.id ? undefined : v.id)}>{one === v.id ? "Hide" : "What is different now"}</button>{can && <button type="button" onClick={() => back(v)}>Go back to it …</button>}</>}>
    {one === v.id ? <Differ was={whole(v)} now={whole(now)} /> : <p class="small soft">{envOf(v.env).size} values, {v.compose.split("\n").length} lines{i === 0 ? ". The last one before now" : ""}.</p>}</Card>)}</>;
}
