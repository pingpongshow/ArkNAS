// The page "VPN" in three parts: own devices, other homes, and providers.
import type { Page } from "./main";
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { ago, bytes, call, sentence, useGet } from "./api";
import { Copy, Fold, Given, Line, Tabs, useTab } from "./netparts";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, Link, Menu, Note, SaveBar, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const under = "/settings/vpn";
type Reach = [string, string, string?][];
const reach: Reach = [["server", "This server", "Its shares, containers, virtual machines and these pages."], ["some", "This server and what you list", "Single addresses or networks, such as one camera or a printer."], ["network", "This server and the home's network", "Also printers, cameras and other computers there."], ["all", "Everything", "The device's whole connection to the internet goes through your home. That protects it in foreign networks."]];
const reachHome: Reach = [["server", "Only this server", "Its shares, containers, virtual machines and these pages."], ["some", "This server and what you list", "Single addresses or networks."], ["network", "This server and the home's network", "Also printers, cameras and other computers here."]];
const listed = (s: string) => s.split(/[\s,;]+/).filter(x => x);
const words = (may?: string, to?: string[]) => may === "some" ? <>This server, {to?.map((t, i) => <span key={t} class="mono">{i > 0 && ", "}{t}</span>)}</> : <>{reach.find(r => r[0] === may)?.[1]}</>;
const at = (name: string) => `/vpn/devices/${encodeURIComponent(name)}`;
const fileName = (name: string) => name.replace(/[^A-Za-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 15) + ".conf";
const fresh = (last?: string) => !!last && Date.now() - +new Date(last) < 4 * 60e3;

/** What can be reached, with a list if it's "some". */
function May({ label, value, to, set, of }: { label: string; value: string; to: string; set: (may: string, to: string) => void; of: Reach }) {
  return <><Choice label={label} value={value} set={m => set(m, to)} of={of} />
    {value === "some" && <Field label="Which addresses" help="One per line, such as 192.168.1.20 or 192.168.1.0/28."><textarea rows={3} class="mono" value={to} onInput={e => set(value, e.currentTarget.value)} required spellcheck={false} /></Field>}</>;
}

const Pass = ({ own, pass }: { own: string; pass: (s: string) => void }) => <Field label="Your own password" help="Because this opens a way into your network."><Text type="password" autocomplete="current-password" value={own} set={pass} required /></Field>;

const Foot = ({ close, yes, off }: { close: () => void; yes: string; off?: boolean }) => <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={off}>{yes}</button></footer>;

const Save = ({ name, text, children }: { name: string; text: string; children?: ComponentChildren }) => <div class="row"><a class="button" download={fileName(name)} href={"data:text/plain;charset=utf-8," + encodeURIComponent(text)}>Save the file</a><Copy text={text} label="Copy the text" words="Copy the text" />{children}</div>;

export function VpnSettings({ me, path }: Page) {
  const g = useGet<T.VPNSeen>("/vpn", 10), [tab, go] = useTab(under, path, ["home", "provider"]);
  const v = g.data, change = me.role === "admin" && me.can.includes("network:change"), p = { v: v!, change, again: g.again, set: g.set };
  if (!v) return <Wrong error={g.error} />;
  return <>
    <Tabs label="Parts of the VPN" under={under} of={[["", "My devices"], ["home", "Another home"], ["provider", "Through a provider"]]} at={tab} set={go} />
    {v.why && <Note kind="bad">{sentence(v.why)}</Note>}
    {v.trying_until && tab !== "provider" && <Note kind="warn">The server's new way to the internet waits for your answer. <button type="button" onClick={() => go("provider")}>See it</button></Note>}
    {tab === "" ? <Mine {...p} /> : tab === "home" ? <Homes {...p} to={go} /> : <Providers {...p} me={me} />}
  </>;
}
interface Part { v: T.VPNSeen; change: boolean; again: () => void; set: (v: T.VPNSeen) => void }

const settings = (v: T.VPNSeen): T.VpnSettings => ({ on: v.on, address: v.address, six: !!v.six, port: v.port, mtu: v.mtu, reach: v.reach ?? "", dns: v.dns ?? "" });
const changesOf = (a: T.VpnSettings, b: T.VpnSettings) => [a.on !== b.on && (b.on ? "VPN on" : "VPN off"), a.reach !== b.reach && "Address of your home", a.port !== b.port && "Port", a.address !== b.address && "Network", !!a.six !== !!b.six && "IPv6", (a.mtu || 0) !== (b.mtu || 0) && "Largest packet", a.dns !== b.dns && "Name server"].filter(x => !!x) as string[];

function Mine({ v, change, again, set }: Part) {
  const [mine, put_] = useState<T.VpnSettings>(), [saved, mark] = useState(false), d = useDo(), [dialog, open] = useState<{ what: "new" | "change" | "again" | "remove"; device?: T.VpnSeen }>();
  const was = settings(v), x = mine ?? was, put = (y: Partial<T.VpnSettings>) => { put_({ ...x, ...y }); mark(false); }, list = v.devices.filter(q => !q.home), ready = v.on && !!v.reach, close = () => open(undefined), done = () => { close(); again(); };
  return <>
    <p class="soft">Your phone and computers reach this server from anywhere, as if they were at home. Nobody else can. It uses WireGuard.</p>
    <form onSubmit={e => e.preventDefault()}><fieldset disabled={!change}><Card title="Access from outside" icon="tunnel" right={<Tag kind={!v.on ? "" : v.why ? "bad" : "good"}>{!v.on ? "off" : v.why ? "doesn't work" : "on"}</Tag>}>
      <Check on={x.on} set={on => put({ on })} help="It also starts with the server then.">Let devices in</Check>
      <Field label="Address of your home, seen from outside" help="A name or IP address. Use dynamic DNS if your IP changes."><Text value={x.reach ?? ""} set={r => put({ reach: r.trim() })} placeholder="home.example.org" /></Field>
      <Field label="Port" help={<>In your router, pass on (forward) UDP port {x.port} to this server. Without that, nothing gets through.</>}><input type="number" class="short" min={1} max={65535} value={x.port} onInput={e => put({ port: Math.round(+e.currentTarget.value) || 0 })} /></Field></Card>
      <Fold title="For experts" icon="tune" right={<span class="small soft mono">{v.address}</span>}>
        <Field label="Network of the VPN" help={v.devices.length ? "It can't be changed while there are devices, because they know it." : "It must not be one that you use at home, or where you are."}><Text value={x.address} set={address => put({ address })} disabled={v.devices.length > 0} /></Field>
        <Check on={!!x.six} set={six => put({ six })} help={<>{v.six ? <>The server is <span class="mono">{v.six.replace(/\/.*/, "")}</span> there. </> : "The server chooses a private network. "}Devices that are there already only get an IPv6 address when you set them up anew.</>}>Also IPv6 inside the VPN</Check>
        <Field label="Name server for devices" help="Only if you have one of your own, such as Pi-hole. Otherwise it's the one of this server."><Text value={x.dns ?? ""} set={dns => put({ dns: dns.trim() })} placeholder="as this server" /></Field>
        <Field label="Largest packet (MTU)" help="1420 is default. Try 1280 if pages load partly."><input type="number" class="short" min={1280} max={9000} value={x.mtu || ""} placeholder="1420" onInput={e => put({ mtu: Math.round(+e.currentTarget.value) || undefined })} /></Field></Fold></fieldset>
      {change && <SaveBar changes={changesOf(was, x)} busy={d.busy} error={d.error} saved={saved} undo={() => { put_(undefined); d.clear(); }} save={() => d.go(async () => { set(await call<T.VPNSeen>("PUT", "/vpn", x)); put_(undefined); mark(true); })} />}</form>
    {v.on && change && <Outside v={v} take={r => put({ reach: r })} />}
    <Card title="Devices" icon="screens" flat right={change && <button type="button" class="main" onClick={() => open({ what: "new" })} disabled={!ready || !!mine}>Add a device …</button>}>
      {!list.length ? <div class="in soft">{ready ? "There are none yet. Each phone or computer gets a key of its own." : "First let devices in, say how your home is reached, and save."}</div> : <div class="over"><table><thead><tr><th>Name</th><th>May reach</th><th>Last heard</th><th class="n">Received</th><th class="n">Sent</th><th /></tr></thead><tbody>
        {list.map(q => <tr key={q.name}><td><strong>{q.name}</strong> {q.off ? <Tag kind="warn">off</Tag> : fresh(q.last) && <Tag kind="good">connected</Tag>}<div class="small soft mono">{q.ip}</div></td><td>{words(q.may, q.to)}</td><Heard x={q} />
          <td class="act">{change && <Menu dots label={`What to do with ${q.name}`} items={[["What it may reach …", () => open({ what: "change", device: q })], [q.off ? "Let it connect again" : "Don't let it connect", () => d.go(async () => { await call("PUT", at(q.name), { may: q.may, to: q.to, off: !q.off }); again(); })], ready && ["New keys …", () => open({ what: "again", device: q })], "-", ["Remove …", () => open({ what: "remove", device: q })]]} />}</td></tr>)}</tbody></table></div>}
    </Card>
    {(dialog?.what === "new" || dialog?.what === "again") && <Add device={dialog.device} close={done} />}
    {dialog?.what === "change" && <Limit x={dialog.device!} of={reach} close={close} go={async (may, to) => { await call("PUT", at(dialog.device!.name), { may, to, off: dialog.device!.off }); done(); }} />}
    {dialog?.what === "remove" && <Sure title={`Remove ${dialog.device!.name}?`} yes="Remove it" danger close={close} go={async () => { await call("DELETE", at(dialog.device!.name)); done(); }}>It can't connect any more. To let it in again, you have to set it up anew.</Sure>}
  </>;
}

const Heard = ({ x }: { x: T.VpnSeen | T.VpnSeenTunnel }) => <><td>{x.last ? <>{ago(x.last)}{x.from && <div class="small soft mono">{x.from}</div>}</> : <span class="soft">never</span>}</td><td class="n">{bytes(x.received_bytes)}</td><td class="n">{bytes(x.sent_bytes)}</td></>;

/** Whether the home can be reached, and what to do if not. */
function Outside({ v, take }: { v: T.VPNSeen; take: (reach: string) => void }) {
  const [got, set] = useState<T.VpnOutside>(), d = useDo();
  const far = v.devices.filter(x => x.from && !/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|169\.254\.|f[cd]|fe80)/.test(x.from)).sort((a, b) => +new Date(b.last ?? 0) - +new Date(a.last ?? 0))[0];
  return <Card title="Can it be reached from outside?" icon="globe" right={far ? <Tag kind="good">yes</Tag> : <Tag>not known yet</Tag>}><div class="stack">
    {far ? <p><strong>{far.name}</strong> came in from the internet {ago(far.last!)}. So the address and the router are right.</p>
      : <><p>To test, connect from your phone with Wi-Fi off and open this page.</p></>}
    <div class="row"><button type="button" disabled={d.busy} onClick={() => d.go(async () => set(await call<T.VpnOutside>("POST", "/vpn/outside")))}>{d.busy ? "Asking …" : "Check it"}</button><span class="small soft">This asks a computer of Cloudflare or Nextcloud on the internet. It sees your home's address, as every website does.</span></div>
    <Wrong error={d.error} />
    {got && <>{got.why && <Note kind="warn">Your home's address can't be found now: {got.why}.</Note>}
      {(got.address || got.six) && <Given label="Your home's address now">{got.address && <Line text={got.address} />}{got.six && <Line text={got.six} />}</Given>}
      {!v.reach ? got.address && <div class="row"><button type="button" onClick={() => take(got.address!)}>Use {got.address}</button><span class="small soft">Most homes get another one from time to time. A name of a dynamic DNS service is better.</span></div>
        : got.fits ? <Note kind="good">{got.name ? <>The name {got.name} leads to your home.</> : "This is the address that you set."}</Note>
          : got.address && <Note kind="bad">{got.name ? got.found?.length ? <>The name {got.name} leads to {got.found.join(", ")}, and not to your home. Look at the dynamic DNS service in your router.</> : <>The name {got.name} leads nowhere.</> : <>You set {v.reach}, but your home has another address now. <button type="button" onClick={() => take(got.address!)}>Use {got.address}</button></>}</Note>}</>}
    {!far && <details><summary>If it doesn't work</summary><ul class="ahead"><li>In the router, UDP port {v.port} has to lead to this server. Look for “port forwarding”. Choose UDP, not TCP.</li><li>If the router shows another address on its internet side than the one above, or one that begins with 100.64 to 100.127, your provider shares one address among many homes. Nobody gets in then. Ask for an own address, or use <Link to="/settings/tailscale">Tailscale</Link>, which needs none.</li><li>If there are two routers one behind the other, both have to pass the port on.</li><li>At home itself, many routers don't let you use the outside address. So try it with the phone's own connection.</li></ul></details>}
  </div></Card>;
}

function Limit({ x, of, close, go }: { x: { name: string; may?: string; to?: string[] }; of: Reach; close: () => void; go: (may: string, to: string[]) => Promise<void> }) {
  const [may, set] = useState(x.may ?? "server"), [to, list] = useState((x.to ?? []).join("\n")), d = useDo();
  return <Dialog title={`What ${x.name} may reach`} close={close} submit={() => d.go(() => go(may, listed(to)))}><div class="stack">
    <May label="It may reach" value={may} to={to} set={(m, t) => { set(m); list(t); }} of={of} /><p class="small soft">This limits it at once. If it may reach more than before, also give it new keys: the other side decides itself what it sends through the VPN, and reads that from its file.</p>
    <Wrong error={d.error} /><Foot close={close} yes="Save" off={d.busy} /></div></Dialog>;
}

function Add({ device, close }: { device?: T.VpnSeen; close: () => void }) {
  const [name, call_] = useState(device?.name ?? ""), [may, set] = useState(device?.may ?? "server"), [to, list] = useState((device?.to ?? []).join("\n")), [own, pass] = useState(""), [key, give_] = useState(""), [self, let_] = useState(false), [got, give] = useState<T.DeviceAnswer>(), d = useDo();
  if (got) return <Dialog title={`Set up ${name}`} close={close} submit={close}><div class="stack">
    {got.picture ? <><p>Install the WireGuard app on the device. On a phone, choose “Add a tunnel”, “Create from QR code”, and scan this:</p>
      <div class="qr"><svg viewBox={`0 0 ${got.picture_size} ${got.picture_size}`} role="img" aria-label="Square code for the WireGuard app"><path d={got.picture} fill="#000" /></svg></div><p>On a computer, open this file in WireGuard:</p></> : <p>Put the device's own private key into this text, and open it in WireGuard:</p>}
    <Save name={name} text={got.text ?? ""} /><Note kind="warn">This is shown only once. Whoever has it gets into your network, so don't send it to anybody.</Note>
    <footer><button class="main">Done</button></footer></div></Dialog>;
  return <Dialog title={device ? `New keys for ${name}` : "Add a device"} close={close} submit={() => d.go(async () => give(await call<T.DeviceAnswer>("PUT", at(name.trim()), { may, to: listed(to), [device ? "again" : "new"]: true, own_password: own, public_key: self ? key.trim() : undefined })))}><div class="stack">
    {device ? <p>The old keys stop working at once. Do this if the device was lost or you want to show the square code again, because it was shown only once.</p> : <Field label="Name" help="Such as “Anna's phone”. Each device needs its own entry."><Text value={name} set={call_} required maxLength={40} /></Field>}
    <May label="It may reach" value={may} to={to} set={(m, t) => { set(m); list(t); }} of={reach} />
    <Check on={self} set={let_} help="For careful people: its private key never leaves it then. It shows the public one.">The device made its keys itself</Check>
    {self && <Field label="Its public key"><Text value={key} set={give_} required maxLength={60} /></Field>}
    <Pass own={own} pass={pass} /><Wrong error={d.error} /><Foot close={close} yes={device ? "Make new keys" : "Add it"} off={d.busy || !name.trim()} /></div></Dialog>;
}

/** A home that was made here and one that came as a file look alike, and only differ in who calls whom. */
function Homes({ v, change, again, to: part }: Part & { to: (k: string) => void }) {
  const here = v.devices.filter(x => x.home), there = v.tunnels.filter(t => t.kind === "home"), ready = v.on && !!v.reach, d = useDo();
  const [dialog, open] = useState<{ what: "make" | "bring" } | { what: "keys" | "limit" | "nets" | "remove"; device: T.VpnSeen } | { what: "limit" | "remove" | "file"; tunnel: T.VpnSeenTunnel }>(), close = () => open(undefined), done = () => { close(); again(); };
  const put = (q: T.VpnSeen, y: Partial<T.VpnSeen>) => call("PUT", at(q.name), { may: q.may, to: q.to, off: q.off, home: true, behind: q.behind, ...y }), alter = (t: T.VpnSeenTunnel, y: Partial<T.TunnelSet>) => call("PUT", `/vpn/tunnels/${t.id}`, y);
  const dev = dialog && "device" in dialog ? dialog.device : undefined, tun = dialog && "tunnel" in dialog ? dialog.tunnel : undefined;
  return <>
    <p class="soft">A permanent tunnel to another server. One side creates it and gives the other a file.</p>
    <Card title="Other homes" icon="house" flat right={change && <span class="row"><button type="button" class="main" onClick={() => open({ what: "make" })} disabled={!ready}>Make one here …</button><button type="button" onClick={() => open({ what: "bring" })}>From the other side's file …</button></span>}>
      {!here.length && !there.length ? <div class="in soft"><p>There are none yet.</p>{!ready && <p>To make one here, first say under <button type="button" onClick={() => part("")}>My devices</button> how your home is reached from outside, and let devices in. If your home can't be reached, let the other side make it, and bring in its file.</p>}</div>
        : <div class="over"><table><thead><tr><th>Name</th><th>There</th><th>May reach here</th><th>Last heard</th><th class="n">Received</th><th class="n">Sent</th><th /></tr></thead><tbody>
          {here.map(q => <tr key={"d" + q.name}><td><strong>{q.name}</strong> {q.off ? <Tag kind="warn">off</Tag> : fresh(q.last) && <Tag kind="good">connected</Tag>}<div class="small soft">{q.endpoint ? "both call each other" : "it calls this server"}</div></td><td><Nets server={q.ip} of={q.behind} /></td><td>{words(q.may, q.to)}</td><Heard x={q} />
            <td class="act">{change && <Menu dots label={`What to do with ${q.name}`} items={[["What it may reach …", () => open({ what: "limit", device: q })], ["Networks there …", () => open({ what: "nets", device: q })], [q.off ? "Let it connect again" : "Don't let it connect", () => d.go(async () => { await put(q, { off: !q.off }); again(); })], ready && ["New keys …", () => open({ what: "keys", device: q })], "-", ["Remove …", () => open({ what: "remove", device: q })]]} />}</td></tr>)}
          {there.map(t => <tr key={"t" + t.id}><td><strong>{t.name}</strong> {!t.on ? <Tag kind="warn">off</Tag> : t.why ? <Tag kind="bad">doesn't work</Tag> : fresh(t.last) && <Tag kind="good">connected</Tag>}<div class="small soft">this server calls <span class="mono">{t.endpoint}</span></div>{t.on && t.why && <div class="small bad">{sentence(t.why)}</div>}</td><td><Nets of={t.allowed} /></td><td>{words(t.may, t.to)}</td><Heard x={t} />
            <td class="act">{change && <Menu dots label={`What to do with ${t.name}`} items={[["What it may reach …", () => open({ what: "limit", tunnel: t })], [t.on ? "Switch it off" : "Switch it on", () => d.go(async () => { await alter(t, { on: !t.on }); again(); })], ["Show its file …", () => open({ what: "file", tunnel: t })], "-", ["Remove …", () => open({ what: "remove", tunnel: t })]]} />}</td></tr>)}</tbody></table></div>}
      {d.error && <div class="in"><Wrong error={d.error} /></div>}</Card>
    <Card title="How it fits together" icon="book"><ul class="ahead"><li>The two homes need different networks. If both use {v.home[0] ?? "192.168.1.0/24"}, only the two servers reach each other, or one home has to change its router.</li><li>The server sees to it that computers at home find the way back. Computers there see everything as coming from this server.</li><li>So that other computers here reach the other home and not only this server, add a way to its network in your router that leads to this server.</li></ul></Card>
    {(dialog?.what === "make" || dialog?.what === "keys") && <MakeHome v={v} device={dev} close={done} />}
    {dialog?.what === "bring" && <Bring kind="home" close={close} done={done} />}
    {dialog?.what === "limit" && <Limit x={(dev ?? tun)!} of={reachHome} close={close} go={async (may, to) => { await (dev ? put(dev, { may, to }) : alter(tun!, { may, to })); done(); }} />}
    {dialog?.what === "nets" && <Behind x={dev!} close={close} go={async behind => { await put(dev!, { behind }); done(); }} />}
    {dialog?.what === "file" && <ShowFile t={tun!} close={close} />}
    {dialog?.what === "remove" && <Sure title={`Remove ${(dev ?? tun)!.name}?`} yes="Remove it" danger close={close} go={async () => { await call("DELETE", dev ? at(dev.name) : `/vpn/tunnels/${tun!.id}`); done(); }}>The two homes aren't connected any more. {dev ? "To connect them again, the other side needs a new file." : "You need the other side's file again to bring it back."}</Sure>}
  </>;
}

const Nets = ({ server, of }: { server?: string; of?: string[] }) => <span class="small mono">{[server, ...(of ?? [])].filter(x => x).map(x => <div key={x}>{x!.replace(/\/(32|128)$/, "")}</div>)}</span>;

const behindHelp = "One per line, such as 192.168.5.0/24. The other side sees its own under Network. Leave it empty to reach only the server there.";

function Behind({ x, close, go }: { x: T.VpnSeen; close: () => void; go: (b: string[]) => Promise<void> }) {
  const [text, set] = useState((x.behind ?? []).join("\n")), d = useDo();
  return <Dialog title={`Networks at ${x.name}`} close={close} submit={() => d.go(() => go(listed(text)))}><div class="stack"><Field label="Networks there" help={behindHelp}><textarea rows={3} class="mono" value={text} onInput={e => set(e.currentTarget.value)} spellcheck={false} /></Field><Wrong error={d.error} /><Foot close={close} yes="Save" off={d.busy} /></div></Dialog>;
}

function MakeHome({ v, device, close }: { v: T.VPNSeen; device?: T.VpnSeen; close: () => void }) {
  const [name, call_] = useState(device?.name ?? ""), [may, set] = useState(device?.may ?? "server"), [to, list] = useState((device?.to ?? []).join("\n")), [behind, nets] = useState((device?.behind ?? []).join("\n")), [own, pass] = useState(""), [got, give] = useState<T.DeviceAnswer>(), d = useDo();
  if (got) return <Dialog title={`The file for ${name}`} close={close} submit={close}><div class="stack">
    <p>On the other server, open this under VPN, “Another home”, “From the other side's file”. Other systems with WireGuard read it too.</p><Save name={name} text={got.text ?? ""} />
    <p>There, the other side says what this home may reach at theirs.</p><Note kind="warn">This is shown only once. Whoever has it can connect in the other home's place, so give it only to them.</Note><footer><button class="main">Done</button></footer></div></Dialog>;
  return <Dialog title={device ? `New keys for ${name}` : "Make a tunnel to another home"} close={close} submit={() => d.go(async () => give(await call<T.DeviceAnswer>("PUT", at(name.trim()), { may, to: listed(to), home: true, behind: listed(behind), [device ? "again" : "new"]: true, own_password: own })))}><div class="stack">
    {device ? <p>The old keys stop working at once, and the other side needs the new file.</p> : <Field label="Name" help="Such as “Parents”."><Text value={name} set={call_} required maxLength={40} /></Field>}
    <Field label="Networks there" help={behindHelp}><textarea rows={2} class="mono" value={behind} onInput={e => nets(e.currentTarget.value)} spellcheck={false} /></Field>
    <May label="The other home may reach here" value={may} to={to} set={(m, t) => { set(m); list(t); }} of={reachHome} />
    {may === "network" && <p class="small soft">That's {v.home.join(", ") || "the network of this home"}. The other home must use another one.</p>}
    <Pass own={own} pass={pass} /><Wrong error={d.error} /><Foot close={close} yes={device ? "Make new keys" : "Make it"} off={d.busy || !name.trim()} /></div></Dialog>;
}

/** Reads somebody else's file. */
function Bring({ kind, close, done }: { kind: "home" | "provider"; close: () => void; done: () => void }) {
  const [name, call_] = useState(""), [file, put] = useState(""), [may, set] = useState("server"), [to, list] = useState(""), [own, pass] = useState(""), [notes, say] = useState<string[]>(), d = useDo(), home = kind === "home";
  const read = async (f?: File) => { if (!f) return; if (f.size > 1 << 16) return; put(await f.text()); if (!name) call_(f.name.replace(/\.[^.]*$/, "").replace(/[^\p{L}\p{N} ._'()-]+/gu, " ").trim().slice(0, 40)); };
  if (notes) return <Dialog title={`${name} is there`} close={done} submit={done}><div class="stack"><p>Some things are different from the file:</p><ul class="ahead">{notes.map(n => <li key={n}>{sentence(n)}</li>)}</ul><footer><button class="main">Good</button></footer></div></Dialog>;
  return <Dialog title={home ? "Bring in the other side's file" : "Bring in a provider's file"} close={close} submit={() => d.go(async () => { const a = await call<T.TunnelAnswer>("POST", "/vpn/tunnels", { kind, name: name.trim(), file, may, to: listed(to), own_password: own }); if (a.notes?.length) say(a.notes); else done(); })}><div class="stack">
    <p>{home ? "The other side makes it in its VPN. It's a small text that begins with [Interface]." : "On your provider's website, choose WireGuard and download a file for a router or for Linux. Use one that no other device uses."}</p>
    <Field label="File"><input type="file" accept=".conf,.txt,text/plain" onChange={e => read(e.currentTarget.files?.[0])} /></Field>
    <Field label="Or its text"><textarea rows={6} class="mono" value={file} onInput={e => put(e.currentTarget.value)} required spellcheck={false} autocomplete="off" placeholder={"[Interface]\nPrivateKey = …"} /></Field>
    <Field label="Name"><Text value={name} set={call_} required maxLength={40} placeholder={home ? "Parents" : ""} /></Field>
    {home && <May label="The other home may reach here" value={may} to={to} set={(m, t) => { set(m); list(t); }} of={reachHome} />}
    <Pass own={own} pass={pass} /><Wrong error={d.error} /><Foot close={close} yes="Bring it in" off={d.busy || !file.trim() || !name.trim()} /></div></Dialog>;
}

function ShowFile({ t, close }: { t: T.VpnSeenTunnel; close: () => void }) {
  const [own, pass] = useState(""), [got, give] = useState<string>(), d = useDo();
  return <Dialog title={`The file of ${t.name}`} close={close} submit={() => got ? close() : d.go(async () => give((await call<T.DeviceAnswer>("POST", `/vpn/tunnels/${t.id}/file`, { own_password: own })).text))}><div class="stack">
    {got ? <><pre class="log">{got}</pre><Save name={t.name} text={got} /><Note kind="warn">It has the keys. Only one place can use it at a time.</Note><footer><button class="main">Done</button></footer></> : <><p>It has the keys of this tunnel.</p><Field label="Your own password"><Text type="password" autocomplete="current-password" value={own} set={pass} required autofocus /></Field><Wrong error={d.error} /><Foot close={close} yes="Show it" off={d.busy} /></>}</div></Dialog>;
}

function Providers({ v, change, again, me }: Part & { me: Page["me"] }) {
  const list = v.tunnels.filter(t => t.kind === "provider"), [dialog, open] = useState<{ what: "bring" | "file" | "remove" | "boxes" | "whole"; t?: T.VpnSeenTunnel }>(), d = useDo(), close = () => open(undefined), done = () => { close(); again(); };
  const [key, hold] = useState<string>(), docker = me.can.some(c => c.startsWith("docker:")), alter = (t: T.VpnSeenTunnel, y: Partial<T.TunnelSet>) => call<T.VpnTrial>("PUT", `/vpn/tunnels/${t.id}`, y);
  const turn = (t: T.VpnSeenTunnel, y: Partial<T.TunnelSet>) => d.go(async () => { const a = await alter(t, y); if (a.key) hold(a.key); again(); });
  return <>
    <p class="soft">Routes chosen traffic through a VPN provider. If the tunnel is down, it has no internet.</p>
    {v.trying_until && <Trial until={v.trying_until} keyed={key} done={() => { hold(undefined); again(); }} />}
    {!v.trying_until && <Wrong error={d.error} />}
    {list.map(t => { const boxes = v.containers[t.id] ?? [], odd = boxes.filter(b => v.leaky?.includes(b)); return <Card key={t.id} title={t.name} icon="globe" right={<><Tag kind={!t.on ? "warn" : t.why ? "bad" : fresh(t.last) ? "good" : ""}>{!t.on ? "off" : t.why ? "doesn't work" : fresh(t.last) ? word("connected") : "no answer yet"}</Tag>
      {change && <Menu dots label={`What to do with ${t.name}`} items={[[t.on ? "Switch it off" : "Switch it on", () => turn(t, { on: !t.on })], ["Show its file …", () => open({ what: "file", t })], "-", ["Remove …", () => open({ what: "remove", t })]]} />}</>}><div class="stack">
        {t.on && t.why && <Note kind="bad">{sentence(t.why)}</Note>}
        {!t.on && (boxes.length > 0) && <Note kind="warn">It's off, so the containers below have no internet now.</Note>}
        <Given label="Server there"><span class="mono">{t.endpoint}</span>{t.last && <div class="small soft">last heard {ago(t.last)}, {bytes(t.received_bytes)} received, {bytes(t.sent_bytes)} sent</div>}</Given>
        {docker && <Given label="Containers that use it" help={<>Their pages are still reached from your home's network. In a container's settings, this is the network <span class="mono">{t.network}</span>.</>}>{boxes.length ? <div class="row">{boxes.map(b => <Link key={b} to={`/docker/app/${encodeURIComponent(b)}`}>{b}</Link>)}</div> : <span class="soft">none</span>}{change && <div class="row"><button type="button" onClick={() => open({ what: "boxes", t })}>Choose containers …</button></div>}</Given>}
        {odd.length > 0 && <Note kind="bad">{odd.join(", ")} {odd.length > 1 ? "are" : "is"} also in another network, and may reach the internet through that one, past the provider. Take {odd.length > 1 ? "them" : "it"} out of the other one in the container's settings.</Note>}
        <Given label="The whole server" help="Including updates, cloud backups, notifications, containers and VMs. Your own VPN and Tailscale are unaffected.">{t.whole ? <><Tag kind={t.on ? "good" : "warn"}>{t.on ? "uses it" : "would use it, but it's off"}</Tag></> : <span class="soft">uses your home's own connection</span>}{change && <div class="row"><button type="button" disabled={d.busy || !!v.trying_until} onClick={() => t.whole ? turn(t, { whole: false }) : open({ what: "whole", t })}>{t.whole ? "Use the home's own connection again" : "Send the whole server through it …"}</button></div>}</Given>
      </div></Card>; })}
    {!list.length ? <Card title="Providers" icon="globe"><div class="stack"><p>There is none yet. You need an account at a VPN provider that offers WireGuard, and the file that it gives you.</p>{change && <div class="row"><button type="button" class="main" onClick={() => open({ what: "bring" })}>Bring in a provider's file …</button></div>}</div></Card> : change && <div class="row after"><button type="button" onClick={() => open({ what: "bring" })}>Another provider's file …</button></div>}
    {dialog?.what === "bring" && <Bring kind="provider" close={close} done={done} />}
    {dialog?.what === "file" && <ShowFile t={dialog.t!} close={close} />}
    {dialog?.what === "boxes" && <Boxes t={dialog.t!} now={v.containers[dialog.t!.id] ?? []} close={close} go={async containers => { await alter(dialog.t!, { containers }); done(); }} />}
    {dialog?.what === "whole" && <Sure title={`Send the whole server through ${dialog.t!.name}?`} yes="Try it" close={close} go={async () => { const a = await alter(dialog.t!, { whole: true, on: true }); hold(a.key); again(); }}><p>Confirm within two minutes, or it reverts.</p><p>If the tunnel is down later, the server has no internet: no updates, no notifications by mail, no backups elsewhere.</p></Sure>}
    {dialog?.what === "remove" && <Sure title={`Remove ${dialog.t!.name}?`} yes="Remove it" danger close={close} go={async () => { await call("DELETE", `/vpn/tunnels/${dialog.t!.id}`); done(); }}>{dialog.t!.whole ? "The whole server uses your home's own connection again then." : "You need the provider's file again to bring it back."}</Sure>}
  </>;
}

/** The server's new way waits for a yes. */
function Trial({ until, keyed, done }: { until: string; keyed?: string; done: () => void }) {
  const [, tick] = useState(0), d = useDo(), left = Math.max(0, Math.round((+new Date(until) - Date.now()) / 1000));
  useEffect(() => { const t = setInterval(() => tick(n => n + 1), 1000); return () => clearInterval(t); }, []);
  return <Note kind="warn"><p><strong>Is the server's new way to the internet right?</strong> See whether the provider answers below. In {Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")} it goes back by itself.</p>
    <Wrong error={d.error} /><div class="row">{keyed ? <button type="button" class="main" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/network/keep", { key: keyed }); done(); })}>Keep it</button> : <span>Only the window in which it was changed can keep it.</span>}<button type="button" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/vpn/undo"); done(); })}>Go back now</button></div></Note>;
}

function Boxes({ t, now, close, go }: { t: T.VpnSeenTunnel; now: string[]; close: () => void; go: (l: string[]) => Promise<void> }) {
  const g = useGet<T.DockerView>("/docker"), [pick, set] = useState<string[]>(now), d = useDo(), all = (g.data?.apps ?? []).filter(a => a.app);
  const other = [...pick.filter(p => !now.includes(p)), ...now.filter(n => !pick.includes(n))];
  return <Dialog title={`Containers that use ${t.name}`} close={close} submit={() => d.go(() => go(pick.filter(p => all.some(a => a.name === p))))}><div class="stack">
    <p>They are made anew with another network, so they stop for a moment. Their folders stay. What you take out goes to Docker's usual network.</p>
    {!g.data ? <Wrong error={g.error} /> : !all.length ? <p class="soft">There are no containers.</p> : <div class="picks">{all.map(a => <Check key={a.name} on={pick.includes(a.name)} set={on => set(on ? [...pick, a.name] : pick.filter(p => p !== a.name))}>{a.name}</Check>)}</div>}
    <p class="small soft">Containers of Compose groups say it in their file: use the network <span class="mono">{t.network}</span> as an external one.</p>
    <Wrong error={d.error} /><Foot close={close} yes={other.length ? `Change ${other.length}` : "Change"} off={d.busy || !other.length} /></div></Dialog>;
}
