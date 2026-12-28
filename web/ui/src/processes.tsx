// "Processes": what needs the processor, memory, drives and network, and to what it belongs.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, capital, number, sentence, useGet, when } from "./api";
import { Curve } from "./curve";
import { Picture } from "./docker";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Check, go, Link, Menu, Meter, Note, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** What well-known services are for. */
const known: Record<string, [string, string]> = {
  "arknas-storage": [word("Storage"), word("Looks after the array, parity and pools.")], "arknas-shares": [word("Shares"), word("Shows the disks together as shares.")], "arknas-docker": ["Docker", word("Starts containers and loads their images.")], "arknas-vms": [word("Virtual machines"), word("Looks after the machines. Each one has a line of its own.")],
  "arknas-smb": ["Samba", word("Shares for Windows, Mac and phones.")], "arknas-winbind": ["Winbind", word("Knows the people of a Windows domain.")], "arknas-wsd": [word("Windows network"), word("Shows the server in the network of Windows.")], "avahi-daemon": ["Avahi", word("Tells other devices the server's name.")], "nfs-server": ["NFS", word("Shares for Linux.")], "nfs-mountd": ["NFS", word("Says who may open the shares for Linux.")],
  "arknas-tailscale": ["Tailscale", word("Access from outside.")], "arknas-ups": [word("Battery"), word("Switches the server off in time when the power fails.")], "arknas-ups-driver": [word("Battery"), word("Talks to the battery.")], ssh: ["SSH", word("The command line from other computers.")], smartd: ["SMART", word("Watches the health of drives.")], "zfs-zed": ["ZFS", word("Notices faults in ZFS pools.")], "wpa_supplicant": [word("Wireless network"), word("Keeps the connection.")],
};
const states: Record<string, string> = { waiting: word("waits for a drive"), ended: word("ended"), stopped: word("stopped") };
const percent = (n: number) => n >= .1 ? `${number(n, n < 10 ? 1 : 0)} %` : "0 %";
const flow = (n: number) => n ? `${bytes(n)}/s` : "–";
type By = "cpu" | "memory" | "drives" | "net" | "name";

