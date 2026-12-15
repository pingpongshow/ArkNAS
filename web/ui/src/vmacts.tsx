// What can be done with a machine, in the list and on its own page: the menu, and the questions that belong to it.
import { useState } from "preact/hooks";
import { bytes, call, type Refused, sentence, useGet } from "./api";
import type * as T from "./types";
import { type Choosable, Check, Dialog, Field, go, Link, Note, Sure, Text, useDo, Wrong } from "./ui";
import { Amount, at, File, give, off, page, room, tail } from "./vmparts";

/** A machine's picture gets a window of its own, so that it stays open beside these pages. */
export const popUp = (id: string) => { const w = open("/screen/" + encodeURIComponent(id), "arknas-" + id, "popup,width=1120,height=800"); w?.focus(); return !!w; };
export const Blocked = ({ id, done }: { id: string; done: () => void }) => <Note kind="warn">Your browser didn't allow a new window. <a href={"/screen/" + encodeURIComponent(id)} target="_blank" onClick={done}>Open the screen in a tab</a>, or allow windows for this server.</Note>;

type What = "end" | "reset" | "remove" | "vnc" | "viewer" | "log" | "copy" | "template" | "snapshot" | "forget" | "disc" | "grow";
interface Asked { what: What; m: T.VmSeen; target?: string }
export interface Acts { again: () => void; busy: boolean; error?: Error; act: (m: T.VmSeen, what: string) => void; ask: (what: What, m: T.VmSeen, target?: string) => void; show: (m: T.VmSeen) => void; menu: (m: T.VmSeen, inList?: boolean) => Choosable[]; also: preact.JSX.Element }

