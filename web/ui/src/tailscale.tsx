// Tailscale: how it is, the devices, and its settings.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { Tile } from "./dashboard";
import { Icon } from "./icons";
import { ago, bytes, call, day, number, sentence, useGet } from "./api";
import { Folder } from "./fields";
import { usePack } from "./plugpack";
import { TailscalePackage } from "./tailpack";
import type * as T from "./types";
import { Card, Check, Field, go, Link, Note, SaveBar, Select, State, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";
import { word } from "./words";

type Settings = Pick<T.TailnetView, "on" | "server" | "networks" | "exit" | "accept" | "use" | "away" | "names" | "ssh" | "closed" | "files" | "port" | "relay">;
const own = (v: T.TailnetView): Settings => ({ on: v.on, server: v.server, networks: v.networks, exit: v.exit, accept: v.accept, use: v.use, away: v.away, names: v.names, ssh: v.ssh, closed: v.closed, files: v.files, port: v.port, relay: v.relay });
const parts: [string, string][] = [["", "Overview"], ["devices", "Devices"], ["containers", "Containers"], ["lock", "Lock"], ["information", "Information"], ["settings", "Settings"], ["version", "Version"]];
type Part = { v: T.TailnetView; set: (v: T.TailnetView) => void; change: boolean };

/** The connection to the owner's other devices by Tailscale. */
export function TailscaleSettings(page: Page) {
  const { me, path } = page;
  const g = useGet<T.TailnetView>("/tailscale", 4), v = g.data, at = path[1] ?? "", change = me.role === "admin" && me.can.includes("network:change");
  if (!v) return <Wrong error={g.error} />;
  if (v.state === "missing") return <><Note kind={v.on ? "warn" : ""}><strong>Tailscale isn't installed.</strong> {me.role === "admin" ? "It's a free package of ArkNAS, and takes a minute." : "An administrator can install it on the page Plugins."}</Note><Offer>{me.role === "admin" && <div class="row"><Link class="button main" to="/plugins/tailscale">Install Tailscale</Link></div>}</Offer></>;
  const part = { v, set: g.set, change };
  return <><div class="subtabs"><nav aria-label="Parts of Tailscale">{parts.map(([k, t]) => <Link key={k} to={"/settings/tailscale" + (k && "/" + k)} aria-current={k === at ? "page" : undefined}>{t}</Link>)}</nav></div>
    {at === "containers" ? <Boxes change={change} /> : at === "devices" ? <Devices {...part} /> : at === "lock" ? <Lock {...part} /> : at === "information" ? <Information {...part} /> : at === "settings" ? <Change {...part} /> : at === "version" ? <TailscalePackage {...page} /> : <Overview {...part} />}</>;
}

const boxSays: Record<string, [string, string]> = { connected: ["good", word("connected")], "sign-in": ["warn", "waits for you to sign in"], approve: ["warn", "waits for approval"], starting: ["", word("starting")], stopped: ["", "not running"], missing: ["warn", "Tailscale isn't installed"] };

/** Containers that are devices of their own. */
function Boxes({ change }: { change: boolean }) {
  const g = useGet<T.TailBoxes>("/tailscale/containers", 4), d = useDo(), l = g.data?.containers;
  if (!l) return <Wrong error={g.error} />;
  return <><Wrong error={d.error} />{!l.length ? <Note>None. Turn it on in a container's settings, under Network and ports.</Note> :
    <Card title="Containers" flat icon="box"><div class="over"><table class="plugstack"><thead><tr><th>Container</th><th>State</th><th>Reached at</th><th /></tr></thead><tbody>{l.map(x => { const [kind, text] = x.gone ? ["", "switched off"] : boxSays[x.state] ?? ["", x.state]; return <tr key={x.container}>
      <td><strong>{x.gone ? x.container : <Link to={`/docker/app/${encodeURIComponent(x.container)}`}>{x.container}</Link>}</strong></td>
      <td><Tag kind={kind}>{text}</Tag>{x.why && <div class="small bad">{sentence(x.why)}</div>}</td>
      <td>{x.web && <div><a href={x.web} target="_blank" rel="noopener noreferrer">{x.web}</a></div>}{x.ips?.map(a => <div key={a} class="mono small">{a}</div>)}{!x.web && x.dns && <div class="small soft">{x.dns}</div>}</td>
      <td class="end">{x.sign_in ? <a class="button main" href={x.sign_in} target="_blank" rel="noopener noreferrer">Sign in</a> : x.gone && change && <button type="button" disabled={d.busy} title="Deletes who it was at Tailscale. Remove it there too, in the list of your devices" onClick={() => d.go(async () => g.set(await call<T.TailBoxes>("DELETE", `/tailscale/containers/${encodeURIComponent(x.container)}`)))}>Forget it</button>}</td></tr>; })}</tbody></table></div></Card>}</>;
}

const inside = (v: T.TailnetView) => v.state === "connected" || v.state === "approve";

/** What it can do, for somebody who doesn't use it yet. */
function Offer({ children }: { children?: preact.ComponentChildren }) {
  const can: [string, string, string][] = [["mesh", "Reach the server from anywhere", "Your phone and computers connect to it as if they were at home. Nothing is opened in your router."], ["tree", "Reach the whole network at home", "Printers, cameras and other devices too, if you offer your network."], ["globe", "Surf through your home", "In a hotel or café, the internet goes through this server."], ["box", "Share one container", "A container can be a device of its own, with its own name."], ["arrive", "Send files to the server", "From the share menu of your phone, with Taildrop."], ["script", "Sign in with SSH", "Without keys and passwords, by who you are at Tailscale."]];
  return <Card title="What Tailscale does" icon="mesh"><div class="stack"><p>Needs a Tailscale account or your own Headscale server.</p>
    <ul class="tailcan">{can.map(([i, t, x]) => <li key={t}><Icon name={i} size={20} /><div><strong>{t}</strong><div class="small soft">{x}</div></div></li>)}</ul>{children}</div></Card>;
}

/** The facts about the connection. */
const Connection = ({ v }: { v: T.TailnetView }) => <Card title="Connection" icon="server" right={<State of={v.state === "connected" ? "running" : "waiting"} text={v.state === "connected" ? word("connected") : "waiting"} />}><dl class="plugfacts">
  <dt>Host name</dt><dd>{v.name}</dd><dt>DNS name</dt><dd class="mono">{v.dns || "none"}</dd>
  {v.ips?.map(a => <><dt>{a.includes(":") ? "IPv6 address" : "IPv4 address"}</dt><dd><a class="mono" href={`${location.protocol}//${a.includes(":") ? `[${a}]` : a}`}>{a}</a></dd></>)}
  <dt>MagicDNS suffix</dt><dd>{v.suffix ? <><span class="mono">{v.suffix}</span>{!v.magic && <span class="soft"> (MagicDNS is off)</span>}</> : "none"}</dd>
  <dt>Network</dt><dd>{v.network || "none"}</dd>{v.owner && <><dt>Signed in by</dt><dd>{v.owner}</dd></>}
  <dt>Devices</dt><dd><Link to="/settings/tailscale/devices">{v.devices.length === 1 ? "1 other" : `${v.devices.length} others`}</Link>, {v.devices.filter(x => x.online).length} online</dd></dl></Card>;

function Overview({ v, set, change }: Part) {
  const d = useDo(), [proof, prove] = useProof(), pack = usePack("tailscale"), [net, type] = useState(""), again = () => d.go(async () => set(await call<T.TailnetView>("POST", "/tailscale/sign-in")));
  const put = (x: Partial<Settings>) => d.go(async () => set(await prove(own_password => call<T.TailnetView>("PUT", "/tailscale", { ...own(v), ...x, own_password }))));
  const soon = year(v.until) && +new Date(v.until!) - Date.now() < 14 * 864e5, exits = v.devices.filter(x => x.exit), auto = pack.v?.auto, add = (n: string) => { if (n && !v.networks.includes(n)) put({ networks: [...v.networks, n] }).then(ok => ok && type("")); };
  const row = (name: string, help: string, on: boolean | undefined, turn: (b: boolean) => void, text?: string) => <tr key={name}><td><strong>{name}</strong><div class="small soft">{help}</div></td><td><Tag kind={on ? "good" : ""}>{text ?? (on ? word("on") : word("off"))}</Tag></td><td class="end">{change && <button type="button" disabled={d.busy || pack.busy} onClick={() => turn(!on)}>{on ? "Switch off" : "Switch on"}<span class="unseen">: {name}</span></button>}</td></tr>;
  const link = (name: string, help: string, on: boolean, text: string) => <tr key={name}><td><strong>{name}</strong><div class="small soft">{help}</div></td><td><Tag kind={on ? "good" : ""}>{text}</Tag></td><td class="end">{change && <Link class="button" to="/settings/tailscale/settings">Change<span class="unseen">: {name}</span></Link>}</td></tr>;
  return <><Wrong error={d.error ?? (change ? pack.error : undefined)} />{v.why && <Note kind="bad">{sentence(v.why)}</Note>}
    {v.state === "off" && <Offer>{change && <div class="row"><button type="button" class="main" disabled={d.busy} onClick={() => put({ on: true })}>Switch it on</button><Link to="/settings/tailscale/settings">Look at the settings first</Link></div>}</Offer>}
    {v.state === "starting" && <Note>It's starting …</Note>}
    {v.sign_in ? <Note kind="warn"><strong>{v.state === "sign-in" ? "Sign in to connect this server." : "The page to sign in anew is ready."}</strong> <p><a class="button main" href={v.sign_in} target="_blank" rel="noopener noreferrer">Open the page to sign in</a></p></Note> : v.state === "sign-in" && <Note kind="warn"><strong>Sign in to connect this server.</strong> {change ? "Asking for the page to sign in …" : "Only an administrator can do that."}</Note>}
    {v.state === "approve" && <Note kind="warn">The server is signed in. It still has to be approved on Tailscale's page for administrators.</Note>}
    {v.notes.map(n => <Note key={n.text} kind="warn"><strong>{sentence(n.text)}</strong>{n.do && <> {sentence(n.do)}</>}</Note>)}
    {v.waiting && <Note kind="warn"><strong>What this server offers isn't allowed yet.</strong> Allow its networks, or its way to the internet, for this server on Tailscale's page for administrators.</Note>}
    {v.lock.on && !v.lock.signed && <Note kind="warn"><strong>Your devices only accept new ones that a trusted device has signed.</strong> <Link to="/settings/tailscale/lock">Look at the lock</Link></Note>}
    {v.lock.trusted && v.lock.out.length > 0 && <Note kind="warn"><strong>{v.lock.out.length === 1 ? "A device waits" : `${v.lock.out.length} devices wait`} for a signature.</strong> <Link to="/settings/tailscale/lock">Look at the lock</Link></Note>}
    {soon && !v.sign_in && <Note kind="warn"><strong>The sign-in runs out on {day(new Date(v.until!))}.</strong> After that, the server can't be reached by Tailscale until somebody signs in again. {change && <button type="button" class="link" disabled={d.busy} onClick={again}>Sign in anew</button>}</Note>}
    {v.state !== "off" && <div class="plugtwo"><div>{inside(v) && <Connection v={v} />}
      <Card title="Networks that this server offers" icon="tree"><div class="stack">{v.networks.length ? <ul class="plugnets">{v.networks.map(n => <li key={n}><span>{n === "home" ? <>The network at home <span class="soft mono">{v.homes.join(", ")}</span></> : <span class="mono">{n}</span>}</span>{change && <button type="button" class="quiet" disabled={d.busy} aria-label={`Remove ${n === "home" ? "the network at home" : n}`} title="Remove" onClick={() => put({ networks: v.networks.filter(y => y !== n) })}><Icon name="cross" size={15} thick={2.2} /></button>}</li>)}</ul> : <p class="soft">None. Only this server itself can be reached.</p>}
        {change && <>{!v.networks.includes("home") && <div class="row"><button type="button" disabled={d.busy} onClick={() => add("home")}>Add the network at home</button></div>}<div class="row"><Text class="mono" aria-label="Another network" placeholder="192.0.2.0/24" value={net} set={type} onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); add(net.trim()); } }} /><button type="button" disabled={d.busy || !net.trim()} onClick={() => add(net.trim())}>Add</button></div></>}</div></Card></div>
    <div><Card title="Configuration" icon="gear" flat><div class="over"><table class="plugstack tailset"><thead><tr><th>Setting</th><th>Now</th><th /></tr></thead><tbody>
      {change && pack.v && row("Newer versions by itself", `Version ${v.version || pack.v.package?.version || ""} is in use.`, auto, b => pack.choose(pack.v!.choice, b))}
      {row("Use networks of other devices", "Such as the network of another house.", v.accept, accept => put({ accept }))}
      {row("Use the names of other devices", "Programs on this server find them by MagicDNS.", v.names, n => put({ names: n }))}
      {row("Sign in with Tailscale's SSH", "Your access rules at Tailscale say who may.", v.ssh, ssh => put({ ssh }))}
      {row("Offer the internet", "Other devices can surf through this server, as an exit node.", v.exit, exit => put({ exit, ...(exit ? { use: "", away: false } : {}) }))}
      <tr><td><strong>Go to the internet through</strong><div class="small soft">An exit node among your devices.</div></td><td colSpan={2}>{change && (exits.length || v.use) ? <Select aria-label="Go to the internet through" disabled={d.busy} value={v.use ?? ""} set={use => put({ use, ...(use ? { exit: false } : { away: false }) })} of={[["", "its own way"], ...exits.map((q): [string, string] => [q.ip, q.name + (q.online ? "" : " (away)")])]} /> : <span class="soft">{v.use ? exits.find(q => q.ip === v.use)?.name ?? v.use : "its own way. No device offers another"}</span>}</td></tr>
      {!!v.use && row("Network at home stays reachable", "While it goes to the internet through another device.", !v.away, b => put({ away: !b }))}
      {link("Files that are sent here", "With Taildrop.", !!v.files, v.files || "off")}
      {link("Relay for your devices", "They use it if they don't reach each other directly.", !!v.relay, v.relay ? `port ${v.relay}` : word("off"))}
    </tbody></table></div></Card></div></div>}{proof}</>;
}
const year = (s?: string) => !!s && new Date(s).getFullYear() > 1980;

