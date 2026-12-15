// The page "Windows and Mac (SMB)": who is connected, how the service works, and which shares it offers.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, capital, number, sentence, useGet, lasting } from "./api";
import { Copy, Fold, Values } from "./netparts";
import { address } from "./share";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, Link, Note, SaveBar, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";
import { word } from "./words";

/** Which computers are connected to a service now. */
export function Connected({ list, busy }: { list: T.Client[]; busy?: boolean }) {
  const people = list.some(c => c.who);
  return <Card flat title="Connected now" icon="users">{list.length ? <div class="over"><table><thead><tr>{people && <th>Who</th>}<th>Computer</th><th>Uses</th><th class="num">Open files</th><th>Connection</th></tr></thead><tbody>{list.map(c => <tr key={c.who + c.from}>{people && <td><strong>{c.who === "shared" ? "Guest" : c.who}</strong></td>}<td class="mono">{c.from}</td>
    <td>{c.shares.length ? c.shares.map((s, i) => <>{i > 0 && ", "}<Link to={address(s)}>{s}</Link></>) : <span class="soft">{busy ? "not known" : "nothing yet"}</span>}</td><td class="num">{c.version === "NFS 3" ? "–" : number(c.files)}</td><td class="small">{c.version}{c.encrypted && ", encrypted"}{c.since && <div class="soft">for {lasting(c.since)}</div>}</td></tr>)}</tbody></table></div> : <div class="in soft">No computer is connected.</div>}</Card>;
}

const changesOf = (a: T.LanSMB, b: T.LanSMB): string[] => [a.enabled !== b.enabled && (b.enabled ? "SMB on" : "SMB off"), a.workgroup !== b.workgroup && "Workgroup", a.mac !== b.mac && "Macs", a.discovery !== b.discovery && "Shown in the network", a.multichannel !== b.multichannel && "Several connections", a.hide_dot_files !== b.hide_dot_files && "Hidden files", a.encrypt !== b.encrypt && "Encryption"].filter(x => !!x) as string[];
const level: Record<string, string> = { public: "Everybody reads and writes", secure: "Everybody reads, some write", private: "Only some people" };