/** Everything that one can do with machines. “also” has to stand somewhere on the page: it holds the questions. */
export function useActs(me: T.Me, runs: boolean, again: () => void): Acts {
  const d = useDo(), [q, set] = useState<Asked>(), [blocked, block] = useState(""), change = me.can.includes("vms:change"), close = () => set(undefined);
  const act = (m: T.VmSeen, what: string) => { d.go(async () => { await call("POST", at(m.id, "/" + what)); again(); }); };
  const ask = (what: What, m: T.VmSeen, target?: string) => set({ what, m, target }), show = (m: T.VmSeen) => block(popUp(m.id) ? "" : m.id);
  const post = (m: T.VmSeen, what: string) => async () => { await call("POST", at(m.id, "/" + what)); again(); };
  const menu = (m: T.VmSeen, inList?: boolean): Choosable[] => {
    const web = page(m), on = change && runs && !m.busy, is = m.state, up = is === "running";
    return [
      change && m.screen && !off(m) && ["Screen", () => show(m), "screens"], web && ["Web page", () => { open(web, "_blank", "noopener"); }, "globe"],
      change && m.screen && !off(m) && ["Remote Viewer …", () => ask("viewer", m), "eye"], m.desktop && ["Remote Desktop", () => desktop(m), "windows"], "-",
      on && is === "stopped" && ["Start", () => act(m, "start"), "start"], on && is === "waiting" && ["Start", () => act(m, "start"), "start"], on && is === "saved" && ["Go on", () => act(m, "start"), "start"], on && is === "paused" && ["Go on", () => act(m, "resume"), "start"],
      on && up && ["Shut down", () => act(m, "stop"), "stop"], on && up && ["Restart", () => act(m, "restart"), "restart"], on && up && ["Pause", () => act(m, "pause"), "clock"], on && (up || is === "paused") && !m.no_save && ["Hibernate", () => act(m, "save"), "archive"],
      on && up && ["Press the reset button …", () => ask("reset", m), "history"], on && !off(m) && ["Switch off …", () => ask("end", m), "power"], on && is === "saved" && ["Forget its kept state …", () => ask("forget", m), "power"], "-",
      inList && [change ? "Edit" : "Show", () => go("/vms/machine/" + m.id), "note"], on && is === "stopped" && ["Copy …", () => ask("copy", m), "copy"], on && is !== "saved" && ["Make a snapshot …", () => ask("snapshot", m), "camera"], change && ["Keep as a template …", () => ask("template", m), "tag"], ["Log", () => ask("log", m), "lines"], "-",
      on && is === "stopped" && ["Remove …", () => ask("remove", m), "trash"],
    ];
  };
  const m = q?.m;
  const also = <>{blocked && <Blocked id={blocked} done={() => block("")} />}
    {m && q.what === "end" && <Sure title={`Switch ${m.name} off at once?`} yes="Switch it off" danger close={close} go={post(m, "end")}><p>This is like pulling the plug. What its programs haven't saved is lost, and its files may be damaged.</p></Sure>}
    {m && q.what === "reset" && <Sure title={`Reset ${m.name}?`} yes="Reset it" danger close={close} go={post(m, "reset")}><p>It starts again at once, without shutting down first. What its programs haven't saved is lost.</p></Sure>}
    {m && q.what === "forget" && <Sure title={`Forget what ${m.name} was doing?`} yes="Forget it" danger close={close} go={post(m, "forget")}><p>It's hibernated. Without its kept state it starts anew the next time, as after a power cut. What its programs hadn't saved is lost.</p></Sure>}
    {m && q.what === "remove" && <Remove m={m} close={close} done={() => { again(); go("/vms"); }} />}
    {m && q.what === "vnc" && <Outside m={m} close={close} done={again} />}
    {m && q.what === "viewer" && <Viewer m={m} close={close} done={again} />}
    {m && q.what === "log" && <Said m={m} close={close} />}
    {m && q.what === "copy" && <Copy m={m} close={close} done={again} />}
    {m && q.what === "template" && <Keep m={m} close={close} />}
    {m && q.what === "snapshot" && <Snap m={m} close={close} done={again} />}
    {m && q.what === "disc" && <Disc me={me} m={m} target={q.target!} close={close} done={again} />}
    {m && q.what === "grow" && <Grow m={m} target={q.target!} close={close} done={again} />}</>;
  return { again, busy: d.busy, error: d.error, act, ask, show, menu, also };
}

/** What one does most often with a machine. */
export const Turn = ({ m, a }: { m: T.VmSeen; a: Acts }) => { const busy = a.busy || !!m.busy;
  return off(m) ? <button type="button" disabled={busy} aria-label={m.state === "saved" ? `Go on with ${m.name}` : `Start ${m.name}`} onClick={() => a.act(m, "start")}>{m.state === "saved" ? "Go on" : "Start"}</button>
    : m.state === "paused" ? <button type="button" disabled={busy} aria-label={`Go on with ${m.name}`} onClick={() => a.act(m, "resume")}>Go on</button> : m.state === "running" ? <button type="button" disabled={busy} aria-label={`Shut down ${m.name}`} onClick={() => a.act(m, "stop")}>Shut down</button> : null; };

const plain = (name: string) => name.replace(/[^\p{L}\p{N} ._()-]+/gu, "_");
/** The small file with which a computer opens Windows' own Remote Desktop. */
export const desktop = (m: T.VmSeen) => give(plain(m.name) + ".rdp", `full address:s:${m.desktop!.includes(":") ? `[${m.desktop}]` : m.desktop}\r\nprompt for credentials:i:1\r\nscreen mode id:i:2\r\nsmart sizing:i:1\r\nredirectclipboard:i:1\r\n`, "application/x-rdp");

/** The small file for Remote Viewer. It needs the screen to be open to other computers. */
function Viewer({ m, close, done }: { m: T.VmSeen; close: () => void; done: () => void }) {
  const g = useGet<T.VmOutside>(at(m.id, "/outside")), d = useDo(), x = g.data;
  const file = (v: T.VmOutside) => give(plain(m.name) + ".vv", `[virt-viewer]\ntype=vnc\nhost=${location.hostname.replace(/^\[|\]$/g, "")}\nport=${v.port}\npassword=${v.password}\ntitle=${m.name.replace(/[\r\n]/g, " ")}\ndelete-this-file=1\n`, "application/x-virt-viewer");
  return <Dialog title={`${m.name} in Remote Viewer`} close={close} submit={() => x && d.go(async () => {
    let v = x; if (!v.on) { await call("PUT", at(m.id, "/outside"), v = { ...x, on: true, password: x.password || made() }); done(); }
    file(v);
  }).then(ok => ok && close())}><Wrong error={g.error ?? d.error} /><div class="stack">
    <p>Remote Viewer (virt-viewer) opens the file you get here.</p>
    {x && !x.on && <Note kind="warn">Programs on other computers can't use this screen yet. It's switched on with this, with a new password that is in the file.</Note>}
    <p class="small soft">The file holds the screen's password. Local network only; VNC isn't encrypted.</p></div>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !x}>{x && !x.on ? "Switch it on and get the file" : "Get the file"}</button></footer></Dialog>;
}

const letters = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789";
const made = () => [...crypto.getRandomValues(new Uint8Array(8))].map(n => letters[n % letters.length]).join("");

/** Lets programs on other computers use a machine's screen. */
function Outside({ m, close, done }: { m: T.VmSeen; close: () => void; done: () => void }) {
  const g = useGet<T.VmOutside>(at(m.id, "/outside")), [mine, set] = useState<Partial<T.VmOutside>>({}), d = useDo();
  const x = g.data && { ...g.data, ...mine };
  return <Dialog title={`Screen of ${m.name}`} close={close} submit={() => x && d.go(async () => { await call("PUT", at(m.id, "/outside"), x); done(); }).then(ok => ok && close())}><Wrong error={g.error ?? d.error} />
    {x && <div class="stack"><p>Any VNC viewer works too, such as Screen Sharing, TigerVNC or Remmina.</p>
      <Check on={x.on} set={on => set({ ...mine, on, ...(on && !x.password ? { password: made() } : {}) })} help="Applies at once.">Programs on other computers may use this screen</Check>
      {x.on && <><Field label="Port" help="From 5900 to 5999."><input type="number" class="short" min={5900} max={5999} value={x.port} onInput={e => set({ ...mine, port: +e.currentTarget.value })} /></Field>
        <Field label="Password" help="6 to 8 letters and digits. Don't reuse one."><Text class="mono" value={x.password} set={password => set({ ...mine, password })} minLength={6} maxLength={8} autocomplete="off" required /></Field>
        <p>In the viewer, connect to <span class="mono">{location.hostname}:{x.port}</span></p>
        <Note>Only computers in your network get in, not the internet. VNC doesn't encrypt what it sends, so use the <Link to="/settings/vpn">VPN</Link> when you aren't at home.</Note></>}</div>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !x}>Save</button></footer></Dialog>;
}

function Remove({ m, close, done }: { m: T.VmSeen; close: () => void; done: () => void }) {
  const [disks, too] = useState(false), own = m.disks.filter(d => d.file.startsWith("/mnt/"));
  return <Sure title={`Remove ${m.name}?`} yes={disks ? "Remove it and delete its disks" : "Remove it"} danger close={close} go={async () => { await call("DELETE", at(m.id) + (disks ? "?disks=1" : "")); done(); }}>
    <p>Its settings here are removed.</p>{own.length > 0 && <><p>Its virtual {own.length === 1 ? "disk" : "disks"}: <span class="mono small">{own.map(d => d.file).join(", ")}</span></p>
      <Check on={disks} set={too} help="Everything on them is lost. This can't be undone.">Delete them too</Check></>}</Sure>;
}

function Said({ m, close }: { m: T.VmSeen; close: () => void }) {
  const g = useGet<string>(at(m.id, "/log"), 5);
  return <Dialog wide title={`What the server wrote about ${m.name}`} close={close}><Wrong error={g.error} /><pre class="log" tabIndex={0}>{g.data === undefined ? "Looking …" : g.data || "Nothing yet."}</pre><footer><button type="button" class="main" onClick={close}>Close</button></footer></Dialog>;
}

/** If the filesystem can't let copies share their data, a complete copy is offered. */
const Whole = ({ m, busy, go }: { m: T.VmSeen; busy: boolean; go: () => void }) => <Note kind="warn">The filesystem of its disks can't make copies that share their data. A complete copy is possible. It needs {bytes(m.disks.reduce((n, f) => n + f.used_bytes, 0))} and takes a while.<div class="row"><button type="button" disabled={busy} onClick={go}>Copy it completely</button></div></Note>;

function Copy({ m, close, done }: { m: T.VmSeen; close: () => void; done: () => void }) {
  const [name, set] = useState(m.name + " 2"), [whole, offer] = useState(false), d = useDo();
  const make = (all: boolean) => d.go(async () => { try { await call("POST", at(m.id, "/copy"), { name, whole: all }); done(); close(); } catch (e) { if ((e as Refused).code === "whole") offer(true); else throw e; } });
  return <Dialog title={`A copy of ${m.name}`} close={close} submit={() => make(false)}><div class="stack"><Wrong error={d.error} /><Field label="Name"><Text value={name} set={set} autofocus required /></Field>{whole && <Whole m={m} busy={d.busy} go={() => make(true)} />}
    <p>The copy gets its own disks and its own network addresses. Nothing is changed at {m.name}.</p><p class="small soft">The system in it is the same, with the same name in the network and the same passwords. Change its name before both run at once. A Windows may ask to be activated again.</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !name}>Make the copy</button></footer></div></Dialog>;
}

