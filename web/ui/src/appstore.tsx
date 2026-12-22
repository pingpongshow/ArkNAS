// The tab "Apps": what there is to add, what is there, what needs a look, and what was there before.
import type { Page } from "./main";
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { ago, call, Refused, sentence, useGet } from "./api";
import { Install } from "./appinstall";
import { Head, settled, Sign, useAttention } from "./appparts";
import { Place } from "./appplace";
import { at, Busy, bunches, type Bunch, Faces, face, group, howMany, page, Picture, Removing, visit } from "./dockerparts";
import { Folder } from "./fields";
import { makers } from "./gpupick";
import { Icon } from "./icons";
import type * as T from "./types";
import { listed } from "./words";
import { Card, Dialog, Field, go, Link, Menu, Note, SaveBar, says, Select, State, Sure, Tag, Text, useDo, Wrong } from "./ui";

const ours = "arknas/", kindAt = (k: string) => "/apps/kind/" + encodeURIComponent(k);
const faults: Record<string, [string, string, string]> = { fault: ["bad", "Stopped by a fault", "alert"], ended: ["warn", "No longer looked after", "clock"], update: ["", "Update ready", "arrive"], recipe: ["", "Newer description", "book"] };
/** The right end of a list's address, such as "media" of /apps/kind/media. */
const bare = (image: string) => image.replace(/@.*/, "").replace(/:[^/:]*$/, "").replace(/^docker\.io\//, "");

/** What was made from an entry of the list, if it's there. */
function mineOf(i: T.AppstoreItem, v?: T.DockerView): { app?: T.DockerSeen; stack?: T.DockerStackSeen; state: string; text: string; page?: string; update: boolean } | undefined {
  const s = v?.stacks.find(x => x.from === ours + i.id);
  if (s) { const l = v!.apps.filter(a => a.stack === s.name), n = howMany({ key: "", name: s.name, apps: l, compose: true, stack: s }); return { stack: s, state: n.of, text: n.text, page: l.find(a => a.page && a.state === "running")?.page, update: s.update }; }
  const a = v?.apps.find(x => x.from === ours + i.id) ?? (i.image ? v?.apps.find(x => bare(x.image) === bare(i.image!)) : undefined);
  return a && { app: a, state: a.state, text: says(a.state === "running" ? "started" : a.state), page: a.state === "running" ? a.page : undefined, update: a.update };
}

/** What can be done with something that is installed. */
function Does({ app: a, stack: s, change, again, about }: { app?: T.DockerSeen; stack?: T.DockerStackSeen; change: boolean; again: () => void; about?: string }) {
  const [gone, drop] = useState(false), d = useDo(), name = a?.name ?? s!.name, to = (what: string) => a ? at(name, what) : group(name, what), on = a ? a.state === "running" : s!.state !== "stopped", act = (what: string) => d.go(async () => { await call("POST", to(what)); again(); settled(); }), mine = !a || a.app;
  return <><Menu dots label={`What to do with ${name}`} items={[!!about && ["About it", () => go("/apps/" + about), "info"], change && mine && ["Its settings", () => go(a ? page(name) : "/docker/group/" + encodeURIComponent(name)), "tools"], ["Show it in Docker", () => go("/docker"), "box"], "-",
    change && !on && ["Start", () => act("/start"), "start"], change && on && ["Stop", () => act("/stop"), "stop"], change && on && ["Restart", () => act("/restart"), "restart"], change && mine && [(a ?? s!).update ? "Update" : "Load it again", () => act("/update"), "arrive"], "-", change && ["Remove …", () => drop(true), "trash"]]} />
    {d.error && <div class="small bad">{d.error.message}</div>}{gone && <Removing app={a} group={s} close={() => drop(false)} done={() => { drop(false); again(); settled(); }} />}</>;
}

/** One program of the list. */
function One({ of: i, v, change, again, lists }: { of: T.AppstoreItem; v?: T.DockerView; change: boolean; again: () => void; lists?: Record<string, string> }) {
  const m = mineOf(i, v), by = [i.maker, i.packer && i.packer !== i.maker && `image by ${i.packer}`].filter(Boolean).join(", ");
  return <article class="entry"><Sign id={i.id} title={i.title} /><div class="what"><h3><Link to={"/apps/" + i.id}>{i.title}</Link></h3><div class="small soft">{by || i.kind}</div></div>
    <div class="tags">{m ? <Tag kind={m.update ? "warn" : "good"}>{m.update ? "Update ready" : "Installed"}</Tag> : null}</div>
    <p title={i.about}>{i.about}</p>
    <div class="foot_"><span class="small soft">{i.kind}{i.group && ", several containers"}{i.list !== "arknas" && <>, {lists?.[i.list] ?? i.list}</>}</span><div class="row tight">{m ? <>{m.page ? <button type="button" onClick={() => visit(m.page)}>Open<span class="unseen"> {i.title}</span></button> : <State of={m.state === "running" ? "started" : m.state} text={m.text} />}<Does app={m.app} stack={m.stack} change={change} again={again} about={i.id} /></> : <><Link class="button" to={"/apps/" + i.id}>About it<span class="unseen">: {i.title}</span></Link>{change && <Link class="button main" to={"/apps/install/" + i.id}>Install<span class="unseen"> {i.title}</span></Link>}</>}</div></div></article>;
}

/** Some of the list. The server looks through it, 48 at once. */
function Some({ ask, most, v, change, again, title, all }: { ask: string; most?: number; v?: T.DockerView; change: boolean; again: () => void; title?: string; all?: string }) {
  const g = useGet<T.AppstoreView>("/docker/store?" + ask), [more, add] = useState<{ ask: string; l: T.AppstoreItem[] }>({ ask, l: [] }), d = useDo(), x = g.data;
  if (!x) return <Wrong error={g.error} />;
  const l = [...x.apps, ...(more.ask === ask ? more.l : [])], shown = most ? l.slice(0, most) : l;
  if (!l.length && !Object.keys(x.lists).length) return title ? null : <Note>No list of programs is here yet. The server fetches ArkNAS's list from the internet a few minutes after it starts. <Link to="/apps/sources">The lists, and how to bring one without the internet</Link></Note>;
  if (!l.length) return title ? null : <p class="soft">There is nothing like that in the list. With <Link to="/docker/new">a container of your own</Link> you can use any image, a <Link to="/docker/group/new">Compose file</Link>, or a template.</p>;
  return <section class="some">{title && <header><h2>{title}</h2>{all && x.total > shown.length && <Link to={all}>All {x.total}</Link>}</header>}<div class="entries">{shown.map(i => <One key={i.id} of={i} v={v} change={change} again={again} lists={x.lists} />)}</div>
    {!most && x.total > l.length && <div class="save"><button type="button" disabled={d.busy} onClick={() => d.go(async () => { const y = await call<T.AppstoreView>("GET", `/docker/store?${ask}&from=${l.length}`); add({ ask, l: [...l.slice(x.apps.length), ...y.apps] }); })}>Show more</button><span class="soft small">{l.length} of {x.total}</span></div>}<Wrong error={d.error} /></section>;
}

export function Store(p: Page) {
  const [a = "", b] = p.path, k = useGet<T.DockerView>("/docker", 4), all = useGet<T.AppstoreView>("/docker/store"), wrong = useAttention(true, 30), gone = useGet<T.DockerGone[]>("/docker/gone"), change = p.me.can.includes("docker:change");
  useEffect(() => { gone.again(); }, [a]);
  if (a === "install" && b) return <Install key={b} id={b} {...p} />;
  const kinds = all.data?.kinds.filter(x => all.data!.counts[x]) ?? [], n = (k.data?.apps.filter(x => !x.stack).length ?? 0) + (k.data?.stacks.length ?? 0), again = () => { k.again(); all.again(); };
  const places: [string, string, string, number | undefined][] = [["", "Discover", "globe", undefined], ["installed", "Installed", "box", n], ["attention", "Needs attention", "alert", wrong.data?.length], ["removed", "Uninstalled", "history", gone.data?.length]];
  const here = a === "kind" ? "kind/" + b : ["installed", "attention", "removed", "sources", "community"].includes(a) ? a : a ? "-" : "";
  const body: ComponentChildren = a === "installed" ? <Installed v={k.data} change={change} again={again} wrong={wrong.data ?? []} /> : a === "attention" ? <Attention g={wrong} v={k.data} change={change} again={again} /> : a === "removed" ? <Removed g={gone} change={change} /> : a === "sources" ? <Sources view={all} {...p} /> : a === "community" ? <Community /> : a === "kind" && b ? <><Head title={b} icon="cubes">{change && <Refresh again={again} />}</Head><Some key={b} ask={"kind=" + encodeURIComponent(b)} v={k.data} change={change} again={again} /></> : a ? <About key={a} id={a} v={k.data} change={change} again={again} lists={all.data?.lists} /> : <Discover v={k.data} kinds={kinds} change={change} again={again} empty={!!all.data && !Object.keys(all.data.lists).length} />;
  return <div class="storepage"><aside>
    <nav aria-label="Parts of Apps"><ul>{places.map(([to, name, icon, n]) => <li key={to}><Link to={"/apps" + (to && "/" + to)} aria-current={here === to ? "page" : undefined}><Icon name={icon} size={18} />{name}{!!n && <span class={"n" + (to === "attention" ? " look" : "")}>{n}</span>}</Link></li>)}</ul>
      <h2 class="small">Kinds</h2><ul>{kinds.map(x => <li key={x}><Link to={kindAt(x)} aria-current={here === "kind/" + x ? "page" : undefined}>{x}<span class="n">{all.data!.counts[x]}</span></Link></li>)}</ul>
      <h2 class="small">The list itself</h2><ul><li><Link to="/apps/sources" aria-current={here === "sources" || here === "community" ? "page" : undefined}><Icon name="book" size={18} />Sources</Link></li></ul></nav>
    <Select aria-label="Parts of Apps" value={here} set={x => go("/apps" + (x && "/" + (x.startsWith("kind/") ? "kind/" + encodeURIComponent(x.slice(5)) : x)))} of={[...(here === "-" ? [["-", "About a program"] as [string, string]] : []), ...places.map(([to, name, , n]): [string, string] => [to, n ? `${name} (${n})` : name]), ...kinds.map((x): [string, string] => ["kind/" + x, `${x} (${all.data!.counts[x]})`]), ["sources", "Sources"], ...(here === "community" ? [["community", "Community Applications"] as [string, string]] : [])]} /></aside>
    <div class="body"><Wrong error={all.error ?? k.error} />{k.data?.state === "off" && a !== "sources" && a !== "community" ? <Note>Docker is switched off. <Link to="/settings/docker">Choose a pool and switch it on</Link> before you install something.</Note> : null}{body}</div></div>;
}

function Discover({ v, kinds, change, again, empty }: { v?: T.DockerView; kinds: string[]; change: boolean; again: () => void; empty?: boolean }) {
  const [find, set] = useState(() => new URLSearchParams(location.search).get("find") ?? ""), [ask, put] = useState(find);
  useEffect(() => { const t = setTimeout(() => { put(find.trim()); history.replaceState(history.state, "", "/apps" + (find.trim() ? "?find=" + encodeURIComponent(find.trim()) : "")); }, 200); return () => clearTimeout(t); }, [find]);
  return <><h1 class="unseen">Apps</h1><div class="seekrow"><div class="seekbar"><Icon name="search" size={20} /><input type="search" value={find} onInput={e => set(e.currentTarget.value)} placeholder="Look for a program, or for what it should do" aria-label="Look for a program" /></div>{change && <Refresh again={again} />}</div>
    {empty && !ask && <Note>No list of programs is here yet. The server fetches ArkNAS's list from the internet a few minutes after it starts. <Link to="/apps/sources">The lists, and how to bring one without the internet</Link></Note>}
    {ask ? <Some ask={"find=" + encodeURIComponent(ask)} v={v} change={change} again={again} /> : <><Some ask="good=1" title="Good to begin with" v={v} change={change} again={again} />{kinds.map(k => <Some key={k} ask={"kind=" + encodeURIComponent(k)} title={k} all={kindAt(k)} most={6} v={v} change={change} again={again} />)}</>}
    <p class="small soft">The programs are made by others, and have licences of their own. They're loaded from the internet when you install them. They come from the lists under <Link to="/apps/sources">Sources</Link>.</p></>;
}

/** Everything about one program. */
function About({ id, v, change, again, lists }: { id: string; v?: T.DockerView; change: boolean; again: () => void; lists?: Record<string, string> }) {
  const listTitle = lists?.[id.includes(".") ? id.slice(0, id.indexOf(".")) : "arknas"], g = useGet<T.StoreAbout>(`/docker/store/${encodeURIComponent(id)}/about`), x = g.data;
  useEffect(() => { if (x) document.title = document.title.replace(/^[^·]*/, x.title + " "); }, [x]);
  if (!x) return g.error ? <><Wrong error={g.error} /><p><Link to="/apps">Back to the list</Link></p></> : null;
  const m = mineOf(x, v), boxes = x.containers ?? [], ports = x.app ? (x.app.ports ?? []).map(p => ({ who: "", n: p.outside, udp: p.protocol === "udp", says: p.title || "" })) : boxes.flatMap(b => b.ports.map(p => ({ who: b.name, n: p.outside, udp: p.protocol === "udp", says: "" }))), folders = x.app ? (x.app.folders ?? []).map(f => ({ out: f.outside, ro: !!f.read_only, says: f.title || f.inside })) : boxes.flatMap(b => b.folders.map(f => ({ out: f.outside, ro: f.read_only, says: `${b.name}: ${f.inside}` })));
  const links = ([["Its own page", x.page, "house"], ["Instructions", x.docs, "book"], ["Source code", x.source, "script"], ["Help", x.help, "buoy"]] as const).filter(l => /^https:\/\//.test(l[1] ?? ""));
  return <><div class="head program"><Sign big id={x.id} title={x.title} /><div><h1>{x.title}</h1><div class="soft">{x.maker && <>by {x.maker}</>}{x.packer && x.packer !== x.maker && <>, image by {x.packer}</>} · <Link to={kindAt(x.kind)}>{x.kind}</Link></div></div><div class="right">
    {m ? <>{m.page ? <button type="button" class="main" onClick={() => visit(m.page)}>Open</button> : <State of={m.state === "running" ? "started" : m.state} text={m.text} />}<Does app={m.app} stack={m.stack} change={change} again={again} />{change && <Link class="button" to={"/apps/install/" + x.id}>Install another one</Link>}</> : change && <Link class="button main" to={"/apps/install/" + x.id}>Install</Link>}</div></div>
    {m?.update && <Note kind="warn">A newer version is ready. <Link to="/apps/attention">Needs attention</Link></Note>}
    <p class="lead">{x.about}</p>{x.note && <p>{x.note}</p>}
    {!!x.needs?.length && <Card title="What you need" icon="check"><ul>{x.needs.map(n => <li key={n}>{sentence(n)}</li>)}</ul></Card>}
    <Card title="What it could do to the server" icon="shield">{x.risks.length ? <ul>{x.risks.map(r => <li key={r} class="warn"><span>{sentence(r)}</span></li>)}</ul> : <p>It only sees the folders below, and can't change anything else on the server.</p>}</Card>
    <Card title="What it will use" icon="folder" right={<span class="small soft">As it would be on this server</span>}><div class="uses">
      <h3>Ports</h3>{ports.length ? <ul>{ports.map(p => <li key={p.who + p.n + p.udp}><strong>{p.n || "Any free one"}</strong>{p.udp && " UDP"}{(p.says || p.who) && <span class="soft"> {p.says || p.who}</span>}</li>)}</ul> : <p class="soft">{x.app?.network === "host" ? "Those of the program, at the server's own address." : "None. It can't be reached from outside."}</p>}
      <h3>Folders</h3>{folders.length ? <ul>{folders.map(f => <li key={f.says + f.out}><span class="mono">{f.out || "You choose it"}</span><span class="soft"> {f.says}{f.ro && ", only to read"}</span></li>)}</ul> : <p class="soft">None.</p>}
      {!!x.gpus && <><h3>Graphics card</h3><p>{x.gpus.needs ? `It needs one from ${listed(x.gpus.options.map(o => makers[o.card]), true)}.` : `It can use one from ${listed(x.gpus.options.map(o => makers[o.card]), true)}.`}</p></>}
      {boxes.length > 1 && <><h3>Containers</h3><ul>{boxes.map(b => <li key={b.name}>{b.name} <span class="mono soft">{b.image}</span></li>)}</ul></>}</div></Card>
    <Card title="Who makes it" icon="info"><dl class="facts">{x.licence && <div><dt>Licence</dt><dd>{x.licence}</dd></div>}{x.image && <div><dt>Image</dt><dd class="mono">{x.image}</dd></div>}<div><dt>Source of this entry</dt><dd><Link to="/apps/sources">{x.list === "arknas" ? "ArkNAS's own list" : listTitle ?? x.list}</Link></dd></div></dl>
      {links.length > 0 && <div class="row links">{links.map(([n, u, icon]) => <a key={n} class="button" href={u} target="_blank" rel="noreferrer"><Icon name={icon} size={17} /> {n}</a>)}</div>}</Card></>;
}

/** Everything that runs here, also what isn't from the list. */
function Installed({ v, change, again, wrong }: { v?: T.DockerView; change: boolean; again: () => void; wrong: T.Wrong[] }) {
  const [find, set] = useState(""), w = find.toLowerCase();
  if (!v) return null;
  // Containers that somebody put together are still single ones here.
  const all = bunches(v.apps.map(a => ({ ...a, group: undefined })), v.stacks).filter(x => !w || x.name.toLowerCase().includes(w));
  return <><Head title="Installed" icon="box">{v.apps.length > 6 && <Text class="short" value={find} set={set} placeholder="Look for …" aria-label="Look for something installed" />}{change && <Refresh again={again} />}</Head>
    {!v.apps.length && !v.stacks.length ? <p class="soft">Nothing is installed yet. <Link to="/apps">Look what there is</Link></p> : <div class="entries">{all.map(x => {
      const b = "key" in x ? x as Bunch : undefined, a = b ? undefined : x as T.DockerSeen, s = b?.stack, n = b ? howMany(b) : undefined, first = b ? face(b) : a, from = (a?.from ?? s?.from)?.startsWith(ours) ? (a?.from ?? s?.from)!.slice(ours.length) : undefined, q = wrong.filter(z => z.name === x.name && z.stack === !!b), open = b ? b.apps.find(o => o.page && o.state === "running")?.page : a!.state === "running" ? a!.page : undefined;
      return <article class="entry" key={b?.key ?? x.name}>{b ? <Faces of={b} /> : <Picture of={a!} />}<div class="what"><h3>{a && !a.app ? x.name : <Link to={b ? "/docker/group/" + encodeURIComponent(x.name) : page(x.name)}>{x.name}</Link>}</h3><div class="small"><State of={n?.of ?? (a!.state === "running" ? "started" : a!.state)} text={n?.text ?? says(a!.state === "running" ? "started" : a!.state)} /></div></div>
        <div class="tags">{q.map(z => <Tag key={z.kind} kind={faults[z.kind]?.[0] || "warn"}>{faults[z.kind]?.[1] ?? z.kind}</Tag>)}</div>
        <p class="cutoff" title={a?.comment}>{a?.comment || (b ? `Compose: ${b.apps.length === 1 ? "1 container" : `${b.apps.length} containers`}` : <span class="mono small">{bare(a!.image)}</span>)}</p><Busy of={s?.task ?? a?.task ?? first?.task} />
        <div class="foot_"><span class="small soft">{from ? "From the list" : a && !a.app && !b ? "Made outside of ArkNAS" : "Added by yourself"}</span><div class="row tight">{open && <button type="button" onClick={() => visit(open)}>Open<span class="unseen"> {x.name}</span></button>}{(a || s) && <Does app={a} stack={s} change={change} again={again} about={from} />}</div></div></article>; })}</div>}</>;
}

/** What somebody should look at, with what can be done about it. */
function Attention({ g, v, change, again }: { g: ReturnType<typeof useAttention>; v?: T.DockerView; change: boolean; again: () => void }) {
  const d = useDo(), l = g.data, to = (w: T.Wrong, what: string) => w.stack ? group(w.name, what) : at(w.name, what), act = (w: T.Wrong, what: string) => d.go(async () => { await call("POST", to(w, what)); again(); settled(); }), news = l?.filter(w => w.kind === "update") ?? [];
  if (!l) return <Wrong error={g.error} />;
  const task = (w: T.Wrong) => w.stack ? v?.stacks.find(s => s.name === w.name)?.task : v?.apps.find(a => a.name === w.name)?.task, own = (w: T.Wrong) => w.stack || !!v?.apps.find(a => a.name === w.name)?.app;
  const deeds = (w: T.Wrong) => !change ? null : w.kind === "update" ? own(w) && <button type="button" disabled={d.busy || !!task(w)} onClick={() => act(w, "/update")}>Update</button> : w.kind === "fault" ? <><button type="button" disabled={d.busy} onClick={() => act(w, "/start")}>Start it again</button>{own(w) && <Link class="button" to={w.stack ? `/docker/group/${encodeURIComponent(w.name)}/log` : page(w.name)}>{w.stack ? "Its log" : "Its settings"}</Link>}</>
    : w.kind === "ended" ? w.instead && <Link class="button" to={"/apps/" + w.instead}>What to take instead</Link> : <><Link class="button" to={w.stack ? `/docker/group/${encodeURIComponent(w.name)}/newer` : "/docker/newer/" + encodeURIComponent(w.name)}>See what changes</Link><button type="button" class="quiet" disabled={d.busy} onClick={() => d.go(async () => { await call("PUT", "/docker/recipe", { name: w.name, stack: w.stack }); settled(); })}>Leave it as it is</button></>;
  const text: Record<string, string> = { fault: "It ended by itself with a fault.", ended: "", update: "A newer version of its image is there.", recipe: "The list describes it in a new way. What you have goes on working, and your own choices stay if you take it over." };
  return <><Head title="Needs attention" icon="alert">{change && news.length > 1 && <button type="button" disabled={d.busy} onClick={() => d.go(async () => { for (const w of news) if (own(w)) await call("POST", to(w, "/update")); again(); settled(); })}>Update all {news.length}</button>}</Head><Wrong error={d.error} />
    {!l.length ? <Note kind="good">Nothing to report.</Note> : Object.keys(faults).filter(k => l.some(w => w.kind === k)).map(k => <Card key={k} title={faults[k]![1]} icon={faults[k]![2]}><ul class="needs">{l.filter(w => w.kind === k).map(w => <li key={w.name + w.stack}><div><strong>{w.name}</strong>{w.stack && <Tag>Compose</Tag>}<div class="small">{sentence(w.text || text[k]!)}</div><Busy of={task(w)} /></div><div class="row tight">{deeds(w)}</div></li>)}</ul></Card>)}
    <p class="small soft">When ArkNAS looks for updates is said in <Link to="/settings/docker">Docker's settings</Link>.</p></>;
}

function Removed({ g, change }: { g: ReturnType<typeof useGet<T.DockerGone[]>>; change: boolean }) {
  const [one, ask] = useState<T.DockerGone>();
  return <><Head title="Uninstalled" icon="history" /><Wrong error={g.error} /><p class="soft">Removed containers stay here for a year, without passwords. Their folders are untouched.</p>
    {g.data && !g.data.length ? <p class="soft">There is nothing.</p> : <div class="entries">{g.data?.map(x => { const folders = x.app?.folders ?? []; return <article class="entry" key={x.name + !!x.stack}><Sign id={x.name} title={x.name} /><div class="what"><h3>{x.name}</h3><div class="small soft">removed {ago(x.when)}</div></div><div class="tags">{x.stack && <Tag>Compose</Tag>}</div>
      <p class="cutoff">{x.app?.comment || x.stack?.comment || <span class="mono small">{x.app ? bare(x.app.image) : "A group from a Compose file"}</span>}{folders.length > 0 && <span class="small soft"> · {folders.length === 1 ? "1 folder" : `${folders.length} folders`}</span>}</p>
      <div class="foot_"><span />{change && <div class="row tight"><button type="button" class="quiet" onClick={() => ask(x)}>Forget …</button><Link class="button" to={(x.stack ? "/docker/group/again/" : "/docker/again/") + encodeURIComponent(x.name)}>Install again</Link></div>}</div></article>; })}</div>}
    {one && <Sure title={`Forget ${one.name}?`} yes="Forget it" close={() => ask(undefined)} go={async () => { g.set(await call<T.DockerGone[]>("DELETE", `/docker/gone/${encodeURIComponent(one.name)}?stack=${one.stack ? 1 : ""}`)); ask(undefined); }}><p>Only its description is deleted. Its folders stay on the server.</p></Sure>}</>;
}

function Sources({ view, me }: { view: ReturnType<typeof useGet<T.AppstoreView>> } & Page) {
  const was = view.data?.appdata, [now, set] = useState<string>(), [saved, mark] = useState(false), d = useDo(), x = now ?? was ?? "", change = me.can.includes("docker:change");
  return <><Head title="Sources" icon="book" />
    <Lists change={change} again={view.again} />
    <div class="cards sources"><Link class="choice" to="/docker/new"><Icon name="arrive" size={24} /><span><strong>Templates</strong><small>By file, by address, or pasted. They're translated, and you look at everything before it starts. Choose “Begin with …” there.</small></span></Link>
      <Link class="choice" to="/docker/group/new"><Icon name="lines" size={24} /><span><strong>Compose files</strong><small>From a program's instructions, a folder of the server, or an address.</small></span></Link>
      <Link class="choice later" to="/apps/community"><Icon name="clock" size={24} /><span><strong>Community Applications <Tag>later</Tag></strong><small>Thousands of programs that people of the community have described.</small></span></Link></div>
    {view.data && !view.data.share && <Place path={was!} change={change && me.can.includes("shares:change")} again={view.again} />}
    {was && <form onSubmit={e => { e.preventDefault(); }}><Card title="Where programs keep their files" icon="folder"><fieldset disabled={!change} class="plain"><div class="stack"><Folder label="App files" help="Default folder for app files: in a share, or a pool's top folder." value={x} set={v => { set(v); mark(false); }} of="docker" required /></div></fieldset></Card>
      {change && <SaveBar changes={x !== was ? ["App files"] : []} busy={d.busy} error={d.error} saved={saved} undo={() => set(undefined)} save={() => d.go(async () => { await call("PUT", "/docker/settings", { appdata: x }); set(undefined); mark(true); view.again(); })} />}</form>}</>;
}

/** A short name for a list, from its title. */
const shortName = (title: string, taken: string[]) => { const b = title.toLowerCase().normalize("NFD").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 24) || "list"; let n = b; for (let i = 2; taken.includes(n); i++) n = `${b}-${i}`; return n; };

/** What a refresh brought, in a line: how many apps, how many need a newer ArkNAS, how many entries couldn't be read, and the lists that couldn't be fetched. */
const brought = (l: T.AppstoreSourceSeen[]) => {
  const on = l.filter(x => !x.off), apps = on.reduce((n, x) => n + x.apps, 0), newer = on.reduce((n, x) => n + x.newer.length, 0), skipped = on.reduce((n, x) => n + x.skipped.length, 0), bad = on.filter(x => x.wrong);
  const head = [`${apps.toLocaleString()} apps`, newer ? `${newer.toLocaleString()} need a newer ArkNAS` : "", skipped ? `${skipped.toLocaleString()} skipped` : ""].filter(Boolean).join(", ");
  return [head, ...bad.map(x => `${x.title}: ${sentence(x.wrong!)}`)].join(". ");
};

/** Fetches the lists again, and says what came. done gets the lists as they are now. */
export function Refresh({ again, done }: { again?: () => void; done?: (l: T.AppstoreSourceSeen[]) => void }) {
  const d = useDo(), [said, say] = useState<{ text: string; bad: boolean }>();
  return <span class="refresh">{d.error ? <span class="small bad" role="status">{d.error.message}</span> : said && <span class={"small " + (said.bad ? "bad" : "soft")} role="status">{said.text}</span>}
    <button type="button" disabled={d.busy} onClick={() => d.go(async () => { say(undefined); const l = await call<T.AppstoreSourceSeen[]>("POST", "/docker/sources/refresh"); done?.(l); again?.(); say({ text: brought(l), bad: l.some(x => !x.off && x.wrong) }); })}><Icon name="restart" size={17} /> {d.busy ? "Refreshing …" : "Refresh"}</button></span>;
}

/** The lists of programs and plugins, where they come from, and how fresh they are. */
export function Lists({ change, again }: { change: boolean; again?: () => void }) {
  const g = useGet<T.AppstoreSourceSeen[]>("/docker/sources"), d = useDo(), [adding, add] = useState(false), [gone, drop] = useState<T.AppstoreSourceSeen>(), [what, show] = useState<T.AppstoreSourceSeen>(), file = useRef<HTMLInputElement>(null), [into, aim] = useState("");
  const l = g.data, put = (n: T.AppstoreSource[]) => d.go(async () => { g.set(await call<T.AppstoreSourceSeen[]>("PUT", "/docker/sources", n)); again?.(); }), plain = (x: T.AppstoreSourceSeen): T.AppstoreSource => ({ id: x.id, title: x.title, address: x.address, off: x.off });
  const upload = (f?: File | null) => f && d.go(async () => { const r = await fetch(`/api/v1/docker/sources/${encodeURIComponent(into)}/file`, { method: "POST", headers: { "Content-Type": "application/gzip" }, body: f }); const p = await r.json().catch(() => ({ error: r.statusText, code: "failed" })); if (!r.ok) throw new Refused(sentence(p.error), p.code, r.status); g.set(p); again?.(); });
  return <Card title="Lists of apps and plugins" icon="book" right={change && l && <div class="row tight"><Refresh again={again} done={l => g.set(l)} /><button type="button" disabled={d.busy} onClick={() => add(true)}>Add a list …</button></div>}>
    <div class="stack"><p class="soft">Apps and plugins come from these lists, checked once a day and kept for offline use.</p>
    <Wrong error={g.error ?? d.error} />
    {l && <div class="over"><table class="lists"><thead><tr><th>List</th><th>Has</th><th>Fresh</th>{change && <th class="act"><span class="unseen">Actions</span></th>}</tr></thead><tbody>
      {l.map(x => <tr key={x.id} class={x.off ? "soft" : ""}><td><strong>{x.title}</strong>{x.usual && <> <Tag>ArkNAS</Tag></>}{x.off && <> <Tag>off</Tag></>}<div class="small soft"><a href={x.address} target="_blank" rel="noreferrer">{x.address.replace(/^https:\/\//, "")}</a></div>
        {x.wrong && <div class="small bad">{sentence(x.wrong)}</div>}{x.newer.length > 0 && <div class="small"><button type="button" class="link" onClick={() => show(x)}>{`${x.newer.length.toLocaleString()} need a newer ArkNAS`}</button></div>}{x.skipped.length > 0 && <div class="small"><button type="button" class="link" onClick={() => show(x)}>{x.skipped.length === 1 ? "1 entry can't be read" : `${x.skipped.length} entries can't be read`}</button></div>}</td>
        <td>{x.here ? <>{x.apps === 1 ? "1 app" : `${x.apps} apps`}{x.plugins > 0 && <>, {x.plugins === 1 ? "1 plugin" : `${x.plugins} plugins`}</>}</> : <span class="soft">{x.off ? "–" : "Not fetched yet"}</span>}</td>
        <td>{x.when ? <span title={new Date(x.when).toLocaleString()}>{ago(x.when)}</span> : <span class="soft">–</span>}{x.looked && <div class="small soft">Asked {ago(x.looked)}</div>}</td>
        {change && <td class="act"><Menu label="More" items={[[x.off ? "Switch on" : "Switch off", () => put(l.map(y => y.id === x.id ? { ...plain(y), off: !y.off } : plain(y))), x.off ? "check" : "pause"], ["Bring a file …", () => { aim(x.id); file.current?.click(); }, "arrive"], !x.usual && ["Remove …", () => drop(x), "trash"]]} /></td>}</tr>)}</tbody></table></div>}</div>
    <input ref={file} type="file" hidden accept=".tar.gz,.tgz,application/gzip" aria-label="File of the list" onChange={e => { upload(e.currentTarget.files?.[0]); e.currentTarget.value = ""; }} />
    {adding && l && <AddList taken={l.map(x => x.id)} close={() => add(false)} done={n => { add(false); put([...l.map(plain), n]); }} />}
    {gone && l && <Sure title={`Remove ${gone.title}?`} yes="Remove" danger go={async () => { put(l.filter(y => y.id !== gone.id).map(plain)); }} close={() => drop(undefined)}><p>Its programs and plugins aren't offered any more. What was installed from it stays, and keeps running.</p></Sure>}
    {what && <Dialog title={`Left out of ${what.title}`} close={() => show(undefined)}>
      {what.newer.length > 0 && <><h3>Needs a newer ArkNAS</h3><ul class="small">{what.newer.map(s => <li key={s} class="mono">{s}</li>)}</ul><p class="small soft">Update ArkNAS to use these.</p></>}
      {what.skipped.length > 0 && <><h3>Can't be read</h3><ul class="small">{what.skipped.map(s => <li key={s} class="mono">{s}</li>)}</ul><p class="small soft">Whoever looks after the list can correct these. The rest of it can be used.</p></>}
    </Dialog>}
  </Card>;
}

function AddList({ taken, close, done }: { taken: string[]; close: () => void; done: (x: T.AppstoreSource) => void }) {
  const [title, name] = useState(""), [address, put] = useState(""), ok = title.trim() !== "" && /^https:\/\/\S+$/.test(address.trim());
  return <Dialog title="Add a list" close={close} submit={() => ok && done({ id: shortName(title, taken), title: title.trim(), address: address.trim(), off: false })}><div class="stack">
    <Note kind="warn">Only add lists of people you trust. Their programs and plugins can do whatever you allow them when you install them.</Note>
    <Field label="Title"><Text value={title} set={name} maxLength={60} placeholder="Our club's programs" /></Field>
    <Field label="Address" help="A GitHub repository, such as https://github.com/someone/apps, or the address of a .tar.gz file."><Text value={address} set={put} placeholder="https://github.com/…" /></Field>
    <div class="row"><button class="main" disabled={!ok}>Add and fetch</button><button type="button" onClick={close}>Cancel</button></div></div></Dialog>;
}

/** What is known about the list of others, and what works without it. */
const Community = () => <><Head title="Community Applications" icon="cubes"><Tag>later</Tag></Head>
  <Card><div class="prose"><p>The large community collection of container apps.</p>
    <p>Not available yet: it needs the maintainers' agreement.</p>
    <p>These work today:</p></div>
    <div class="cards"><Link class="choice" to="/apps"><Icon name="cubes" size={24} /><span><strong>Our own list</strong><small>The programs that most people begin with.</small></span></Link><Link class="choice" to="/docker/new"><Icon name="box" size={24} /><span><strong>Any image</strong><small>Give its name, and ArkNAS asks the image which ports and folders it wants.</small></span></Link><Link class="choice" to="/docker/new"><Icon name="arrive" size={24} /><span><strong>Templates</strong><small>A file or an address. They're at the top of the page for a new container, under "Template".</small></span></Link></div></Card></>;

