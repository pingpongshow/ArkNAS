// Public addresses: names under Local names that are reached from the internet, with
// certificates from Let's Encrypt.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, call, sentence, useGet, when } from "./api";
import type * as T from "./types";
import { word } from "./words";
import { Card, Check, Dialog, Field, Link, Menu, Note, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";

const checks: [string, string][] = [["http", "Port 80 (HTTP-01)"], ["cloudflare", "Cloudflare DNS"], ["duckdns", "DuckDNS"], ["desec", "deSEC"]];
const onlys: [string, string][] = [["", "Everybody"], ["signin", "Those with an account here"], ["home", "Only at home and over the VPN"]];
const named = (l: [string, string][], k: string) => word(l.find(x => x[0] === k)?.[1] ?? k);
const plain = (n: T.PublicSeen): T.PublicName => ({ host: n.host, check: n.check, only: n.only });

export function PublicAddresses({ me }: Page) {
  const g = useGet<T.PublicView>("/public", 10), d = useDo(), [edit, open] = useState<{ at: number; name: T.PublicName }>(), [gone, drop] = useState<number>(), [risk, ask] = useState(false), [admin, sure] = useState(false);
  const v = g.data, change = me.role === "admin" && me.can.includes("network:change");
  if (!v) return <Wrong error={g.error} />;
  const names = v.names.map(n => ({ host: n.host, check: n.check, only: n.only })), base = { on: v.on, email: v.email, agreed: v.agreed, staging: v.staging, admin_from_internet: v.admin_from_internet, names };
  const put = async (x: Partial<T.PublicSettings>) => g.set(await call<T.PublicView>("PUT", "/public", { ...base, ...x }));
  return <>
    <Wrong error={d.error ?? g.error} />
    <Note kind="warn"><strong>This makes programs reachable from the whole internet.</strong> The router has to pass port 80 and 443 on to this server ({v.http} and {v.https} here). Strangers will then try to break into every program, so keep them up to date and give them good passwords. For yourself and your family, the <Link to="/settings/vpn">VPN</Link> or <Link to="/settings/tailscale">Tailscale</Link> is safer. Look also at the <Link to="/settings/firewall">firewall</Link>.</Note>
    {!v.safe && <Note kind="bad">https:// is off for this server. Switch it on under Management access first.</Note>}
    <Card title="Public addresses"><div class="stack">
      <p>Names under <Link to="/settings/names">Local names</Link> that should work from outside, such as <span class="mono">media.example.com</span>, get a certificate from Let's Encrypt that every browser trusts. It's renewed by itself, about 30 days before it ends. The name has to lead to your public address, for example with <Link to="/settings/ddns">Dynamic DNS</Link>.</p>
      <Check on={v.on} disabled={!change || d.busy || !v.safe} set={on => on ? ask(true) : d.go(() => put({ on }))}>Reach these names from the internet</Check>
      <p class="small soft">While it's on, the server's own pages and all other names answer only at home and over the VPN.</p>
      <Field label="Email for Let's Encrypt" help="Optional. Let's Encrypt writes if a certificate is about to end."><Text value={v.email} disabled={!change} set={email => g.set({ ...v, email })} placeholder="you@example.com" /></Field>
      <Check on={v.agreed} disabled={!change} set={agreed => g.set({ ...v, agreed })} help={v.terms}>I agree to the terms of Let's Encrypt</Check>
      <Check on={!!v.staging} disabled={!change} set={staging => g.set({ ...v, staging })} help="For trying: its certificates aren't trusted by browsers, but it allows many more tries.">Use the test service of Let's Encrypt</Check>
      <Check on={!!v.admin_from_internet} disabled={!change} set={on => on ? sure(true) : g.set({ ...v, admin_from_internet: false })}>Also the server's own pages from the internet</Check>
      {change && <div class="row"><button class="main" disabled={d.busy} onClick={() => d.go(() => put({}))}>Save</button></div>}</div></Card>
    <Card flat title="Names" right={change && <button disabled={!v.local.length} onClick={() => open({ at: -1, name: { host: v.local.find(h => !v.names.some(n => n.host === h)) ?? "", check: "http", only: "" } })}>Add a name</button>}>
      {!v.local.length && <div class="in soft">Add a name such as media.example.com under Local names first, with the program it leads to.</div>}
      {!v.seen.length ? <div class="in soft">There are none yet.</div> : <div class="over"><table><thead><tr><th>Name</th><th>Proof</th><th>Who</th><th>Certificate</th><th /></tr></thead><tbody>{v.seen.map((n, i) => <tr key={n.host}>
        <td><strong>{n.host}</strong></td><td class="small">{named(checks, n.check)}</td><td class="small">{named(onlys, n.only ?? "")}</td>
        <td class="small">{n.busy ? <Tag>being got</Tag> : n.until ? <><Tag kind={n.why ? "warn" : "good"}>{word("until")} {when(n.until)}</Tag>{n.renewed && <span class="soft"> {word("got")} {ago(n.renewed)}</span>}</> : !v.on ? <Tag>off</Tag> : !n.why && <Tag>waiting</Tag>}
          {n.why && <div class="warn">{sentence(n.why)}{n.tried && <span class="soft"> ({ago(n.tried)})</span>}</div>}</td>
        <td class="act">{change && <Menu quiet label="Actions" items={[v.on && v.agreed && ["Renew now", () => d.go(async () => g.set(await call<T.PublicView>("POST", `/public/${encodeURIComponent(n.host)}/renew`))), "restart"], ["Change …", () => open({ at: i, name: plain(n) })], ["Remove …", () => drop(i)]]} />}</td></tr>)}</tbody></table></div>}</Card>
    {edit && <Edit {...edit} local={v.local} close={() => open(undefined)} save={async n => { await put({ names: edit.at < 0 ? [...names, n] : names.map((x, i) => i === edit.at ? n : x) }); open(undefined); }} />}
    {gone !== undefined && <Sure title={`Remove ${v.names[gone]?.host}?`} yes="Remove it" close={() => drop(undefined)} go={async () => { await put({ names: names.filter((_, i) => i !== gone) }); drop(undefined); }}><p>It answers only at home again, and its certificate is deleted. The name under Local names stays.</p></Sure>}
    {risk && <Sure title="Reach these names from the internet?" yes="Switch it on" danger close={() => ask(false)} go={() => put({ on: true })}><p>Once the router passes the ports on, anybody on the internet can reach these programs. Make sure they ask for a password, or choose "Those with an account here" for them.</p></Sure>}
    {admin && <Sure title="Open the server's own pages to the internet?" yes="Open them" danger close={() => sure(false)} go={async () => { g.set({ ...v, admin_from_internet: true }); }}><p>Strangers could then try passwords on the server itself, which controls all disks, files and programs. This is rarely a good idea; use the VPN instead. Save afterwards to apply it.</p></Sure>}
  </>;
}

function Edit({ at, name, local, close, save }: { at: number; name: T.PublicName; local: string[]; close: () => void; save: (n: T.PublicName) => Promise<void> }) {
  const [x, set] = useState<T.PublicName>(name), d = useDo(), put = (y: Partial<T.PublicName>) => set({ ...x, ...y });
  return <Dialog title={at < 0 ? "Add a name" : `Change ${name.host}`} close={close} submit={() => d.go(() => save(x))}><div class="stack">
    <Field label="Name" help="From Local names. It has to lead to your public address."><Select value={x.host} set={host => put({ host })} of={local} /></Field>
    <Field label="How the name is proved" help={x.check === "http" ? "Let's Encrypt looks on port 80. The router has to pass it on." : "A record is set in the name's DNS, with the token from Dynamic DNS. No port has to be open for this."}><Select value={x.check} set={check => put({ check })} of={checks} /></Field>
    <Field label="Who may use it"><Select value={x.only ?? ""} set={only => put({ only })} of={onlys} /></Field>
    <Wrong error={d.error} /></div>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !x.host}>Save</button></footer></Dialog>;
}
