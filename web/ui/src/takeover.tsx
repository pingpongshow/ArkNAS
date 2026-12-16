// Everything that can be taken over from an Unraid system, one part after another.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import { Plan } from "./plan";
import { NextUnraid, Power } from "./power";
import { TrialStart, useTrial } from "./trial";
import { Folder } from "./fields";
import type * as T from "./types";
import { Card, Check, Link, Note, Select, Sure, Tag, useDo, Wrong } from "./ui";
import { listed } from "./words";

const Says = ({ all }: { all: string[] }) => all.length ? <ul class="small soft">{all.map(n => <li key={n}>{sentence(n)}</li>)}</ul> : null;

/** A list to choose from. What is here already can't be chosen again. */
function Choose({ all, on, set }: { all: T.ComingItem[]; on: string[]; set: (s: string[]) => void }) {
  return <>{all.map(x => <div key={x.name}><Check on={on.includes(x.name)} disabled={x.here} set={b => set(b ? [...on, x.name] : on.filter(n => n !== x.name))}>
    {x.name} {x.here ? <Tag kind="good">here already</Tag> : x.start ? <Tag>starts by itself</Tag> : null}</Check>
    <Says all={x.notes} />{x.risks.length > 0 && !x.here && <Note kind="warn"><strong>What it could do</strong><ul>{x.risks.map(r => <li key={r}>{sentence(r)}</li>)}</ul></Note>}</div>)}</>;
}

function Boxes({ c, pools, take, again, trial }: { trial: boolean; c: T.Coming; pools: string[]; again: () => void; take: (x: T.TakeOver) => Promise<boolean> }) {
  const v = useGet<T.DockerView>("/docker", 5), tasks = useGet<T.TaskTask[]>("/tasks", 3), d = c.docker, usual = (l: T.ComingItem[]) => l.filter(x => !x.here && (x.used || !!d.why)).map(x => x.name);
  const [apps, setApps] = useState<string[]>(), [groups, setGroups] = useState<string[]>(), [pool, setPool] = useState(""), [busy, work] = useState(false);
  const on = v.data?.state === "running", at = pool || d.pool || pools[0] || "", a = apps ?? usual(d.apps), g = groups ?? usual(d.groups);
  const used = d.apps.filter(x => x.used || d.why), rest = d.apps.filter(x => !x.used && !d.why), last = tasks.data?.filter(t => t.kind === "unraid docker").sort((s, t) => s.began < t.began ? 1 : -1)[0], task = last && !last.ended ? last : undefined;
  useEffect(() => { if (last?.ended) again(); }, [last?.ended]);
  const go = async (x: T.TakeOver) => { work(true); await take(x); v.again(); tasks.again(); work(false); };
  if (!d.on && !d.apps.length && !d.groups.length) return null;
  return <Card title="Containers"><div class="stack">
    {d.why && <Note kind="warn">{sentence(d.why)} Until then, only the templates can be seen, and not which containers there really were.</Note>}
    <Says all={d.notes} />
    {v.data && v.data.state !== "running" && v.data.state !== "off" ? <p>Docker is {v.data.state}{v.data.why && `: ${v.data.why}`}.</p> : !on ? <><p>{d.images ? "Docker is switched off here. It can use the images and volumes that Unraid has already. Their file isn't changed, and what changes during the trial is kept in a new folder on this pool." : "Docker is switched off here. Its own files will be on a pool, in a new folder. Unraid's stay where they are."}</p>
      {trial && !d.images && !d.why && <p class="small soft">Unraid's images are kept in a way that can't be used here, so they are loaded anew from the internet.</p>}
      {d.networks.length > 0 && <p class="small soft">These networks are made too: {d.networks.map(n => n.name + (n.subnet ? ` (${n.subnet})` : "")).join(", ")}.</p>}
      {pools.length ? <div class="row"><Select aria-label="Pool for Docker" value={at} set={setPool} of={pools} /><button class="main" disabled={busy} onClick={() => go({ docker: true, pool: at })}>Switch Docker on</button></div> : <Note kind="warn">Docker needs a pool. Take over or make one first.</Note>}</>
      : <><p>{!d.images && "The images are loaded anew from the internet. "}The folders that the containers use stay the same, so each goes on where it stopped. Unraid must not be running them at the same time.</p>
        <Choose all={d.groups} on={g} set={setGroups} /><Choose all={used} on={a} set={setApps} />
        {rest.length > 0 && <details><summary>{rest.length} {rest.length === 1 ? "template" : "templates"} without a container</summary><Choose all={rest} on={a} set={setApps} /></details>}
        {last?.error && <Note kind="bad">{sentence(last.error)}</Note>}{task ? <Note>{sentence(task.text || "They are being taken over")}</Note> : <div class="row"><button class="main" disabled={busy || !a.length && !g.length} onClick={() => go({ apps: a, groups: g })}>Take over {a.length + g.length}</button><Link to="/docker">See them</Link></div>}</>}
  </div></Card>;
}

