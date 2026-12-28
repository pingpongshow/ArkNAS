import type { Page } from "./main";
import { stateOf } from "./main";
import { useEffect, useRef, useState } from "preact/hooks";
import { type Graph, History } from "./history";
import { ago, bytes, call, capital, day, degrees, hour, number, sentence, span, useGet, when } from "./api";
import { named } from "./look";
import type * as T from "./types";
import { language, sensor, word } from "./words";
import { bunches, face, Faces, howMany, Picture } from "./docker";
import { lines } from "./plugins";
import { Icon } from "./icons";
import { Link, Meter, Note, Select, State, Tag, says } from "./ui";
import { BackupTile } from "./backup";
import { TailscaleTile } from "./tailscale";
import { BatteryTile } from "./ups";
import { Face } from "./users";
import { Finish } from "./assistant";
import { GraphicsTile } from "./graphics";

export const fullness = (used?: number, all?: number) => !all ? 0 : (used ?? 0) / all * 100;
export const tone = (p: number) => p >= 95 ? "bad" : p >= 85 ? "warn" : "";

export const Room = ({ used, all, what }: { used?: number; all?: number; what: string }) => !all ? null :
  <div class="room gauge"><span class="num small">{bytes(used)} of {bytes(all)}</span><Meter part={fullness(used, all)} kind={tone(fullness(used, all))} label={`Space used on ${what}`} /></div>;

/** What needs attention, with a button where one click settles it. */
export function Alerts({ array, again, change }: { array?: T.Array; again: () => void; change: boolean }) {
  if (!array) return null;
  const notices = array.notices.filter(n => !array.alerts.some(a => a.text === n.text));
  return <>
    {array.error && <Note kind="bad">{sentence(array.error)}</Note>}
    {array.stick_problem && <Note kind="warn">{sentence(array.stick_problem)}</Note>}
    {array.interrupted && <Note kind="warn">{sentence(array.interrupted)}</Note>}
    {array.alerts.filter(a => a.what !== "locked storage" ).map(a => <Note key={a.what + (a.drive ?? a.name)} kind={a.level === "urgent" || a.level === "bad" ? "bad" : "warn"}>
      <strong>{sentence(a.text)}</strong><p class="small">{sentence(a.do)} <span class="soft">Since {when(a.since)}.</span></p>
      {change && a.drive && /sector|transfer/.test(a.what) && <button type="button" onClick={() => call("POST", `/drives/${encodeURIComponent(a.drive!)}/accept`).then(again, again)}>These numbers are normal for this drive</button>}
    </Note>)}
    {notices.map(n => <Note key={n.text} kind="warn">{n.slot && <strong>{capital(n.slot)}: </strong>}{sentence(n.text)}</Note>)}
  </>;
}


/** Works out how busy something was between two looks. */
function useSystem() {
  const s = useGet<T.System>("/system", 2);
  const last = useRef<T.System>(undefined);
  const [two, set] = useState<[T.System, T.System]>();
  useEffect(() => { if (s.data) { if (last.current) set([last.current, s.data]); last.current = s.data; } }, [s.data]);
  return { now: s.data, two };
}

const folded = "folded tiles", closed = (): string[] => { try { return JSON.parse(localStorage.getItem(folded) ?? "[]"); } catch { return []; } };

/** One tile. Closed ones stay closed in this browser. */
export function Tile({ icon, title, sub, to, does, children }: { icon: string; title: string; sub?: preact.ComponentChildren; to?: string; does?: preact.ComponentChildren; children?: preact.ComponentChildren }) {
  const [off, set] = useState(() => closed().includes(title));
  const turn = () => { set(!off); try { localStorage.setItem(folded, JSON.stringify([...closed().filter(x => x !== title), ...(off ? [] : [title])])); } catch { /* private window */ } };
  return <section class="tile"><header><Icon name={icon} size={40} thick={1.3} /><div><h2>{title}</h2>{sub && <div class="small">{sub}</div>}</div>
    <div class="does">{does}{to && <Link to={to} title={`Open ${title}`} aria-label={`Open ${title}`}><Icon name="gear" /></Link>}<button type="button" aria-expanded={!off} aria-label={`${off ? "Show" : "Hide"} ${title}`} title={off ? "Show" : "Hide"} onClick={turn}><Icon name={off ? "down" : "up"} thick={2.2} /></button></div></header>
    {!off && <div class="in">{children}</div>}</section>;
}

