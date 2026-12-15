// The server's connections. A change that could cut somebody off has to be confirmed over the new one.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import { Copy, speed, Tabs, useRates, useTab, Values } from "./netparts";
import { Outgoing } from "./netout";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, Note, SaveBar, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const bonds: [string, string][] = [["active-backup", "one works, the others wait for a fault"], ["802.3ad", "all together (LACP, the switch has to know it)"], ["balance-alb", "share the work, with any switch"], ["balance-tlb", "share what is sent, with any switch"], ["balance-xor", "share by address (the switch has to know it)"], ["balance-rr", "in turns (the switch has to know it)"], ["broadcast", "all send the same"]];
const automatic: T.NetworkAddress = { ipv4: "dhcp", ipv6: "auto" };

const tabs: [string, string][] = [["", "Connections"], ["names", "Names and routes"], ["out", "Way to the internet"]];
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function NetworkSettings({ me, path }: Page) {
  const admin = me.role === "admin", [tab, turn] = useTab("/settings/net", path, ["names", "out"]);
  return <><Tabs label="Parts of Network" under="/settings/net" of={admin ? tabs : tabs.slice(0, 2)} at={tab} set={turn} />
    {tab === "out" ? admin && <Outgoing /> : <Connections me={me} names={tab === "names"} turn={turn} />}</>;
}

/** The first two parts. They are one set of settings, and are tried together. */
function Connections({ me, names, turn }: { me: T.Me; names: boolean; turn: (k: string) => void }) {
  const v = useGet<T.NetworkView>("/network", 5), [mine, set] = useState<T.NetworkConfig | undefined>((history.state as { network?: T.NetworkConfig } | null)?.network), [key, hold] = useState(""), [sure, ask] = useState(false), [saved, mark] = useState(false), d = useDo();
  const rate = useRates(v.data?.connections);
  if (!v.data) return <Wrong error={v.error} />;
  const { config } = v.data, x = mine ?? config, change = me.can.includes("network:change");
  const put = (y: Partial<T.NetworkConfig>) => { set({ ...x, ...y }); mark(false); };
  if (v.data.trying && (key || change)) return <Trial view={v.data} k={key} done={() => { hold(""); set(undefined); v.again(); }} />;
  const ready = { ...x, dns: x.dns.filter(Boolean), search: x.search.filter(Boolean) };
  const cuts = !same([ready.links, ready.dns, ready.search, ready.routes], [config.links, config.dns, config.search, config.routes]);
  const changes = mine ? [!same(x.links, config.links) && "connections", !same(x.descriptions ?? {}, config.descriptions ?? {}) && "descriptions", !same([ready.dns, ready.search], [config.dns, config.search]) && "names", !same(x.routes, config.routes) && "ways", !same(x.answers, config.answers) && "where the server answers"].filter(c => typeof c === "string") : [];
  const save = async () => { const t = await call<T.Trying>("PUT", "/network", ready); hold(t.key); set(undefined); mark(!t.key); v.again(); };
  // What nobody could be cut off by is saved without a question.
  const start = () => changes.some(c => c !== "descriptions") ? ask(true) : d.go(save);
  return <form onSubmit={e => { e.preventDefault(); start(); }}><Wrong error={v.error} />
    {v.data.problem && <Note kind="bad">The network doesn't work as it's set up. {sentence(v.data.problem)}</Note>}
    <fieldset disabled={!change}>{names ? <Names v={v.data} x={x} put={put} turn={turn} change={change} /> : <All v={v.data} x={x} put={put} change={change} rate={rate} />}</fieldset>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} yes={changes.some(c => c !== "descriptions") ? "Try it …" : "Save"} save={start} undo={() => { set(undefined); d.clear(); }} />}
    {sure && <Sure title="Change the network?" yes="Try it" close={() => ask(false)} go={save}><p>{cuts ? "Connections to the server are cut for a moment: these pages, files that are open on shares, and containers and virtual machines that are in your network. Docker and machines needn't be stopped." : "Computers that use a service over another connection lose it at once."}</p><p>Confirm within two minutes, or the previous network settings come back.</p></Sure>}
  </form>;
}