export function Processes({ me }: Page) {
  const admin = me.role === "admin", g = useGet<T.ProgramsView>(admin ? "/system/programs" : null, 3), past = useGet<T.ProgramsSample[]>("/system/past", 3), sys = useGet<T.System>("/system", 3), boxes = useGet<T.DockerView>(me.can.some(c => c.startsWith("docker")) ? "/docker" : null, 10), vms = useGet<T.VmView>(me.can.some(c => c.startsWith("vms")) ? "/vms" : null, 10);
  const [by, sort] = useState<By>("cpu"), [flat, turn] = useState(false), [kind, only] = useState(""), [find, look] = useState(""), [all, every] = useState(false), [open, show] = useState(""), [cores, also] = useState(false), [parts, fold] = useState(false);
  if (!admin) return <Note>Only administrators can see this, because what a program was started with can have passwords in it.</Note>;
  const v = g.data, text = find.trim().toLowerCase(), p = past.data ?? [], now = p[p.length - 1], m = sys.data?.memory, value = (x: { cpu_percent: number; memory_bytes: number; read: number; written: number; in?: number; out?: number }) => by === "memory" ? x.memory_bytes : by === "drives" ? x.read + x.written : by === "net" ? (x.in ?? 0) + (x.out ?? 0) : x.cpu_percent;
  const title = (x: T.ProgramsGroup) => x.id === "arknas" ? word("ArkNAS itself") : x.of === "kernel" ? word("The kernel") : x.of === "person" ? x.owner ?? "" : x.of === "service" ? known[x.owner ?? ""]?.[0] ?? x.owner ?? "" : (x.owner ?? "").replace(/^plugin-/, "");
  const says = (x: T.ProgramsGroup) => x.id === "arknas" ? word("These pages, settings, and what the system needs.") : x.of === "kernel" ? word("Linux. Also what parity, RAID and encryption need.") : x.of === "person" ? word("Signed in on the command line.") : x.of === "container" ? x.owner?.startsWith("plugin-") ? word("Plugin") : word("Container") : x.of === "vm" ? word("Virtual machine") : known[x.owner ?? ""]?.[1] ?? word("Service");
  const belongs = (x: T.ProgramsProgram) => x.of === "kernel" ? "kernel" : v?.groups.find(h => h.id === `${x.of}:${x.owner ?? ""}`)?.id ?? "arknas";
  const hit = (x: T.ProgramsProgram) => !text || [x.name, x.command, x.user, x.owner, String(x.pid)].some(y => y?.toLowerCase().includes(text)), order = <X extends { cpu_percent: number; memory_bytes: number; read: number; written: number }>(l: X[], name: (x: X) => string) => [...l].sort((a, b) => by === "name" ? name(a).localeCompare(name(b)) : value(b) - value(a) || b.cpu_percent - a.cpu_percent || b.memory_bytes - a.memory_bytes);
  const of = (x: T.ProgramsGroup) => kind === "" || (kind === "service" ? x.of === "service" || x.id === "arknas" : x.of === kind);
  const groups = order((v?.groups ?? []).filter(x => of(x) && (!text || title(x).toLowerCase().includes(text) || v!.programs.some(q => belongs(q) === x.id && hit(q)))), title), list = order((v?.programs ?? []).filter(x => hit(x) && (kind === "" ? x.of !== "kernel" || x.cpu_percent >= 1 : x.of === kind)), x => x.name);
  // A bar is as long as the number says, not as the row that needs the most: the processor of one core, memory of all there is.
  // Drives and the network have no known end, so theirs is what 1 Gbit/s carries, or the busiest row if that needs more.
  const full = by === "memory" ? m?.total ?? 0 : by === "drives" || by === "net" ? Math.max(125e6, ...groups.map(value)) : 100;
  const tile = (k: By, icon: string, name: string, big: preact.ComponentChildren, curve: preact.ComponentChildren, small: preact.ComponentChildren) => <section class={"card meterTile" + (by === k ? " on" : "")}><button type="button" aria-pressed={by === k} onClick={() => sort(k)} title={word("Order the list by this")}><span class="row"><Icon name={icon} /><span>{name}</span></span><strong class="num">{big}</strong>{curve}</button><div class="small soft">{small}</div></section>;
  const line = (k: "cpu_percent" | "memory_bytes" | "read" | "written" | "in" | "out") => p.map(x => ({ time: x.time, value: x[k] })), used = m ? m.total - m.available : 0;
  const row = (x: T.ProgramsProgram, named = false) => <tr key={x.pid}><td class="wraps"><button type="button" class="link" aria-expanded={open === String(x.pid)} onClick={() => show(open === String(x.pid) ? "" : String(x.pid))}>{x.name}</button>{states[x.state] && <> <Tag kind={x.state === "waiting" ? "" : "warn"}>{states[x.state]}</Tag></>}</td>{named && <td class="small">{title(v!.groups.find(h => h.id === belongs(x)) ?? { id: "arknas", of: "system" } as T.ProgramsGroup)}</td>}<td class="n">{percent(x.cpu_percent)}</td><td class="n">{x.memory_bytes ? bytes(x.memory_bytes) : "–"}</td><td class="n">{flow(x.read + x.written)}</td><td class="small">{x.user}</td><td class="small nowrap" title={when(x.since)}>{ago(x.since)}</td><td class="n small soft">{x.pid}</td></tr>;
  const table = (l: T.ProgramsProgram[], named = false) => <div class="over"><table class="progs"><thead><tr><th>Process</th>{named && <th>Belongs to</th>}<th class="n">Processor</th><th class="n">Memory</th><th class="n">Drives</th><th>User</th><th>Runs</th><th class="n">Number</th></tr></thead><tbody>{l.map(x => <>{row(x, named)}{open === String(x.pid) && <tr key={x.pid + " more"} class="more"><td colSpan={named ? 8 : 7}><One of={x} again={g.again} owner={title(v!.groups.find(h => h.id === belongs(x)) ?? { id: "arknas", of: "system" } as T.ProgramsGroup)} /></td></tr>}</>)}</tbody></table></div>;
  const shown = <X,>(l: X[]) => all || text ? l.slice(0, 500) : l.slice(0, flat ? 25 : 10), count = flat ? list.length : groups.length;
  return <><Wrong error={g.error ?? past.error} />
    <div class="meterTiles">
      {tile("cpu", "chip", word("Processor"), now ? percent(now.cpu_percent) : "–", <Curve of={line("cpu_percent")} most={100} label="Processor in the last minutes" />, v && <button type="button" class="link" aria-expanded={cores} onClick={() => also(!cores)}>{`${v.cores} threads`}</button>)}
      {tile("memory", "memory", word("Memory"), m ? bytes(used) : "–", <Curve of={line("memory_bytes")} most={m?.total} label="Memory in the last minutes" />, m && <button type="button" class="link" aria-expanded={parts} onClick={() => fold(!parts)}>of {bytes(m.total)}</button>)}
      {tile("drives", "disks", word("Drives"), now ? flow(now.read + now.written) : "–", <Curve of={line("read")} second={line("written")} label="What was read and written in the last minutes" />, now && <span class="num">{flow(now.read)} read, {flow(now.written)} written</span>)}
      {tile("net", "tree", word("Network"), now ? flow(now.in + now.out) : "–", <Curve of={line("in")} second={line("out")} label="What came and went in the last minutes" />, now && <span class="num">{flow(now.in)} in, {flow(now.out)} out</span>)}
      {sys.data?.graphics.filter(c => c.percent !== undefined).slice(0, 1).map(c => <section key={c.address} class="card meterTile"><Link to="/tools/graphics"><span class="row"><Icon name="card" /><span>Graphics card</span></span><strong class="num">{number(c.percent!)} %</strong></Link><div class="small soft">{c.name}</div></section>)}
    </div>
    {cores && sys.data && <Cores of={sys.data} />}
    {parts && m && <Card title="Memory"><div class="split" role="img" aria-label={`${bytes(Math.max(0, used - m.zfs))} used, ${bytes(m.cache)} cache, ${bytes(m.zfs)} for ZFS`}><i class="used" style={{ flexGrow: Math.max(0, used - m.zfs) }} /><i class="zfs" style={{ flexGrow: m.zfs }} /><i class="cache" style={{ flexGrow: m.cache }} /><i style={{ flexGrow: Math.max(0, m.total - used - m.cache) }} /></div>
      <dl class="facts"><dt><i class="key used" /> Programs</dt><dd class="num">{bytes(Math.max(0, used - m.zfs))}</dd>{m.zfs > 0 && <><dt><i class="key zfs" /> Cache of ZFS</dt><dd class="num">{bytes(m.zfs)}</dd></>}<dt><i class="key cache" /> Cache for files</dt><dd class="num">{bytes(m.cache)}</dd><dt>Can still be used</dt><dd class="num">{bytes(m.available)}</dd></dl><p class="small soft">Caches make the server faster. They give their memory back when programs need it.</p></Card>}
    <div class="row tools"><Select class="auto" aria-label="Which" value={kind} set={only} of={[["", "Everything"], ["container", "Containers"], ["vm", "Machines"], ["service", "Services"], ["person", "People"], ["kernel", "The kernel"]]} /><Text class="short" value={find} set={look} placeholder="Look for …" aria-label="Look for a process" /><span class="end"><Check on={flat} set={turn}>Single processes</Check></span></div>
    {!v ? !g.error && <p class="soft">Looking …</p> : !count ? <Card><p class="soft">There is nothing like this.</p></Card> : flat ? <Card flat>{table(shown(list), true)}</Card> :
      <Card flat><div class="owners">{shown(groups).map(x => { const is = open.startsWith("g") && open.slice(1) === x.id || !open.startsWith("g") && !!open && v.programs.some(q => String(q.pid) === open && belongs(q) === x.id), app = x.of === "container" ? boxes.data?.apps.find(a => a.name === x.owner) : undefined, vm = x.of === "vm" ? vms.data?.machines.find(a => a.name === x.owner) : undefined;
        return <section key={x.id}><div class="owner"><button type="button" class="quiet" aria-expanded={is} aria-label={title(x)} onClick={() => show(is ? "" : "g" + x.id)}><span class="face">{app ? <Picture of={app} /> : <span class="app plain"><Icon name={x.of === "vm" ? "screens" : x.of === "person" ? "account" : x.of === "container" ? "box" : x.of === "kernel" ? "chip" : x.id === "arknas" ? "server" : "gear"} size={22} /></span>}</span><span class="name"><strong>{title(x)}</strong><span class="small soft">{says(x)}</span></span>
            <span class="bar"><Meter part={full ? value(x) / full * 100 : 0} label={title(x)} /></span>
            <span class="num"><small>Processor</small>{percent(x.cpu_percent)}</span><span class="num"><small>Memory</small>{bytes(x.memory_bytes)}</span><span class="num"><small>Drives</small>{flow(x.read + x.written)}</span><span class="num"><small>Network</small>{x.net ? flow(x.in + x.out) : "–"}</span></button>
            <Acts of={x} app={app} vm={vm} change={me} again={g.again} /></div>
          {is && <div class="in">{table(order(v.programs.filter(q => belongs(q) === x.id), q => q.name).slice(0, 60))}</div>}</section>; })}</div></Card>}
    {v && !all && !text && count > (flat ? 25 : 10) && <button type="button" onClick={() => every(true)}>Show all {count}</button>}</>;
}