function Keep({ m, close }: { m: T.VmSeen; close: () => void }) {
  const [name, set] = useState(m.name), [ready, be] = useState(false), d = useDo();
  return <Dialog title="Keep it as a template" close={close} submit={() => ready ? close() : d.go(async () => { await call("POST", at(m.id, "/template"), { name }); be(true); })}><div class="stack"><Wrong error={d.error} />
    {ready ? <Note kind="good">It's kept. You find it under <Link to="/vms/new">Add</Link>, below your own templates.</Note> : <><Field label="Name of the template"><Text value={name} set={set} autofocus required /></Field><p>New machines can begin with these settings: memory, processors, hardware, the sizes of its disks and its networks.</p><p class="small soft">What is on its disks isn't in it, nor are its devices of the server. To get a machine with the same content, make a copy.</p></>}
    <footer>{!ready && <button type="button" onClick={close}>Cancel</button>}<button class="main" disabled={d.busy || !name}>{ready ? "Close" : "Keep it"}</button></footer></div></Dialog>;
}

/** A copy of the disks that needs no room until something changes. */
export function Snap({ m, close, done }: { m: T.VmSeen; close: () => void; done: (v: T.VmSnapshots) => void }) {
  const [name, call_] = useState(""), [comment, say] = useState(""), [whole, offer] = useState(false), d = useDo(), still = off(m);
  const make = (all: boolean) => d.go(async () => { try { done(await call<T.VmSnapshots>("POST", at(m.id, "/snapshots"), { name, comment, whole: all })); close(); } catch (e) { if ((e as Refused).code === "whole" && still) offer(true); else throw e; } });
  return <Dialog title={`A snapshot of ${m.name}`} close={close} submit={() => make(false)}><div class="stack"><Wrong error={d.error} />
    <div class="grid two"><Field label="Name"><Text value={name} set={call_} autofocus placeholder="before the update" /></Field><Field label="Note"><Text value={comment} set={say} /></Field></div>
    {whole && <Whole m={m} busy={d.busy} go={() => make(true)} />}
    <p class="small soft">A snapshot keeps the disks and settings{still ? "" : ". The machine stands still for a moment"}. It isn't a backup: it's on the same drive.</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !name}>Make a snapshot</button></footer></div></Dialog>;
}

