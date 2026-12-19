// What several pages of virtual machines need: signs of systems, words, a chooser for files, and fields with units.
import type { ComponentChildren } from "preact";
import { useRef, useState } from "preact/hooks";
import { bytes, call, useGet } from "./api";
import { Icon } from "./icons";
import { upload } from "./send";
import type * as T from "./types";
import { Field, Meter, Select, State, Text, useDo, Wrong, says } from "./ui";
import { logos } from "./oslogos";
import { word } from "./words";

export const at = (id: string, rest = "") => "/vms/machines/" + encodeURIComponent(id) + rest;
export const off = (m: T.VmSeen) => ["stopped", "waiting", "saved"].includes(m.state);
export const swap = <X,>(l: X[], i: number, x?: X) => { const out = [...l]; if (x === undefined) out.splice(i, 1); else out[i] = x; return out; };
export const size = (mb: number) => mb < 1024 ? `${mb} MB` : `${+(mb / 1024).toFixed(1)} GB`;
export const tail = (f: string) => f.slice(f.lastIndexOf("/") + 1);

/** Signs of systems, drawn for ArkNAS: a window, a terminal or another shape, with a few letters. Systems with a logo in oslogos.ts show that instead. */
const signs: Record<string, [string, number, ("window" | "terminal" | "house" | "plain")?]> = {
  windows11: ["11", 212], windows10: ["10", 205], windowsserver: ["SRV", 222], windows8: ["8", 190], windows7: ["7", 198], windowsxp: ["XP", 140],
  ubuntu: ["U", 18, "terminal"], debian: ["D", 340, "terminal"], fedora: ["F", 225, "terminal"], arch: ["A", 200, "terminal"], opensuse: ["S", 95, "terminal"], redhat: ["R", 0, "terminal"], linux: [">_", 45, "terminal"],
  homeassistant: ["", 196, "house"], freebsd: ["B", 5, "plain"], other: ["?", 265, "plain"],
};
export function Sign({ of, os, large }: { of?: string; os?: string; large?: boolean }) {
  const [text, tint, kind = "window"] = signs[of ?? ""] ?? signs[os === "windows" ? "windowsserver" : os === "linux" ? "linux" : "other"]!, n = !signs[of ?? ""] && os === "windows" ? "" : text, logo = logos[of ?? ""];
  if (logo) return <span class={"vmsign" + (large ? " large" : "")} style={{ "--tint": tint }} aria-hidden="true"><svg class="solid" viewBox="-3 -3 30 30"><path d={logo} /></svg></span>;
  // Windows: a window of four panes, drawn for ArkNAS. Its version is in the name beside it.
  if ((of ?? "").startsWith("windows") || !signs[of ?? ""] && os === "windows") return <span class={"vmsign" + (large ? " large" : "")} style={{ "--tint": tint }} aria-hidden="true"><svg class="solid" viewBox="0 0 40 40"><path d="M8 8h11v11H8zM21 8h11v11H21zM8 21h11v11H8zM21 21h11v11H21z" /></svg></span>;
  return <span class={"vmsign" + (large ? " large" : "")} style={{ "--tint": tint }} aria-hidden="true"><svg viewBox="0 0 40 40">
    {kind === "house" ? <path d="M6 20L20 8l14 12M10 17v15h20V17M17 32v-8h6v8" /> : kind === "plain" ? <circle cx="20" cy="20" r="14" /> : <><rect x="4.500" y="7" width="31" height="26" rx="3" />{kind === "window" ? <path d="M4.500 13h31M8.500 10h.01M11.500 10h.01M14.500 10h.01" /> : <path d="M4.500 13h31" />}</>}
    {!n && kind === "window" && <path d="M20 16v14M12 23h16M12 16.500h16v13H12z" />}
    {n && <text x="20" y={kind === "plain" ? 21 : 24} font-size={n.length > 2 ? 10 : 13}>{n}</text>}</svg></span>;
}

const states: Record<string, string> = { saved: word("hibernated"), stopping: word("shutting down"), sleeping: word("sleeping") };
export const Is = ({ m }: { m: T.VmSeen }) => m.busy ? <span class="state warn">{m.busy}</span> : <State of={m.state === "running" ? "started" : m.state === "saved" ? "stopped" : m.state} text={states[m.state] ?? says(m.state === "running" ? "started" : m.state)} />;