function Cores({ of }: { of: T.System }) {
  const [was, keep] = useState<[T.System, T.System]>([of, of]);
  if (was[1] !== of) keep([was[1], of]);
  const [a, b] = was;
  return <Card title="Cores"><div class="loads">{b.cpu.load.slice(1).map((x, i) => { const y = a.cpu.load[i + 1], part = y && x.total > y.total ? (x.busy - y.busy) / (x.total - y.total) * 100 : 0; return <div key={i} class="load small"><span>CPU {i}</span><span class="num">{Math.round(part)}%</span><Meter part={part} label={`CPU ${i}`} /></div>; })}</div></Card>;
}

/** What can be done with a container or a machine. */
function Acts({ of, app, vm, change, again }: { of: T.ProgramsGroup; app?: T.DockerSeen; vm?: T.VmSeen; change: T.Me; again: () => void }) {
  const [ask, set] = useState<"" | "stop" | "restart">(""), name = of.owner ?? "";
  if (!app && !vm) return <span class="acts" />;
  const may = change.can.includes(app ? "docker:change" : "vms:change"), path = app ? `/docker/apps/${encodeURIComponent(name)}/${ask}` : `/vms/machines/${encodeURIComponent(vm?.id ?? "")}/${ask}`;
  return <span class="acts"><Menu dots label={`More about ${name}`} items={[[app ? "Open Docker" : "Open the machines", () => go(app ? "/docker" : "/vms"), app ? "box" : "screens"], ["Log", () => go(`/tools/logs?of=${encodeURIComponent((app ? name.startsWith("plugin-") ? "plugin:" + name.slice(7) : "container:" + name : "machine:" + name))}`), "lines"], may && "-", may && ["Restart …", () => set("restart"), "restart"], may && ["Stop …", () => set("stop"), "stop"]]} />
    {ask && <Sure title={ask === "stop" ? `Stop ${name}?` : `Restart ${name}?`} yes={ask === "stop" ? "Stop" : "Restart"} close={() => set("")} go={() => call("POST", path).then(again)}><p>{vm ? "The system in the machine is asked to shut down." : "What uses this container has to wait meanwhile."}</p></Sure>}</span>;
}

