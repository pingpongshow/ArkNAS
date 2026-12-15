// What was added to the system, and what is in it already. Each addition says what it needs, and
// runs only after somebody has agreed to that.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { ago, call, sentence, useGet } from "./api";
import { Folder } from "./fields";
import { Icon } from "./icons";
import { Nvidia } from "./nvidia";
import { GraphicsPack } from "./gpupack";
import { known } from "./gear";
import { type Held, type Pack, packs, PackState, usePack } from "./plugpack";
import { TailscalePackage } from "./tailpack";
import type * as T from "./types";
import { Card, Check, Dialog, Field, go, Link, Menu, Meter, Note, SaveBar, Select, State, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** What needs no plugin, and where it is. */
const built: [name: string, icon: string, to: string][] = [
  ["Apps", "cubes", "/apps"], ["Scripts", "script", "/tools/scripts"], ["Containers in groups", "box", "/docker"], ["Files", "folder", "/tools/files"],
  ["Backup", "archive", "/backup"], ["ZFS", "tree", "/tools/zfs"], ["Snapshots by plan", "clock", "/tools/zfs"], ["GPU", "card", "/tools/graphics"], ["Move between disks", "move", "/tools/shift"],
  ["Drive bays", "server", "/tools/bays"], ["Temperatures and fans", "gauge", "/settings/cooling"], ["Fine tuning", "tools", "/settings/tuning"], ["Python", "script", "/settings/python"],
  ["UPS", "battery", "/settings/ups"], ["Unassigned drives", "disk", "/main"], ["VPN", "shield", "/settings/vpn"],
];

export function Plugins(p: Page) {
  const at = p.path[0] ?? "";
  if (!at) return <All {...p} />;
  if (at === "get") return <Get {...p} />;
  if (at === "tailscale" && p.me.tailscale) return <Moved to="/settings/tailscale" />;
  const pack = packs.find(x => x.id === at);
  return <><div class="head"><h1><Icon name={pack?.icon ?? "cubes"} />{pack?.title ?? "Plugin"}</h1><div class="right"><Link class="button" to="/plugins">All plugins</Link></div></div>
    {at === "nvidia" ? <Nvidia {...p} /> : at === "tailscale" ? <TailscalePackage {...p} /> : at === "intel" || at === "amd" ? <GraphicsPack key={at} of={at} {...p} /> : <One key={at} id={at} {...p} />}</>;
}

/** What is installed has its settings elsewhere. */
function Moved({ to }: { to: string }) { useEffect(() => go(to), []); return null; }

/** All of them, with what each can do now. The page of one uses it too. */
function usePlugins(me: T.Me) {
  const g = useGet<T.PluginSeen[]>("/plugins", 10), boxes = useGet<T.DockerView>("/docker", 5), d = useDo(), change = me.role === "admin" && me.can.includes("system:change");
  const [find, seek] = useState(false), [offer, show] = useState<T.PluginOffer>(), [gone, drop] = useState<T.PluginSeen>();
  const x0 = useDo(), look = async (x: T.PluginLook) => { show(await call<T.PluginOffer>("POST", "/plugins/look", x)); seek(false); };
  const windows = <>
    {find && <Find close={() => seek(false)} look={look} />}
    {offer && <Agree offer={offer} known={g.data?.find(p => p.plugin.id === offer.plugin.plugin.id)} close={() => show(undefined)} done={l => { g.set(l); show(undefined); boxes.again(); }} />}
    {gone && <Sure title={`Remove ${gone.plugin.name}?`} yes="Remove" danger close={() => drop(undefined)} go={async () => { g.set(await call<T.PluginSeen[]>("DELETE", "/plugins/" + gone.plugin.id)); go("/plugins"); }}><p>Its container is removed. If it has a folder of its own, that stays in appdata.</p></Sure>}</>;
  return { g, d, change, off: boxes.data?.state === "off", windows, add: () => seek(true), check: () => d.go(async () => g.set(await call<T.PluginSeen[]>("POST", "/plugins/check"))),
    get: (list: string) => x0.go(() => look({ list })), busy: x0.busy, error: x0.error,
    box: (id: string) => boxes.data?.apps.find(a => a.name === "plugin-" + id), update: (p: T.PluginSeen) => d.go(() => look({ id: p.plugin.id })), remove: drop };
}

const name = (to: string, icon: string, text: string) => <Link to={to} class="plugname"><Icon name={icon} size={24} thick={1.5} /><strong>{text}</strong></Link>;

const Subs = ({ now, children }: { now: "" | "get"; children?: preact.ComponentChildren }) => <><h1 class="unseen">Plugins</h1><div class="subtabs"><nav aria-label="Parts of Plugins"><Link to="/plugins" aria-current={now === "" ? "page" : undefined}>Installed</Link><Link to="/plugins/get" aria-current={now === "get" ? "page" : undefined}>Available</Link></nav>{children}</div></>;

/** The ready-made ones with their state. */
function usePacks(me: T.Me, reload: () => void) {
  const held: Record<Pack, Held> = { nvidia: usePack("nvidia"), intel: usePack("intel"), amd: usePack("amd"), tailscale: usePack("tailscale", v => { if (!!v.package !== !!me.tailscale) reload(); }) };
  return packs.map(p => ({ ...p, h: held[p.id], v: held[p.id].v }));
}

/** Only what is installed. */
function All({ me, reload }: Page) {
  const x = usePlugins(me), { g, change } = x, all = usePacks(me, reload), here = all.filter(p => p.v?.package), error = x.d.error ?? g.error ?? all.find(p => p.h.error)?.h.error, known = !!g.data && all.every(p => p.v);
  return <><Subs now=""><div class="row acts">{change && !!g.data?.some(p => p.from) && <button type="button" disabled={x.d.busy} onClick={x.check}>Look for updates</button>}<Link class="button main" to="/plugins/get">Browse plugins</Link></div></Subs>
    <Wrong error={error} />
    {x.off && !!g.data?.length && <Note kind="warn">Plugins in containers need Docker, and it's switched off. <Link to="/settings/docker">Docker's settings</Link></Note>}
    {known && !here.length && !g.data!.length ? <Card title="Installed" icon="cubes"><div class="stack"><p>No plugin is installed. A plugin adds something that ArkNAS doesn't have by itself, such as a driver or a connection.</p><div class="row"><Link class="button main" to="/plugins/get">Browse plugins</Link></div></div></Card> : <Card flat title="Installed" icon="cubes"><div class="over"><table class="plugstack"><thead><tr><th>Plugin</th><th>State</th><th>Version</th><th>Author</th><th /></tr></thead><tbody>
      {here.map(({ id, icon, title, about, to, own, h, v }) => <tr key={id}><td>{name(own ?? to, icon, title)}<div class="small soft">{about}</div>{v!.why && v!.state !== "loaded" && <div class="small warn">{sentence(v!.why)}</div>}</td><td><PackState v={v!} /></td><td>{v!.package!.version}{v!.newer && <div><Tag kind="warn">{v!.newer} is available</Tag></div>}</td><td>ArkNAS</td>
        <td class="act"><div class="row">{change && v!.newer && v!.from && <button type="button" disabled={h.busy} onClick={h.fetch}>Update</button>}<Link class="button" to={own ?? to}>Settings</Link></div></td></tr>)}
      {g.data?.map(p => { const b = x.box(p.plugin.id); return <tr key={p.plugin.id}>
        <td>{name("/plugins/" + p.plugin.id, "cubes", p.plugin.name)}<div class="small soft">{p.plugin.about}</div>{p.wrong && <div class="small bad">{sentence(p.wrong)}</div>}</td>
        <td>{b ? <><State of={b.state} />{b.why && <div class="small">{b.why}</div>}</> : <span class="soft">–</span>}</td><td>{p.plugin.version}{p.newer && <div><Tag kind="warn">{p.newer} is available</Tag></div>}</td><td>{p.plugin.author}</td>
        <td class="act">{change && <Menu label="More" items={[!!b?.page && b.state === "running" && ["Open what it shows", () => open(b.page, "_blank", "noreferrer"), "out"], !!p.newer && [p.asks ? "Update, it wants more …" : "Update …", () => x.update(p), "arrive"], !!p.plugin.version && ["Settings", () => go("/plugins/" + p.plugin.id), "gear"], !!p.plugin.home && ["Its home page", () => open(p.plugin.home, "_blank", "noreferrer"), "globe"], "-", ["Remove …", () => x.remove(p), "trash"]]} />}</td></tr>; })}</tbody></table></div></Card>}
    <Card title="Built into ArkNAS" icon="check"><p class="soft">These need no plugin. They're a part of the system and get their updates with it.</p>
      <ul class="plugbuilt">{built.map(([n, icon, to]) => <li key={n}><Link to={to}><Icon name={icon} size={24} thick={1.5} /><strong>{n}</strong></Link></li>)}</ul></Card>
    {x.windows}</>;
}

/** What can be installed: the ready-made ones, and others by their address. */
function Get({ me, reload }: Page) {
  const x = usePlugins(me), all = usePacks(me, reload), nvidia = useGet<T.Graphics[]>("/packages/nvidia/cards").data, intel = useGet<T.Unit[]>("/packages/intel/cards").data, amd = useGet<T.Unit[]>("/packages/amd/cards").data;
  const found: Partial<Record<Pack, string[] | undefined>> = { nvidia: nvidia?.map(c => c.name), intel: intel?.map(c => known(c.name)), amd: amd?.map(c => known(c.name)) };
  // What fits to this computer comes first.
  const order = [...all].sort((a, b) => +!!(found[b.id]?.length) - +!!(found[a.id]?.length));
  return <><Subs now="get" /><Wrong error={x.d.error ?? x.g.error} />
    <Card title="Ready to install" icon="cubes"><p class="soft">Made and signed for ArkNAS. Nothing of it is in the system until you install it.</p><ul class="pluggrid">{order.map(p => { const v = p.v, cards = found[p.id], busy = p.h.busy || v?.state === "working"; return <li key={p.id}><header><Icon name={p.icon} size={30} thick={1.4} /><h3><Link to={p.to}>{p.title}</Link></h3>{v?.package && <Tag kind="good">installed</Tag>}</header>
      <p>{p.about}</p>{cards && <p class={"small " + (cards.length ? "good" : "soft")}>{cards.length ? word(`For ${cards.join(", ")}`) : word("No such graphics card was found in this computer.")}</p>}
      {busy && <p class="small" role="status">It's being loaded. That can take some minutes …</p>}<Wrong error={p.h.error} />
      <footer>{v?.package ? <Link class="button" to={p.own ?? p.to}>Settings</Link> : x.change && v?.from ? <button type="button" class={cards?.length || !cards ? "main" : ""} disabled={busy} onClick={p.h.fetch}>Install<span class="unseen"> {p.title}</span></button> : null}{!v?.package && <Link class="button quiet" to={p.to}>{v && !v.from ? "From a file …" : "More about it"}</Link>}</footer></li>; })}</ul>
      {all.some(p => p.v && !p.v.from && !p.v.package) && <p class="small soft">No address for updates is set, so these can only come from a file. <Link to="/tools/update">The address for updates</Link></p>}</Card>
    <Listed x={x} />
    <Card title="From others" icon="globe"><div class="stack"><p class="soft">Plugins run in their own container and only get what you allow.</p>{x.change && <div class="row"><button type="button" onClick={x.add}>Add by address …</button></div>}</div></Card>
    <Card title="Programs" icon="box"><p class="soft">Programs such as Jellyfin or Nextcloud aren't plugins. They run as containers.</p><div class="cards"><Link class="choice" to="/apps"><Icon name="cubes" size={24} /><span><strong>Apps</strong><small>The programs that most people begin with, set up with a few clicks.</small></span></Link><Link class="choice later" to="/apps/community"><Icon name="clock" size={24} /><span><strong>Community Applications <Tag>later</Tag></strong><small>The great list of programs from the community. What works today, and what comes later.</small></span></Link></div></Card>
    {x.windows}</>;
}

/** Plugins of the lists under Apps, Sources. */
function Listed({ x }: { x: ReturnType<typeof usePlugins> }) {
  const g = useGet<T.PluginListed[]>("/plugins/listed"), l = g.data;
  return <Card title="From your lists" icon="book"><p class="soft">From the lists of apps and plugins. Each runs in a container of its own and gets only what you agree to. <Link to="/apps/sources">The lists</Link></p><Wrong error={g.error ?? x.error} />
    {l && !l.length && <p class="small soft">None of your lists has a plugin now.</p>}
    {!!l?.length && <ul class="pluggrid">{l.map(p => <li key={p.id}><header>{p.icon ? <img class="plugpic" src={`/api/v1/plugins/listed/${encodeURIComponent(p.id)}/icon`} alt="" width={30} height={30} /> : <Icon name="cubes" size={30} thick={1.4} />}<h3>{p.plugin.name}</h3>{p.have && <Tag kind="good">installed</Tag>}</header>
      <p>{p.plugin.about}</p><p class="small soft">{p.plugin.version} · by {p.plugin.author}</p>
      <footer>{p.have ? <Link class="button" to={"/plugins/" + p.plugin.id}>Settings</Link> : x.change ? <button type="button" class="main" disabled={x.busy} onClick={() => x.get(p.id)}>Install …<span class="unseen"> {p.plugin.name}</span></button> : null}{p.plugin.home && <a class="button quiet" href={p.plugin.home} target="_blank" rel="noreferrer">Its home page</a>}</footer></li>)}</ul>}</Card>;
}

/** The page of one plugin. */
function One({ id, me }: Page & { id: string }) {
  const x = usePlugins(me), p = x.g.data?.find(q => q.plugin.id === id), b = x.box(id);
  if (!p) return x.g.data ? <Note kind="warn">There is no such plugin. <Link to="/plugins">All plugins</Link></Note> : <Wrong error={x.g.error} />;
  const q = p.plugin;
  return <><Wrong error={x.d.error} />{p.wrong && <Note kind="bad">{sentence(p.wrong)}</Note>}{p.newer && <Note>Version {p.newer} is available.{p.asks && " It wants more than the present one."}</Note>}
    <Card title={q.name} icon="cubes" right={b && <State of={b.state} />}><div class="stack"><p>{q.about}</p>{b?.why && <p class="warn">{sentence(b.why)}</p>}
      <dl class="plugfacts"><dt>Version</dt><dd>{q.version}</dd><dt>Author</dt><dd>{q.author}</dd><dt>Installed</dt><dd>{ago(p.added)}</dd><dt>Container</dt><dd class="mono">{q.image}</dd>{q.needs.folders?.map(f => <><dt>{sentence(f.why).replace(/\.$/, "")}</dt><dd class="mono">{p.folders[f.inside] || "–"} <span class="soft">{f.write ? "may change it" : "only reads it"}</span></dd></>)}</dl>
      <div class="row">{b?.page && b.state === "running" && <a class="button main" href={b.page} target="_blank" rel="noreferrer">Open what it shows</a>}{x.change && <>{p.newer && <button disabled={x.d.busy} onClick={() => x.update(p)}>Update …</button>}</>}{q.home && <a class="button" href={q.home} target="_blank" rel="noreferrer">Its home page</a>}{x.change && <button class="danger" onClick={() => x.remove(p)}>Remove …</button>}</div></div></Card>
    {x.change && !!q.version && <Own p={p} set={x.g.set} />}
    {p.tile && <Card title="On the dashboard" icon="board">{lines(p.tile)}</Card>}{x.windows}</>;
}

function Find({ close, look }: { close: () => void; look: (x: T.PluginLook) => Promise<void> }) {
  const [from, at] = useState(""), [text, write] = useState(""), d = useDo();
  return <Dialog title="Add a plugin" close={close} submit={() => d.go(() => look(text.trim() ? { text } : { from: from.trim() }))}><div class="stack"><Wrong error={d.error} />
    <Field label="Address of its description" help="A .toml address from its author. You see what it wants before installing."><Text value={from} set={at} placeholder="https://" autofocus disabled={!!text.trim()} /></Field>
    <details><summary>Paste the description instead</summary><textarea rows={10} class="mono" aria-label="Description" value={text} onInput={e => write(e.currentTarget.value)} /></details>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !from.trim() && !text.trim()}>Show it</button></footer></div></Dialog>;
}

type Answers = { folders: Record<string, string>; values: Record<string, string>; port: number };
const begin = (p: T.PluginSeen | T.PluginOffer["plugin"]): Answers => ({ folders: p.folders ?? {}, values: p.values ?? {}, port: p.plugin.page ? p.port || p.plugin.page : 0 });

/** The folders, values and port that a plugin asks for. */
function Asked({ p, x, known, put }: { p: T.PluginSeen["plugin"]; x: Answers; known?: T.PluginSeen; put: (y: Partial<Answers>) => void }) {
  const value = (a: T.PluginAsk) => x.values[a.key] ?? a.usual ?? "", say = (k: string, v: string) => put({ values: { ...x.values, [k]: v } }), kept = (k: string) => known?.secret?.includes(k);
  return <>
    {p.needs.folders?.map(f => <Folder key={f.inside} label={`Folder: ${f.why}`} help={f.write ? "It may change and delete files there." : "It can only read there."} value={x.folders[f.inside] ?? ""} set={v => put({ folders: { ...x.folders, [f.inside]: v } })} of="plugins" required />)}
    {p.settings?.map(a => <Field key={a.key} label={a.title + (a.must ? "" : " (can be empty)")} help={a.help}>{a.kind === "yes" ? <Select value={value(a) || "no"} set={v => say(a.key, v)} of={[["yes", "Yes"], ["no", "No"]]} /> : a.kind === "choice" ? <Select value={value(a)} set={v => say(a.key, v)} of={[...(value(a) ? [] : [""]), ...(a.of ?? [])]} /> : <Text type={a.kind === "secret" ? "password" : a.kind === "number" ? "number" : "text"} autocomplete="off" value={value(a)} set={v => say(a.key, v)} placeholder={kept(a.key) ? "stays as it is" : ""} required={a.must && !kept(a.key)} />}</Field>)}
    {!!p.page && <Field label="Port for its own page"><input type="number" class="short" min={1} max={65535} value={x.port} onInput={e => put({ port: +e.currentTarget.value })} /></Field>}
  </>;
}

/** The settings of an installed plugin, on its page. */
function Own({ p, set }: { p: T.PluginSeen; set: (l: T.PluginSeen[]) => void }) {
  const [mine, put] = useState<Answers>(), [saved, mark] = useState(false), d = useDo(), q = p.plugin, x = mine ?? begin(p), was = begin(p);
  if (!q.settings?.length && !q.needs.folders?.length && !q.page) return <Card title="Settings" icon="gear"><p class="soft">This plugin has nothing to set.</p></Card>;
  const changes = [JSON.stringify(x.folders) !== JSON.stringify(was.folders) && "Folders", JSON.stringify(x.values) !== JSON.stringify(was.values) && "Settings", x.port !== was.port && "Port"].filter(Boolean) as string[];
  return <><Card title="Settings" icon="gear"><div class="stack"><Asked p={q} x={x} known={p} put={y => { put({ ...x, ...y }); mark(false); }} /></div></Card>
    <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => put(undefined)} save={() => d.go(async () => { set(await call<T.PluginSeen[]>("PUT", "/plugins", { plugin: q, from: p.from, ...x, added: p.added })); put(undefined); mark(true); })} /></>;
}

