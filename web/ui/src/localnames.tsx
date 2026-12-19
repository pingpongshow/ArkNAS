// Names such as media.local that lead to programs, without their ports.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Check, Dialog, Field, Link as To, Menu, Note, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { listedParts } from "./words";

export function LocalNames({ me }: Page) {
  const g = useGet<T.NamesView>("/names", 5), d = useDo(), [edit, open] = useState<{ at: number; name: T.NamesName }>(), [gone, drop] = useState<number>(), [end, ask] = useState(false), [tie, link] = useState(false), [off, cut] = useState(false), [many, list] = useState(false);
  const v = g.data, change = me.role === "admin" && me.can.includes("network:change");
  if (!v) return <Wrong error={g.error} />;
  const put = async (x: Partial<T.NamesSettings>) => g.set(await call<T.NamesView>("PUT", "/names", { on: v.on, ending: v.ending, names: v.names, ...x }));
  const ending = v.ending || "local", other = ending !== "local" || v.names.some(n => !n.host.endsWith(".local"));
  return <>
    <Wrong error={d.error ?? g.error} />
    <Card title="Names for programs" right={<To to="/tools/guides/local-names" class="button">Guide</To>}><div class="stack">
      <p>Open Jellyfin as <span class="mono">media.local</span>, for example, instead of remembering an address with a port. The server passes the pages on itself. Names that end in <span class="mono">.local</span> work at once on computers, phones and tablets in your home network. Any other ending works too, once your router knows it. Only your home network can use them.</p>
      <Check on={v.on} disabled={!change || d.busy} set={on => d.go(() => put({ on }))}>Use names for programs</Check>
      <p>New names end in <span class="mono">.{ending}</span> {change && <button type="button" onClick={() => ask(true)}>Change the ending …</button>}</p>
      {v.why && <Note kind="warn">{sentence(v.why)}</Note>}</div></Card>
    <Card flat title="Names" right={change && <><button onClick={() => list(true)}>From containers …</button><button onClick={() => open({ at: -1, name: { host: "" } })}>Add a name</button></>}>
      {!v.names.length ? <div class="in soft">There are none yet.</div> : <div class="over"><table><thead><tr><th>Name</th><th>Leads to</th><th>State</th><th /></tr></thead><tbody>{v.names.map((n, i) => { const s = v.seen.find(x => x.host === n.host); return <tr key={n.host}>
        <td class="name">{v.on && !n.off && s?.to ? <a href={(n.https_only ? "https://" : "http://") + n.host} target="_blank" rel="noreferrer"><strong>{n.host}</strong></a> : <strong>{n.host}</strong>}</td>
        <td>{s?.what || n.app || n.to}{s?.to && s.to !== s.what && <div class="small soft mono">{s.to.replace(/^https?:\/\/127\.0\.0\.1/, "port ").replace("port :", "port ")}</div>}</td>
        <td>{!v.on || n.off ? <Tag>off</Tag> : s?.why ? <span class="small warn">{sentence(s.why)}</span> : !s?.to ? <Tag kind="warn">not running</Tag> : n.host.endsWith(".local") && !s.announced ? <Tag kind="warn">not announced yet</Tag> : s.entered ? <Tag kind="good">in Pi-hole</Tag> : v.pihole.taken.includes(n.host) ? <Tag kind="warn">Pi-hole has another address for it</Tag> : s.elsewhere ? <Tag kind="warn">your router doesn't lead it here</Tag> : <Tag kind="good">works</Tag>}{n.https_only && <> <Tag>https only</Tag></>}</td>
        <td class="act">{change && <Menu quiet label="Actions" items={[["Change …", () => open({ at: i, name: n })], [n.off ? "Switch on" : "Switch off", () => d.go(() => put({ names: v.names.map((x, k) => k === i ? { ...x, off: !x.off } : x) }))], ["Remove …", () => drop(i)]]} />}</td></tr>; })}</tbody></table></div>}</Card>
    <Card title="Pi-hole" right={change && (v.pihole.on ? <Menu quiet label="Actions" items={[["Change …", () => link(true)], ["Disconnect …", () => cut(true)]]} /> : <button onClick={() => link(true)}>Connect Pi-hole …</button>)}><div class="stack">
      <p>{v.pihole.on ? <>This server enters its names in Pi-hole, and removes them there when they are gone here. Entries that you made in Pi-hole yourself are never changed.</> : <>If Pi-hole is the name server in your home, this server can enter its names there by itself.</>}</p>
      {v.pihole.on && <dl class="facts small"><dt>Pi-hole</dt><dd>{v.pihole.app || v.pihole.to}</dd><dt>Entered there</dt><dd>{v.pihole.entered.join(", ") || "none"}</dd></dl>}
      {v.pihole.why && <Note kind="warn">{sentence(v.pihole.why)}</Note>}
      {!v.pihole.on && v.pihole.entered.length > 0 && <Note kind="warn">These names are still in Pi-hole: {v.pihole.entered.join(", ")}. They are removed as soon as it answers. {change && <button type="button" class="link" onClick={() => d.go(async () => g.set(await call<T.NamesView>("DELETE", "/names/pihole")))}>Leave them there</button>}</Note>}
      {v.pihole.on && !other && <Note>.local names work without a DNS server. Choose another ending, such as home.arpa, to use Pi-hole.</Note>}</div></Card>
    {other && !(v.pihole.on && !v.pihole.why) && <Note>Names that don't end in .local have to be known to your router or your own DNS server. Let them point to {listedParts(v.addresses.map(a => <span key={a} class="mono">{a}</span>), true)}.{ending !== "local" && <> If it can, one entry for <span class="mono">*.{ending}</span> is enough for all of them.</>}</Note>}
    {tie && <Link now={v.pihole} close={() => link(false)} save={async x => { g.set(await call<T.NamesView>("PUT", "/names/pihole", x)); link(false); }} />}
    {off && <Sure title="Disconnect Pi-hole?" yes="Disconnect" close={() => cut(false)} go={async () => { g.set(await call<T.NamesView>("PUT", "/names/pihole", { on: false })); cut(false); }}><p>The names that this server entered are removed from Pi-hole. Everything else there stays.</p></Sure>}
    {many && <Many ending={ending} all={v.names} close={() => list(false)} save={async l => { await put({ on: true, names: [...v.names, ...l] }); list(false); }} />}
    {end && <Ending now={ending} names={v.names} close={() => ask(false)} save={async x => { await put(x); ask(false); }} />}
    {edit && <Edit {...edit} ending={ending} all={v.names} close={() => open(undefined)} save={async n => { await put({ names: edit.at < 0 ? [...v.names, n] : v.names.map((x, i) => i === edit.at ? n : x) }); open(undefined); }} />}
    {gone !== undefined && <Sure title={`Remove ${v.names[gone]?.host}?`} yes="Remove it" close={() => drop(undefined)} go={() => put({ names: v.names.filter((_, i) => i !== gone) })}><p>The program itself stays as it is, and can still be opened with its port.</p></Sure>}
  </>;
}

/** "Immich_server" → "immich-server" */
const word = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);

/** Names for all containers that have a page, filled in and ready to be changed. */
function Many({ ending, all, close, save }: { ending: string; all: T.NamesName[]; close: () => void; save: (l: T.NamesName[]) => Promise<unknown> }) {
  const k = useGet<T.DockerView>("/docker"), d = useDo(), [mine, set] = useState<Record<string, { on?: boolean; host?: string }>>({});
  if (!k.data) return k.error ? <Dialog title="Names from containers" close={close}><Wrong error={k.error} /></Dialog> : null;
  const apps = k.data.apps.filter(a => a.page && !all.some(n => n.app === a.name)).sort((a, b) => a.name.localeCompare(b.name));
  // the one that people open gets the short name of its group
  const first = (a: T.DockerSeen) => { const g = a.stack ?? a.group; return g && apps.filter(o => (o.stack ?? o.group) === g).length === 1 ? g : a.name; };
  const rows = apps.map(a => { const m = mine[a.name] ?? {}, host = (m.host ?? word(first(a))).trim().toLowerCase(); return { a, on: m.on ?? true, host: m.host ?? word(first(a)), full: host && !host.includes(".") ? `${host}.${ending}` : host }; });
  const on = rows.filter(r => r.on), twice = (f: string) => all.some(n => n.host === f) || on.filter(r => r.full === f).length > 1, put = (n: string, x: { on?: boolean; host?: string }) => set({ ...mine, [n]: { ...mine[n], ...x } });
  return <Dialog wide title="Names from containers" close={close} submit={() => d.go(() => save(on.map(r => ({ host: r.full, app: r.a.name }))))}><div class="stack"><Wrong error={d.error} />
    {!rows.length ? <p>Every container with a page has a name already.</p> : <><p class="small soft">Change the names as you like. The address and port come from the container, and follow it when they change.</p>
      <div class="over"><table><thead><tr><th>Container</th><th>Name</th><th>Port</th></tr></thead><tbody>{rows.map(r => <tr key={r.a.name}><td><Check on={r.on} set={on => put(r.a.name, { on })}>{r.a.name}</Check></td>
        <td><Text aria-label={`Name for ${r.a.name}`} value={r.host} disabled={!r.on} required={r.on} set={host => put(r.a.name, { host })} /><div class={"small " + (r.on && twice(r.full) ? "warn" : "soft mono")}>{r.on && twice(r.full) ? "This name is in the list already." : r.full}</div></td><td class="mono small">{/:(\d+)/.exec((r.a.page ?? "").replace(/^https?:\/\/(\[.*?\])?/, ""))?.[1] ?? "–"}</td></tr>)}</tbody></table></div></>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !on.length || on.some(r => !r.full || twice(r.full))}>Add</button></footer></div></Dialog>;
}

function Link({ now, close, save }: { now: T.NamesPiHoleSeen; close: () => void; save: (x: T.NamesPiHole) => Promise<unknown> }) {
  const k = useGet<T.DockerView>("/docker"), [app, set] = useState(now.to ? "" : now.app), [to, at] = useState(now.to ?? ""), [password, secret] = useState(""), d = useDo();
  const here = [...new Set([...(now.app ? [now.app] : []), ...(k.data?.apps ?? []).filter(a => /(^|\/)pihole(:|@|$)/.test(a.image)).map(a => a.name)])];
  if (!k.data && !k.error) return null;
  const chosen = app ?? here[0] ?? "", kept = now.password && chosen === (now.app ?? "") && (!!chosen || to === now.to);
  return <Dialog title="Connect Pi-hole" close={close} submit={() => d.go(() => save({ on: true, ...(chosen ? { app: chosen } : { to: to.trim() }), ...(password ? { password } : {}) }))}><div class="stack"><Wrong error={d.error} />
    {here.length > 0 && <Field label="Pi-hole"><Select value={chosen} set={set} of={[...here.map((a): [string, string] => [a, a]), ["", "On another device …"]]} /></Field>}
    {!chosen && <Field label="Address" help="Pi-hole 6 or newer"><Text value={to} set={at} autofocus placeholder="http://192.168.1.20" inputMode="url" /></Field>}
    <Field label="Password" help={kept ? "Empty leaves it as it is." : chosen ? "Empty uses the one from the container's settings." : "The one for Pi-hole's page. If it asks for a second code at the sign-in, use an app password."}><Text type="password" value={password} set={secret} autocomplete="off" /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !chosen && !to.trim()}>Connect</button></footer></div></Dialog>;
}