export function SMB({ me }: Page) {
  const g = useGet<T.Settings>("/array/settings"), v = useGet<T.Sharing>("/network/sharing", 10), s = useGet<T.Shares>("/shares", 30), [mine, set] = useState<T.LanSMB>(), d = useDo(), [saved, mark] = useState(false), [sure, ask] = useState(false);
  if (!g.data) return <Wrong error={g.error} />;
  const was = g.data.smb, x = mine ?? was, put = (y: Partial<T.LanSMB>) => { set({ ...x, ...y }); mark(false); }, change = me.can.includes("storage:change"), now = v.data?.smb, offered = (s.data?.shares ?? []).filter(q => q.smb.export !== "no"), direct = g.data.direct;
  const send = async () => { g.set(await call<T.Settings>("PUT", "/array/settings", { smb: x })); set(undefined); mark(true); v.again(); };
  const open = now?.clients.reduce((n, c) => n + c.files, 0) ?? 0;
  return <><Card title="State" icon="windows" right={<Tag kind={!was.enabled ? "" : now?.running ? "good" : now && offered.length + direct.length ? "bad" : ""}>{!was.enabled ? "off" : !now ? "…" : now.running ? "running" : offered.length + direct.length ? "doesn't run" : "waits for a share"}</Tag>}><div class="stack">
      <p>{!was.enabled ? "No share is offered to Windows and Mac now." : !now ? "" : !now.running ? offered.length + direct.length ? <>The service should run, but doesn't. Its part of the <Link to="/tools/logs">log</Link> says why.</> : "It starts by itself as soon as a share is offered over SMB." : now.clients.length ? `${now.clients.length === 1 ? "One computer is" : number(now.clients.length) + " computers are"} connected, with ${open === 1 ? "one open file" : number(open) + " open files"}.` : "It runs, and no computer is connected now."}</p>
      {was.enabled && v.data && <Values of={[["For Windows", <Addresses of={v.data.names.map(n => "\\\\" + n)} />], ["For Mac and Linux", <Addresses of={v.data.names.map(n => "smb://" + (n.includes(":") ? `[${n}]` : n))} />]]} />}</div></Card>
    {was.enabled && now?.running && <Connected list={now.clients} />}
    <form onSubmit={e => e.preventDefault()}><fieldset disabled={!change}><Card title="How it works"><div class="stack"><Check on={x.enabled} set={enabled => put({ enabled })}>Offer shares over SMB</Check>
      {x.enabled && <><Field label="Workgroup" help="In a domain, the domain's name is used instead."><Text class="short" value={x.workgroup} set={workgroup => put({ workgroup })} maxLength={15} required /></Field>
        <Check on={x.discovery} set={discovery => put({ discovery })} help="The server appears by itself in Explorer and Finder.">Show this server in the network</Check>
        <Check on={x.mac} set={mac => put({ mac })} help="Keeps Mac tags and metadata. Needed for Time Machine.">Work well with Macs</Check>
        <Check on={x.hide_dot_files} set={hide_dot_files => put({ hide_dot_files })} help="Windows then treats them like its own hidden files. Macs and Linux hide them anyway.">Hide files that begin with a dot</Check>
        <Check on={x.multichannel} set={multichannel => put({ multichannel })} help="Faster with several or very fast network connections.">Let one computer use several connections at once</Check>
        <Choice label="Encrypt what is sent" value={x.encrypt} set={encrypt => put({ encrypt })} of={[["", "If the other computer asks for it", "Usual. Passwords are never sent readable, with any choice."], ["can", "Whenever the other computer can", "Nobody in your network can read along. It costs speed, most of all with an older processor."], ["always", "Always", "Windows 7 and other old devices can't connect any more, and neither can guests without a password."]]} />
        {changesOf(was, x).length > 0 && !!now?.clients.length && <p class="small soft">Open files stay open. This counts for each computer from its next connection.</p>}</>}</div></Card></fieldset>
      {change && <SaveBar changes={changesOf(was, x)} busy={d.busy} error={d.error} saved={saved} undo={() => { set(undefined); d.clear(); }} save={() => was.enabled && !x.enabled && now?.clients.length ? ask(true) : d.go(send)} />}</form>
    {sure && <Sure title="Switch SMB off?" yes="Switch it off" danger close={() => ask(false)} go={send}><p>{now!.clients.length === 1 ? "One computer is" : `${now!.clients.length} computers are`} connected and will be cut off. Files that are open there can't be saved any more.</p></Sure>}
    <Card flat title="Shares over SMB" icon="folder">{offered.length + direct.length ? <div class="over"><table><thead><tr><th>Share</th><th>Who may use it</th><th>Who writes</th><th>Shown</th></tr></thead><tbody>
      {offered.map(q => <tr key={q.name}><td><Link to={address(q.name)}>{q.name}</Link></td><td>{level[q.smb.security]}{q.smb.security === "private" && <div class="small soft">{[...q.smb.write, ...q.smb.read].join(", ") || "nobody was chosen, so it isn't offered"}</div>}</td><td>{q.smb.security === "public" ? "everybody" : q.smb.write.join(", ") || "nobody"}</td><td>{q.smb.export === "hidden" ? "only who knows its name" : "in the list"}{q.smb.time_machine && <> <Tag>Time Machine</Tag></>}</td></tr>)}
      {direct.map(q => <tr key={"d" + q.name}><td>{capital(q.name)} <Tag>whole drive</Tag></td><td>Only some people<div class="small soft">{[...q.write, ...q.read].join(", ")}</div></td><td>{q.write.join(", ") || "nobody"}</td><td>only who knows its name</td></tr>)}</tbody></table></div> : <div class="in soft">There are none. Whether a share is offered is on the page of each <Link to="/shares">share</Link>.</div>}</Card>
    {me.role === "admin" && was.enabled && <><Directory server={me.server} /><More /></>}</>;
}

function Addresses({ of }: { of: string[] }) { return <>{of.slice(0, 3).map(a => <div key={a} class="copyline"><span class="mono">{a}</span><Copy text={a} label="Copy the address" /></div>)}</>; }

/** Membership in an Active Directory domain. */
function Directory({ server }: { server: string }) {
  const g = useGet<T.LanDomainView>("/domain", 10), d = useDo(), [box, open] = useState<"" | "join" | "leave">(""), [x, set] = useState({ realm: "", user: "Administrator", password: "", where: "" }), [gone, lost] = useState(false);
  if (!g.data) return <Wrong error={g.error} />;
  const v = g.data, close = () => { open(""); d.clear(); set({ ...x, password: "" }); };
  const go = () => d.go(async () => { g.set(await call<T.LanDomainView>("POST", "/domain/" + box, box === "join" ? x : { realm: "", user: gone ? "" : x.user, password: gone ? "" : x.password, forget: gone || undefined })); open(""); set({ ...x, password: "" }); });
  return <Fold title="Active Directory" icon="users" open={!!v.why} right={<Tag kind={v.works ? "good" : v.short ? "warn" : ""}>{v.works ? word("connected") : v.short ? "no answer" : "not used"}</Tag>}><div class="stack">
    {v.short ? <><p>The server is in the domain {v.realm}. Its people and groups can be chosen in the settings of each share. They sign in there with the name and password of the domain.</p>{v.why && <Note kind="warn">{sentence(v.why)}</Note>}<p class="small soft">Users of this server still work. From a computer in the domain, they write the server's name in front, as in <span class="mono">{server}\anna</span>.</p></> : <p>Join a Windows (Active Directory) domain.</p>}
    <div class="row"><button type="button" onClick={() => open(v.short ? "leave" : "join")}>{v.short ? "Leave the domain …" : "Join a domain …"}</button></div>
    {box && <Dialog title={box === "join" ? "Join a domain" : "Leave the domain?"} close={close} submit={go}><div class="stack"><Wrong error={d.error} />
      {box === "join" ? <><p>The server has to use the domain's name server, which is set on the page <Link to="/settings/net">Network</Link>, and its clock has to be right. People who are connected to shares have to connect again.</p>
        <Field label="Domain" help="Its full name."><Text value={x.realm} set={realm => set({ ...x, realm })} placeholder="ad.example.com" autofocus required /></Field></> : <><p>People of the domain can't use the shares any more. No file changes.</p><Check on={gone} set={lost} help="The server's account stays in the domain, and somebody has to remove it there.">The domain doesn't exist any more</Check></>}
      {!gone && <div class="two"><Field label="Account" help="Somebody who may add computers to the domain."><Text value={x.user} set={user => set({ ...x, user })} required /></Field><Field label="Password" help="It's used once and not kept."><input type="password" autocomplete="off" value={x.password} onInput={e => set({ ...x, password: e.currentTarget.value })} required /></Field></div>}
      {box === "join" && <Field label="Place in the domain" help="Empty for the usual one, or such as Servers/Storage."><Text value={x.where} set={where => set({ ...x, where })} /></Field>}
      <footer><button type="button" onClick={close}>Cancel</button><button class={box === "join" ? "main" : "danger"} disabled={d.busy}>{d.busy ? "One moment …" : box === "join" ? "Join" : "Leave"}</button></footer></div></Dialog>}</div></Fold>;
}

/** The owner's own lines for Samba. They can do anything, so the password is asked for. */
function More() {
  const g = useGet<T.Extra>("/network/smb-extra"), [mine, set] = useState<string>(), [proof, ask] = useProof(), d = useDo(), [saved, mark] = useState(false), x = mine ?? g.data?.text ?? "";
  return <Fold title="Extra lines for Samba" icon="script" right={<Tag>{g.data?.text ? "used" : "none"}</Tag>}><div class="stack"><p class="soft">Extra smb.conf lines, checked before use. A share's section begins with its name in brackets.</p>
    <textarea class="mono" rows={6} aria-label="Extra lines" spellcheck={false} value={x} onInput={e => { set(e.currentTarget.value); mark(false); }} placeholder={"max log size = 1000\n\n[Films]\nveto files = /*.tmp/"} /><Wrong error={d.error ?? g.error} />
    <div class="row"><button type="button" disabled={d.busy || mine === undefined} onClick={() => d.go(async () => { g.set(await ask(own => call<T.Extra>("PUT", "/network/smb-extra", { text: x, own_password: own }))); set(undefined); mark(true); })}>Test and save these lines</button>{!!x && <button type="button" onClick={() => { set(""); mark(false); }}>As it came</button>}{saved && <span class="good" role="status">Saved</span>}</div>{proof}</div></Fold>;
}
