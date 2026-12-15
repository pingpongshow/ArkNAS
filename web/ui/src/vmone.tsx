// The page of one machine: what it does now, its snapshots, its settings, and its whole description.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { bytes, call, sentence, useGet, when } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Link, Menu, Note, Sure, useDo, Wrong } from "./ui";
import { Says, Cards, Drives } from "./vms";
import { desktop, Snap, Turn, useActs } from "./vmacts";
import { Area } from "./vmadd";
import { Form, Risky } from "./vmform";
import { address, at, coresOf, Is, off, page, Sign, size, Use } from "./vmparts";

export function One(p: Page & { id: string }) {
  const { id, me } = p, v = useGet<T.VmView>("/vms", 3), change = me.can.includes("vms:change"), x = useGet<T.MachineSeen>(change ? at(id) : null), runs = change && v.data?.state === "running", a = useActs(me, runs, v.again), [raw, show] = useState(false), [saved, done] = useState(false), [left, gone] = useState(false);
  if (!v.data || change && !x.data && !x.error) return <Wrong error={v.error} />;
  const m = v.data.machines.find(q => q.id === id);
  if (!m) return left ? null : <Note kind="warn">There is no such machine. <Link to="/vms">All machines</Link></Note>;
  if (raw && x.data) return <Raw seen={x.data} back={() => { show(false); x.again(); }} />;
  const web = page(m), ip = address(m);
  return <div class="one vmone">
    <div class="head"><h1><Link to="/vms" class="up">Virtual machines</Link> <Icon name="right" size={16} /> {m.name}</h1><div class="right">{m.screen && change && !off(m) && <button type="button" class="iconed" onClick={() => a.show(m)}><Icon name="screens" size={17} />Screen</button>}{runs && <Turn m={m} a={a} />}<Menu label="More" items={a.menu(m)} /></div></div>
    <Wrong error={a.error ?? v.error ?? x.error} />{a.also}
    {v.data.state !== "running" && <Note kind="warn">Virtual machines can't run now. {v.data.why && sentence(v.data.why)}</Note>}
    <div class="card"><div class="in"><div class="vmnow"><Sign of={m.system} os={m.os} large /><dl class="facts">
      <div><dt>State</dt><dd><Is m={m} /><Says m={m} />{m.state === "saved" && <div class="small soft">Its memory is kept on the pool. It goes on where it was.</div>}</dd></div>
      <div><dt>Usage now</dt><dd><Use m={m} all /></dd></div>
      <div><dt>Processors and memory</dt><dd>{m.cpus === 1 ? "1 processor" : `${m.cpus} processors`}, {size(m.memory_mb)}<div class="small"><Link to={"/settings/cores#vm:" + m.id}>{coresOf(m.pinned)}</Link></div></dd></div>
      <div><dt>Reach it</dt><dd>{ip ? <span class="num">{ip}</span> : <span class="soft">no address known</span>}{web && <div><a href={web} target="_blank" rel="noopener">Web page</a></div>}{m.desktop && <div><button type="button" class="link" onClick={() => desktop(m)}>File for Remote Desktop</button></div>}{change && m.screen && <><div><button type="button" class="link" disabled={off(m)} onClick={() => a.ask("viewer", m)}>File for Remote Viewer …</button></div><div class="small">{m.outside_port ? <span class="num">{`VNC is on, port ${m.outside_port}`}</span> : <span class="soft">VNC for other programs is off</span>} <button type="button" class="link" onClick={() => a.ask("vnc", m)}>Change …</button></div></>}</dd></div></dl></div></div></div>
    <div class="card"><div class="in vminside"><Drives m={m} a={a} change={runs} disks={m.drives.filter(q => q.kind === "disk")} discs={m.drives.filter(q => q.kind === "disc")} /><Cards m={m} /><Own m={m} change={runs} again={v.again} /></div></div>
    {change && <Snapshots m={m} />}
    {x.data && <><div class="head vmhead"><h2>Settings</h2>{me.role === "admin" && <div class="right"><button type="button" class="iconed" onClick={() => show(true)}><Icon name="script" size={17} />Whole description (XML)</button></div>}</div>
      <Form key={x.data.text} me={me} pools={p.pools} start={x.data.machine} risks={x.data.risks} saved={saved} runs={!off(m)} after={() => { done(true); x.again(); v.again(); }} touched={() => done(false)} left={left} /></>}
    {runs && <Card title="Remove"><div class="row"><button type="button" class="danger" disabled={m.state !== "stopped" && m.state !== "waiting"} onClick={() => { gone(true); a.ask("remove", m); }}>Remove …</button>{!off(m) ? <span class="small soft">Shut it down first.</span> : m.state === "saved" && <span class="small soft">It's hibernated. Let it go on and shut it down first.</span>}</div></Card>}
  </div>;
}

/** The server's devices that it has. Those at USB go in and out while it runs. */
function Own({ m, change, again }: { m: T.VmSeen; change: boolean; again: () => void }) {
  const devs = useGet<T.VmDevice[]>("/vms/devices", m.state === "running" ? 10 : 0), d = useDo(), name = (i: string) => devs.data?.find(q => q.id === i)?.name ?? i, up = change && m.state === "running", plug = (usb: string, into: boolean) => d.go(async () => { await call("POST", at(m.id, "/plug"), { usb, in: into }); again(); });
  const list = devs.data?.filter(q => q.kind === "usb" && !q.busy && !m.own.includes(q.id) && !m.plugged.includes(q.id)) ?? [];
  return <section><h3>Devices of the server</h3><Wrong error={d.error} />{!m.own.length && !m.plugged.length && <p class="soft">It has none.</p>}<ul class="vmdrives">{m.own.map(i => <li key={i}><Icon name={i.includes(".") ? "card" : "plug"} size={18} /><div>{name(i)}<div class="small soft mono">{i}</div></div></li>)}
    {m.plugged.map(i => <li key={i}><Icon name="plug" size={18} /><div>{name(i)}<div class="small soft">until it's switched off</div></div>{up && <button type="button" disabled={d.busy} onClick={() => plug(i, false)}>Unplug</button>}</li>)}</ul>
    {up && (list.length ? <Menu label="Plug in a USB device" items={list.map(q => [q.by ? `${q.name} (${q.by} has it)` : q.name, () => { plug(q.id, true); }, "plug"])} /> : <p class="small soft">There is no other USB device that it could get.</p>)}</section>;
}

/** Snapshots of a machine: copies of its disks that need no room until something changes. */
function Snapshots({ m }: { m: T.VmSeen }) {
  const p = at(m.id, "/snapshots"), [busy, set] = useState(false), g = useGet<T.VmSnapshots>(p, busy ? 2 : 0), [making, begin] = useState(false), [ask, about] = useState<{ what: "back" | "drop"; s: T.VmSnapshot }>();
  const still = off(m) && m.state !== "saved", list = g.data?.snapshots ?? [];
  useEffect(() => { set(!!g.data?.busy); }, [g.data?.busy]);
  useEffect(() => { if (g.data && g.data.snapshots.length !== m.snapshots) g.again(); }, [m.snapshots]);
  return <Card flat={list.length > 0} title="Snapshots" icon="camera" right={<button type="button" disabled={!!g.data?.busy || m.state === "saved"} title={m.state === "saved" ? "It's hibernated. Let it go on first." : undefined} onClick={() => begin(true)}>Make a snapshot …</button>}>
    {(g.error || g.data?.error || g.data?.busy || !list.length) && <div class={list.length ? "in" : ""}><Wrong error={g.error} />{g.data?.error && <Note kind="bad">The last one didn't work. {sentence(g.data.error)}</Note>}{g.data?.busy && <Note>{sentence(g.data.busy)}</Note>}{g.data && !list.length && <p class="soft">There are none. A snapshot keeps the disks and settings as they are now, so that you can go back to them.</p>}</div>}
    {list.length > 0 && <div class="over"><table><thead><tr><th>Name</th><th>Made</th><th class="n">Free without it</th><th /></tr></thead><tbody>{list.map(s => <tr key={s.name}><td><strong>{s.name}</strong>{s.comment && <div class="small soft">{s.comment}</div>}{s.ran && <div class="small soft">{s.calm ? "while it ran" : "while it ran, as after a power cut"}</div>}</td><td class="small nowrap">{when(s.made)}</td><td class="n">{s.copied ? bytes(s.bytes) : s.alone_bytes === undefined || s.alone_bytes < 0 ? <span class="soft">–</span> : bytes(s.alone_bytes)}</td><td class="act"><div class="row"><button type="button" disabled={!still} title={still ? undefined : "To go back to one, shut the machine down first."} onClick={() => about({ what: "back", s })}>Go back …</button><button type="button" onClick={() => about({ what: "drop", s })}>Remove …</button></div></td></tr>)}</tbody></table></div>}
    {making && <Snap m={m} close={() => begin(false)} done={g.set} />}
    {ask && <Sure danger title={ask.what === "back" ? `Make ${m.name} as it was?` : `Remove the snapshot ${ask.s.name}?`} yes={ask.what === "back" ? "Go back" : "Remove"} close={() => about(undefined)} go={async () => { g.set(ask.what === "back" ? await call<T.VmSnapshots>("POST", `${p}/${encodeURIComponent(ask.s.name)}/back`) : await call<T.VmSnapshots>("DELETE", `${p}/${encodeURIComponent(ask.s.name)}`)); }}>{ask.what === "back" ? <><p>Its disks and settings become as they were on {when(ask.s.made)}. What was written on its disks since then is gone for good.</p><p>If you may need it, make a snapshot of the present state first. The other snapshots stay.</p></> : <p>The machine stays as it is now. You can't go back to {when(ask.s.made)} any more.</p>}</Sure>}</Card>;
}

function Raw({ seen, back }: { seen: T.MachineSeen; back: () => void }) {
  const [text, put] = useState(seen.text), [risks, warn] = useState<string[]>(), d = useDo(), set = (s: string) => { put(s); warn(undefined); };
  return <div class="one"><div class="head"><h1><Link to="/vms" class="up">Virtual machines</Link> <Icon name="right" size={16} /> {seen.machine.name}</h1><div class="right"><button type="button" onClick={back}>As a form</button></div></div>
    <form onSubmit={e => { e.preventDefault(); d.go(async () => {
      if (!risks) { const l = (await call<T.MachineSeen>("PUT", "/vms/text", { id: seen.machine.id, text, look: true })).risks; if (l.some(r => !seen.risks.includes(r))) return warn(l); }
      await call("PUT", "/vms/text", { id: seen.machine.id, text }); back();
    }); }}><div class="card"><div class="in"><p class="soft">This is libvirt's whole description. A mistake is refused, and the old one stays.</p><Area text={text} set={set} rows={34} /></div></div>
      <Risky list={risks} /><Wrong error={d.error} /><div class="save"><button class="main" disabled={d.busy || text === seen.text}>{risks ? "Save it anyway" : "Save"}</button><button type="button" onClick={back}>Cancel</button></div></form></div>;
}
