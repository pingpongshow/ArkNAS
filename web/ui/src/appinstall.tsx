// Installs a program of the list. It asks only what can't be guessed, and says live what it does.
import { SetupNote } from "./appsetup";
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import { Head, Sign } from "./appparts";
import { Place } from "./appplace";
import { envOf, New, putEnv } from "./dockercompose";
import { Edit, portName } from "./dockerform";
import { at, Copy, group, Lines, page, Risks, swap, visit } from "./dockerparts";
import { Folder } from "./fields";
import { GpuPick } from "./gpupick";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Check, Field, go, Link, Meter, Note, Text, useDo, Wrong } from "./ui";

/** A password that was made up. It can be seen, copied and changed. */
function Password({ label, help, value, set, must }: { label: string; help?: string; value: string; set: (s: string) => void; must?: boolean }) {
  const [seen, show] = useState(true), [ready] = useState(!!value);
  return <Field label={label} help={help ?? (ready ? "This one was made up for you. Keep it, for example in your password manager." : must ? undefined : "It can stay empty.")}><span class="value"><Text type={seen ? "text" : "password"} class="mono" value={value} set={set} required={must} autocomplete="off" />{value && <><button type="button" onClick={() => show(!seen)}>{seen ? "Hide" : "Show"}</button><Copy text={value} /></>}</span></Field>;
}