function Machines({ c, pools, take }: { c: T.Coming; pools: string[]; take: (x: T.TakeOver) => Promise<boolean> }) {
  const v = useGet<T.VmView>("/vms", 10), d = c.vms, [mine, set] = useState<string[]>(), [pool, setPool] = useState(""), [busy, work] = useState(false);
  const on = v.data && v.data.state !== "off", at = pool || d.pool || pools[0] || "", m = mine ?? d.machines.filter(x => !x.here).map(x => x.name);
  const go = async (x: T.TakeOver) => { work(true); await take(x); v.again(); work(false); };
  if (!d.on && !d.machines.length) return null;
  return <Card title="Virtual machines"><div class="stack">
    {d.why && <Note kind="warn">{sentence(d.why)}</Note>}
    {!on ? pools.length ? <><p>Virtual machines are switched off here.</p><div class="row"><Select aria-label="Pool for virtual machines" value={at} set={setPool} of={pools} /><button class="main" disabled={busy} onClick={() => go({ vms: true, pool: at })}>Switch them on</button></div></> : <Note kind="warn">Virtual machines need a pool. Take over or make one first.</Note>
      : d.machines.length > 0 && <><p>Their disks stay where they are. What their firmware and their security chip had noted is taken over too.</p><Choose all={d.machines} on={m} set={set} />
        <div class="row"><button class="main" disabled={busy || !m.length} onClick={() => go({ machines: m })}>Take over {m.length}</button><Link to="/vms">See them</Link></div></>}
  </div></Card>;
}