function Ending({ now, names, close, save }: { now: string; names: T.NamesName[]; close: () => void; save: (x: Partial<T.NamesSettings>) => Promise<unknown> }) {
  const [to, set] = useState(now), [all, also] = useState(true), d = useDo(), end = to.trim().toLowerCase().replace(/^[*.]+|\.+$/g, "");
  const old = names.filter(n => n.host.endsWith("." + now)), swap = (n: T.NamesName) => old.includes(n) ? { ...n, host: n.host.slice(0, -now.length) + end } : n;
  return <Dialog title="Ending of names" close={close} submit={() => d.go(() => save({ ending: end, ...(all ? { names: names.map(swap) } : {}) }))}><div class="stack"><Wrong error={d.error} />
    <Field label="Names end in" help="local or home.arpa, or your own domain such as home.example.org."><Text value={to} set={set} autofocus placeholder="local" /></Field>
    {end && end !== "local" && <Note>Your router or DNS server must point these names to this server, or use Pi-hole here.</Note>}
    {old.length > 0 && end !== now && <Check on={all} set={also} help="Their former addresses stop working.">Also change the names that are there already</Check>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !end || end === now}>Save</button></footer></div></Dialog>;
}

function Edit({ at, name, ending, all, close, save }: { at: number; name: T.NamesName; ending: string; all: T.NamesName[]; close: () => void; save: (n: T.NamesName) => Promise<unknown> }) {
  const k = useGet<T.DockerView>("/docker"), [n, set] = useState(name), [own, other] = useState(!!name.to), d = useDo();
  const apps = (k.data?.apps ?? []).map(a => a.name).sort(), ch = (x: Partial<T.NamesName>) => set({ ...n, ...x });
  useEffect(() => { if (k.error || k.data && !apps.length) other(true); }, [k.data, k.error]);
  const host = n.host.trim().toLowerCase(), full = host && !host.includes(".") ? `${host}.${ending}` : host, twice = all.some((x, i) => i !== at && x.host === full);
  const out: T.NamesName = { host: full, ...(own ? { to: n.to?.trim() } : { app: n.app, ...(n.port ? { port: n.port } : {}) }), ...(n.https_only ? { https_only: true } : {}), ...(n.off ? { off: true } : {}) };
  return <Dialog title={at < 0 ? "Add a name" : `Change ${name.host}`} close={close} submit={() => d.go(() => save(out))}><div class="stack"><Wrong error={d.error} />
    <Field label="Name" help={full && full !== host ? `It becomes ${full}` : "One word, or a whole name with any ending"}><Text value={n.host} set={host => ch({ host })} autofocus placeholder={`media.${ending}`} /></Field>
    {twice && <Note kind="warn">This name is in the list already.</Note>}
    <Field label="Leads to"><Select value={own ? "" : n.app ?? "?"} set={v => { other(!v); ch(v ? { app: v, to: undefined, ...(!n.host || n.host === word(n.app ?? "") ? { host: word(v) } : {}) } : { app: undefined }); }} of={[...(n.app || own ? [] : [["?", "Choose a container"] as [string, string]]), ...apps.map((a): [string, string] => [a, a]), ["", "Another address …"]]} /></Field>
    {own ? <Field label="Address" help="A program on another device, or one on this server that isn't a container"><Text value={n.to ?? ""} set={to => ch({ to })} placeholder="http://192.168.1.20:8080" inputMode="url" /></Field>
      : <Field label="Port in the container" help="Only if it has several. Empty means the one of its pages."><input type="number" class="short" min={1} max={65535} value={n.port || ""} onInput={e => ch({ port: +e.currentTarget.value || undefined })} /></Field>}
    <Check on={!!n.https_only} set={https_only => ch({ https_only })} help="Browsers warn once, unless your own certificate covers this name.">Only with https</Check>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !host || twice || (own ? !n.to?.trim() : !n.app)}>Save</button></footer></div></Dialog>;
}