export function Install({ id, ...p }: Page & { id: string }) {
  const g = useGet<T.AppstoreReady>(`/docker/store/${id}`), about = useGet<T.StoreAbout>(`/docker/store/${id}/about`), view = useGet<T.AppstoreView>(`/docker/store?ids=${id}`), k = useGet<T.DockerView>("/docker");
  const used = useGet<T.PortUse[]>("/docker/ports"), [made, see] = useState<T.DockerStackLook>(), [app, put] = useState<T.DockerApp>(), [stack, pile] = useState<T.DockerStack>(), [all, wide] = useState(false), [agreed, agree] = useState(false), [runs, run] = useState<string>(), d = useDo(), r = g.data;
  // A group is looked at as it would be here, with its own name and free ports.
  const looked = stack ?? r?.stack;
  useEffect(() => { if (looked) call<T.DockerStackLook>("POST", "/docker/compose/look", { name: looked.name, compose: looked.compose, override: looked.override, env: looked.env, gpu: looked.gpu, start: true }).then(see, () => {}); }, [r, looked?.env, looked?.gpu]);
  if (!r) return <Wrong error={g.error} />;
  const a = app ?? r.app, s = stack ?? r.stack, name = a?.name ?? s?.name ?? r.title, risks = made?.risks ?? about.data?.risks ?? [], boxes = made?.containers ?? [];
  if (runs) return <Going name={runs} title={r.title} stack={!!s} me={p.me} />;
  if (all && a) return <Edit {...p} given={{ app: a, risks }} />;
  if (all && s) return <New {...p} given={s} />;
  const data = view.data?.appdata ?? "/mnt/user/appdata", own = (f: string) => f === data || f.startsWith(data + "/");
  const ch = (y: Partial<T.DockerApp>) => put({ ...a!, ...y }), env = envOf(s?.env), words = (n: string, v: string) => pile({ ...s!, env: putEnv(s!.env, n, v) });
  const folders = (a?.folders ?? []).map((f, i) => ({ f, i })).filter(({ f }) => !f.advanced && !own(f.outside) && f.outside.startsWith("/mnt/") || f.required && !f.outside), values = (a?.variables ?? []).map((v, i) => ({ v, i })).filter(({ v }) => !v.advanced), asks = s ? r.asks : [];
  const off = k.data && k.data.state !== "running", none = !folders.length && !values.length && !asks.length && !r.home && !r.gpus, change = p.me.can.includes("docker:change");
  // What it takes without asking, so that nobody has to wonder later.
  const ports = a ? (a.ports ?? []).filter(q => q.outside).map(q => q.outside + (q.protocol === "udp" ? " UDP" : "")) : boxes.flatMap(b => b.ports.map(q => String(q.outside))), places = a ? (a.folders ?? []).filter(f => own(f.outside)).map(f => f.outside) : [...new Set(boxes.flatMap(b => b.folders.map(f => f.outside)).filter(own))];
  const secrets = (made?.values ?? []).filter(x => x.secret && env.get(x.name) && !asks.some(q => q.name === x.name)).map(x => x.name);
  // Ports that somebody else has. It isn't installed before each is another one.
  const who = (n: number, proto: string, self: number) => ((u?: T.PortUse) => u && (u.app ? u.by : `the server (${u.by})`))(used.data?.find(u => u.port === n && u.protocol === proto)) ?? ((a?.ports ?? []).some((q, i) => i !== self && q.outside === n && (q.protocol || "tcp") === proto) ? "another of its ports" : undefined);
  const freeFrom = (n: number, protos: string[]) => { let f = n + 1; while (f < 65535 && protos.some(x => who(f, x, -1))) f++; return f; };
  const clashes: { port: number; protos: string[]; by: string; free: number; env?: string }[] = [];
  if (a && a.network !== "host" && !r.home) (a.ports ?? []).forEach((q, i) => { const by = q.outside ? who(q.outside, q.protocol || "tcp", i) : undefined; if (!by) return; const c = clashes.find(x => x.port === q.outside); if (c) c.protos.push(q.protocol || "tcp"); else clashes.push({ port: q.outside, protos: [q.protocol || "tcp"], by, free: 0 }); });
  if (s) for (const b of boxes) for (const q of b.ports) if (q.by && !clashes.some(x => x.port === q.outside)) clashes.push({ port: q.outside, protos: [q.protocol], by: q.by, free: q.free ?? 0, env: [...env.entries()].find(([, v]) => v === String(q.outside))?.[0] });
  for (const c of clashes) if (a) c.free = freeFrom(c.port, c.protos);
  const move = (c: typeof clashes[number]) => a ? ch({ ports: (a.ports ?? []).map(q => q.outside === c.port ? { ...q, outside: c.free } : q) }) : c.env && words(c.env, String(c.free));
  const save = () => d.go(async () => {
    await call("PUT", a ? "/docker/apps" : group(s!.name), a ? { app: { ...a, start: true } } : { ...s!, go: true });
    run(name);
  });
  return <><div class="head"><h1><Sign id={id} title={r.title} />Install {r.title}</h1><div class="right"><button type="button" onClick={() => wide(true)}><Icon name="tools" size={17} /> All settings</button></div></div>
    {off && <Note kind="warn">{k.data?.state === "off" ? "Docker is switched off." : "Docker doesn't run now."} <Link to="/settings/docker">Docker's settings</Link></Note>}
    {view.data && !view.data.share && <Place path={data} change={p.me.can.includes("shares:change")} again={view.again} />}
    {r.have && <Note kind="warn">You have {r.title} already. This makes a second one, which is called {name}.</Note>}
    {!!r.needs?.length && <Note><p>It needs:</p><ul>{r.needs.map(n => <li key={n}>{sentence(n)}</li>)}</ul></Note>}
    {r.note && <Note>{r.note}</Note>}<Risks of={risks} many={!!s} />
    <form onSubmit={e => { e.preventDefault(); save(); }}><fieldset disabled={!change} class="plain"><Card title={none ? "Ready to install" : "Only this is asked"} icon={none ? "check" : "note"}><div class="stack">
      {none && <p>Nothing has to be said. You set {r.title} up on its own page afterwards.</p>}
      {folders.map(({ f, i }) => <Folder key={i} label={f.title || f.inside} help={f.help} value={f.outside} set={v => ch({ folders: swap(a!.folders, i, { ...f, outside: v }) })} of="docker" required />)}
      {values.map(({ v, i }) => { const set = (x: string) => ch({ variables: swap(a!.variables, i, { ...v, value: x }) }); return v.secret ? <Password key={i} label={v.title || v.name} help={v.help} value={v.value} set={set} must={v.required} /> : <Field key={i} label={v.title || v.name} help={v.help ?? (v.required ? undefined : "It can stay empty.")}><Text value={v.value} set={set} required={v.required} /></Field>; })}
      {asks.map(q => q.kind === "folder" ? <Folder key={q.name} label={q.title} help={q.help} value={env.get(q.name) ?? ""} set={v => words(q.name, v)} of="docker" required /> : q.kind === "secret" ? <Password key={q.name} label={q.title} help={q.help} value={env.get(q.name) ?? ""} set={v => words(q.name, v)} must={!q.optional} /> : <Field key={q.name} label={q.title} help={q.help ?? (q.optional ? "It can stay empty." : undefined)}><Text value={env.get(q.name) ?? ""} set={v => words(q.name, v)} required={!q.optional} /></Field>)}
      {r.gpus && <GpuPick of={r.gpus} now={(a ?? s)?.gpu} image={a?.image} set={(gpu, image) => a ? ch({ gpu, image: image ?? a.image }) : pile({ ...s!, gpu })} />}
      {r.home && !r.home.network && <Note kind="warn">It needs an address of its own at home. Add a home network first: <Link to="/settings/docker">Docker's settings</Link>.</Note>}
      {r.home?.network && a && <Field label="Its address at home" help={`In ${r.home.subnet}. The server checks that no other device has it.`}><Text value={a.address ?? ""} set={v => ch({ address: v.trim() })} required /></Field>}
      {r.home?.network && !r.home.reach && <p class="small soft">The server itself can't reach it, nor it the server. <Link to="/settings/docker">Docker's settings</Link> can change that.</p>}
      {clashes.length > 0 && <Note kind="warn"><p><strong>{clashes.length === 1 ? "A port is in use." : "Ports are in use."}</strong> {r.title} can only be installed when each of its ports is free.</p>
        {clashes.map(c => <div key={c.port} class="row tight"><span>{portName(c.port, c.protos.length > 1 ? "tcp" : c.protos[0]!)}{c.protos.length > 1 && " TCP and UDP"} is used by {c.by}.</span>{(a || c.env) && c.free > 0 ? <button type="button" onClick={() => move(c)}>Use port {c.free}</button> : <button type="button" onClick={() => wide(true)}>Choose another one …</button>}</div>)}
        {clashes.some(c => c.port === 53) && <p class="small">Devices only use port 53 for DNS. Stop the other one first, or give it another port.</p>}</Note>}
      <dl class="facts"><div><dt>Its name here</dt><dd>{name}</dd></div>{ports.length > 0 && <div><dt>{ports.length === 1 ? "Port" : "Ports"}</dt><dd>{ports.join(", ")}</dd></div>}{places.length > 0 && <div><dt>Its own files</dt><dd class="mono small">{places.map(f => <div key={f}>{f}</div>)}</dd></div>}<div><dt>Start</dt><dd>with the server</dd></div></dl>
      {secrets.length > 0 && <details><summary>Passwords that were made up for it</summary><p class="small soft">They are kept among its values in Docker, so you don't need to write them down.</p>{secrets.map(x => <div key={x} class="row tight"><span>{x}</span><span class="mono">{env.get(x)}</span><Copy text={env.get(x) ?? ""} /></div>)}</details>}</div></Card>
      {risks.length > 0 && <Check on={agreed} set={agree}>I have read what it can do, and want that</Check>}
      <Wrong error={d.error} /><div class="save"><button class="main" disabled={d.busy || !!off || !!r.home && !r.home.network || risks.length > 0 && !agreed || clashes.length > 0 || !used.data}>Install</button><button type="button" onClick={() => go("/apps/" + id)}>Cancel</button></div></fieldset></form></>;
}

/** What Docker does with it now, until it can be opened. */
function Going({ name, title, stack, me }: { name: string; title: string; stack: boolean; me: T.Me }) {
  const v = useGet<T.DockerView>("/docker", 1), said = useGet<T.DockerSaid>(stack ? group(name, "/said") : null, 1);
  const mine = v.data?.apps.filter(a => stack ? a.stack === name : a.name === name) ?? [], s = v.data?.stacks.find(x => x.name === name), t = stack ? s?.task : mine[0]?.task, failed = t?.state === "failed" ? t.error : undefined, works = !!t && !failed || stack && !!said.data?.goes, runs = mine.filter(a => a.state === "running"), fault = s?.fault ?? mine[0]?.fault, done = !works && !failed && mine.length > 0 && runs.length === mine.length, first = runs.find(a => a.page), wait = first?.status?.includes("starting");
  const steps: [string, boolean, boolean][] = [["Asked Docker", true, false], ["Loading the program", runs.length > 0 || done, works && !runs.length], ["Started", done, !done && runs.length > 0]];
  return <><Head title={done ? `${title} is installed` : failed ? `${title} couldn't be installed` : `Installing ${title}`} icon={done ? "check" : failed ? "alert" : "arrive"} />
    <Card><div class="stack going">
      <ol class="did">{steps.map(([n, ok, now]) => <li key={n} class={ok ? "good" : now ? "now" : ""}><Icon name={ok ? "check" : now ? "arrow" : "dots"} size={17} thick={2.4} />{n}</li>)}</ol>
      {works && !!t && <div>{t.text || "Working …"}{!!t.total_bytes && <><Meter part={100 * (t.done_bytes ?? 0) / t.total_bytes} label="Loaded" /><span class="small soft">{bytes(t.done_bytes)} of {bytes(t.total_bytes)}</span></>}</div>}
      {failed && <Note kind="bad">{sentence(failed)}</Note>}{!failed && !works && fault && <Note kind="bad">{sentence(fault)}</Note>}
      {stack && !!said.data?.lines.length && <Lines text={said.data.lines.join("\n")} />}
      {done && <p>{wait ? `${title} is getting ready. Its page may take a moment to open.` : first ? `${title} runs. Set it up on its own page now.` : `${title} runs. It has no page of its own.`}</p>}
      {(done || failed) && <SetupNote name={name} stack={stack} boxes={runs.map(a => a.name)} me={me} />}
      {!done && !failed && <p class="small soft">You can leave this page. It goes on by itself.</p>}
      <div class="row">{first && <button type="button" class="main" disabled={!done} onClick={() => visit(first.page)}>Open {title}</button>}{(failed || fault) && <Link class="button main" to={stack ? "/docker/group/" + encodeURIComponent(name) : page(name)}>Change its settings</Link>}{failed && me.can.includes("docker:change") && mine.length > 0 && <button type="button" onClick={() => call("POST", stack ? group(name, "/start") : at(name, "/start")).then(v.again, () => v.again())}>Try again</button>}<Link class="button" to="/docker">Show it in Docker</Link><Link class="button" to="/apps">More programs</Link></div></div></Card></>;
}