/** The settings of the Backup plugin, and the plans for ZFS snapshots. */
function Copies({ c, busy, take }: { c: T.Coming; busy: boolean; take: (x: T.TakeOver) => Promise<boolean> }) {
  const b = c.backup, plans = c.plans ?? [], [mine, set] = useState<string[]>(), can = plans.filter(p => p.there && !p.here), on = mine ?? can.map(p => p.dataset);
  return <>
    {b && <Card title="Backups" icon="archive"><div class="stack"><p>The jobs of Unraid's Backup plugin are taken over switched off. They go on in the folders that the plugin used, so nothing is copied anew. Its versions count too: the oldest go when there are more than the job keeps. Look through each job, and then switch it on.</p>
      <div class="over"><table><thead><tr><th>Job</th><th>What</th><th>Where</th></tr></thead><tbody>{b.jobs.map(j => <tr key={j.id}><td>{j.name}</td><td>{b.sets.find(s => s.id === j.set)?.name}</td><td>{b.places.find(q => q.id === j.place)?.name}</td></tr>)}</tbody></table></div>
      <Says all={b.notes} /><div class="row"><button class="main" disabled={busy || b.here} onClick={() => take({ backup: true })}>{b.here ? "They are here" : "Take them over"}</button><Link to="/backup/jobs">See them</Link></div></div></Card>}
    {plans.length > 0 && <Card title="Plans for ZFS snapshots" icon="clock"><div class="stack"><p>How often snapshots were made on Unraid, and how long they were kept. Snapshots that are there already stay, and are never removed by these plans.</p>
      {plans.map(p => <div key={p.dataset}><Check on={p.here || on.includes(p.dataset)} disabled={p.here || !p.there} set={y => set(y ? [...on, p.dataset] : on.filter(n => n !== p.dataset))}>{p.dataset} {p.here ? <Tag kind="good">here already</Tag> : !p.there ? <Tag kind="warn">its pool isn't open here</Tag> : null}</Check>
        <div class="small soft">{([[p.hours, "hourly"], [p.days, "daily"], [p.weeks, "weekly"], [p.months, "monthly"], [p.years, "yearly"]] as [number, string][]).filter(q => q[0]).map(q => `${q[0]} ${q[1]}`).join(", ")}{p.children && ", with the datasets in it"}</div><Says all={p.notes} /></div>)}
      <div class="row"><button class="main" disabled={busy || !on.length} onClick={() => take({ plans: on })}>Take over {on.length}</button><Link to="/main">See the pools</Link></div></div></Card>}
  </>;
}

const address = (a: T.NetworkAddress) => [a.ipv4 === "dhcp" ? "an address from the router" : a.ipv4_address, a.ipv4_gateway && `over ${a.ipv4_gateway}`].filter(Boolean).join(", ") || "no address";

/** Says whether the stick's own idea of the disks still fits. */
function WayBack() {
  const c = useGet<T.TakeoverBack>("/takeover/back", 10), [off, power] = useState(false), b = c.data;
  const l = (all: string[]) => <ul>{all.map(n => <li key={n}>{sentence(n)}</li>)}</ul>;
  return <Card title="Back to Unraid"><div class="stack"><Wrong error={c.error} />
    {b && <>{b.answer === "no" ? <Note kind="bad"><strong>Don't start Unraid with this stick now. It could damage files.</strong>{l(b.why)}</Note>
      : b.answer === "first" ? <Note kind="warn"><strong>You can go back to Unraid, but something has to be done first.</strong></Note>
      : <Note kind="good"><strong>You can start Unraid with this stick again.</strong> Its disks and pools are as it knows them.</Note>}
      {b.first.length > 0 && l(b.first)}
      <details><summary>What will be different there</summary>{l(b.look)}</details>
      {b.answer !== "no" && <><p class="small soft">Switch the server off here, so that all disks are closed. Then take out ArkNAS's stick, put in Unraid's, and switch the server on. If you change anything about the disks there, read its stick again when you come back.</p><NextUnraid /><div><button onClick={() => power(true)}>Switch the server off …</button></div></>}</>}
    {off && <Power what="shutdown" close={() => power(false)} />}</div></Card>;
}

export function Takeover(p: Page) {
  const c = useGet<T.Coming>("/takeover"), d = useDo(), [ask, plan] = useState<{ ask: T.Ask; title: string }>(), [folder, setFolder] = useState(""), [ready, mark] = useState<string[]>(), [end, finish] = useState(false);
  const trying = !!useTrial()?.on;
  const pools = (p.pools ?? []).filter(x => x.state === "open").map(x => x.name), key = `${p.array?.state} ${pools.join()}`;
  useEffect(() => { if (c.data?.from) c.again(); }, [key]); // more can be read once its storage is there
  if (!c.data) return <><Wrong error={c.error} />{!c.error && <p class="soft">Looking …</p>}</>;
  const x = c.data, again = () => { p.again(); c.again(); };
  const read = (y: T.ReadStick) => d.go(async () => c.set(await call<T.Coming>("POST", "/takeover", y)));
  const take = (y: T.TakeOver) => d.go(async () => { await call("POST", "/takeover/take", y); c.set(await call<T.Coming>("GET", "/takeover")); });
  if (!x.from) return <>
    <p>Your disks, shares, users, containers and virtual machines can be taken over from Unraid. You choose what, step by step. Nothing on Unraid's boot stick is changed, and you can start the server from it again later. Once the stick was read, you can choose to only try ArkNAS.</p>
    <Wrong error={d.error} />
    <Card title="Unraid's boot stick"><div class="stack">
      {x.sticks.length ? x.sticks.map(s => <div class="row" key={s.part}><strong>{s.name || s.part}</strong><button class="main" disabled={d.busy} onClick={() => read({ part: s.part })}>Read its settings</button></div>)
        : <><p>Plug Unraid's boot stick into this server, while it's running. Nothing starts from it.</p><div><button disabled={d.busy} onClick={c.again}>Look again</button></div></>}
      <details><summary>The stick isn't here, but there is a copy of it</summary><form class="stack" onSubmit={e => { e.preventDefault(); read({ folder }); }}><Folder label="Folder with the copy" help="For example the unpacked ZIP file of Unraid's flash backup, in a share." value={folder} set={setFolder} of="system" /><div><button disabled={d.busy || !folder}>Read it</button></div></form></details>
    </div></Card></>;

  const set = ready ?? x.settings.filter(s => s.key).map(s => s.key), array = x.array && p.array?.state === "empty", left = x.pools.filter(q => !q.here);
  const people = x.users?.users ?? [], shares = x.shares?.shares ?? [];
  const bring = (what: "users" | "shares") => d.go(async () => { const take: T.Takeover = { from: x.from!, take: true }; await (what === "users" ? call("POST", "/users/import", take).then(() => x.pictures.length ? call("POST", "/takeover/take", { pictures: true } satisfies T.TakeOver) : undefined) : call("POST", "/shares/import", take)); c.again(); });
  return <div class="prose">
    <p>From <strong>{x.server || "the Unraid server"}</strong>{x.version && `, Unraid ${x.version}`}. Go from top to bottom. You can leave this page and come back until the server restarts.</p>
    <TrialStart />
    <Wrong error={d.error} />
    {x.left.length > 0 && <Note kind="warn">These files were too large to be read: {x.left.join(", ")}.</Note>}
    {(x.array || x.pools.length > 0) && <Card title="Disks"><div class="stack">
      {x.array && <div class="row"><strong>Array</strong>{array ? <button class="main" onClick={() => plan({ ask: { command: "array import", from: x.from }, title: "Take over the array" })}>Take over …</button> : <Tag kind="good">here already</Tag>}{!array && p.array?.state === "stopped" && <Link to="/main">Start it</Link>}</div>}
      {x.pools.map(q => <div class="row" key={q.name}><strong>Pool {q.name}</strong><span class="soft">{q.drives} {q.drives === 1 ? "drive" : "drives"}</span>{q.here && <Tag kind="good">here already</Tag>}</div>)}
      {left.length > 0 && <div><button class="main" onClick={() => plan({ ask: { command: "pool import", from: x.from }, title: "Take over the pools" })}>Take over {left.length === 1 ? "the pool" : "the pools"} …</button></div>}
      <p class="small soft">Nothing is written to the disks for this. You see each step before it's done.</p>
    </div></Card>}
    {(people.length > 0 || shares.length > 0) && <Card title="Users and shares"><div class="stack">
      {people.length > 0 && <><p><strong>{people.length} {people.length === 1 ? "user" : "users"}:</strong> {people.map(u => u.name).join(", ")}. Their passwords for shares stay the same. Who is here already stays as they are.{x.pictures.length > 0 && ` Their pictures come too: ${x.pictures.join(", ")}.`}</p><Says all={x.users!.notes} /><div><button class="main" disabled={d.busy} onClick={() => bring("users")}>Take over the users</button></div></>}
      {shares.length > 0 && <><p><strong>{shares.length} {shares.length === 1 ? "share" : "shares"}:</strong> {shares.map(s => s.name).join(", ")}. Shares that have settings here keep those.</p><Says all={x.shares!.notes} /><div class="row"><button class="main" disabled={d.busy} onClick={() => bring("shares")}>Take over the shares</button><Link to="/shares">See them</Link></div></>}
    </div></Card>}
    {x.settings.length > 0 && <Card title="Settings of the server"><div class="stack">
      <div class="over"><table><thead><tr><th /><th>Unraid</th><th>Now</th></tr></thead><tbody>{x.settings.map(s => <tr key={s.title}><td>{s.key ? <Check on={set.includes(s.key)} set={b => mark(b ? [...set, s.key] : set.filter(k => k !== s.key))}>{s.title}</Check> : s.title}{s.note && <small class="soft">{sentence(s.note)}</small>}</td><td>{s.was}</td><td>{s.now || "–"}</td></tr>)}</tbody></table></div>
      {set.includes("name") && <p class="small soft">A new name gets a new certificate. Don't run two servers with the same name.</p>}
      <div><button class="main" disabled={d.busy || !set.length} onClick={() => take({ settings: set })}>Take over {set.length}</button></div></div></Card>}
    <Boxes c={x} pools={pools} take={take} again={c.again} trial={trying} />
    {trying ? (x.vms.on || x.vms.machines.length > 0) && <Card title="Virtual machines"><p class="soft">They aren't part of the trial. You can take them over once you keep using ArkNAS.</p></Card> : <Machines c={x} pools={pools} take={take} />}
    <Copies c={x} busy={d.busy} take={take} />
    {x.network && <Card title="Network"><div class="stack"><p>On Unraid, the server had {listed(x.network.config.links.map(l => address(l.address)))}{x.network.config.links.some(l => l.vlans.length) && ", and VLANs"}.</p><Says all={x.network.notes} />
      {!x.network.sure && <p class="small soft">It isn't certain which network card was which. Check that on the next page.</p>}
      <div><button onClick={() => { history.pushState({ network: x.network!.config }, "", "/settings/net"); dispatchEvent(new PopStateEvent("popstate")); scrollTo(0, 0); }}>Fill in the network page with it</button></div></div></Card>}
    {x.vpn && <Card title="VPN"><div class="stack"><p>Unraid let devices connect from outside with WireGuard. If you take that over, they go on working as they are. Their keys are read from the stick for that, so it has to be plugged in.</p>
      {x.vpn.notes.length > 0 && <Note kind="warn"><ul>{x.vpn.notes.map(n => <li key={n}>{sentence(n)}</li>)}</ul></Note>}
      <div class="row"><button class="main" disabled={d.busy || x.vpn.here} onClick={() => take({ vpn: true })}>{x.vpn.here ? "Devices are here" : "Take it over"}</button><Link to="/settings/vpn">See it</Link></div></div></Card>}
    {x.scripts.length > 0 && <Card title="Scripts"><div class="stack"><p>Scripts are taken over with their schedules off. Check each before turning it on.</p>{x.scripts.map(s => <details key={s.name}><summary><strong>{s.name}</strong> <span class="soft">{s.when}</span> {s.unraid && <Tag kind="warn">uses commands that only Unraid has</Tag>} {s.here && <Tag kind="good">here already</Tag>}</summary>{s.says && <p>{s.says}</p>}{!!s.known?.length && <Note><strong>Some of it is built in here, so you may not need it:</strong><ul>{s.known.map(k => <li key={k}>{sentence(k)}</li>)}</ul></Note>}{!s.plan && <p class="soft">This server can't start it at that moment, so it only runs by hand.</p>}<pre>{s.text}</pre></details>)}
      <div class="row"><button class="main" disabled={d.busy || x.scripts.every(s => s.here)} onClick={() => take({ scripts: x.scripts.filter(s => !s.here).map(s => s.name) })}>Take them over</button><Link to="/tools/scripts">See them</Link></div></div></Card>}
    {x.plugins.length > 0 && <Card flat title="Plugins"><div class="over"><table><thead><tr><th>On Unraid</th><th>Here</th></tr></thead><tbody>{x.plugins.map(q => <tr key={q.name}><td>{q.name}</td><td>{q.here || <span class="soft">Nothing does its job yet</span>}{q.package && <div><Link class="button" to={"/plugins/" + q.package}>Install it</Link></div>}</td></tr>)}</tbody></table></div></Card>}
    {x.others.length > 0 && <Card title="Still to do by hand"><ul>{x.others.map(o => <li key={o}>{sentence(o)}</li>)}</ul></Card>}
    {!trying && <WayBack />}
    <div class="row"><button onClick={() => finish(true)}>I'm finished</button><span class="soft small">Then the copy of Unraid's settings is deleted from this server's memory.</span></div>
    {ask && <Plan {...ask} close={() => plan(undefined)} done={again} />}
    {end && <Sure title="Finished with Unraid's settings?" yes="Delete the copy" close={() => finish(false)} go={async () => { await call("DELETE", "/takeover"); c.again(); }}><p>What you took over stays. To take over more, read the stick again.</p></Sure>}
  </div>;
}