function Disc({ me, m, target, close, done }: { me: T.Me; m: T.VmSeen; target: string; close: () => void; done: () => void }) {
  const was = m.drives.find(x => x.target === target)?.file ?? "", [file, set] = useState(was), s = useGet<T.VmService>("/vms/settings"), r = useGet<T.VmDrivers>("/vms/drivers"), d = useDo(), use = r.data?.use;
  return <Dialog title={was ? "Put in another disc" : "Put in a disc"} close={close} submit={() => d.go(async () => { await call("POST", at(m.id, "/disc"), { target, file }); done(); close(); })}><div class="stack"><Wrong error={d.error ?? s.error} />
    {was && <p>In it now: <span class="mono">{tail(was)}</span></p>}{s.data && <File me={me} label="Disc (an .iso file)" kind="disc" from={s.data.discs} value={file} set={set} />}
    {m.os === "windows" && use && use !== file && <div class="row"><button type="button" onClick={() => set(use)}>Take the drivers for Windows</button></div>}
    <p class="small soft">{off(m) ? "It's in the drive at the next start." : "The machine sees it at once."}</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !file || file === was}>Put it in</button></footer></div></Dialog>;
}

function Grow({ m, target, close, done }: { m: T.VmSeen; target: string; close: () => void; done: () => void }) {
  const x = m.drives.find(q => q.target === target), is = Math.ceil((x?.bytes ?? 0) / 2 ** 30), [gb, set] = useState(is + 20), d = useDo();
  return <Dialog title="Make the virtual disk larger" close={close} submit={() => d.go(async () => { await call("POST", at(m.id, "/grow"), { target, gb }); done(); close(); })}><div class="stack"><Wrong error={d.error} />
    <p><span class="mono small">{x?.file}</span> has {bytes(x?.bytes)} now.</p><div class="field"><span>New size</span><Amount label="New size" units={room} value={gb} set={set} min={is + 1} /></div>
    <p>It can't be shrunk again. Then extend the partition inside the VM.</p>
    {m.snapshots > 0 && <Note>{sentence("if you go back to a snapshot, the disk has its former size again")}</Note>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || gb <= is}>Make it larger</button></footer></div></Dialog>;
}