const Ring = ({ part, name, kind = "" }: { part: number; name: string; kind?: string }) => <div class="small">{name}<svg class={"ring " + kind} viewBox="0 0 100 100" role="img" aria-label={`${name}: ${Math.round(part)} percent`}><circle cx="50" cy="50" r="42" /><circle class="part" cx="50" cy="50" r="42" stroke-dasharray={`${part * 2.639} 264`} transform="rotate(-90 50 50)" /><text x="50" y="50">{Math.round(part)}%</text></svg></div>;

const Load = ({ name, part }: { name: string; part: number }) => <div class="load gauge small"><span>{name}</span><span class="num">{Math.round(part)}%</span><Meter part={part} label={name} /></div>;

/** What came and went in the last minutes. */
function Traffic({ points }: { points: [number, number][] }) {
  const top = Math.max(1000, ...points.flat()), line = (k: 0 | 1) => points.map((p, i) => `${i ? "L" : "M"}${300 - (points.length - 1 - i) * 5} ${100 - p[k] / top * 96}`).join("");
  return <svg class="chart" viewBox="0 0 300 100" preserveAspectRatio="none" role="img" aria-label={`Network traffic, at most ${bytes(top)} each second`}><path d={line(0)} /><path class="out" d={line(1)} /></svg>;
}

const healthy = (d?: T.Drive) => !d ? <span class="soft">–</span> : d.failing || d.alerts.length ? <span class="bad">look at it</span> : <span class="good">healthy</span>;

