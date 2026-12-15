// Docker's own settings. They're a page of the settings.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { call, capital, sentence, useGet } from "./api";
import { Place, shareOf } from "./appplace";
import { looks, swap } from "./dockerparts";
import { Space } from "./dockerimages";
import { Folder } from "./fields";
import type * as T from "./types";
import { Card, Check, Dialog, Field, Link, Note, SaveBar, says, Select, Text, useDo, Wrong } from "./ui";

const num = (a: string) => { const p = a.split(".").map(Number); return p.length === 4 && p.every(n => n >= 0 && n < 256) ? ((p[0]! << 24 | p[1]! << 16 | p[2]! << 8 | p[3]!) >>> 0) : undefined; };
const name = (n: number) => [24, 16, 8, 0].map(s => n >>> s & 255).join(".");
/** The first and the last address of "192.168.1.208/28". */
export function ends(cidr = ""): [number, number] | undefined {
  const [a, b] = cidr.split("/"), n = num(a ?? ""), bits = +(b ?? "");
  if (n === undefined || !b || !(bits >= 0 && bits <= 32)) return;
  const size = 2 ** (32 - bits), first = Math.floor(n / size) * size;
  return [first, first + size - 1];
}
const span = (cidr?: string) => { const e = ends(cidr); return e ? `${name(e[0])} to ${name(e[1])}` : cidr ?? ""; };

/** What could go wrong with a network at home. */
function Clash({ of: n, lan }: { of: T.DockerNetwork; lan?: T.DockerOffer }) {
  const e = ends(n.range ?? n.subnet);
  if (!lan || !e || n.driver === "bridge") return null;
  const own = num(lan.address.split("/")[0]!), there = [...lan.near, ...(lan.gateway ? [lan.gateway] : [])].filter(a => { const x = num(a); return x !== undefined && x >= e[0] && x <= e[1]; });
  if (!n.range) return <Note kind="warn">Limit the range so Docker doesn't hand out addresses your router uses.</Note>;
  if (own !== undefined && own >= e[0] && own <= e[1]) return <Note kind="bad">The server's own address is among those that Docker would give out.</Note>;
  if (there.length) return <Note kind="warn">Other devices use {there.slice(0, 4).join(", ")} now, which {there.length === 1 ? "is" : "are"} among the addresses that Docker would give out. Choose another part.</Note>;
  return lan.router ? <p class="small soft">Your router gives out addresses in this network too. Set it so that it leaves out {span(n.range)}. Otherwise two devices can get the same one.</p> : null;
}

