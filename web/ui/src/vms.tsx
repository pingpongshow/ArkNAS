// Virtual machines: which page it is, the list, and the window with a machine's screen.
import type { Page } from "./main";
import type RFB from "@novnc/novnc";
import { Fragment } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import { Icon } from "./icons";
import { useTrial } from "./trial";
import type * as T from "./types";
import { type Choosable, Dialog, Field, go, Link, Menu, Meter, Note, Sure, Text, useDo, Wrong } from "./ui";
import { type Acts, Turn, useActs } from "./vmacts";
import { Make, Ways } from "./vmadd";
import { One } from "./vmone";
import { address, Agent, at, coresOf, Is, off, page, Sign, size, tail, Traffic, Use, Works } from "./vmparts";
export { MachineSettings } from "./vmset";

export function VMs(p: Page) {
  const [a, b] = p.path;
  if (a === "new") return <Make {...p} />;
  if (a === "machine" && b) return <One key={b} id={b} {...p} />;
  return <List {...p} />;
}

function List(p: Page) {
  const { me } = p, v = useGet<T.VmView>("/vms", 3), d = useDo(), [open, show] = useState<string[]>([]), [ask, about] = useState<"start" | "stop">(), trying = useTrial()?.on;
  const change = me.can.includes("vms:change"), x = v.data, runs = x?.state === "running", a = useActs(me, runs, v.again);
  if (!x) return <Wrong error={v.error} />;
  const l = x.machines, idle = l.filter(m => off(m) && !m.busy), busy = l.filter(m => m.state === "running"), all = (what: string) => async () => { await call("POST", "/vms/all/" + what); v.again(); };
  const add = change && runs && <Link class="button main iconed" to="/vms/new"><Icon name="add" size={18} thick={2.2} />Add</Link>;
  const more: Choosable[] = [change && runs && idle.length > 0 && ["Start all …", () => about("start"), "start"], change && runs && busy.length > 0 && ["Shut down all …", () => about("stop"), "stop"], "-", ["Settings", () => go("/settings/vms"), "gear"]];
  return <div class="vmlist">
    <div class="head"><h1>Virtual machines</h1><div class="right"><Menu label="For all machines" dots quiet items={more} />{add}</div></div>
    <Wrong error={v.error ?? a.error ?? d.error} />{a.also}
    {trying && <Note>Virtual machines aren't part of the trial. You can use them once you keep using ArkNAS.</Note>}
    {x.state === "off" && !trying && <Note>Virtual machines are switched off. <Link to="/settings/vms">Choose a pool and switch them on</Link></Note>}
    {x.state === "waiting" && <Note kind="warn">They can't run yet. {x.why && sentence(x.why)}</Note>}{x.state === "starting" && <Note>The service for virtual machines is starting …</Note>}
    {x.state === "failed" && <Note kind="bad">Virtual machines can't run. {x.why && sentence(x.why)}</Note>}
    {x.hold && <Note kind="warn">No machine starts by itself for now. <Link to="/settings/vms">Change that in the settings</Link></Note>}
    {x.notes.map(n => <Note key={n} kind="warn">{sentence(n)}</Note>)}
    <Works kind="vm disk" done={v.again} />
    {!l.length ? <div class="card"><div class="welcome"><Icon name="screens" size={44} thick={1.4} /><h2>There is no machine yet</h2><p>A virtual machine is a whole computer inside this one, with its own system, such as Windows or Linux.</p></div>{change && runs && <div class="in"><Ways me={me} /></div>}</div> :
      <div class="card"><div class="over"><table class="vmtable"><thead><tr><th>Name</th><th>Usage now</th><th>Disks and network now</th><th>Address</th><th>Disks</th><th>Starts itself</th><th /></tr></thead><tbody>{l.map(m => { const out = open.includes(m.id), flip = () => show(out ? open.filter(i => i !== m.id) : [...open, m.id]); return <Fragment key={m.id}>
        <tr class={"vmrow" + (out ? " out" : "")}>
          <td class="vmname"><div class="row top"><Menu label={`What can be done with ${m.name}`} face={<Sign of={m.system} os={m.os} />} items={a.menu(m, true)} /><div><Link to={"/vms/machine/" + m.id}><strong>{m.name}</strong></Link><div class="row vmstate"><Is m={m} /><button type="button" class="link small" aria-expanded={out} onClick={flip}><Icon name={out ? "down" : "right"} size={14} thick={2.2} />{out ? "Less" : "Details"}</button></div><Says m={m} /></div></div></td>
          <td data-label="Usage now"><Use m={m} /><div class="small soft num">{m.cpus === 1 ? "1 processor" : `${m.cpus} processors`}, {size(m.memory_mb)}</div></td>
          <td data-label="Disks and network now"><Traffic m={m} /></td>
          <td data-label="Address" class="small"><Address m={m} /></td>
          <td data-label="Disks" class="small num">{m.disks.length ? m.disks.map(f => <div key={f.file} title={f.file}>{f.bytes ? <>{bytes(f.used_bytes)} of {bytes(f.bytes)}<Meter part={100 * f.used_bytes / f.bytes} label={`Used of ${tail(f.file)}`} /></> : tail(f.file)}</div>) : <span class="soft">none</span>}</td>
          <td data-label="Starts itself"><input type="checkbox" aria-label={`${m.name} starts with the server`} checked={m.start} disabled={!change || d.busy} onChange={() => d.go(async () => { await call("PUT", at(m.id, "/start"), { start: !m.start, order: m.order, wait_seconds: m.wait_seconds }); v.again(); })} /></td>
          <td class="act"><div class="row">{change && m.screen && !off(m) && <button type="button" aria-label={`Screen of ${m.name}`} onClick={() => a.show(m)}>Screen</button>}{change && runs && <Turn m={m} a={a} />}</div></td></tr>
        {out && <tr class="vmmore"><td colSpan={7}><Inside m={m} a={a} change={change && !!runs} /></td></tr>}</Fragment>; })}</tbody></table></div></div>}
    {ask === "start" && <Sure title={idle.length === 1 ? "Start 1 machine?" : `Start ${idle.length} machines?`} yes="Start all" close={() => about(undefined)} go={all("start")}><p>{idle.map(m => m.name).join(", ")}</p><p>They start one after the other, in their order.</p></Sure>}
    {ask === "stop" && <Sure title={busy.length === 1 ? "Shut down 1 machine?" : `Shut down ${busy.length} machines?`} yes="Shut down all" close={() => about(undefined)} go={all("stop")}><p>{busy.map(m => m.name).join(", ")}</p><p>The system in each is asked to shut down. Programs in it can refuse that.</p></Sure>}
  </div>;
}

/** What one has to know about a machine besides its state. */
export const Says = ({ m }: { m: T.VmSeen }) => <>{m.comment && <div class="small soft">{m.comment}</div>}{m.why && <div class="small warn">{sentence(m.why)}</div>}{m.failed && <div class="small bad">{sentence(m.failed)}</div>}{m.changed && <div class="small soft">Your changes count from its next start.</div>}</>;

/** Where a machine is in the network, with its own page if it has one. */
function Address({ m }: { m: T.VmSeen }) {
  const a = address(m), web = page(m), n = m.networks.flatMap(c => c.addresses).length;
  if (off(m)) return <span class="soft">–</span>;
  if (!a) return <span class="soft">{m.networks.length ? "not known" : "no network"}</span>;
  return <>{web ? <a href={web} target="_blank" rel="noopener" class="num">{a}</a> : <span class="num">{a}</span>}{n > 1 && <span class="soft"> and {n - 1} more</span>}{m.addresses_from === "seen" && <div class="soft">seen in the network</div>}</>;
}

/** The details below a line: disks, discs, network cards, snapshots and devices. */
function Inside({ m, a, change }: { m: T.VmSeen; a: Acts; change: boolean }) {
  const disks = m.drives.filter(x => x.kind === "disk"), discs = m.drives.filter(x => x.kind === "disc");
  return <div class="vminside"><Drives m={m} a={a} change={change} disks={disks} discs={discs} /><Cards m={m} />
    <section><h3>Also</h3><dl><dt>Snapshots</dt><dd><Link to={"/vms/machine/" + m.id}>{m.snapshots === 0 ? "none" : m.snapshots === 1 ? "1 snapshot" : `${m.snapshots} snapshots`}</Link></dd><dt>Devices of the server</dt><dd>{m.own.length + m.plugged.length ? m.own.length + m.plugged.length : "none"}</dd>
      <dt>Processor cores</dt><dd><Link to={"/settings/cores#vm:" + m.id}>{coresOf(m.pinned)}</Link></dd>{m.folders.length > 0 && <><dt>Folders of the server</dt><dd class="mono small">{m.folders.join(", ")}</dd></>}{m.outside_port && <><dt>VNC</dt><dd class="num">{`port ${m.outside_port}`}</dd></>}</dl></section></div>;
}

const buses: Record<string, string> = { virtio: "virtio", sata: "SATA", ide: "IDE", usb: "USB", scsi: "SCSI" };
export function Drives({ m, a, change, disks, discs }: { m: T.VmSeen; a: Acts; change: boolean; disks: T.VmDrive[]; discs: T.VmDrive[] }) {
  const d = useDo();
  return <section><h3>Disks and discs</h3><Wrong error={d.error} />{!m.drives.length && <p class="soft">It has none.</p>}<ul class="vmdrives">{disks.map(x => <li key={x.target}><Icon name="disk" size={18} /><div><div class="num">{x.bytes ? x.used_bytes !== undefined && x.file.startsWith("/mnt/") ? `${bytes(x.used_bytes)} of ${bytes(x.bytes)} used` : bytes(x.bytes) : "not there now"} <span class="soft">{buses[x.bus] ?? x.bus}, {x.format}</span></div><div class="mono small soft wraps">{x.file}</div></div>{change && !!x.bytes && x.file.startsWith("/mnt/") && m.state !== "saved" && <button type="button" onClick={() => a.ask("grow", m, x.target)}>Make larger …</button>}</li>)}
    {discs.map(x => <li key={x.target}><Icon name="disc" size={18} /><div>{x.file ? <><div>{tail(x.file)}</div><div class="mono small soft wraps">{x.file}</div></> : <span class="soft">Disc drive, empty</span>}</div>{change && m.state !== "saved" && <span class="row">{x.file && <button type="button" disabled={d.busy} aria-label={`Eject ${tail(x.file)}`} onClick={() => d.go(async () => { await call("POST", at(m.id, "/disc"), { target: x.target, file: "" }); a.again(); })}>Eject</button>}<button type="button" onClick={() => a.ask("disc", m, x.target)}>{x.file ? "Put in another …" : "Put in a disc …"}</button></span>}</li>)}</ul></section>;
}

export const net = (to: string) => to === "virbr0" ? "the server's own network" : to === "virbr1" ? "only among machines" : to.replace("direct:", "");
export function Cards({ m }: { m: T.VmSeen }) {
  const none = !off(m) && m.networks.length > 0 && !m.networks.some(n => n.addresses.length);
  return <section><h3>Network cards</h3>{!m.networks.length && <p class="soft">It has none.</p>}<ul class="vmdrives">{m.networks.map(n => <li key={n.mac}><Icon name="tree" size={18} /><div>{n.addresses.length ? n.addresses.map(i => <div key={i} class="num wraps">{i}</div>) : <span class="soft">{off(m) ? "The machine is off." : "No address known"}</span>}<div class="small soft">{net(n.to)}, {n.model}, <span class="mono">{n.mac}</span></div></div></li>)}</ul>
    {m.addresses_from === "seen" && <p class="small soft">The server saw these addresses in the network. Some may be old. <Agent m={m} /></p>}{none && <p class="small soft"><Agent m={m} /></p>}</section>;
}

/** What is in the window of a machine's picture. */
export function Screen({ id }: { id: string }) {
  const box = useRef<HTMLDivElement>(null), con = useRef<RFB>(), v = useGet<T.VmView>("/vms", 5), [state, be] = useState<"" | "on" | "off">(""), [again, retry] = useState(0), [pass, ask] = useState(false), [word, type] = useState(""), m = v.data?.machines.find(q => q.id === id), d = useDo(), [paste, put] = useState<string>();
  useEffect(() => { document.title = m?.name ?? "Screen"; }, [m?.name]);
  useEffect(() => {
    let end = false; be("");
    import("@novnc/novnc").then(({ default: Viewer }) => {
      if (end || !box.current) return;
      const r = new Viewer(box.current, `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/v1${at(id, "/screen")}`, { wsProtocols: ["binary"] });
      r.scaleViewport = true; r.background = "transparent"; con.current = r;
      r.addEventListener("connect", () => { be("on"); r.focus(); }); r.addEventListener("disconnect", () => be("off")); r.addEventListener("credentialsrequired", () => ask(true));
      // What is copied in the machine comes to this computer, if the browser allows it.
      r.addEventListener("clipboard", e => { navigator.clipboard?.writeText((e as CustomEvent<{ text: string }>).detail.text).catch(() => {}); });
    }, () => be("off"));
    return () => { end = true; con.current?.disconnect(); con.current = undefined; };
  }, [again]);
  const start = () => d.go(async () => { await call("POST", at(id, "/start")); setTimeout(() => retry(n => n + 1), 1500); v.again(); });
  return <div class="screen"><header><strong>{m?.name ?? "Screen"}</strong>{m && <Is m={m} />}<div class="right"><button disabled={state !== "on"} onClick={() => put("")}>Paste text …</button><button disabled={state !== "on"} onClick={() => con.current?.sendCtrlAltDel()}>Ctrl + Alt + Del</button><button onClick={() => box.current?.requestFullscreen()}>Full screen</button><button onClick={() => close()}>Close</button></div></header>
    <Wrong error={d.error ?? v.error} />
    {state === "off" && <Note kind="warn">The screen isn't connected. {m && off(m) ? <>The machine doesn't run. <button type="button" disabled={d.busy} onClick={start}>{m.state === "saved" ? "Go on with it" : "Start it"}</button></> : <button type="button" onClick={() => retry(again + 1)}>Connect again</button>}</Note>}
    <div class="vnc" ref={box} />
    {paste !== undefined && <Dialog title="Text for the machine" close={() => put(undefined)} submit={() => { con.current?.clipboardPasteFrom(paste); put(undefined); con.current?.focus(); }}><Field label="Text" help="Goes to the VM's clipboard. Needs “Copy and paste” on."><textarea rows={5} value={paste} autofocus onInput={e => put(e.currentTarget.value)} /></Field><footer><button type="button" onClick={() => put(undefined)}>Cancel</button><button class="main" disabled={!paste}>Hand it over</button></footer></Dialog>}
    {pass && <Dialog title="The screen has a password" close={() => ask(false)} submit={() => { con.current?.sendCredentials({ password: word }); ask(false); }}><Field label="Password"><Text type="password" value={word} set={type} autocomplete="off" /></Field><footer><button class="main">Connect</button></footer></Dialog>}</div>;
}