/** The first address that a browser or program can use, and a machine's own page. */
export const address = (m: T.VmSeen) => { const l = m.networks.flatMap(n => n.addresses); return l.find(a => !a.includes(":")) ?? l[0]; };
export const page = (m: T.VmSeen) => { const a = address(m); if (!m.web) return undefined; const u = m.web.includes("[address]") ? a && m.web.replace(/\[address\]/g, a.includes(":") ? `[${a}]` : a) : m.web; return u && /^https?:\/\//.test(u) ? u : undefined; };

const inside: Record<string, string> = { arch: "pacman -S qemu-guest-agent", opensuse: "zypper install qemu-guest-agent", fedora: "dnf install qemu-guest-agent", redhat: "dnf install qemu-guest-agent", freebsd: "pkg install qemu-guest-agent" };
/** How the program gets into the machine that tells the server its addresses. */
export const Agent = ({ m }: { m: T.VmSeen }) => m.system === "homeassistant" ? <>It says its addresses by itself once it has started.</> : m.os === "windows" ? <>To see its addresses, install the guest agent in Windows: it's on the disc with the drivers, in the folder <span class="mono">guest-agent</span>.</>
  : m.os === "linux" || m.system === "freebsd" ? <>To see its addresses, install the guest agent in it: <code>{inside[m.system ?? ""] ?? "apt install qemu-guest-agent"}</code></> : <>The server hasn't seen an address of it yet.</>;

/** How much a machine uses now: its processors, its memory, and what goes to disks and networks. */
export function Use({ m, all }: { m: T.VmSeen; all?: boolean }) {
  const u = m.use, part = u ? u.cpu_percent / Math.max(1, m.cpus) : 0, given = (u?.given_bytes || m.memory_mb * 2 ** 20);
  if (off(m)) return <span class="soft">–</span>;
  return <div class="vmuse num"><div title={m.cpus === 1 ? "Of its processor" : `Of its ${m.cpus} processors`}><Icon name="chip" size={15} /><span>{u ? `${part < 10 ? part.toFixed(1) : Math.round(part)} %` : "…"}</span><Meter part={part} label={`Processor load of ${m.name}`} /></div>
    <div title="Memory of the server that it takes"><Icon name="memory" size={15} /><span>{u ? bytes(u.memory_bytes) : "…"}</span><Meter part={u ? 100 * u.memory_bytes / given : 0} label={`Memory of ${m.name}`} /></div>{all && <Traffic m={m} />}</div>;
}
const rate = (n: number) => n < 1000 ? "–" : bytes(n) + "/s";
export const Traffic = ({ m }: { m: T.VmSeen }) => { const u = m.use; return off(m) || !u ? <span class="soft">–</span> : <div class="vmrate num"><div title="Reads from and writes to its disks, each second"><Icon name="disk" size={15} /><span>{rate(u.read_rate)}</span><span>{rate(u.write_rate)}</span></div><div title="Receives from and sends to the network, each second"><Icon name="tree" size={15} /><span>{rate(u.receive_rate)}</span><span>{rate(u.send_rate)}</span></div></div>; };

let files = 0;
/** A file on storage: typed, chosen from a list, or sent from this computer. */
export function File({ label, help, value, set, kind, from, me, bare, required, placeholder }: { label: string; help?: ComponentChildren; value: string; set: (s: string) => void; kind: "disc" | "disk" | "more" | "rom"; from: string; me: T.Me; bare?: boolean; required?: boolean; placeholder?: string }) {
  const [id] = useState(() => "vmfile" + files++), [open, show] = useState(false), [there, go] = useState(() => value.startsWith("/mnt/") ? value.slice(0, value.lastIndexOf("/")) : from);
  const g = useGet<T.VMFiles>(open ? `/vms/files?kind=${kind}&path=${encodeURIComponent(there)}` : null), d = useDo(), [far, tell] = useState<number>(), pick = useRef<HTMLInputElement>(null), v = g.data;
  const up = there.slice(0, there.lastIndexOf("/")) || "/mnt", send = (f?: globalThis.File) => f && d.go(async () => { tell(0); try { await upload(`/files/upload?path=${encodeURIComponent(there + "/" + f.name)}&clash=`, f, tell); set(there + "/" + f.name); g.again(); } finally { tell(undefined); if (pick.current) pick.current.value = ""; } });
  const body = <><div class="pick"><Text id={id} class="mono" value={value} set={set} required={required} placeholder={placeholder} aria-label={label} /><button type="button" class="iconed" aria-expanded={open} aria-controls={id + "-list"} onClick={() => show(!open)}><Icon name="folder" size={16} />{open ? "Close" : "Choose"}</button>{value && !required && <button type="button" class="quiet" aria-label="Take it out" title="Take it out" onClick={() => set("")}><Icon name="cross" size={16} /></button>}</div>
    {open && <div class="folders" id={id + "-list"}><Wrong error={g.error ?? d.error} /><div class="row"><button type="button" class="quiet" disabled={there === "/mnt"} onClick={() => go(up)}><Icon name="up" size={16} />Up</button><strong class="mono">{there}</strong>{there !== from && <button type="button" class="quiet" onClick={() => go(from)}>Back to the usual folder</button>}</div>
      {v && <ul>{v.folders.map(n => <li key={"d" + n}><button type="button" class="iconed" onClick={() => go(there + "/" + n)}><Icon name="folder" size={16} />{n}</button></li>)}{v.files.map(f => <li key={f.name}><button type="button" aria-pressed={value === there + "/" + f.name} onClick={() => { set(there + "/" + f.name); show(false); }}><Icon name={kind === "disc" ? "disc" : "disk"} size={16} />{f.name} <span class="soft small">{bytes(f.bytes)}</span></button></li>)}{!v.files.length && <li class="soft">There is no such file in this folder.</li>}</ul>}
      {me.role === "admin" && there.split("/").length > 3 && kind !== "rom" && <div class="row"><input ref={pick} type="file" hidden onChange={e => send(e.currentTarget.files?.[0])} /><button type="button" class="quiet iconed" disabled={far !== undefined} onClick={() => pick.current?.click()}><Icon name="up" size={16} />Send one from this computer</button>{far !== undefined && <><Meter part={far} label="Sent" /><span class="small num">{Math.round(far)} %</span></>}</div>}</div>}</>;
  return bare ? body : <div class="field"><span><label for={id}>{label}</label></span>{body}{help && <small>{help}</small>}</div>;
}

/** An amount with its unit. What is kept is the smaller unit. */
export function Amount({ value, set, units, min = 1, label, disabled }: { value: number; set: (n: number) => void; units: [string, number][]; min?: number; label: string; disabled?: boolean }) {
  const [u, choose] = useState(() => [...units].reverse().find(x => value && value % x[1] === 0)?.[0] ?? units[0]![0]), by = units.find(x => x[0] === u)![1];
  return <span class="row amountof"><input type="number" class="short" aria-label={label} disabled={disabled} min={min / by} step="any" value={+(value / by).toFixed(3)} onInput={e => { const n = Math.round(+e.currentTarget.value * by); if (n >= 0) set(n); }} /><Select class="auto" aria-label="Unit" disabled={disabled} value={u} set={choose} of={units.map(x => x[0])} /></span>;
}
export const memory: [string, number][] = [["MB", 1], ["GB", 1024]], room: [string, number][] = [["GB", 1], ["TB", 1024]];

/** A part of a form that says what is in it while it's folded. */
export const Part = ({ title, icon, says, children, open, right }: { title: string; icon: string; says: ComponentChildren; children: ComponentChildren; open?: boolean; right?: ComponentChildren }) => {
  const [on, fold] = useState(!!open);
  return <section class={"card vmpart" + (on ? " open" : "")}><header><button type="button" class="vmfold" aria-expanded={on} onClick={() => fold(!on)}><h2><Icon name={icon} />{title}</h2>{!on && <span class="soft vmsays">{says}</span>}<Icon name={on ? "up" : "down"} size={18} thick={2} /></button>{on && right && <div class="right">{right}</div>}</header>{on && <div class="in">{children}</div>}</section>;
};

/** Gives this computer a small file. */
export function give(name: string, text: string, type: string) {
  const a = document.createElement("a"); a.href = URL.createObjectURL(new Blob([text], { type })); a.download = name; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000);
}

