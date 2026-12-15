// How people and programs reach the server to look after it: these pages, the terminal, SSH and the API.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { call, day, sentence, useGet, when } from "./api";
import { Copy, Fold, Line, Tabs, useTab } from "./netparts";
import { Programs } from "./programs";
import { terminal } from "./terminal";
import type * as T from "./types";
import { Card, Check, Dialog, Field, Link, Note, Select, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";

export function Access(p: Page) {
  const { me, path, reload } = p, admin = me.role === "admin", change = me.can.includes("settings:change"), [tab, turn] = useTab("/settings/access", path, ["api"]);
  return <><Tabs label="Parts of Management access" under="/settings/access" of={[["", "Access"], ["api", "API"]]} at={tab} set={turn} />
    {tab === "api" ? <Programs me={me} /> : <><Addresses /><Pages change={change} /><Terminals me={me} change={change} reload={reload} /><Shell admin={admin} /><Certificate change={admin} />
      <p class="soft">From outside, use the <Link to="/settings/vpn">VPN</Link> or <Link to="/settings/tailscale">Tailscale</Link> rather than opening a port in your router.</p></>}</>;
}

const kinds: Record<string, string> = { name: "Local name", number: "IP address", certificate: "Certificate name", vpn: "VPN", tailscale: "Tailscale" };

/** Every way to these pages, and whether it works. */
function Addresses() {
  const g = useGet<T.Reached>("/network/addresses", 30), here = location.origin;
  return <Card flat title="Addresses of this server" icon="globe">{!g.data ? <div class="in">{g.error ? <Wrong error={g.error} /> : <p class="soft">Trying them …</p>}</div> : <div class="over"><table class="addresses"><thead><tr><th>Address</th><th>Type</th><th>Now</th></tr></thead><tbody>
    {g.data.addresses.map(a => <tr key={a.url}><td><span class="copyline"><a class="mono" href={a.url}>{a.url}</a><Copy text={a.url} label="Copy the address" /></span></td><td>{kinds[a.of]}</td><td>{a.works ? <Tag kind="good">{a.url === here ? "you are here" : "answers"}</Tag> : <><Tag kind="bad">doesn't answer</Tag> <span class="small soft">{sentence(a.why ?? "")}</span></>}</td></tr>)}</tbody></table></div>}</Card>;
}

function Pages({ change }: { change: boolean }) {
  const g = useGet<T.Machine>("/system/settings"), d = useDo();
  const [mine, set] = useState<Partial<T.Machine>>({}), [saved, mark] = useState(false), [moved, move] = useState("");
  // If the old port answers again, the change was undone.
  useEffect(() => { if (!moved) return; let gone = false; const t = setInterval(() => fetch("/api/v1/auth").then(() => { if (gone) location.reload(); }, () => { gone = true; }), 3000); return () => clearInterval(t); }, [moved]);
  if (!g.data) return <Wrong error={g.error} />;
  const x = { ...g.data, ...mine }, put = (y: Partial<T.Machine>) => { set({ ...mine, ...y }); mark(false); };
  const save = () => d.go(async () => {
    const y = await call<T.Machine>("PUT", "/system/settings", mine);
    const port = y.https ? (y.https_port === 443 ? "" : ":" + y.https_port) : (y.http_port === 80 ? "" : ":" + y.http_port);
    if (y.trial) move(`${y.https ? "https" : "http"}://${location.hostname}${port}/settings/access#keep=${y.trial.key}`);
    g.set(y); set({}); mark(!y.trial);
  });
  const shown = g.data.https ? `https${g.data.https_port === 443 ? "" : ", port " + g.data.https_port}` : `http${g.data.http_port === 80 ? "" : ", port " + g.data.http_port}`;
  return <><Fold title="HTTPS" icon="windows" right={<Tag kind={g.data.https ? "good" : ""}>{shown}</Tag>}><form class="stack" onSubmit={e => { e.preventDefault(); save(); }}><fieldset class="stack" disabled={!change}>
      <Check on={x.https} set={on => put({ https: on, http_port: on || x.http_port ? x.http_port : 80 })} help="The server makes its own certificate, so browsers warn about it once, unless you add your own below.">Use HTTPS</Check>
      <div class="two">{x.https ? <Field label="HTTPS://" help="443 is default"><input type="number" class="short" min={1} max={65535} value={x.https_port} onInput={e => put({ https_port: +e.currentTarget.value })} /></Field>
        : <Field label="HTTP://" help="80 is default"><input type="number" class="short" min={1} max={65535} value={x.http_port} onInput={e => put({ http_port: +e.currentTarget.value })} /></Field>}
      <Field label="Sign out after"><Select value={String(x.idle_minutes)} set={v => put({ idle_minutes: +v })} of={[["15", "15 minutes"], ["60", "1 hour"], ["240", "4 hours"], ["720", "12 hours"], ["1440", "1 day"], ["10080", "1 week"], ["43200", "30 days"]]} /></Field></div>
      {x.https && <><Check on={x.http_port !== 0} set={on => put({ http_port: on ? 80 : 0 })} help="Redirects to HTTPS.">Also answer on HTTP</Check>
      {x.http_port !== 0 && <Field label="Port for http://"><input type="number" class="short" min={1} max={65535} value={x.http_port} onInput={e => put({ http_port: +e.currentTarget.value })} /></Field>}</>}</fieldset>
    <Wrong error={d.error} />{change && <div class="row"><button class="main" disabled={d.busy}>Save</button>{saved && <span class="good" role="status">Saved</span>}</div>}</form></Fold>
    {moved && <Dialog title="The pages have moved" close={() => {}}><p>Open the new address, sign in, and confirm that it works.</p><p><a class="button main" href={moved}>Open {moved.split("/settings")[0]}</a></p><p class="soft">Without confirmation within two minutes, the old address comes back.</p></Dialog>}</>;
}

function Terminals({ me, change, reload }: { me: T.Me; change: boolean; reload: () => void }) {
  const g = useGet<T.Machine>("/system/settings"), d = useDo();
  if (!g.data) return null;
  return <Fold title="Terminal in the browser" icon="script" right={<Tag kind={g.data.terminal ? "good" : ""}>{g.data.terminal ? "on" : "off"}</Tag>}><div class="stack"><Wrong error={d.error} />
    <Check on={g.data.terminal} disabled={!change || d.busy} set={on => d.go(async () => { g.set(await call<T.Machine>("PUT", "/system/settings", { terminal: on })); reload(); })}>Allow administrators in browser terminal access</Check>
    {me.terminal && g.data.terminal && <div class="row"><button type="button" onClick={() => terminal()}>Open a terminal</button></div>}<p class="small soft">Command history: <Link to="/settings/console">Console</Link></p></div></Fold>;
}

function Shell({ admin }: { admin: boolean }) {
  const g = useGet<T.SshdView>("/ssh", 10), [mine, set] = useState<Partial<T.SshdView>>({}), [word, type] = useState(""), [saved, mark] = useState(false), [adding, add] = useState(false), [key, paste] = useState(""), [gone, drop] = useState<T.SshdKey>(), [proof, ask] = useProof(), d = useDo(), k = useDo();
  if (!g.data) return <Wrong error={g.error} />;
  const v = g.data, x = { ...v, ...mine }, put = (y: Partial<T.SshdView>) => { set({ ...mine, ...y }); mark(false); }, none = !v.keys.length;
  const save = () => d.go(async () => { g.set(await ask(own => call<T.SshdView>("PUT", "/ssh", { ...mine, new_password: word || undefined, own_password: own }))); set({}); type(""); mark(true); });
  return <><Fold title="SSH" icon="key" open={!!v.why || v.on && !v.running} right={<Tag kind={v.on ? v.running ? "good" : "bad" : ""}>{v.on ? v.running ? "on" : "doesn't run" : "off"}</Tag>}><div class="stack">
    {v.why && <Note kind="bad">{sentence(v.why)}</Note>}
    <form class="stack" onSubmit={e => { e.preventDefault(); save(); }}><fieldset class="stack" disabled={!admin}>
      <Check on={x.on} set={on => put({ on })} help={none && !x.password ? "Needs a key below, or a password." : undefined}>Use SSH</Check>
      <Field label="Port" help="22 is default"><input type="number" class="short" min={1} max={65535} value={x.port} onInput={e => put({ port: +e.currentTarget.value })} /></Field>
      <Check on={x.password} set={password => put({ password })} help="Keys are safer, but you can enable password">Use password</Check>
      {x.password && <Field label={v.password ? "Another password for root" : "Password for root"} help={v.password ? "Leave it empty to keep the present one." : "At least 10 characters."}><Text type="password" value={word} set={w => { type(w); mark(false); }} autocomplete="new-password" required={!v.password} minLength={10} /></Field>}</fieldset>
      <Wrong error={d.error} />{admin && <div class="row"><button class="main" disabled={d.busy}>Save</button>{saved && <span class="good" role="status">Saved</span>}</div>}</form>
    {v.on && <p>Connect with: <Line text={`ssh ${v.port === 22 ? "" : `-p ${v.port} `}root@${location.hostname}`} /></p>}</div>
    <div class="head inner"><h2>Keys for SSH</h2><div class="right">{admin && <button type="button" onClick={() => { k.clear(); paste(""); add(true); }}>Add a key</button>}</div></div>{none ? <div class="soft">None. An authorized_keys file in the stick's setup folder also counts, and turns SSH on at the next start.</div> :
      <div class="over"><table><thead><tr><th>Name</th><th>Kind</th><th>Fingerprint</th><th /></tr></thead><tbody>{v.keys.map(q => <tr key={q.print}><td><strong>{q.name || "without a name"}</strong></td><td class="small">{q.kind.replace(/^ssh-/, "")}</td><td class="mono small wraps">{q.print}</td><td class="act">{admin && <button type="button" class="quiet" onClick={() => drop(q)}>Remove …</button>}</td></tr>)}</tbody></table></div>}</Fold>
    {adding && <Dialog title="Add a key for SSH" close={() => add(false)} submit={() => k.go(async () => { g.set(await ask(own => call<T.SshdView>("POST", "/ssh/keys", { key, own_password: own }))); add(false); })}><div class="stack"><Wrong error={k.error} />
      <p>Whoever has the other half of this key can do everything on the server.</p>
      <Field label="Public key" help="One line from a .pub file, such as id_ed25519.pub. To make one: ssh-keygen -t ed25519"><textarea class="mono small" rows={4} value={key} onInput={e => paste(e.currentTarget.value)} spellcheck={false} autofocus /></Field>
      <footer><button type="button" onClick={() => add(false)}>Cancel</button><button class="main" disabled={k.busy || !key.trim()}>Add it</button></footer></div></Dialog>}
    {gone && <Sure title={`Remove the key ${gone.name || gone.print}?`} yes="Remove it" danger close={() => drop(undefined)} go={async () => { g.set(await call<T.SshdView>("POST", "/ssh/keys/remove", { print: gone.print })); }}><p>It doesn't open the server any more. Connections that are open go on until they end.</p></Sure>}
    {proof}</>;
}

function Certificate({ change }: { change: boolean }) {
  const c = useGet<T.CertSeen>("/system/certificate"), [box, open] = useState(false), [cert, setCert] = useState(""), [key, setKey] = useState(""), d = useDo();
  const put = (p: { cert: string; key: string }) => d.go(async () => { c.set(await call<T.CertSeen>("PUT", "/system/certificate", p)); setCert(""); setKey(""); open(false); });
  if (!c.data) return <Wrong error={c.error} />;
  const left = (Date.parse(c.data.ends) - Date.now()) / 864e5, soon = c.data.own && left < 21; // the server renews its own in time
  return <Fold title="Certificate" icon="lock" open={soon} right={<Tag kind={soon ? "warn" : c.data.own ? "good" : ""}>{c.data.own ? "your own" : "the server's"}, until {day(new Date(c.data.ends))}</Tag>}><div class="stack">
    {soon && <Note kind="warn">It ends in {Math.max(0, Math.floor(left))} days. Bring a new one before that, or the server uses its own, about which browsers warn.</Note>}
    <p>{c.data.own ? `It was issued by ${c.data.by || "an unknown name"}.` : "The certificate is self-signed."}</p>
    <dl class="facts"><dt>For</dt><dd>{c.data.names.join(", ")}</dd><dt>Ends</dt><dd>{when(c.data.ends)}</dd><dt>Fingerprint</dt><dd class="mono small" style={{ overflowWrap: "anywhere" }}>{c.data.fingerprint}</dd></dl>
    {!box && <Wrong error={d.error} />}
    {change && <div class="row"><button onClick={() => { d.clear(); open(true); }}>Use your own …</button>{c.data.own && <button disabled={d.busy} onClick={() => put({ cert: "", key: "" })}>Back to the server's</button>}</div>}
    {box && <Dialog title="Use your own certificate" close={() => open(false)} submit={() => put({ cert, key })}><div class="stack"><Wrong error={d.error} />
      <Field label="Certificate" help="The full chain, server certificate first. Begins with -----BEGIN CERTIFICATE-----"><textarea class="mono small" rows={6} value={cert} onInput={e => setCert(e.currentTarget.value)} spellcheck={false} /></Field>
      <Field label="Its private key"><textarea class="mono small" rows={6} value={key} onInput={e => setKey(e.currentTarget.value)} spellcheck={false} autocomplete="off" /></Field>
      <footer><button type="button" onClick={() => open(false)}>Cancel</button><button class="main" disabled={d.busy || !cert || !key}>Use it</button></footer></div></Dialog>}</div></Fold>;
}