type Part = { v: T.NetworkView; x: T.NetworkConfig; put: (y: Partial<T.NetworkConfig>) => void; change: boolean };

function All({ v, x, put, change, rate }: Part & { rate: ReturnType<typeof useRates> }) {
  const { cards } = v, [about, show] = useState("");
  const link = (i: number, y: Partial<T.NetworkLink>) => {
    const was = x.links[i]!, links = x.links.map((l, j) => j === i ? { ...l, ...y } : l), a = was.cards[0], b = links[i]!.cards[0];
    // What belongs to a connection is kept by its first card, and goes with it to another.
    if (a === b || !a || !b) return put({ links });
    const to = (id: string) => id === a || id.startsWith(a + ".") ? b + id.slice(a.length) : id;
    put({ links, descriptions: Object.fromEntries(Object.entries(x.descriptions ?? {}).map(([k, w]) => [to(k), w])), answers: { pages: x.answers.pages.map(to), shares: x.answers.shares.map(to), ssh: x.answers.ssh.map(to) } });
  };
  const used = x.links.flatMap(l => l.cards), air = (mac: string) => !!cards.find(c => c.mac === mac)?.wifi, free = cards.filter(c => !used.includes(c.mac));
  const name = (mac: string) => { const c = cards.find(q => q.mac === mac); return c?.wifi ? `${c.name}, wireless${c.network ? `, in ${c.network}` : ""}` : c ? `${c.name}${c.plugged ? (c.mbit ? `, ${speed(c.mbit)}` : "") : ", nothing is plugged in"}` : mac + ", which isn't there"; };
  const now = (id: string) => v.connections.find(c => c.id === id), says = (id: string, w: string) => { const { [id]: _, ...rest } = x.descriptions ?? {}; put({ descriptions: w ? { ...rest, [id]: w } : rest }); };
  const Says = (id: string) => <Field label="Description" help="In your own words, such as “To the cellar”."><Text value={x.descriptions?.[id] ?? ""} maxLength={60} set={w => says(id, w)} /></Field>;
  const details = (macs: string[]) => cards.filter(c => macs.includes(c.mac)).map(c => <button key={c.mac} type="button" class="quiet" onClick={() => show(c.mac)}>{macs.length > 1 ? `Details of ${c.name}` : "Details"}</button>);
  const idle = free.filter(c => !c.plugged && !c.wifi), live = free.filter(c => c.plugged || c.wifi);
  return <>{x.links.map((l, i) => { const id = l.cards[0] ?? ""; return <Card key={i} icon={l.wifi ? "signal" : "tree"} title={x.descriptions?.[id] || (x.links.length > 1 ? `Connection ${i + 1}` : "Connection")} right={<>{details(l.cards)}{change && <button type="button" class="quiet" onClick={() => put({ links: x.links.filter((_, j) => j !== i) })}>Remove</button>}</>}>
      <Now c={now(id)} rate={rate} /><div class="stack">{id && Says(id)}
        <Choose label="Network cards">{cards.map(c => <Check key={c.mac} on={l.cards.includes(c.mac)} set={on => { if (c.wifi) return link(i, on ? { cards: [c.mac], bond: undefined, bridge: false, vlans: [], wifi: { name: "" } } : { cards: [], wifi: undefined }); const all = on ? [...l.cards.filter(m => !air(m)), c.mac] : l.cards.filter(m => m !== c.mac); link(i, { cards: all, bond: all.length > 1 ? l.bond ?? "active-backup" : undefined, wifi: undefined }); }} help={c.mac + (used.includes(c.mac) && !l.cards.includes(c.mac) ? " · used by another connection" : "")}>{name(c.mac)}</Check>)}</Choose>
        {l.cards.length > 1 && <Field label="How they work together"><Select value={l.bond ?? "active-backup"} set={bond => link(i, { bond })} of={bonds} /></Field>}
        {l.wifi ? <Air card={l.cards[0]!} now={cards.find(c => c.mac === l.cards[0])} w={l.wifi} set={wifi => link(i, { wifi })} /> : <Check on={l.bridge} set={bridge => link(i, { bridge })} help={`It's called br${i}. Virtual machines that use it are in your network like real computers.`}>Let virtual machines and containers join</Check>}
        <At a={l.address} set={address => link(i, { address })} />
        <Field label="Largest packet, in bytes" help="Empty for the usual 1500. With another value, everything in this network needs the same."><input type="number" class="short" min={1280} max={9216} value={l.mtu ?? ""} onInput={e => link(i, { mtu: +e.currentTarget.value || undefined })} /></Field>
        {!l.wifi && <Choose label="VLANs">{l.vlans.map((w, j) => { const vlan = (y: Partial<T.NetworkVLAN>) => link(i, { vlans: l.vlans.map((o, k) => k === j ? { ...o, ...y } : o) }), at = now(`${id}.${w.id}`); return <div class="vlan stack" key={j}><div class="row"><Field label="Number"><input type="number" class="short" min={1} max={4094} value={w.id || ""} onInput={e => vlan({ id: +e.currentTarget.value })} /></Field><button type="button" class="quiet pad" onClick={() => link(i, { vlans: l.vlans.filter((_, k) => k !== j) })}>Remove</button></div>
          <Check on={w.bridge} set={bridge => vlan({ bridge })}>{w.id ? `Virtual machines can join, as br${i}.${w.id}` : "Virtual machines can join"}</Check><At a={w.address} set={address => vlan({ address })} />{at && at.addresses.length > 0 && <p class="small soft">It has the address {at.addresses.join(", ")} now.</p>}</div>; })}
          <button type="button" onClick={() => link(i, { vlans: [...l.vlans, { id: 0, bridge: false, address: { ipv4: "none", ipv6: "none" } }] })}>Add a VLAN</button></Choose>}</div></Card>; })}
    {live.map(c => <Card key={c.mac} icon={c.wifi ? "signal" : "tree"} title={x.descriptions?.[c.mac] || (c.wifi ? "Wireless card" : "Connection")} right={<><Tag>automatic</Tag>{details([c.mac])}</>}><Now c={now(c.mac)} rate={rate} /><div class="stack">
      <p class="soft">{c.wifi ? "This card isn't in any wireless network." : x.links.length ? "This card isn't part of a connection, so it asks the router for an address." : "The router gives this connection its address. That's right for most homes."}</p>{!c.wifi && Says(c.mac)}
      {change && <div class="row next">{c.wifi ? <button type="button" onClick={() => put({ links: [...x.links, { cards: [c.mac], bridge: false, wifi: { name: "" }, address: automatic, vlans: [] }] })}>Join a wireless network …</button> : <button type="button" onClick={() => put({ links: [...x.links, { cards: [c.mac], bridge: true, address: automatic, vlans: [] }] })}>Set it up myself</button>}</div>}</div></Card>)}
    {idle.length > 0 && <Card flat icon="cut" title="Nothing is plugged in"><div class="over"><table><tbody>{idle.map(c => <tr key={c.mac}><td><strong>{c.name}</strong></td><td class="mono small">{c.mac}</td><td class="act">{change && <button type="button" class="quiet" onClick={() => put({ links: [...x.links, { cards: [c.mac], bridge: true, address: automatic, vlans: [] }] })}>Set it up</button>}{details([c.mac])}</td></tr>)}</tbody></table></div></Card>}
    {change && x.links.length > 0 && <div class="row after"><button type="button" onClick={() => put({ links: [], routes: [] })}>Back to automatic</button></div>}
    <Answers v={v} x={x} put={put} />
    {about && <Details mac={about} close={() => show("")} />}</>;
}

