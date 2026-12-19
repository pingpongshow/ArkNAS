// Dynamic DNS: names on the internet that follow the public address of the home network.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, call, sentence, useGet, when } from "./api";
import type * as T from "./types";
import { word } from "./words";
import { Card, Check, Dialog, Field, Link, Menu, Note, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";

const providers: [string, string][] = [["duckdns", "DuckDNS"], ["cloudflare", "Cloudflare"], ["noip", "No-IP"], ["dynu", "Dynu"], ["desec", "deSEC"], ["dyndns2", "Other (dyndns2)"]];
const called = (p: string) => providers.find(x => x[0] === p)?.[1] ?? p;
const plain = (n: T.DdnsSeen): T.DdnsName => ({ name: n.name, provider: n.provider, user: n.user, url: n.url, ipv6: n.ipv6 });

export function DynamicDNS({ me }: Page) {
  const g = useGet<T.DdnsView>("/ddns", 10), d = useDo(), [edit, open] = useState<{ at: number; name: T.DdnsName; token: boolean }>(), [gone, drop] = useState<number>();
  const v = g.data, change = me.role === "admin" && me.can.includes("network:change");
  if (!v) return <Wrong error={g.error} />;
  const names = v.names.map(plain), put = async (x: Partial<T.DdnsSettings>) => g.set(await call<T.DdnsView>("PUT", "/ddns", { on: v.on, names, ...x }));
  return <>
    <Wrong error={d.error ?? g.error} />
    <Card title="Dynamic DNS" right={change && v.on && v.names.length > 0 && <button disabled={d.busy} onClick={() => d.go(async () => g.set(await call<T.DdnsView>("POST", "/ddns/update")))}>Update now</button>}><div class="stack">
      <p>Most internet lines get another address now and then. A name such as <span class="mono">home.duckdns.org</span> follows it, so devices outside, such as those in the <Link to="/settings/vpn">VPN</Link>, always find your home.</p>
      <Check on={v.on} disabled={!change || d.busy} set={on => d.go(() => put({ on }))} help="Every 5 minutes the server asks several services for the public address. Only a change is passed on.">Keep the names up to date</Check>
      {v.on && <dl class="facts small"><dt>Public address</dt><dd>{v.ip4 || v.ip6 ? [v.ip4, v.ip6].filter(Boolean).join(", ") : <span class="soft">not known yet</span>}{v.checked && <span class="soft"> · looked {ago(v.checked)}</span>}</dd></dl>}
      {v.on && v.why && <Note kind="warn">{sentence(v.why)}</Note>}
      <p class="small soft">This only gives the name. To reach the server from outside, use the <Link to="/settings/vpn">VPN</Link>; opening other ports in the router is rarely needed.</p></div></Card>
    <Card flat title="Names" right={change && <button onClick={() => open({ at: -1, name: { name: "", provider: "duckdns", ipv6: false }, token: false })}>Add a name</button>}>
      {!v.names.length ? <div class="in soft">There are none yet.</div> : <div class="over"><table><thead><tr><th>Name</th><th>Provider</th><th>Address there</th><th>State</th><th /></tr></thead><tbody>{v.names.map((n, i) => <tr key={n.name}>
        <td><strong>{n.name}</strong></td><td>{called(n.provider)}</td><td class="mono small">{[n.ip4, n.ip6].filter(Boolean).join(", ")}</td>
        <td>{!v.on ? <Tag>off</Tag> : n.why ? <span class="small warn">{sentence(n.why)}</span> : n.updated ? <span class="small"><Tag kind="good">up to date</Tag> <span class="soft" title={when(n.updated)}>told {ago(n.updated)}</span></span> : <Tag>waiting</Tag>}</td>
        <td class="act">{change && <Menu quiet label="Actions" items={[["Change …", () => open({ at: i, name: plain(n), token: n.token })], ["Remove …", () => drop(i)]]} />}</td></tr>)}</tbody></table></div>}</Card>
    {edit && <Edit {...edit} close={() => open(undefined)} save={async n => { await put({ on: v.on || edit.at < 0, names: edit.at < 0 ? [...names, n] : names.map((x, i) => i === edit.at ? n : x) }); open(undefined); }} />}
    {gone !== undefined && <Sure title={`Remove ${v.names[gone]?.name}?`} yes="Remove it" close={() => drop(undefined)} go={async () => { await put({ names: names.filter((_, i) => i !== gone) }); drop(undefined); }}><p>The name stays at the provider with the address it has now. Its token is deleted here.</p></Sure>}
  </>;
}

const tokenHelp: Record<string, string> = {
  duckdns: "The token at the top of your DuckDNS page.",
  cloudflare: "An API token with the permission Zone, DNS, Edit for this domain. Not the Global API key.",
  noip: "Your No-IP password, or the password of a DDNS key.",
  dynu: "Your Dynu password, or its IP update password.",
  desec: "A token of your deSEC account.",
  dyndns2: "The password for updates.",
};

function Edit({ at, name, token, close, save }: { at: number; name: T.DdnsName; token: boolean; close: () => void; save: (n: T.DdnsName) => Promise<void> }) {
  const [x, set] = useState<T.DdnsName>({ ...name, token: "" }), d = useDo(), put = (y: Partial<T.DdnsName>) => set({ ...x, ...y }), user = ["noip", "dynu", "dyndns2"].includes(x.provider);
  const same = at >= 0 && x.provider === name.provider;
  return <Dialog title={at < 0 ? "Add a name" : `Change ${name.name}`} close={close} submit={() => d.go(() => save(x))}><div class="stack">
    <Field label="Provider"><Select value={x.provider} set={provider => put({ provider })} of={providers} /></Field>
    <Field label="Name" help={x.provider === "duckdns" ? "Such as home.duckdns.org" : "The whole name, such as home.example.com"}><Text value={x.name} set={name => put({ name })} placeholder={x.provider === "duckdns" ? "home.duckdns.org" : "home.example.com"} /></Field>
    {x.provider === "dyndns2" && <Field label="Update address" help="From your provider, such as https://example.com/nic/update"><Text value={x.url ?? ""} set={url => put({ url })} /></Field>}
    {user && <Field label="User name"><Text value={x.user ?? ""} set={user => put({ user })} autocomplete="off" /></Field>}
    <Field label={x.provider === "cloudflare" || x.provider === "duckdns" || x.provider === "desec" ? "Token" : "Password"} help={[word(tokenHelp[x.provider] ?? ""), same && token ? word("Empty leaves it as it is.") : "", word("It stays on this server.")].filter(Boolean).join(" ")}><Text type="password" value={x.token ?? ""} set={token => put({ token })} autocomplete="new-password" /></Field>
    <Check on={x.ipv6} set={ipv6 => put({ ipv6 })} help="Only if your line has IPv6 and the name should lead there too.">Also the IPv6 address</Check>
    <Wrong error={d.error} /></div>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !x.name.trim()}>Save</button></footer></Dialog>;
}