export function DockerSettings({ me, pools }: Page) {
  const g = useGet<T.DockerDaemon>("/docker/settings"), v = useGet<T.DockerView>("/docker", 5), about = useGet<T.DockerAbout>("/docker/about", 30), on = v.data?.state === "running", space = useGet<T.DockerSpace>(on ? "/docker/space" : null), lans = useGet<T.DockerOffer[]>("/docker/offers"), sys = useGet<T.System>("/system");
  const [mine, set] = useState<Partial<T.DockerDaemon>>({}), [saved, mark] = useState(false), [sure, ask] = useState(false), d = useDo();
  useEffect(() => { if (g.data && location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView(); }, [!!g.data]);
  if (!g.data) return <Wrong error={g.error} />;
  const was = g.data, x = { ...was, ...mine }, change = me.can.includes("docker:change"), put = (y: Partial<T.DockerDaemon>) => { set({ ...mine, ...y }); mark(false); }, open = (pools ?? []).filter(p => p.state === "open" && p.known).map(p => p.name), pool = pools?.find(p => p.name === was.pool);
  const names: Record<string, string> = { enabled: "on or off", pool: "pool", log_mb: "log", stop_seconds: "time to end", check_updates: "look for updates", updates: "updates", networks: "networks", processes: "processes", reach: "reach each other", appdata: "place for programs", versions: "earlier versions", build: "Dockerfiles" };
  const changes = (Object.keys(mine) as (keyof T.DockerDaemon)[]).filter(k => JSON.stringify(mine[k]) !== JSON.stringify(was[k])).map(k => names[k] ?? k);
  const again = was.enabled && on && (!x.enabled || x.pool !== was.pool || x.log_mb !== was.log_mb || x.stop_seconds !== was.stop_seconds), runs = v.data?.apps.filter(a => a.state === "running").length ?? 0;
  const save = () => d.go(async () => { g.set(await call<T.DockerDaemon>("PUT", "/docker/settings", x)); set({}); mark(true); ask(false); v.again(); lans.again(); about.again(); });
  const net = (i: number, y: Partial<T.DockerNetwork>) => put({ networks: swap(x.networks, i, { ...x.networks[i]!, ...y }) }), lan = (n: T.DockerNetwork) => lans.data?.find(l => l.name === n.parent), at = (n: T.DockerNetwork, o: T.DockerOffer) => n.parent === o.name;
  const few = (k: "log_mb" | "stop_seconds" | "processes" | "versions", min: number, max?: number) => <input type="number" class="short" min={min} max={max} required value={x[k]} onInput={e => put({ [k]: +e.currentTarget.value })} />;
  return <form onSubmit={e => { e.preventDefault(); again ? ask(true) : save(); }}><fieldset disabled={!change} class="plain">
    <div class="stats"><div><span>Docker</span><strong class={looks[v.data?.state ?? ""]}>{v.data ? capital(says(v.data.state)) : "…"}</strong><small>{about.data?.version ? `Version ${about.data.version}` : v.data?.state === "off" ? "Switch it on below" : ""}</small></div>
      <div><span>Its files are on</span><strong>{was.pool || "–"}</strong><small>{pool ? <>{pool.filesystem}{pool.drives.length > 1 && `, ${pool.drives.length} drives`}</> : was.pool ? "This pool isn't open" : "No pool is chosen"}</small></div>
      <div><span>Containers</span><strong>{v.data?.apps.length ?? "…"}</strong><small>{runs} started. <Link to="/docker">Show them</Link></small></div></div>
    {on && <><Space v={space} change={change} /><p class="small more"><Link to="/docker/images">Clean up images and volumes</Link></p></>}
    {v.data?.why && <Note kind="warn">{sentence(v.data.why)}</Note>}
    <Card title="General" icon="gear"><div class="stack">
      <Check on={x.enabled} set={enabled => put({ enabled, pool: x.pool || open[0] || "" })} help="Containers start with the server, as soon as their folders are there.">Run containers</Check>
      <Field label="Log of each container, in MB" help="Older lines are dropped. Docker restarts for this.">{few("log_mb", 1)}</Field>
      <Field label="Seconds to end by themselves" help="Then containers are killed. Docker restarts for this change.">{few("stop_seconds", 1, 600)}</Field></div></Card>
    <Card title="Where files are kept" icon="folder"><div class="stack">
      <Field label="Docker's own files" help={open.length || x.pool ? "Images, and what containers store outside of your folders. An SSD is best." : "Make or open a pool first. An SSD is best."}><Select value={x.pool} set={pool => put({ pool })} of={(x.pool ? open : ["", ...open]).map((p): [string, string] => [p, p || "no pool"])} /></Field>
      {was.enabled && was.pool && x.pool !== was.pool && <Note kind="warn">All containers are made anew on the pool {x.pool}, and their images are loaded again. Their folders stay where they are. What a container stored anywhere else is left behind on {was.pool}.</Note>}
      <Folder label="The programs' own files" help="Default folder for app settings and databases. Installed apps stay where they are." value={x.appdata} set={appdata => put({ appdata })} of="docker" required /></div></Card>
    {about.data && !about.data.data && shareOf(was.appdata) && me.can.includes("shares:change") && <Place path={was.appdata} change={change} again={about.again} />}
    <Card title="Limits" icon="gauge"><div class="stack">
      <Field label="Processes of each container at most" help="0 is no limit.">{few("processes", 0, 4194304)}</Field></div></Card>
    <div id="networks"><Card title="Networks" icon="mesh" right={change && <button type="button" onClick={() => put({ networks: [...x.networks, { name: "", driver: "bridge" }] })}>Add another one</button>}><div class="stack">
      <p class="soft">Gives containers their own address on your network.</p>
      {!!lans.data?.length && <div class="cards">{lans.data.map(o => { const i = x.networks.findIndex(n => at(n, o)), y = x.networks[i] ?? o.network; return <div key={o.name} class={"choice" + (i >= 0 ? " on" : "")}><label class="check"><input type="checkbox" checked={i >= 0} onChange={e => put({ networks: e.currentTarget.checked ? [...x.networks, o.network] : x.networks.filter(n => !at(n, o)) })} /><span><strong>Addresses in the network at {o.name}</strong><small>{y.subnet}{y.gateway && `, through ${y.gateway}`}. Docker gives out {y.range ? span(y.range) : "any address"}. It's called “{y.name}”.</small></span></label></div>; })}</div>}
      {x.networks.map((n, i) => <div class="netline" key={i}><div class="line">
        <Field label="Name"><Text class="short" required value={n.name} set={name => net(i, { name })} /></Field><Field label="Kind"><Select class="short" value={n.driver} set={driver => net(i, { driver, parent: driver === "bridge" ? undefined : n.parent ?? sys.data?.networks[0]?.name })} of={[["bridge", "inside the server"], ["macvlan", "at home (macvlan)"], ["ipvlan", "at home (ipvlan)"]]} /></Field>
        {n.driver !== "bridge" && <Field label="Connection"><Select class="short" value={n.parent ?? ""} set={parent => net(i, { parent })} of={sys.data?.networks.map(q => q.name) ?? []} /></Field>}
        <Field label="Addresses"><Text class="short" value={n.subnet ?? ""} set={v => net(i, { subnet: v || undefined })} placeholder={n.driver === "bridge" ? "chosen by Docker" : "192.168.1.0/24"} /></Field>{n.driver !== "bridge" && <><Field label="Gateway"><Text class="short" value={n.gateway ?? ""} set={v => net(i, { gateway: v || undefined })} /></Field><Field label="Give out"><Text class="short" value={n.range ?? ""} set={v => net(i, { range: v || undefined })} placeholder="192.168.1.208/28" /></Field></>}
        <button type="button" class="quiet pad" onClick={() => put({ networks: swap(x.networks, i) })}>Remove</button></div>
        {n.driver === "ipvlan" && <p class="small soft">With ipvlan, containers share the server's MAC address. For Wi-Fi and some routers.</p>}<Clash of={n} lan={lan(n)} /></div>)}
      {x.networks.some(n => n.driver !== "bridge") && <Check on={x.reach} set={reach => put({ reach })} help="Otherwise containers with their own IP can't reach the server, and the other way round.">The server and containers with an address of their own may reach each other</Check>}
      <p class="small soft"><Link to="/docker/networks">All networks, and who is in them</Link></p></div></Card></div>
    <Card title="Updates" icon="arrive"><div class="stack">
      <Check on={x.check_updates} set={check_updates => put({ check_updates })} help="It only asks whether there are newer versions, and tells you.">Look for updates every day</Check>
      <Check on={x.updates.on} set={on => put({ updates: { ...x.updates, on } })} help="For containers without their own setting. If a new version fails, the old one keeps running.">Update containers without asking</Check>
      {x.updates.on && <><Field label="Time"><input type="time" class="short" required value={x.updates.at} onInput={e => put({ updates: { ...x.updates, at: e.currentTarget.value } })} /></Field><Field label="Days to wait" help="Waits until a new version is this old."><input type="number" class="short" min={0} max={90} value={x.updates.days} onInput={e => put({ updates: { ...x.updates, days: +e.currentTarget.value } })} /></Field>
        <p class="small soft indent">A new version may change its files so that the old one can't read them any more. <Link to="/docker/backup">Make backups</Link> before that time.</p></>}</div></Card>
    <Card title="Compose" icon="lines"><div class="stack">
      <p class="soft">Compose is built in. It runs groups of containers that are described in a file. <Link to="/docker/group/new">Add one</Link></p>
      <Field label="Earlier versions to keep" help="Of each file. They're on its page, where you can go back to one. 0 keeps none.">{few("versions", 0, 50)}</Field>
      <Check on={x.build} set={build => put({ build })} help="Builds images from a Dockerfile in a share. Whoever can write there decides what runs.">Files may make programs from a Dockerfile</Check></div></Card>
    {again && <Note kind="warn">Docker has to {x.enabled ? "restart" : "stop"} for this. {runs === 1 ? "The container that runs stops" : `The ${runs} containers that run stop`}{x.enabled ? " for a moment, and start again" : ""}.</Note>}
    {change ? <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => set({})} save={() => again ? ask(true) : save()} /> : <Wrong error={d.error} />}
  </fieldset>
    {sure && <Dialog title={x.enabled ? "Restart Docker now?" : "Switch Docker off?"} close={() => ask(false)} submit={save}><Wrong error={d.error} /><p>{runs === 1 ? "1 container runs now. It stops" : `${runs} containers run now. They stop`}{x.enabled ? " for a moment, and start again by themselves when Docker runs." : ", and stay off until you switch Docker on again."}</p>{x.pool !== was.pool && x.enabled && <p>On the new pool, all images are loaded again, which can take a while.</p>}<footer><button type="button" onClick={() => ask(false)}>Cancel</button><button class={x.enabled ? "main" : "danger"} disabled={d.busy}>{x.enabled ? "Save and restart" : "Switch it off"}</button></footer></Dialog>}
  </form>;
}