/** A name on the left, and several things that belong to it. */
const Choose = ({ label, children }: { label: string; children: preact.ComponentChildren }) => <fieldset class="choose"><legend>{label}</legend><div>{children}</div></fieldset>;

/** How a connection does now. */
function Now({ c, rate }: { c?: T.NetworkConnection; rate: ReturnType<typeof useRates> }) {
  if (!c) return <p class="soft">This connection is new. It's used after you have tried it.</p>;
  const r = rate(c.id);
  return <Values of={[["Now", <Tag kind={c.up ? "good" : "bad"}>{c.up ? word("connected") : "not connected"}</Tag>], !!c.wifi && ["Network", c.wifi], !!c.mbit && ["Speed", speed(c.mbit)],
    ["Address", c.addresses.length ? c.addresses.map(a => <span key={a} class="copyline"><span class="mono">{a}</span><Copy text={a.split("/")[0]!} /></span>) : <span class="soft">none</span>], c.routers.length > 0 && ["Router", c.routers.map(a => <span key={a} class="mono">{a}</span>)],
    c.up && ["Receives", <span class="num">{r ? r[0] : "…"}</span>], c.up && ["Sends", <span class="num">{r ? r[1] : "…"}</span>]]} />;
}

/** What a card says about itself. */
function Details({ mac, close }: { mac: string; close: () => void }) {
  const g = useGet<T.NetworkDetails>(`/network/cards/${mac}`, 5), c = g.data;
  const rows: [string, string | number | undefined][] = c ? [["Maker", c.maker], ["Model", c.product], ["Driver", c.driver], ["Firmware", c.firmware], ["Hardware address", c.mac], ["Speed", speed(c.mbit)], ["Highest speed", speed(c.best_mbit)], ["Both ways at once", c.duplex === "full" ? "yes" : c.duplex === "half" ? "no, only in turns" : ""], ["Largest packet", c.mtu && `${c.mtu} bytes`],
    ["Damaged when received", String(c.bad_received)], ["Damaged when sent", String(c.bad_sent)], ["Lost when received", String(c.lost_received)], ["Lost when sent", String(c.lost_sent)]] : [];
  return <Dialog title={c ? `Network card ${c.name}` : "Network card"} close={close} submit={close}><Wrong error={g.error} />
    {c?.slow && <Note kind="warn">This card could work at {speed(c.best_mbit)}, but the connection only has {speed(c.mbit)}. Often that's a damaged or old cable, or an old switch. Try another cable first.</Note>}
    {c?.duplex === "half" && !c.slow && <Note kind="warn">Only one side can speak at a time, which makes it slow. Let the switch or router find out the speed by itself.</Note>}
    {c && c.bad_received + c.bad_sent > 1000 && <Note kind="warn">Many damaged packets. If it grows, try another cable or switch port.</Note>}
    {c && <dl class="facts">{rows.filter(([, w]) => w).map(([k, w]) => <><dt key={k}>{k}</dt><dd class={k === "Hardware address" ? "mono" : ""}>{w}</dd></>)}</dl>}
    <p class="small soft">The numbers of packets are since the server started.</p><footer><button class="main">Close</button></footer></Dialog>;
}

/** Over which connections the server's own services can be used. */
function Answers({ v, x, put }: Omit<Part, "change">) {
  const also: Record<string, string> = { vpn: "VPN", tailscale: "Tailscale" };
  const places: [string, string][] = [...x.links.flatMap((l, i): [string, string][] => l.cards[0] ? [[l.cards[0], x.descriptions?.[l.cards[0]] || `Connection ${i + 1}`], ...l.vlans.filter(w => w.id).map((w): [string, string] => [`${l.cards[0]}.${w.id}`, `VLAN ${w.id}`])] : []),
    ...v.cards.filter(c => !x.links.some(l => l.cards.includes(c.mac))).map((c): [string, string] => [c.mac, x.descriptions?.[c.mac] || `Network card ${c.name}`]), ...v.also.map((p): [string, string] => [p.id, also[p.id] ?? p.id])];
  const of: [keyof T.NetworkAnswers, string][] = [["pages", "These pages"], ["shares", "Shares (SMB and NFS)"], ["ssh", "Command line (SSH)"]], set = (k: keyof T.NetworkAnswers, l: string[]) => put({ answers: { ...x.answers, [k]: l } });
  if (places.length < 2 && !of.some(([k]) => x.answers[k].length)) return null;
  return <Card title="Where the server answers" icon="server"><div class="stack"><p class="soft">Usually everywhere. With several networks you can decide, for example, that guests don't see these pages.</p>
    {of.map(([k, what]) => { const l = x.answers[k]; return <div key={k}><Field label={what}><Select value={l.length ? "some" : "all"} set={w => set(k, w === "all" ? [] : places.map(p => p[0]))} of={[["all", "over all connections"], ["some", "only over these:"]]} /></Field>
      {l.length > 0 && <div class="next">{places.map(([id, n]) => <Check key={id} on={l.includes(id)} disabled={l.length === 1 && l[0] === id} set={on => set(k, on ? [...l, id] : l.filter(o => o !== id))} help={l.length === 1 && l[0] === id ? "One has to stay." : undefined}>{n}</Check>)}</div>}</div>; })}</div></Card>;
}

const origins: Record<string, string> = { network: "From the connections", vpn: "VPN", tailscale: "Tailscale", machines: "Virtual machines", docker: "Docker" };

function Names({ v, x, put, turn, change }: Part & { turn: (k: string) => void }) {
  const t = useDo(), [tried, tell] = useState<T.NetworkAsked[]>(), g = useGet<T.Routing>("/network/routes", 10), servers = x.dns.filter(Boolean), own = x.dns.length > 0;
  const words = (s: string) => s.split(/[\s,]+/).filter((q, k, all) => q || k === all.length - 1 && k > 0);
  const route = (i: number, y: Partial<T.NetworkRoute>) => put({ routes: x.routes.map((o, j) => j === i ? { ...o, ...y } : o) });
  return <><Card title="Name servers" icon="search"><div class="stack"><p class="soft">They find the address that belongs to a name, such as example.com. The server asks {v.name_servers.join(", ") || "none"} now.</p>
      <Choice label="Ask" value={own ? "own" : "router"} set={w => { tell(undefined); put({ dns: w === "own" ? (v.name_servers.length ? v.name_servers : [""]) : [] }); }} of={[["router", "the one that the router names (usual)"], ["own", "others"]]} />
      {own && <Field label="Their addresses" help="Separated by spaces. These replace the router's."><Text value={x.dns.join(" ")} set={s => { const l = words(s); put({ dns: l.length ? l : [""] }); tell(undefined); }} placeholder="192.168.1.2" /></Field>}
      <Wrong error={t.error} />{change && <div class="next row"><button type="button" disabled={t.busy || !(own ? servers : v.name_servers).length} onClick={() => t.go(async () => { tell(undefined); tell((await call<T.NamesTried>("POST", "/network/names/try", { servers: own ? servers : v.name_servers })).servers); })}>{t.busy ? "Asking …" : "Try them"}</button><span class="small soft">This asks each of them for a name, and changes nothing.</span></div>}
      {tried && <ul class="tried next" role="status">{tried.map(a => <li key={a.server}><Tag kind={a.works ? "good" : "bad"}>{a.works ? "answers" : "doesn't work"}</Tag> <span class="mono">{a.server}</span> <span class="soft">{a.works ? `in ${a.milliseconds} ms` : sentence(a.why ?? "")}</span></li>)}</ul>}
      <Field label="Domains to look in" help="So that “printer” also finds “printer.home.arpa”. Separated by spaces."><Text value={x.search.join(" ")} set={s => put({ search: words(s) })} /></Field></div></Card>
    <Card title="Ways of your own" icon="right"><div class="stack"><p class="soft">For networks that aren't reached by the usual router, such as one behind another router at home.</p>
      {!x.links.length ? <><p>In automatic mode the router knows all ways. To add one of your own, set up the connection yourself first.</p><div class="row"><button type="button" onClick={() => turn("")}>To the connections</button></div></> : <>
        {x.routes.map((r, i) => <div class="line wayline" key={i}><Field label="To"><Text value={r.to} set={to => route(i, { to })} placeholder="10.8.0.0/24" /></Field><Field label="By the router"><Text value={r.via} set={via => route(i, { via })} placeholder="192.168.1.9" /></Field><Field label="Order" help="If two lead there, the smaller one is used."><input type="number" class="short" min={0} max={1048576} value={r.metric ?? ""} placeholder="0" onInput={e => route(i, { metric: +e.currentTarget.value || undefined })} /></Field><button type="button" class="quiet pad" onClick={() => put({ routes: x.routes.filter((_, j) => j !== i) })}>Remove</button></div>)}
        <div class="row"><button type="button" onClick={() => put({ routes: [...x.routes, { to: "", via: "" }] })}>Add a way</button></div></>}</div></Card>
    <Card flat title="All ways now" icon="table">{!g.data ? <div class="in"><Wrong error={g.error} /></div> : <>{g.data.routes.some(r => r.of === "own") && <Ways title="Your own" of={g.data.routes.filter(r => r.of === "own")} open />}
      {Object.entries(origins).map(([k, t]) => { const l = g.data!.routes.filter(r => r.of === k); return l.length > 0 && <Ways key={k} title={t} of={l} open={k === "network"} />; })}</>}</Card></>;
}

const Ways = ({ title, of, open }: { title: string; of: T.NetworkWay[]; open?: boolean }) => <details class="netways" open={open}><summary>{title} <span class="soft">({of.length})</span></summary><div class="over"><table><thead><tr><th>To</th><th>By the router</th><th>Device</th><th>Order</th></tr></thead>
  <tbody>{of.map((r, i) => <tr key={i}><td class="mono">{r.to === "default" ? "everything else" : r.to}</td><td class="mono">{r.via ?? <span class="soft">directly</span>}</td><td class="mono">{r.device}</td><td class="num">{r.metric ?? 0}</td></tr>)}</tbody></table></div></details>;

/** The wireless network that a card joins. */
function Air({ card, now, w, set }: { card: string; now?: T.NetworkCard; w: T.NetworkWiFi; set: (w: T.NetworkWiFi) => void }) {
  const [list, hear] = useState<T.NetworkAir[]>(), d = useDo(), it = list?.find(a => a.name === w.name);
  const look = () => d.go(async () => hear((await call<T.Nearby>("GET", "/network/wifi?card=" + encodeURIComponent(card))).networks));
  return <Choose label="Wireless network"><div class="stack"><Wrong error={d.error} />{now?.network && <p class="small soft">It's in {now.network} now{now.percent ? `, received with ${now.percent} %` : ""}.</p>}
    <div class="row"><button type="button" disabled={d.busy} onClick={look}>{d.busy ? "Looking …" : "Look for networks"}</button></div>
    {list && (list.length ? <div class="radios">{list.map(a => <label class="check" key={a.name}><input type="radio" name={"air" + card} disabled={!a.works} checked={a.name === w.name} onChange={() => set({ ...w, name: a.name, open: a.open || undefined, hidden: undefined, password: undefined, known: undefined })} /><span><span>{a.name}</span><small>{a.percent} %, {a.ghz} GHz{a.open ? ", without a password" : !a.works ? ", needs a company's account" : ""}</small></span></label>)}</div> : <p class="soft">None was found.</p>)}
    <div class="two"><Field label="Name"><Text value={w.name} set={name => set({ ...w, name, known: undefined })} /></Field>{!w.open && <Field label="Password" help={w.known ? "Empty to keep the one that's saved." : undefined}><input type="password" autocomplete="new-password" value={w.password ?? ""} onInput={e => set({ ...w, password: e.currentTarget.value || undefined })} /></Field>}</div>
    <div class="two"><Field label="Country" help="Two letters, such as DE or US. Needed for many 5 GHz networks."><input class="short" maxLength={2} value={w.country ?? ""} onInput={e => set({ ...w, country: e.currentTarget.value.toUpperCase() || undefined })} /></Field><div>{!it && <><Check on={!!w.hidden} set={y => set({ ...w, hidden: y || undefined })}>It doesn't tell its name</Check><Check on={!!w.open} set={y => set({ ...w, open: y || undefined, password: undefined })}>It has no password</Check></>}</div></div>
    <p class="small soft">A cable is preferred when connected. Over Wi-Fi, VMs and containers can't get their own addresses.</p></div></Choose>;
}

function At({ a, set }: { a: T.NetworkAddress; set: (a: T.NetworkAddress) => void }) {
  return <div class="two"><div class="stack"><Field label="IPv4 address"><Select value={a.ipv4} set={ipv4 => set({ ...a, ipv4, ipv4_address: undefined, ipv4_gateway: undefined })} of={[["dhcp", "from the router"], ["static", "my own"], ["none", word("none")]]} /></Field>
    {a.ipv4 === "static" && <><Field label="Address and size of the network"><Text value={a.ipv4_address ?? ""} set={v => set({ ...a, ipv4_address: v || undefined })} placeholder="192.168.1.5/24" /></Field><Field label="Router"><Text value={a.ipv4_gateway ?? ""} set={v => set({ ...a, ipv4_gateway: v || undefined })} placeholder="192.168.1.1" /></Field></>}</div>
    <div class="stack"><Field label="IPv6 address"><Select value={a.ipv6} set={ipv6 => set({ ...a, ipv6, ipv6_address: undefined, ipv6_gateway: undefined })} of={[["auto", "from the router"], ["static", "my own"], ["none", word("none")]]} /></Field>
      {a.ipv6 === "static" && <><Field label="Address and size of the network"><Text value={a.ipv6_address ?? ""} set={v => set({ ...a, ipv6_address: v || undefined })} placeholder="fd00::5/64" /></Field><Field label="Router"><Text value={a.ipv6_gateway ?? ""} set={v => set({ ...a, ipv6_gateway: v || undefined })} /></Field></>}</div></div>;
}

function Trial({ view, k, done }: { view: T.NetworkView; k: string; done: () => void }) {
  const [now, tick] = useState(Date.now()), d = useDo(), left = Math.max(0, Math.round((Date.parse(view.until!) - now) / 1000));
  useEffect(() => { const t = setInterval(() => tick(Date.now()), 1000); return () => clearInterval(t); }, []);
  // With another address, this page can't ask the server any more. Its owner opens the new one.
  const own = view.config.links.flatMap(l => [l.address, ...l.vlans.map(w => w.address)]).flatMap(a => [a.ipv4_address, a.ipv6_address && `[${a.ipv6_address.split("/")[0]}]`]).filter(Boolean).map(a => a!.split("/")[0]!).filter(a => a !== location.hostname);
  return <Card title="Is everything as you want it?" icon="help"><Wrong error={d.error} /><p>The new network is in use. The old one comes back in <strong class="num">{left}</strong> seconds if you don't confirm.</p>
    {k ? <><p>If you can read this and the seconds go on, the server can still be reached here.</p><div class="row"><button class="main" type="button" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/network/keep", { key: k }); done(); })}>Keep the new network</button><button type="button" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/network/undo"); done(); })}>Back to the old one</button></div>
      {own.length > 0 && <><p /><p>If this page stops answering, open the server at its new address, and confirm it there:</p><ul>{own.map(a => <li key={a}><a href={`${location.protocol}//${a}${location.port ? ":" + location.port : ""}/#keep=${k}`} target="_blank" rel="noreferrer">{location.protocol}//{a}</a></li>)}</ul></>}</> :
      <button type="button" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/network/undo"); done(); })}>Back to the old network now</button>}</Card>;
}

/** Shown before signing in, if somebody comes with the key of a change. */
export function Keep({ k, close }: { k: string; close: () => void }) {
  const d = useDo(), [ok, set] = useState(false);
  return <div class="sign"><div class="card"><div class="in stack"><h1>The new network works</h1><Wrong error={d.error} />{ok ? <><p>It's kept.</p><button class="main" onClick={close}>Go on</button></> : <><p>You reached the server at its new address. Keep it like this?</p><button class="main" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/network/keep", { key: k }); set(true); })}>Keep the new network</button></>}</div></div></div>;
}