/** Tailnet Lock: which keys may let devices in, and who waits. */
function Lock({ v, set, change }: Part) {
  const d = useDo(), [proof, prove] = useProof(), l = v.lock;
  if (!inside(v)) return <Note>The lock is shown once the server is connected.</Note>;
  const sign = (key: string) => d.go(async () => set(await prove(own_password => call<T.TailnetView>("POST", "/tailscale/lock/sign", { key, own_password }))));
  return <><Wrong error={d.error} />
    <Card title="Tailnet Lock" icon="key" right={<Tag kind={l.on ? "good" : ""}>{l.on ? word("on") : word("off")}</Tag>}><div class="stack"><p>New devices must be signed by a trusted device.</p>
      {!l.on && <p class="soft">Off: any device signing in with your account is accepted. Turn it on in Tailscale's admin console.</p>}
      <dl class="plugfacts">{l.on && <><dt>This server</dt><dd>{l.signed ? <span class="good">is signed</span> : <span class="bad">isn't signed yet, so the others don't accept it</span>}</dd><dt>May sign others</dt><dd>{l.trusted ? word("yes") : word("no")}</dd></>}
        {l.own && <><dt>Its lock key</dt><dd class="mono">{l.own}</dd></>}{l.key && <><dt>Sign it with</dt><dd class="mono">tailscale lock sign {l.key}</dd></>}</dl>
      {l.key && <p class="small soft">Enter this on one of your trusted devices.</p>}{!l.on && l.own && <p class="small soft">Use this key if the server should be one of the trusted devices.</p>}{l.on && !l.trusted && l.own && <p class="small soft">Add its key to the trusted ones at Tailscale if it should be able to sign others.</p>}</div></Card>
    {l.on && <Card title="Waiting for a signature" flat icon="clock">{!l.out.length ? <p class="in soft">No device waits.</p> : <div class="over"><table class="plugstack"><thead><tr><th>Device</th><th>Addresses</th><th>Key</th><th /></tr></thead><tbody>{l.out.map(x => <tr key={x.key}><td><strong>{x.name}</strong></td><td class="mono small">{x.ips?.map(a => <div key={a}>{a}</div>)}</td><td class="mono small">{x.key}</td><td class="end">{change && l.trusted && <button type="button" disabled={d.busy} onClick={() => sign(x.key)}>Sign<span class="unseen"> {x.name}</span></button>}</td></tr>)}</tbody></table></div>}</Card>}
    {l.on && <Card title="Keys that may sign" flat icon="key"><div class="over"><table class="plugstack"><thead><tr><th>Key</th><th>Votes</th></tr></thead><tbody>{l.keys.map(k => <tr key={k.key}><td><span class="mono small">{k.key}</span> {k.own && <Tag kind="good">this server</Tag>}</td><td>{k.votes}</td></tr>)}</tbody></table></div></Card>}{proof}</>;
}

/** All facts in one place. */
function Information({ v }: Part) {
  if (v.state === "off") return <Note>Tailscale is switched off, so there is nothing to say yet.</Note>;
  const is = (b: boolean, good = true) => <span class={b === good ? "good" : good ? "bad" : ""}>{b ? word("yes") : word("no")}</span>;
  return <div class="plugtwo"><div><Card title="State" icon="info"><dl class="plugfacts"><dt>Version</dt><dd>{v.version || "unknown"}</dd>
      <dt>Health</dt><dd>{v.why ? <span class="bad">{sentence(v.why)}</span> : v.notes.length ? v.notes.map(n => <div key={n.text}>{sentence(n.text)}</div>) : <span class="good">No problems</span>}</dd>
      <dt>Signed in</dt><dd>{is(inside(v))}</dd><dt>In the list of devices</dt><dd>{is(v.listed)}</dd><dt>Online</dt><dd>{is(v.online)}</dd>
      <dt>Sign-in runs out</dt><dd>{!inside(v) ? "–" : year(v.until) ? day(new Date(v.until!)) : "never"}</dd><dt>Tags</dt><dd>{v.tags?.join(", ") || "none"}</dd><dt>Lock</dt><dd>{v.lock.on ? word("on") : word("off")}{v.lock.on && (v.lock.signed ? ", this server is signed" : ", this server isn't signed")}</dd>
      <dt>You're connected by Tailscale</dt><dd>{v.via ? word("yes") : "no, over the network at home"}</dd><dt>Nearest relay</dt><dd>{v.near || "none yet"}</dd></dl></Card></div>
    <div>{inside(v) && <Connection v={v} />}<Card title="Good to know" icon="book"><ul><li>Reports about how you use it are never sent to Tailscale.</li><li>Its key is kept on the stick, and only the system can read it.</li><li>Funnel, which opens a page to the whole internet, isn't offered, because everybody could then reach this server.</li></ul></Card></div></div>;
}

function Devices({ v, change }: Part) {
  const [q, seek] = useState(""), [only, show] = useState(""), [who, whose] = useState(""), [tests, tell] = useState<Record<string, T.TailnetPing | "now" | Error>>({});
  if (!inside(v)) return <Note>The devices are shown once the server is connected.</Note>;
  if (!v.devices.length) return <Note>There are no others yet. Install Tailscale on your phone or computer, and sign in there with the same account.</Note>;
  const rented = v.devices.filter(x => x.rented).length, owners = [...new Set(v.devices.filter(x => !x.rented).map(x => x.owner ?? "").filter(Boolean))].sort();
  const fits = (x: T.TailnetDevice) => only === "rented" ? !!x.rented : (!x.rented || x.used) && (only === "online" ? x.online : only === "away" ? !x.online : only === "exit" ? x.exit : only === "networks" ? !!x.networks?.length : true);
  const w = q.toLowerCase().split(/\s+/).filter(Boolean), list = v.devices.filter(x => fits(x) && (!who || x.owner === who) && w.every(s => `${x.name} ${x.dns} ${x.ips?.join(" ")} ${x.system} ${x.owner}`.toLowerCase().includes(s))).sort((a, b) => +b.online - +a.online || a.name.localeCompare(b.name));
  const test = async (ip: string) => { tell(t => ({ ...t, [ip]: "now" })); const r = await call<T.TailnetPing>("POST", "/tailscale/test", { ip }).catch((e: Error) => e); tell(t => ({ ...t, [ip]: r })); };
  const way = (x: T.TailnetDevice) => !x.online || !x.active ? <span class="soft">{x.online ? "no traffic now" : "–"}</span> : x.direct ? <>directly<div class="small soft mono">{x.at}</div></> : x.peer ? "through a relay of your own" : <>through a relay<div class="small soft">{x.relay}</div></>;
  return <><div class="row tailsift"><input type="search" aria-label="Search devices" placeholder="Search" value={q} onInput={e => seek(e.currentTarget.value)} />
      <Select aria-label="Which devices" value={only} set={show} of={[["", "All devices"], ["online", "Online"], ["away", "Away"], ["exit", "Offer the internet"], ["networks", "Offer networks"], ...(rented ? [["rented", `Mullvad (${rented})`] as [string, string]] : [])]} />
      {owners.length > 1 && <Select aria-label="Whose devices" value={who} set={whose} of={[["", "Everybody's"], ...owners.map((o): [string, string] => [o, o])]} />}<span class="soft small">{list.length === 1 ? "1 device" : `${list.length} devices`}, {list.filter(x => x.online).length} online</span></div>
    <Card title="Devices" flat icon="mesh">{!list.length ? <p class="in soft">No device fits that.</p> : <div class="over"><table class="plugstack taildev"><thead><tr><th>Name</th><th>Addresses</th><th>State</th><th>Internet</th><th>Connection</th><th class="n">Received</th><th class="n">Sent</th><th /></tr></thead><tbody>{list.map(x => { const t = tests[x.ip]; return <tr key={x.ip + x.name}>
      <td><strong>{x.name}</strong>{x.dns && <div class="small soft mono">{x.dns}</div>}<div class="small soft">{[x.system, x.owner].filter(Boolean).join(", ")}</div>{!!x.networks?.length && <div class="small soft">offers {x.networks.join(", ")}</div>}</td>
      <td class="mono small">{(x.ips ?? [x.ip]).map(a => <div key={a}>{a}</div>)}</td>
      <td>{x.expired ? <Tag kind="warn">has to sign in again</Tag> : x.online ? <Tag kind="good">online</Tag> : <span class="soft">{x.seen ? `seen ${ago(x.seen)}` : "away"}</span>}</td>
      <td data-is="Internet" class={x.exit || x.used ? "" : "none"}>{x.used ? <Tag kind="good">in use</Tag> : x.exit ? "offered" : <span class="soft">–</span>}</td><td data-is="Connection" class={x.online ? "" : "none"}>{way(x)}</td>
      <td data-is="Received" class={"n" + (x.received ? "" : " none")}>{x.received ? bytes(x.received) : <span class="soft">–</span>}</td><td data-is="Sent" class={"n" + (x.sent ? "" : " none")}>{x.sent ? bytes(x.sent) : <span class="soft">–</span>}</td>
      <td class="end">{change && <button disabled={t === "now"} title="Test the connection" onClick={() => test(x.ip)}>Test<span class="unseen"> the connection to {x.name}</span></button>}{t && <div class="small" role="status">{t === "now" ? "Trying …" : t instanceof Error ? <span class="bad">{t.message}</span> : t.reached ? <span class="good">{t.direct ? `Reached directly in ${number(t.ms)} ms` : t.relay ? `Reached through the relay ${t.relay} in ${number(t.ms)} ms` : `Reached through a relay in ${number(t.ms)} ms`}</span> : <span class="bad">{sentence(t.why ?? "it doesn't answer")}</span>}</div>}</td></tr>; })}</tbody></table></div>}</Card>
    {rented > 0 && only !== "rented" && <p class="small soft">{rented} exit nodes of Mullvad aren't in this list. Choose “Mullvad” above to see them.</p>}</>;
}

const names: Record<keyof Settings, string> = { on: "Switch it on", server: "A server of my own (Headscale)", networks: "Networks", exit: "The internet", accept: "Networks that other devices offer", use: "Way to the internet", away: "The network at home can be reached meanwhile", names: "Names of the other devices", ssh: "Sign in with SSH", closed: "What can be reached on this server", files: "Files that are sent to this server", port: "Fixed port", relay: "Port as a relay" };
const same = (a: unknown, b: unknown) => JSON.stringify(a ?? "") === JSON.stringify(b ?? "") || (a || "") === (b || "");

function Change({ v, set: show, change }: Part) {
  const [mine, put] = useState<Partial<Settings>>({}), [saved, mark] = useState(false), [net, type] = useState(""), [ask, about] = useState<"out" | "forget">(), d = useDo(), act = useDo(), [proof, prove] = useProof();
  const was = own(v), x = { ...was, ...mine }, set = (y: Partial<Settings>) => { put({ ...mine, ...y }); mark(false); }, changes = (Object.keys(names) as (keyof Settings)[]).filter(k => !same(x[k], was[k])).map(k => names[k]);
  const save = () => d.go(async () => { show(await prove(own_password => call<T.TailnetView>("PUT", "/tailscale", { ...x, own_password }))); put({}); mark(true); });
  const add = (n: string) => { if (n && !x.networks.includes(n)) set({ networks: [...x.networks, n] }); type(""); }, exits = v.devices.filter(q => q.exit), closed = (k: string) => x.closed.includes(k), close = (k: string, open: boolean) => set({ closed: open ? x.closed.filter(c => c !== k) : [...x.closed, k].sort() });
  return <><fieldset disabled={!change}>
    <Card title="Tailscale" icon="mesh"><div class="stack"><Check on={x.on} set={on => set({ on })} help="It also works while the array is stopped. Reports to the company are never sent.">Switch it on</Check>
      <details open={!!x.server}><summary>A server of my own (Headscale)</summary><Field label="Its address" help={inside(v) ? "Sign out first to change it." : "Empty for Tailscale itself."}><Text value={x.server ?? ""} set={server => set({ server })} placeholder="https://head.example.org" disabled={inside(v)} /></Field></details></div></Card>
    <div class="plugtwo"><div>
    <Card title="What your devices reach through this server" icon="tree"><div class="stack">
      <div class="field" role="group" aria-label="Networks"><span>Networks</span><div>{x.networks.length ? <ul class="plugnets">{x.networks.map(n => <li key={n}><span>{n === "home" ? <>The network at home <span class="soft mono">{v.homes.join(", ")}</span></> : <span class="mono">{n}</span>}</span><button type="button" class="quiet" aria-label={`Remove ${n === "home" ? "the network at home" : n}`} title="Remove" onClick={() => set({ networks: x.networks.filter(y => y !== n) })}><Icon name="cross" size={15} thick={2.2} /></button></li>)}</ul> : <p class="soft">None. Only this server itself can be reached.</p>}
        {!x.networks.includes("home") && <p><button type="button" onClick={() => add("home")}>Add the network at home</button></p>}
        <div class="row"><Text class="mono" aria-label="Another network" placeholder="192.0.2.0/24" value={net} set={type} onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); add(net.trim()); } }} /><button type="button" disabled={!net.trim()} onClick={() => add(net.trim())}>Add</button></div></div></div>
      <Check on={x.exit} set={exit => set({ exit })} help="Useful in a hotel's network: the connection then goes through your home.">The internet</Check><p class="small soft">You also have to allow networks and the internet for this server on Tailscale's page for administrators.</p></div></Card>
    <Card title="What can be reached on this server" icon="wall"><div class="stack"><p class="soft">This counts for connections by Tailscale. The firewall counts for all others.</p>
      <Check on={!closed("pages")} set={b => close("pages", b)} help="The address in the browser with which you manage the server.">These pages</Check><Check on={!closed("shares")} set={b => close("shares", b)} help="Files by SMB and NFS.">Shares</Check><Check on={!closed("ssh")} set={b => close("ssh", b)} help="The usual way with a key or a password.">SSH</Check></div></Card>
    </div><div>
    <Card title="What this server uses" icon="globe"><div class="stack">
      <Check on={x.accept} set={accept => set({ accept })} help="Such as the network of another house, or that of your parents.">Networks that other devices offer</Check>
      <Check on={x.names} set={n => set({ names: n })} help="Lets this server resolve your Tailscale device names.">Names of the other devices</Check>
      <Field label="Way to the internet" help={exits.length || x.use ? "All that the server does on the internet then goes through that device." : "None of your devices offers the internet yet."}><Select value={x.use ?? ""} set={use => set({ use, ...(use ? {} : { away: false }) })} of={[["", "its own"], ...exits.map((q): [string, string] => [q.ip, q.name + (q.online ? "" : " (away)")])]} /></Field>
      {x.use && <Check on={!x.away} set={b => set({ away: !b })} help="Without this, nobody at home reaches the server any more, only by Tailscale.">The network at home can be reached meanwhile</Check>}</div></Card>
    <Card title="Sign in with SSH" icon="script"><Check on={x.ssh} set={ssh => set({ ssh })} help="Controlled by your Tailscale access rules. Those allowed get full root access.">Tailscale signs people in</Check></Card>
    <Card title="Files that are sent to this server" icon="arrive"><Folder label="Folder" help="Other devices can send files with Taildrop. Empty means that none are taken." value={x.files ?? ""} set={files => set({ files })} of="system" /></Card>
    <Card title="Ports" icon="link"><details open={!!x.port || !!x.relay}><summary>{x.port || x.relay ? "Own ports" : "The usual ones"}</summary><div class="stack">
      <Field label="Fixed port" help="Empty for 41641. Forward it in your router for more direct connections."><input type="number" class="short" min={1024} max={65535} aria-label="Fixed port" value={x.port || ""} onInput={e => set({ port: +e.currentTarget.value || undefined })} /></Field>
      <Field label="Port as a relay" help="A relay for your devices when they can't connect directly. Empty for none."><input type="number" class="short" min={1024} max={65535} aria-label="Port as a relay" value={x.relay || ""} onInput={e => set({ relay: +e.currentTarget.value || undefined })} /></Field></div></details></Card></div></div>
    </fieldset>
    {change && <><SaveBar changes={changes} busy={d.busy} error={d.error} save={save} undo={() => put({})} saved={saved} />
      <Card title="More" icon="gear"><div class="stack"><Wrong error={act.error} /><div class="row">{v.on && <button disabled={act.busy} onClick={() => act.go(async () => show(await call<T.TailnetView>("POST", "/tailscale/restart")))}>Restart Tailscale</button>}
        {inside(v) && <button disabled={act.busy} onClick={() => act.go(async () => { show(await call<T.TailnetView>("POST", "/tailscale/sign-in")); go("/settings/tailscale"); })}>Sign in anew</button>}{inside(v) && <button onClick={() => about("out")}>Sign out …</button>}<button class="danger" onClick={() => about("forget")}>Remove everything …</button></div>
        <p class="small soft">Its version is changed on the page of <Link to="/settings/tailscale/version">its package</Link>.</p></div></Card></>}{proof}
    {ask === "out" && <Sure title="Sign out of Tailscale?" yes="Sign out" danger close={() => about(undefined)} go={async () => show(await call<T.TailnetView>("POST", "/tailscale/sign-out"))}><p>The server leaves your devices. Whoever is connected by Tailscale loses the connection. The settings stay.</p></Sure>}
    {ask === "forget" && <Sure title="Remove everything of Tailscale?" yes="Remove everything" danger close={() => about(undefined)} go={async () => { show(await call<T.TailnetView>("POST", "/tailscale/forget")); put({}); }}><p>The server leaves your devices, and all settings on this page are forgotten. The package stays installed.</p></Sure>}
  </>;
}

/** On the dashboard, while it's switched on. */
export function TailscaleTile() {
  const v = useGet<T.TailnetView>("/tailscale", 15).data;
  if (!v?.on || v.state === "missing") return null;
  const on = v.state === "connected", line = (icon: string, name: string, value: preact.ComponentChildren, kind = "") => <div><dt><Icon name={icon} size={17} />{name}</dt><dd class={kind}>{value}</dd></div>;
  return <Tile icon="mesh" title="Tailscale" to="/settings/tailscale"><dl class="lines">{line("globe", "Online", on ? word("yes") : v.state === "sign-in" ? "no, somebody has to sign in" : v.state === "approve" ? "no, it has to be approved" : word("no"), on ? "good" : "bad")}
    {v.name && line("server", "Host name", v.name)}{v.dns && line("tag", "DNS name", <span class="mono">{v.dns}</span>)}
    {!!v.ips?.length && line("tree", "Addresses", v.ips.map(a => <div class="mono" key={a}>{a}</div>))}</dl>{v.why && <p class="small warn">{sentence(v.why)}</p>}</Tile>;
}