export function Dashboard({ me, array, pools, again }: Page) {
  const { now: s, two } = useSystem();
  const unlock = useGet<T.Unlocking>("/unlock", 10), shares = useGet<T.Shares>("/shares", 30), users = useGet<T.People>("/users"), faces = useGet<T.UserMore[]>("/users/more"), boxes = useGet<T.DockerView>("/docker", 5), vms = useGet<T.VmView>("/vms", 5), drives = useGet<T.Drive[]>("/drives", 30), cool = useGet<T.CoolingView>("/system/cooling", 10), plugins = useGet<T.PluginSeen[]>("/plugins", 10);
  const heat = (kind: string) => cool.data?.sensors.filter(x => x.kind === kind && x.celsius !== undefined) ?? [], hottest = heat("processor").sort((a, b) => b.celsius! - a.celsius!)[0], turning = cool.data?.fans.filter(f => f.rpm) ?? [];
  const load = (i: number) => { const a = two?.[0].cpu.load[i], b = two?.[1].cpu.load[i]; return a && b && b.total > a.total ? (b.busy - a.busy) / (b.total - a.total) * 100 : 0; };
  const speed = (n: T.Net, k: "received" | "sent") => { const a = two?.[0].networks.find(x => x.name === n.name); const t = two ? (+new Date(two[1].now) - +new Date(two[0].now)) / 1000 : 0; return a && t > 0 ? Math.max(0, n[k] - a[k]) / t : 0; };
  const watts = (() => { const t = two ? (+new Date(two[1].now) - +new Date(two[0].now)) / 1000 : 0; return !two || t <= 0 || !two[1].cpu.energy?.length ? undefined : two[1].cpu.energy.reduce((n, e, i) => { const a = two[0].cpu.energy[i]?.used ?? e.used; return n + (e.used < a ? e.used + e.most - a : e.used - a); }, 0) / 1e6 / t; })();
  const [hist, look] = useState<{ title: string; graphs: Graph[] }>(), past_ = (title: string, graphs: Graph[]) => <button type="button" title={word("History")} aria-label={`${word("History")}: ${title}`} onClick={() => look({ title, graphs })}><Icon name="history" /></button>;
  const gpus = (s?.graphics ?? []).map((c, i): [string, string] => [`gpu.${i}.watts`, c.name || "GPU"]);
  const [cores, show] = useState<"bars" | "graph" | "">("bars"), [busy, went] = useState<number[]>([]), [every, all] = useState(true), [card, pick] = useState(""), [past, note] = useState<Record<string, [number, number][]>>({});
  useEffect(() => { if (two) went(o => [...o, load(0)].slice(-61)); }, [two]);
  useEffect(() => { if (two) note(o => Object.fromEntries(two[1].networks.map(n => [n.name, [...(o[n.name] ?? []), [speed(n, "received"), speed(n, "sent")] as [number, number]].slice(-61)]))); }, [two]);
  const [kind, text] = stateOf(array, pools), m = s?.memory, used = m ? m.total - m.available : 0, power = (what: string) => dispatchEvent(new CustomEvent("power", { detail: what }));
  const net = s?.networks.find(n => n.name === card) ?? s?.networks.find(n => n.up && n.addresses.length) ?? s?.networks[0], drive = (id: string) => drives.data?.find(d => d.id === id || d.id.endsWith(id) || id.endsWith(d.id));
  const slots = array?.slots ?? [], data = slots.filter(x => x.room_bytes), sum = (f: (s: T.Slot) => number) => data.reduce((n, x) => n + f(x), 0), seen = (boxes.data?.apps ?? []).filter(a => every || a.state === "running");
  const row = (key: string, name: string, id: string, ok: string, fill?: preact.ComponentChildren) => { const d = drive(id); return <tr key={key}><td><Icon name="disk" size={16} /> {name}</td><td><span class={"dot " + ok} />{ok === "good" ? "active" : "look at it"}</td><td class="num">{d?.celsius !== undefined ? degrees(d.celsius) : d?.power === "sleeping" ? "asleep" : "–"}</td><td>{healthy(d)}</td><td>{fill ?? "–"}</td></tr>; };
  const heads = <thead><tr><th>Device</th><th>Status</th><th>Temp</th><th>Health</th><th>Used</th></tr></thead>, fill = (u: number, a: number, what: string) => <div class="gauge"><span class="num small">{Math.round(fullness(u, a))}%</span><Meter part={fullness(u, a)} kind={tone(fullness(u, a))} label={`Space used on ${what}`} /></div>;
  return <>
    <h1 class="unseen">Dashboard</h1>
    {!!unlock.data?.waiting.length && <Note kind="warn"><strong>Encrypted storage is waiting for its key: {unlock.data.waiting.join(", ")}.</strong>{me.can.includes("storage:change") && <p><Link to="/main/unlock" class="button">Unlock</Link></p>}</Note>}
    <Alerts array={array} again={again} change={me.can.includes("storage:change")} />
    <Finish me={me} />
    <div class="tiles">
      <Tile icon="server" title={me.server} sub={<>{me.description && <div>{me.description}</div>}<span class={"dot " + kind} />{text}</>} to="/settings/server" does={me.can.includes("system:change") && <><button type="button" title="Restart the server" aria-label="Restart the server" onClick={() => power("restart")}><Icon name="restart" /></button><button type="button" title="Switch the server off" aria-label="Switch the server off" onClick={() => power("shutdown")}><Icon name="power" /></button></>}>{s && <>
        <div class="time">{hour(new Date(s.now))}</div><div>{new Date(s.now).toLocaleDateString(language || [], { weekday: "long" })}, {day(new Date(s.now))}</div>
        <dl class="labels"><div><dt><Icon name="note" size={17} />Version</dt><dd>ArkNAS {s.version}, Linux {s.kernel}</dd></div><div><dt><Icon name="clock" size={17} />Uptime</dt><dd>{span((+new Date(s.now) - +new Date(s.booted)) / 1000)}</dd></div>{array?.last_check && <div><dt><Icon name="shield" size={17} />Last parity check</dt><dd>{when(array.last_check.ended || array.last_check.began)}, {array.last_check.errors ? <span class="bad">{array.last_check.errors} errors</span> : "no errors"}</dd></div>}</dl></>}</Tile>
      {s && (s.board.maker || s.board.model || s.board.bios || heat("board").length > 0 || turning.length > 0) && <Tile icon="board" title="Motherboard" to="/settings/cooling">{(s.board.maker || s.board.model) && <div>{s.board.maker} {s.board.model}</div>}{s.board.bios && <div>BIOS {s.board.bios}, {s.board.bios_date}</div>}{(heat("board").length > 0 || turning.length > 0) && <dl class="facts small">{heat("board").slice(0, 3).map(x => <><dt>{sensor(x.name)}</dt><dd class="num">{degrees(x.celsius)}</dd></>)}{turning.slice(0, 6).map(f => <><dt>{cool.data!.rules.find(r => r.fan === f.key)?.name || sensor(f.name)}</dt><dd class="num">{number(f.rpm!)} /min</dd></>)}</dl>}</Tile>}
      <Tile icon="chip" title="Processor" sub={s?.cpu.model} does={past_(word("Processor"), [{ title: word("Load"), unit: "%", lines: [["cpu.load", word("Processor")]] }, { title: word("Temperature"), unit: "°C", lines: [["cpu.temp", word("Processor")]] }, { title: word("Power"), unit: "W", lines: [["cpu.watts", word("Processor")], ...gpus, ["ups.watts", "UPS"]] }])}>{s && <><Load name="Overall" part={load(0)} /><div class="row small">{hottest && <span>Temperature: <span class={"num " + (hottest.high && hottest.celsius! >= hottest.high - 10 ? "bad" : "")}>{degrees(hottest.celsius)}</span></span>}{watts !== undefined && <span>Power: <span class="num">{number(watts)} W</span></span>}</div>
        <div class="row small" role="group" aria-label="What is shown">{([["bars", "Each core"], ["graph", "Graph"]] as const).map(([k, name]) => <button key={k} type="button" class="link small" aria-pressed={cores === k} onClick={() => show(cores === k ? "" : k)}>{name}</button>)}</div>
        {cores === "graph" && <><svg class="chart" viewBox="0 0 300 100" preserveAspectRatio="none" role="img" aria-label="How busy the processor was in the last two minutes"><path d={busy.map((p, i) => `${i ? "L" : "M"}${300 - (busy.length - 1 - i) * 5} ${99 - p * .98}`).join("")} /></svg><p class="small soft">The last two minutes, from 0 to 100%</p></>}
        {cores === "bars" && (["fast", "small", ""] as const).map(kind => { const l = s.cpu.list.filter(c => (c.kind ?? "") === kind); return l.length > 0 && <div key={kind}>{kind && <h3 class="small">{kind === "fast" ? "Fast cores" : "Efficient cores"}</h3>}<div class="loads">{l.map(c => <Load key={c.threads[0]} name={`CPU ${c.threads.join(" · ")}`} part={c.threads.reduce((n, t) => n + load(t + 1), 0) / c.threads.length} />)}</div></div>; })}</>}</Tile>
      <Tile icon="memory" title="System" sub={m && `Memory: ${bytes(m.total)}`} does={past_(word("System"), [{ title: word("Memory"), unit: "B", lines: [["mem.used", word("In use")], ["zfs.arc", word("ZFS cache")]] }])}>{m && <><div class="rings"><Ring name="RAM usage" part={used / m.total * 100} kind={used / m.total > .92 ? "warn" : ""} />{data.length > 0 && <Ring name="Array" part={fullness(sum(x => x.used_bytes ?? 0), sum(x => x.room_bytes!))} kind={tone(fullness(sum(x => x.used_bytes ?? 0), sum(x => x.room_bytes!)))} />}{pools?.filter(p => p.bytes).slice(0, 3).map(p => <Ring key={p.name} name={p.name} part={fullness(p.used_bytes, p.bytes)} kind={tone(fullness(p.used_bytes, p.bytes))} />)}</div>
        <dl class="facts small"><dt>In use</dt><dd class="num">{bytes(used)}</dd><dt>Cache for files</dt><dd class="num">{bytes(m.cache)}</dd>{m.zfs > 0 && <><dt>ZFS cache</dt><dd class="num">{bytes(m.zfs)}</dd></>}<dt>Available</dt><dd class="num">{bytes(m.available)}</dd></dl></>}</Tile>
      {net && <Tile icon="tree" title="Interface" to="/settings/net" does={past_(net.name, [{ title: net.name, unit: "B/s", lines: [[`net.${net.name}.in`, word("Received")], [`net.${net.name}.out`, word("Sent")]] }])} sub={s!.networks.length > 1 ? <Select aria-label="Network card" value={net.name} set={pick} of={s!.networks.map(n => n.name)} /> : net.name}><p class="row small"><span><Icon name="down" size={15} thick={2.4} /> In: <span class="num">{bytes(speed(net, "received"))}/s</span></span><span><Icon name="up" size={15} thick={2.4} /> Out: <span class="num">{bytes(speed(net, "sent"))}/s</span></span></p>
        <Traffic points={past[net.name] ?? []} /><dl class="facts small"><dt>Speed</dt><dd>{net.up ? net.mbit ? (net.mbit >= 1000 ? net.mbit / 1000 + " Gbit/s" : net.mbit + " Mbit/s") : word("connected") : "no cable"}</dd><dt>Address</dt><dd class="mono">{net.addresses.join(", ") || "none"}</dd></dl></Tile>}
      <BatteryTile />
      {me.role === "admin" && <BackupTile />}
      {me.tailscale && me.can.some(c => c.startsWith("network:")) && <TailscaleTile />}
      {s && <GraphicsTile cards={s.graphics} />}
      {plugins.data?.filter(p => p.tile).map(p => <Tile key={"plugin " + p.plugin.id} icon="cubes" title={p.plugin.tile!} sub={p.plugin.name} to="/plugins">{lines(p.tile!)}</Tile>)}
      {boxes.data && boxes.data.state !== "off" && <Tile icon="box" title="Docker" to="/docker" sub={<label class="check"><input type="checkbox" checked={every} onChange={() => all(!every)} /><span>All apps</span></label>}><div class="apps">{bunches(seen, []).map(a => "key" in a ? <div key={a.key}><Faces of={a} /><span style={{ minWidth: 0 }}>{face(a)?.page && face(a)!.state === "running" ? <a href={face(a)!.page} target="_blank" rel="noreferrer">{a.name}</a> : <strong>{a.name}</strong>}{(n => <State of={n.of} text={says(n.text)} />)(howMany({ ...a, apps: (boxes.data?.apps ?? []).filter(o => a.compose ? o.stack === a.name : !o.stack && o.group === a.name) }))}</span></div> : <div key={a.name}><Picture of={a} /><span style={{ minWidth: 0 }}>{a.page && a.state === "running" ? <a href={a.page} target="_blank" rel="noreferrer">{a.name}</a> : <strong>{a.name}</strong>}<State of={a.state} text={says(a.state === "running" ? "started" : a.state)} /></span></div>)}</div>{!seen.length && <p class="soft">None.</p>}</Tile>}
      {vms.data && vms.data.state !== "off" && <Tile icon="screens" title="Virtual machines" to="/vms"><div class="apps">{vms.data.machines.map(v => <div key={v.id}><span class="app plain"><Icon name={v.os === "windows" ? "windows" : "screens"} size={34} thick={1.3} /></span><span style={{ minWidth: 0 }}><strong>{v.name}</strong><State of={v.state} text={says(v.state === "running" ? "started" : v.state)} /></span></div>)}</div>{!vms.data.machines.length && <p class="soft">None.</p>}</Tile>}
      {slots.length > 0 && <Tile icon="disks" title="Array" to="/main" sub={data.length > 0 && `Used: ${bytes(sum(x => x.used_bytes ?? 0))} of ${bytes(sum(x => x.room_bytes!))}`}><div class="over"><table>{heads}<tbody>{slots.map(x => row(x.name, named(x.name), x.disk, x.condition === "ok" ? "good" : "bad", x.parity ? undefined : fill(x.used_bytes ?? 0, x.room_bytes ?? 0, x.name)))}</tbody></table></div></Tile>}
      {pools?.filter(p => p.known).map(p => <Tile key={p.name} icon="disks" title={p.name} to="/main" does={past_(p.name, [{ title: word("Space used"), unit: "B", lines: [[`pool.${p.name}.used`, p.name]] }, { title: word("Reading and writing"), unit: "B/s", lines: [[`pool.${p.name}.read`, word("Read")], [`pool.${p.name}.write`, word("Written")]] }])} sub={p.bytes ? `Used: ${bytes(p.used_bytes)} of ${bytes(p.bytes)}` : p.state}><div class="over"><table>{heads}<tbody>{p.drives.map((x, i) => row(x.id, named(p.drives.length > 1 ? `${p.name} ${i + 1}` : p.name), x.id, p.state === "open" && !p.degraded ? "good" : "bad", i || !p.bytes ? undefined : fill(p.used_bytes ?? 0, p.bytes, p.name)))}</tbody></table></div></Tile>)}
      <Tile icon="folder" title="Shares" to="/shares" sub={shares.data && `${shares.data.shares.length} shares`}>{shares.data && (shares.data.shares.length ? <div class="over"><table><thead><tr><th>Name</th><th>Description</th><th>Security</th></tr></thead><tbody>{shares.data.shares.map(x => <tr key={x.name}><td><Icon name="folder" size={16} /> {x.name}</td><td class="small">{x.comment || "–"}</td><td>{x.smb.export === "no" ? "–" : capital(x.smb.security)}{!x.ready && <> <Tag kind="warn">not ready</Tag></>}</td></tr>)}</tbody></table></div> : <p class="soft">There are none yet.</p>)}</Tile>
      <Tile icon="users" title="Users" to="/users" sub={users.data && `${users.data.users.length} users`}>{users.data && <table><thead><tr><th>Name</th><th>Description</th><th class="n">Write</th><th class="n">Read</th></tr></thead><tbody>{users.data.users.map(u => <tr key={u.name}><td><span class="row tight"><Face name={u.name} stamp={faces.data?.find(f => f.name === u.name)?.picture} size={22} /> {u.name}</span></td><td class="small">{u.role === "admin" ? "Administrator" : u.role === "viewer" ? "May look" : "Shares"}</td><td class="n">{count(shares.data, u.name, true)}</td><td class="n">{count(shares.data, u.name, false)}</td></tr>)}</tbody></table>}</Tile>
    </div>
    {hist && <History {...hist} close={() => look(undefined)} />}
  </>;
}

const count = (s: T.Shares | undefined, name: string, write: boolean) => s?.shares.filter(x => x.smb.export !== "no" && (write ? x.smb.write : x.smb.read).includes(name)).length || "–";
export { ago };
