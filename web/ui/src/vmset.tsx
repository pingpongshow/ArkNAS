// The settings of all machines. They're a page of the settings.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import { Folder } from "./fields";
import { Icon } from "./icons";
import { logs } from "./notices";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, Link, Note, SaveBar, Select, State, Tag, useDo, Wrong } from "./ui";
import { Help, off, tail, Works } from "./vmparts";
import { word } from "./words";

const says: Record<string, string> = { off: word("switched off"), waiting: word("waiting"), starting: word("starting"), running: word("running"), failed: word("doesn't work") };
const named: [string, (keyof T.VmService)[]][] = [[word("on or off"), ["enabled", "pool"]], [word("folders"), ["folder", "discs"]], [word("network"), ["network"]], [word("drivers"), ["drivers"]], [word("shutting down"), ["end", "stop_seconds"]], [word("starting"), ["hold"]]];

export function MachineSettings({ me, pools }: Page) {
  const g = useGet<T.VmService>("/vms/settings"), v = useGet<T.VmView>("/vms", 5), sys = useGet<T.System>("/system", 10), [mine, set] = useState<Partial<T.VmService>>({}), [saved, mark] = useState(false), d = useDo();
  if (!g.data) return <Wrong error={g.error} />;
  const was = g.data, x = { ...was, ...mine }, change = me.can.includes("vms:change"), put = (y: Partial<T.VmService>) => { set({ ...mine, ...y }); mark(false); }, open = (pools ?? []).filter(p => p.state === "open" && p.known).map(p => p.name);
  const l = v.data?.machines ?? [], up = l.filter(m => !off(m)), used = up.reduce((n, m) => n + (m.use?.memory_bytes ?? 0), 0), given = l.filter(m => m.own.some(i => i.includes("."))), changes = named.filter(([, ks]) => ks.some(k => x[k] !== was[k])).map(n => n[0]);
  const save = () => d.go(async () => { g.set(await call<T.VmService>("PUT", "/vms/settings", x)); set({}); mark(true); v.again(); });
  const nets: [string, string][] = [["virbr0", "the server's own network (NAT)"], ["virbr1", "only among machines and the server"], ...(sys.data?.networks ?? []).filter(n => !/^(virbr|docker|veth|vnet|br-|lo$|macv|tun|wg|tailscale)/.test(n.name)).map((n): [string, string] => [/^br/.test(n.name) ? n.name : "direct:" + n.name, `your network, over ${n.name}`])];
  return <form onSubmit={e => { e.preventDefault(); save(); }}><fieldset disabled={!change}>
    <Card title="State" icon="screens" right={v.data && <State of={v.data.state === "off" ? "stopped" : v.data.state} text={says[v.data.state] ?? v.data.state} />}><div class="stack">{v.data?.why && <Note kind="warn">{sentence(v.data.why)}</Note>}
      <dl class="facts vmfacts"><div><dt>Machines</dt><dd>{v.data ? l.length ? `${up.length} of ${l.length} running` : "none yet" : "…"}</dd></div><div><dt>Memory in use by them</dt><dd class="num">{up.length ? <>{bytes(used)}{sys.data && <span class="soft">{` of ${bytes(sys.data.memory.total)}`}</span>}</> : "none"}</dd></div>
        <div><dt>Programs</dt><dd class="num">{v.data?.qemu ? <>QEMU {v.data.qemu}<br />libvirt {v.data.libvirt}</> : <span class="soft">not started</span>}</dd></div>
        <div><dt>See also</dt><dd>{me.role === "admin" && <button type="button" class="link" onClick={() => logs("vms")}>Log of libvirt</button>}<br /><Link to="/settings/cores">CPU pinning</Link><br /><Link to="/settings/boot">Boot options</Link></dd></div></dl>
      <Check on={x.enabled} set={enabled => put({ enabled, pool: x.pool || open[0] || "" })}>Run virtual machines</Check>
      <Field label="Firmware settings and security chips are on" help={open.length || x.pool ? "They're small, but an encrypted Windows can't be opened without them. The virtual disks are separate." : "Make or open a pool first."}><Select value={x.pool} set={pool => put({ pool })} of={x.pool ? [...new Set([x.pool, ...open])] : ["", ...open]} /></Field>
      <Check on={x.hold} set={hold => put({ hold })} help="Temporarily. Each VM's setting is kept.">Don't start any machine by itself</Check></div></Card>
    <Card title="Their files"><div class="stack"><Folder label="Folder for new virtual disks" value={x.folder} set={folder => put({ folder })} of="vms" /><Folder label="Folder with discs (.iso files)" value={x.discs} set={discs => put({ discs })} of="vms" /></div></Card>
    <Card title="New machines"><div class="stack"><Field label="Usual network" help={x.network === "virbr0" ? "They reach your network and the internet. Nothing from outside reaches them." : x.network === "virbr1" ? "They reach each other and the server, and nothing else." : x.network.startsWith("direct:") ? "They get addresses from your router. The server itself can't reach them this way." : "They get addresses from your router, like computers of their own."}><Select value={x.network} set={network => put({ network })} of={nets} /></Field>
      <p class="small soft aligned">Bridges and VLANs are made on the page <Link to="/settings/net">Network</Link>.</p></div></Card>
    <Drivers x={x} put={put} change={change} />
    <Card title="When the server shuts down"><div class="stack"><Choice label="The machines" value={x.end} set={end => put({ end })} of={[["stop", "are shut down", "The system in each is asked to end, as with its own button."], ["save", "are hibernated", "Their memory is kept on the pool, which needs as much room as they use. They go on where they were at the next start."]]} />
      <p class="small soft aligned">Each machine can have its own choice in its settings, under “Starting and stopping”.</p>
      {given.length > 0 ? <Note>{given.map(m => m.name).join(", ")} {given.length === 1 ? "has a device" : "have devices"} of the server, and can't be hibernated. Such machines are always shut down.</Note> : x.end === "save" && <p class="small soft aligned">Machines with a device of the server can't be hibernated. They're always shut down.</p>}
      <Field label="Seconds to shut down" help="After that, a machine is switched off when its storage is closed or the server is."><input type="number" class="short" min={1} max={600} value={x.stop_seconds} onInput={e => put({ stop_seconds: +e.currentTarget.value })} /></Field></div></Card>
  </fieldset>{change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} save={save} undo={() => { set({}); d.clear(); }} />}</form>;
}

