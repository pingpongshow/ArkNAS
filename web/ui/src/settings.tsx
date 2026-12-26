import type { Page } from "./main";
import { copy } from "./dockerparts";
import type { ComponentChildren } from "preact";
import { HomeSettings } from "./homeset";
import { packs, usePack } from "./plugpack";
import { useEffect, useState } from "preact/hooks";
import { ago, call, sentence, useGet, when } from "./api";
import { DockerSettings } from "./dockersettings";
import { NetworkSettings } from "./network";
import { MachineSettings } from "./vms";
import { Access } from "./access";
import { DynamicDNS } from "./ddns";
import { PublicAddresses } from "./public";
import { HistorySettings } from "./history";
import { SystemFolder } from "./sysfolder";
import { UserSettings } from "./usersettings";
import { Console } from "./console";
import { NFS } from "./nfs";
import { SMB } from "./smb";
import { Server } from "./server";
import { Schedules } from "./schedules";
import { DiskSettings } from "./disksettings";
import { ShareSettings } from "./sharesettings";
import { UpsSettings } from "./ups";
import { VpnSettings } from "./vpn";
import { Records } from "./records";
import { Tuning } from "./tuning";
import { Cooling } from "./cooling";
import { Energy } from "./energy";
import { LocalNames } from "./localnames";
import { Display } from "./display";
import { Clock } from "./clock";
import { NoticeSettings } from "./notify";
import { TailscaleSettings } from "./tailscale";
import { PythonSettings } from "./python";
import { BootSettings, CoreGrid } from "./boot";
import { Portrait } from "./users";
import { FirewallSettings } from "./firewall";
import { Places, settings, Trail } from "./places";
import type * as T from "./types";
import { Icon } from "./icons";
import { Card, Check, Dialog, Field, Link, Note, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { listed, said, word } from "./words";


/** The pages by their address, one line each. */
const pages: Record<string, (p: Page) => ComponentChildren> = {
  account: p => <Account {...p} />,
  look: p => <Display {...p} />,
  server: p => <Server {...p} />,
  access: p => <Access {...p} />,
  people: p => <UserSettings {...p} />,
  storage: p => <DiskSettings {...p} />,
  shares: p => <ShareSettings {...p} />,
  notices: p => <NoticeSettings {...p} />,
  vpn: p => <VpnSettings {...p} />,
  tailscale: p => <TailscaleSettings {...p} />,
  firewall: p => <FirewallSettings {...p} />,
  boot: p => <BootSettings {...p} />,
  cores: p => <CoreGrid {...p} />,
  ups: p => <UpsSettings {...p} />,
  net: p => <NetworkSettings {...p} />,
  time: p => <Clock {...p} />,
  console: p => <Console {...p} />,
  schedules: p => <Schedules {...p} />,
  vms: p => <MachineSettings {...p} />,
  docker: p => <DockerSettings {...p} />,
  logs: p => <Records {...p} />,
  power: p => <Energy {...p} />,
  tuning: p => <Tuning {...p} />,
  cooling: p => <Cooling {...p} />,
  names: p => <LocalNames {...p} />,
  ddns: p => <DynamicDNS {...p} />,
  public: p => <PublicAddresses {...p} />,
  history: p => <HistorySettings {...p} />,
  system: p => <SystemFolder {...p} />,
  home: p => <HomeSettings {...p} />,
  keys: p => <Keys {...p} />,
  python: p => <PythonSettings {...p} />,
  smb: p => <SMB {...p} />,
  nfs: p => <NFS {...p} />,
};

export function Settings(p: Page) {
  const at = p.path[0];
  if (!at) return <><Places of={settings} under="settings" me={p.me} title="Settings" />{p.me.role === "admin" && <Installed me={p.me} />}</>;
  const page = pages[at];
  return <><Trail of={settings} under="settings" at={at} title="Settings" />{page ? page(p) : <Note kind="warn">There is no such page.</Note>}</>;
}

/** The settings of what was added. */
function Installed({ me }: { me: T.Me }) {
  const l = useGet<T.PluginSeen[]>("/plugins").data ?? [], nv = usePack("nvidia").v, intel = usePack("intel").v, amd = usePack("amd").v, here: Record<string, boolean> = { tailscale: !!me.tailscale, nvidia: !!nv?.package, intel: !!intel?.package, amd: !!amd?.package };
  const all: [string, string, string][] = [...packs.filter(p => here[p.id]).map((p): [string, string, string] => [p.own ?? p.to, p.icon, p.title]), ...l.map((p): [string, string, string] => ["/plugins/" + p.plugin.id, "cubes", p.plugin.name])];
  return all.length ? <section class="card"><header><h2><Icon name="cubes" />Installed plugins</h2></header><ul class="places">{all.map(([to, icon, name]) => <li key={to}><Link to={to}><Icon name={icon} size={32} thick={1.4} /><span>{name}</span></Link></li>)}</ul></section> : null;
}

function Account({ me, reload }: Page) {
  const [old, setOld] = useState(""), [fresh, setFresh] = useState(""), [again, setAgain] = useState(""), d = useDo(), [saved, mark] = useState(false), [box, open] = useState<"" | "add" | "remove">("");
  const ses = useGet<T.AccessSession[]>("/auth/sessions");
  return <>
    <Card title="Picture"><div class="who"><Portrait name={me.user!} stamp={me.picture} changed={reload} /></div></Card>
    <Card title="Password"><form class="stack" onSubmit={e => { e.preventDefault(); d.go(async () => { if (fresh !== again) throw new Error("The two new passwords are different."); await call("PUT", "/auth/password", { old, new: fresh }); setOld(""); setFresh(""); setAgain(""); mark(true); ses.again(); }); }}><Wrong error={d.error} />
      <input type="text" autocomplete="username" value={me.user} hidden readonly />
      <Field label="Present password"><Text type="password" value={old} set={setOld} autocomplete="current-password" required /></Field>
      <div class="two"><Field label="New password"><Text type="password" value={fresh} set={setFresh} autocomplete="new-password" required /></Field><Field label="Once more"><Text type="password" value={again} set={setAgain} autocomplete="new-password" required /></Field></div>
      <div class="row"><button class="main" disabled={d.busy}>Change it</button>{saved && <span class="good" role="status">Changed. You're signed out everywhere else.</span>}</div></form></Card>
    <Card title="Second factor" right={<Tag kind={me.second ? "good" : ""}>{me.second ? "on" : "off"}</Tag>}><p>With an authenticator app on your phone, a stolen password alone isn't enough to sign in.</p><p><button onClick={() => open(me.second ? "remove" : "add")}>{me.second ? "Turn it off …" : "Set it up …"}</button></p></Card>
    <Card title={me.role === "admin" ? "Who is signed in" : "Where you're signed in"} flat><div class="over"><table><thead><tr><th>Who</th><th>From</th><th>With</th><th>Last seen</th><th /></tr></thead><tbody>{ses.data?.map(s => <tr key={s.id}><td>{s.user} {s.this && <Tag kind="good">this one</Tag>}</td><td class="mono small">{s.from}</td><td class="small">{s.with}</td><td>{ago(s.seen)}</td><td class="act">{!s.this && <button class="quiet" onClick={() => call<T.AccessSession[]>("DELETE", "/auth/sessions/" + encodeURIComponent(s.id)).then(ses.set, ses.again)}>End it</button>}</td></tr>)}</tbody></table></div></Card>
    {box === "add" && <Second close={() => { open(""); reload(); }} />}
    {box === "remove" && <Off close={() => open("")} done={() => { open(""); reload(); }} />}
  </>;
}

function Off({ close, done }: { close: () => void; done: () => void }) {
  const [password, set] = useState(""), d = useDo();
  return <Dialog title="Turn the second factor off" close={close} submit={() => d.go(async () => { await call("POST", "/auth/second/remove", { password }); done(); })}><div class="stack"><Wrong error={d.error} /><p>After this, the password alone is enough to sign in.</p><Field label="Your password"><Text type="password" value={password} set={set} autofocus autocomplete="current-password" /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={d.busy || !password}>Turn it off</button></footer></div></Dialog>;
}

function Second({ close }: { close: () => void }) {
  const [f, set] = useState<T.Factor>(), [password, setPassword] = useState(""), [code, setCode] = useState(""), [codes, show] = useState<string[]>(), d = useDo();
  useEffect(() => { d.go(async () => set(await call<T.Factor>("POST", "/auth/second"))); }, []);
  if (codes) return <Dialog title="Keep these codes" close={() => {}}><p>Each works once if you lose your phone. They aren't shown again.</p><ul class="mono">{codes.map(c => <li key={c}>{c}</li>)}</ul>
    <footer><button type="button" onClick={() => copy(codes.join("\n"))}>Copy</button><button type="button" class="main" onClick={close}>I have kept them</button></footer></Dialog>;
  return <Dialog title="Set up a second factor" close={close} submit={() => d.go(async () => show((await call<T.Codes>("PUT", "/auth/second", { password, secret: f!.secret, code })).recovery))}><div class="stack"><Wrong error={d.error} />
    {f && <><p>Scan this with an authenticator app, then type the code that it shows.</p><div class="qr"><svg viewBox={`0 0 ${f.picture_size} ${f.picture_size}`} role="img" aria-label="Square code for the app"><path d={f.picture} fill="#000" /></svg></div><p class="small">If you can't scan it, type this into the app: <span class="mono">{f.secret.replace(/(.{4})/g, "$1 ")}</span></p>
      <div class="two"><Field label="Code from the app"><Text class="short mono" value={code} set={setCode} inputMode="numeric" autocomplete="one-time-code" /></Field><Field label="Your password"><Text type="password" value={password} set={setPassword} autocomplete="current-password" /></Field></div></>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !code || !password}>Turn it on</button></footer></div></Dialog>;
}

function Keys({ me }: Page) {
  const u = useGet<T.Unlocking>("/unlock", 20), [box, open] = useState(false), [gone, end] = useState<T.Way>(), [quiet, limit] = useState<T.Way>(), change = me.can.includes("storage:change");
  return <><p>Other ways to unlock encrypted storage at start, such as a USB key file.</p>
    <p class="small soft">No Tang server yet? TangE turns a small ESP32 board into one: <Link to="/tools/guides/tange">Guide</Link>, <a href="https://github.com/pingpongshow/TangE" target="_blank" rel="noreferrer">TangE on GitHub</a></p>
    {u.data?.notes?.map(n => <Note key={n} kind="warn">{sentence(n)}</Note>)}<Wrong error={u.error} />
    <Card flat title="Ways to open it" right={change && <button onClick={() => open(true)}>Set one up</button>}>{u.data?.ways.length ? <table class="stacked"><thead><tr><th>Name</th><th>Needs</th><th /></tr></thead><tbody>{u.data.ways.map(w => <tr key={w.name}><td class="who"><strong>{w.name}</strong>{w.error && <div class="small bad">{sentence(w.error)}</div>}{w.check_in && <Beats c={w.check_in} />}</td><td class="wraps" style={{ gridColumn: "1 / -1" }} data-label={word("Needs")}>{listed([w.usb && `the USB stick ${w.usb.stick}`, w.helper && `the server at ${w.helper.url}`, w.pin && "a PIN"].filter(Boolean))}</td><td class="act">{change && w.check_in && <button class="quiet" onClick={() => limit(w)}>Lock …</button>}{change && <button class="quiet" onClick={() => end(w)}>Remove</button>}</td></tr>)}</tbody></table> : <div class="in soft">Only the passphrase.</div>}</Card>
    {box && <NewWay close={() => open(false)} done={x => { u.set(x); open(false); }} />}
    {quiet && <Limit way={quiet} close={() => limit(undefined)} done={x => { u.set(x); limit(undefined); }} />}
    {gone && <Sure title={`Remove ${gone.name}?`} yes="Remove" close={() => end(undefined)} go={async () => u.set(await call<T.Unlocking>("DELETE", "/unlock/ways/" + encodeURIComponent(gone.name)))}><p>The passphrase still works, so make sure you have it.</p></Sure>}</>;
}

const waits: [number, string][] = [[0, "never"], [10, "after 10 minutes"], [15, "after 15 minutes"], [30, "after 30 minutes"], [60, "after 1 hour"], [120, "after 2 hours"], [360, "after 6 hours"], [720, "after 12 hours"], [1440, "after 1 day"], [4320, "after 3 days"], [10080, "after 7 days"]];

/** How the regular messages to TangE go. */
function Beats({ c }: { c: T.CheckIn }) {
  return <div class="small soft">{c.state === "open" ? <Tag kind="good">TangE answers</Tag> : c.state === "closed" ? <Tag kind="warn">TangE waits for your approval</Tag> : c.state === "silent" ? <Tag kind="bad">TangE is silent</Tag> : c.state === "sealed" ? <Tag kind="warn">Check-ins begin once TangE helps</Tag> : c.state === "resting" ? <Tag>No check-ins while nothing is open</Tag> : <Tag>Check-ins begin</Tag>}
    {c.state === "silent" && c.heard && <> Last answer {ago(c.heard)}.</>}{c.state === "silent" && c.error && <> {sentence(c.error)}</>}
    {c.lock_at ? c.holds ? <> The server restarts after this: {said(c.holds)}.</> : <> <strong>The server restarts at {when(c.lock_at)}.</strong></> : c.lock > 0 && <> Lock without an answer: {word(waits.find(w => w[0] === c.lock)?.[1] ?? `after ${c.lock} minutes`)}</>}</div>;
}

function Limit({ way, close, done }: { way: T.Way; close: () => void; done: (u: T.Unlocking) => void }) {
  const c = way.check_in!, d = useDo(), [minutes, set] = useState(String(c.lock)), [anyway, force] = useState(c.anyway), of = waits.map(([n, t]) => [String(n), word(t)] as [string, string]);
  if (!waits.some(w => w[0] === c.lock)) of.push([String(c.lock), word(`after ${c.lock} minutes`)]);
  return <Dialog title="Lock when TangE is silent" close={close} submit={() => d.go(async () => done(await call<T.Unlocking>("PUT", `/unlock/ways/${encodeURIComponent(way.name)}/lock`, { minutes: +minutes, anyway })))}><div class="stack"><Wrong error={d.error} />
    <Field label="Lock the storage"><Select value={minutes} set={set} of={of} /></Field>
    {minutes !== "0" ? <><Note kind="warn">The server restarts then, which ends containers, virtual machines and transfers. Its storage stays locked until TangE helps or you enter the passphrase. A Wi-Fi outage is enough for that.</Note>
      <Check on={anyway} set={force} help="Otherwise the lock waits for the end of it. It always waits while a disk or pool is being changed.">Also during a parity check or rebuild</Check></> : <p class="small soft">Open storage stays open if TangE can't be reached. You get an alert after 5 minutes.</p>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Save</button></footer></div></Dialog>;
}

function NewWay({ close, done }: { close: () => void; done: (u: T.Unlocking) => void }) {
  const sticks = useGet<T.UnlockStick[]>("/unlock/sticks"), d = useDo();
  const [name, setName] = useState(""), [key, setKey] = useState(""), [again, setAgain] = useState(""), [stick, setStick] = useState(""), [url, setUrl] = useState(""), [seen, look] = useState<T.HelperSeen>(), [print, setPrint] = useState(""), [pin, setPin] = useState(""), [secret, setSecret] = useState(""), ask = useDo();
  const fine = /^[a-z0-9][a-z0-9-]{0,31}$/.test(name), rule = word("Small letters, digits and hyphens.");
  const at = url.trim(), own = /\/s\/[a-z2-9]{8}\/?$/.test(at), test = () => ask.go(async () => { setPrint(""); look(await call<T.HelperSeen>("POST", "/unlock/helper", { url: at })); });
  return <Dialog title="Another way to open encrypted storage" close={close} submit={() => d.go(async () => done(await call<T.Unlocking>("POST", "/unlock/ways", { name, key, again, stick: stick || undefined, url: at || undefined, fingerprint: print || undefined, pin: pin || undefined, secret: own ? secret.trim() : undefined })))}><div class="stack"><Wrong error={d.error} />
    <p>Choose one or more parts. All that you choose are needed then.</p>
    <Field label="Name" help={name && !fine ? <span class="bad">{rule}</span> : rule}><Text value={name} set={s => setName(s.toLowerCase())} autofocus required maxLength={32} placeholder="tange" /></Field>
    <Field label="USB stick" help="A small file is written to it. Nothing else on it changes."><Select value={stick} set={setStick} of={[["", word("none")], ...(sticks.data ?? []).filter(s => !s.refuse).map(s => [s.serial, `${s.model} ${s.label ?? ""}`] as [string, string])]} /></Field>
    <Field label="Tang server" help="Another device in your network that runs Tang, such as http://192.168.1.20"><Text value={url} set={u => { setUrl(u); look(undefined); setPrint(""); }} inputMode="url" autocomplete="off" /></Field>
    <p key="tange" class="small soft">It can be a small ESP32 board with <a href="https://github.com/pingpongshow/TangE" target="_blank" rel="noreferrer">TangE</a>. Add this server on TangE's page first, then enter the address and the secret from there.</p>
    {at && <div key="tang" class="stack"><Wrong error={ask.error} />
      {!seen && <div class="row"><button type="button" disabled={ask.busy} onClick={test}>{ask.busy ? "Connects …" : "Test the connection"}</button></div>}
      {seen && !print && <Note><strong>Is this the right server?</strong><p>It says that its key is:</p><p class="mono wraps">{seen.fingerprint}</p><p class="small soft">You see the same on that server with the command <span class="mono">tang-show-keys</span>, or on TangE's page. Once you confirm it, no other server can take its place.</p><button type="button" class="main" onClick={() => setPrint(seen.fingerprint)}>Yes, that's it</button></Note>}
      {print && <div class="row"><Tag kind="good">its key is confirmed</Tag></div>}
      {own && <Field label="Heartbeat secret" help="TangE shows it once, when you add a server there. With it, this server checks in every minute, and TangE refuses it after an absence."><Text class="mono" value={secret} set={setSecret} autocomplete="off" required /></Field>}</div>}
    <div key="pin"><Field label="PIN"><Text type="password" value={pin} set={setPin} autocomplete="off" /></Field></div>
    <div key="passphrase" class="two"><Field label="Passphrase of the storage"><Text type="password" value={key} set={setKey} autocomplete="off" required /></Field><Field label="Once more"><Text type="password" value={again} set={setAgain} autocomplete="off" required /></Field></div>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !fine || !key || key !== again || !stick && !at || !!at && !print || own && !secret.trim()}>Set it up</button></footer></div></Dialog>;
}

