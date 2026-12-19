// Settings of the home page: its port, and what is on it.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, Refused, sentence, useGet } from "./api";
import { type Back, Looks, pictureOf, Preview } from "./homelook";
import { WidgetList } from "./homewidgets";
import type * as T from "./types";
import { Card, Check, Field, Note, Text, useDo, Wrong, says } from "./ui";

export function HomeSettings({ me }: Page) {
  const g = useGet<T.HomeSeen>("/home/all", 5), boxes = useGet<T.DockerView>("/docker", 5), [mine, set] = useState<T.HomeSettings>(), [saved, mark] = useState(false), [back, take] = useState<Back>(), d = useDo(), v = g.data, x = mine ?? v?.settings;
  if (me.role !== "admin") return <Note>Only an administrator can change the home page.</Note>;
  if (!v || !x) return <Wrong error={g.error} />;
  const put = (y: Partial<T.HomeSettings>) => { set({ ...x, ...y }); mark(false); }, at = (p: string) => `${p ? "https" : "http"}://${location.hostname}:${v.settings.port}${p}`;
  const card = (name: string): T.HomeCard => x.apps.find(a => a.name === name) ?? { name }, change = (name: string, y: Partial<T.HomeCard>) => put({ apps: x.apps.some(a => a.name === name) ? x.apps.map(a => a.name === name ? { ...a, ...y } : a) : [...x.apps, { name, ...y }] });
  const apps = boxes.data?.apps ?? [], names = [...apps.map(a => a.name), ...x.apps.map(a => a.name).filter(n => !apps.some(a => a.name === n))];
  const seen = v.apps.filter(a => a.page && !card(a.name).hidden).map(a => ({ ...a, hidden: false, title: card(a.name).title || a.name }));
  return <form onSubmit={e => { e.preventDefault(); d.go(async () => { if (back && x.look?.back === "picture") {
      const r = await fetch("/api/v1/home/background", { method: "PUT", headers: { "Content-Type": "image/jpeg" }, body: back.file });
      if (!r.ok) { const p = await r.json().catch(() => ({ error: r.statusText, code: "failed" })); throw new Refused(sentence(p.error), p.code, r.status); }
    }
    g.set(await call<T.HomeSeen>("PUT", "/home/settings", x)); set(undefined); take(undefined); mark(true); }); }}><fieldset>
    {v.settings.on && (v.why ? <Note kind="warn">The home page can't be reached: {sentence(v.why)}</Note> : <Note kind="good"><p>Home page: <a href={at("")} target="_blank" rel="noreferrer">{at("")}</a></p><p>Admin view: <a href={at("/admin")} target="_blank" rel="noreferrer">{at("/admin")}</a></p><p class="small">If these don't open, check that port {v.settings.port} isn't blocked by a VPN or firewall.</p></Note>)}
    <Card title="Home page" icon="house"><div class="stack"><Check on={x.on} set={on => put({ on })}>Offer a home page</Check>
      <Field label="Port"><input type="number" class="short" min={1024} max={65535} value={x.port || ""} onInput={e => put({ port: Math.round(+e.currentTarget.value) || 0 })} /></Field><Field label="Title" help="Empty for the server's name."><Text value={x.title ?? ""} set={title => put({ title })} /></Field>
      <Check on={!!x.sign_in} set={sign_in => put({ sign_in })}>Enable Home Page only for users with accounts</Check></div></Card>
    <Card title="Home Page Theme" icon="colours"><Looks value={x.look} set={look => put({ look })} stamp={v.picture} back={back} take={b => { take(b); mark(false); }} /></Card>
    <Card title="Preview" icon="eye">{seen.length ? <Preview look={x.look} picture={back?.shown ?? pictureOf(v.picture)} title={x.title || v.title} apps={seen} /> : <p class="soft">Nothing is on it now. Programs appear here while they run, if they have a page.</p>}</Card>
    <Card title="Widgets" icon="gauge"><p class="soft">Boxes above the apps, such as the storage, the weather or what plays. Each page has its own; one widget can be on both. The page for everybody never shows addresses, keys or the names of people.</p>
      <div class="sides2"><div><h3>Administrator's page</h3><WidgetList value={x.widgets ?? []} set={widgets => put({ widgets })} everyone={false} /></div><div><h3>Page for everybody</h3><WidgetList value={x.widgets ?? []} set={widgets => put({ widgets })} everyone /></div></div></Card>
    <Card flat title="What is on it" icon="box">{names.length ? <div class="over"><table><thead><tr><th>Container</th><th>Everybody sees it</th><th>Title</th><th>Address of its page</th></tr></thead><tbody>{names.map(n => { const c = card(n), a = apps.find(b => b.name === n); return <tr key={n}><td><strong>{n}</strong>{a && a.state !== "running" && <div class="small soft">{says(a.state)}, so not shown now</div>}</td>
      <td><input type="checkbox" aria-label={`Everybody sees ${n}`} checked={!c.hidden} onChange={() => change(n, { hidden: !c.hidden || undefined })} /></td><td><Text aria-label={`Title of ${n}`} placeholder={n} value={c.title ?? ""} set={title => change(n, { title })} /></td>
      <td><Text class="mono" aria-label={`Address of ${n}`} placeholder={a?.page || "http://[IP]:[PORT:8080]/"} value={c.page ?? ""} set={page => change(n, { page })} /></td></tr>; })}</tbody></table></div> : <div class="in soft">There are no containers yet.</div>}
      <div class="in small soft">[IP] is the server's address, [PORT:8080] the outside port for 8080. Containers without a page are only shown to administrators.</div></Card>
    <Wrong error={d.error} />{saved && !mine && <Note kind="good">Saved.</Note>}<div class="save"><button class="main" disabled={d.busy || !mine}>Apply</button></div></fieldset></form>;
}