/** What is made in the background: copies of disks, and drivers. */
export function Works({ done, kind }: { done?: () => void; kind?: string }) {
  const g = useGet<T.TaskTask[]>("/vms/tasks", 3), d = useDo(), last = useRef(0), l = (g.data ?? []).filter(t => (!kind || t.kind === kind) && (["waiting", "running"].includes(t.state) || t.state === "failed" && Date.now() - +new Date(t.ended ?? 0) < 36e5)), busy = l.filter(t => t.state !== "failed").length;
  if (last.current > busy) setTimeout(() => done?.()); last.current = busy;
  return <>{l.map(t => <div class={"note vmwork " + (t.state === "failed" ? "bad" : "")} key={t.id}><div><strong>{t.about}</strong> {t.state === "failed" ? <div>{t.error}</div> : <span class="soft">{t.text || "waiting …"}</span>}{t.state !== "failed" && !!t.total_bytes && <><Meter part={100 * (t.done_bytes ?? 0) / t.total_bytes} label="Done" /><span class="small num">{`${bytes(t.done_bytes)} of ${bytes(t.total_bytes)}`}</span></>}</div>{t.state !== "failed" && <button type="button" disabled={d.busy} onClick={() => d.go(async () => g.set(await call<T.TaskTask[]>("DELETE", "/vms/tasks/" + t.id)))}>Cancel</button>}</div>)}<Wrong error={d.error} /></>;
}

/** Which of the server's threads something may use, in words. */
/** Cores such as "4-7,9", as "4 to 7, 9". */
export const spans = (l: string) => l.split(",").map(r => { const [a, b] = r.split("-"); return b ? word(`${a} to ${b}`) : a!; }).join(", ");
export const coresOf = (threads?: string, inside?: boolean) => threads ? <>{`Cores ${spans(threads)}`}</> : inside ? <>all cores</> : <>All cores</>;
export const Help = ({ label, children, help }: { label: string; children: ComponentChildren; help?: ComponentChildren }) => <div class="field"><span>{label}</span><div>{children}</div>{help && <small>{help}</small>}</div>;
export { Field };