/** The disc with drivers that makes Windows faster in a machine. Nothing is loaded without asking. */
function Drivers({ x, put, change }: { x: T.VmService; put: (y: Partial<T.VmService>) => void; change: boolean }) {
  const g = useGet<T.VmDrivers>("/vms/drivers"), d = useDo(), [ask, about] = useState<T.VmDriver>(), [older, list] = useState<T.VmDriver[]>(), [want, choose] = useState(""), here = g.data?.here ?? [], has = (v?: string) => here.some(q => q.version === v);
  const get = (v: T.VmDriver) => d.go(async () => { await call("POST", "/vms/drivers", { version: v.version }); about(undefined); g.again(); });
  return <Card title="Drivers for Windows" right={here.length > 0 && <Tag kind="good">there</Tag>}><div class="stack"><Wrong error={g.error ?? d.error} />
    <p>The virtio-win drivers for Windows VMs.</p>
    <Works kind="vm drivers" done={g.again} />
    {here.length === 0 ? <p class="soft">There is none here yet.</p> : <Field label="New Windows machines get" help="By themselves, as a second disc."><Select value={x.drivers} set={drivers => put({ drivers })} of={[["", "the newest that is here"], ...here.map((v): [string, string] => [v.file!, v.version || tail(v.file!)])]} /></Field>}
    {here.length > 0 && <Help label="Here"><ul class="plain">{here.map(v => <li key={v.file}>{v.version || word("unknown version")} <span class="small soft">{bytes(v.bytes)}, <span class="mono wraps">{v.file}</span></span></li>)}</ul></Help>}
    {change && <div class="row beside"><button type="button" class="iconed" disabled={d.busy} onClick={() => d.go(async () => about(await call<T.VmDriver>("GET", "/vms/drivers/newest")))}><Icon name="arrive" size={17} />Get the newest …</button><button type="button" class="quiet" disabled={d.busy} onClick={() => d.go(async () => list(await call<T.VmDriver[]>("GET", "/vms/drivers/older")))}>An older one …</button></div>}
    {older && <div class="row beside"><Select aria-label="Version" value={want} set={choose} of={[["", "Choose a version"], ...older.map((v): [string, string] => [v.version, v.version])]} /><button type="button" disabled={!want || d.busy} onClick={() => d.go(async () => about((await call<T.VmDriver[]>("GET", "/vms/drivers/older?version=" + encodeURIComponent(want)))[0]))}>Look at it …</button></div>}
    {ask && <Dialog title="Drivers for Windows" close={() => about(undefined)} submit={() => get(ask)}><Wrong error={d.error} /><dl class="facts"><div><dt>Version</dt><dd class="num">{ask.version}</dd></div><div><dt>Size</dt><dd class="num">{ask.bytes ? bytes(ask.bytes) : "not known"}</dd></div></dl><p>From <span class="mono small wraps">{ask.from}</span></p>{has(ask.version) ? <Note kind="good">This version is here already.</Note> : <p>It's put into the folder with discs, {x.discs}.</p>}
      <footer><button type="button" onClick={() => about(undefined)}>Cancel</button><button class="main" disabled={d.busy || has(ask.version)}>Download it</button></footer></Dialog>}</div></Card>;
}