function Agree({ offer, known, close, done }: { offer: T.PluginOffer; known?: T.PluginSeen; close: () => void; done: (l: T.PluginSeen[]) => void }) {
  const p = offer.plugin.plugin, wants = offer.plain.length + offer.grave.length > 0, d = useDo(), [sure, agree] = useState(!wants);
  const [x, set] = useState(() => begin(offer.plugin));
  return <Dialog wide title={wants ? `${offer.was ? "Update" : "Install"} ${p.name} ${p.version}?` : p.name} close={close} submit={() => d.go(async () => done(await call<T.PluginSeen[]>("PUT", "/plugins", { plugin: p, from: offer.plugin.from, ...x, added: offer.plugin.added })))}><div class="stack"><Wrong error={d.error} />
    {wants && <><p>{p.about}</p><p class="small soft">From {p.author}. Its container: <span class="mono">{p.image}</span></p>
      {offer.grave.length > 0 && <Note kind="bad"><strong>Only agree if you trust its author:</strong><ul>{offer.grave.map(s => <li key={s}>{sentence(s)}</li>)}</ul></Note>}
      {offer.plain.length > 0 && <div><strong>What it wants</strong><ul>{offer.plain.map(s => <li key={s}>{sentence(s)}</li>)}</ul></div>}</>}
    <Asked p={p} x={x} known={known} put={y => set({ ...x, ...y })} />
    {wants && <Check on={sure} set={agree}>I agree to this</Check>}
    <footer><button type="button" onClick={close}>Cancel</button><button class={offer.grave.length ? "danger" : "main"} disabled={d.busy || !sure}>{wants ? offer.was ? "Update" : "Install" : "Save"}</button></footer></div></Dialog>;
}

/** What a plugin shows on the dashboard. */
export const lines = (t: T.PluginTile) => <><dl class="plugfacts small">{t.lines.map(l => <><dt>{l.name}</dt><dd class={l.kind}>{l.value}{l.percent !== undefined && <Meter part={l.percent} label={l.name} />}</dd></>)}</dl>{t.note && <p class="small soft">{t.note}</p>}<p class="small soft">{ago(t.at)}</p></>;