/** Everything about one process. */
function One({ of, owner, again }: { of: T.ProgramsProgram; owner: string; again: () => void }) {
  const g = useGet<T.ProgramsMore>(`/system/programs/${of.pid}`, 15), x = g.data, d = useDo(), [ask, sure] = useState(false), [tried, did] = useState(false);
  const files = x?.files ?? [], disks = x?.disks ?? [], end = (force: boolean) => call("POST", `/system/programs/${of.pid}/end`, { since: of.since, force }).then(() => { did(true); again(); });
  return <div class="stack"><dl class="facts"><dt>Command</dt><dd class="mono small anywhere">{of.command || "It has none."}</dd><dt>Runs since</dt><dd>{when(of.since)}</dd><dt>Threads</dt><dd class="num">{of.threads}</dd>{(of.read > 0 || of.written > 0) && <><dt>Drives</dt><dd class="num">{flow(of.read)} read, {flow(of.written)} written</dd></>}{!!x?.children && <><dt>Started by it</dt><dd>{x.children === 1 ? "1 process" : `${x.children} processes`}</dd></>}</dl>
    {disks.length > 0 && <p><Icon name="disks" size={16} /> Its open files keep {disks.length === 1 ? <strong>{capital(disks[0]!)}</strong> : <strong>{disks.map(capital).join(", ")}</strong>} awake.</p>}
    {files.length > 0 && <details><summary>{files.length === 1 ? "1 open file on storage" : `${files.length} open files on storage`}</summary><ul class="mono small anywhere">{files.slice(0, 200).map(f => <li key={f}>{f}</li>)}</ul></details>}
    <Wrong error={g.error ?? d.error} />
    {of.fixed ? <p class="small soft">It can't be ended, because {of.fixed}.</p> : <div class="row"><button type="button" onClick={() => sure(true)}>{tried ? "End it by force …" : "End it …"}</button>{tried && <span class="small soft" role="status">It was asked to end. If it stays, it can be ended by force.</span>}</div>}
    {ask && <Sure title={tried ? `End ${of.name} by force?` : `End ${of.name}?`} yes={tried ? "End it by force" : "End it"} danger close={() => sure(false)} go={() => end(tried)}><p>It belongs to {owner}. {sentence(tried ? word("It can't save anything any more, and what it was writing can be damaged") : word("It's asked to end, and can save its work first"))}</p>{!!x?.children && <p>{x.children === 1 ? "One more process was started by it, and may end too." : `${x.children} more processes were started by it, and may end too.`}</p>}{files.length > 0 && <p>{files.length === 1 ? "It has a file on storage open." : `It has ${files.length} files on storage open.`}</p>}{of.of === "container" && <p>If it's the main process of the container, the container stops.</p>}</Sure>}</div>;
}
