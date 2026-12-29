// The home page at its own port: everything that runs on the server and has a page. At /admin
// is the administrator's, with all containers that run.
import { follow, followed, learn } from "./look";
import "./style.css";
import icon from "./icon.svg";
import { render } from "preact";
import { useEffect, useState } from "preact/hooks";
import { call, onLeft, useGet } from "./api";
import { Icon } from "./icons";
import { Apps, Picture } from "./homeparts";
import { Boards, Laid } from "./homeboard";
import type * as T from "./types";
import { language, word } from "./words";
import { dress, pictureOf } from "./homelook";
import { Check, Dialog, Field, Note, Select, Text, useDo, Wrong } from "./ui";
import { Sign } from "./sign";

const admin = location.pathname.startsWith("/admin"), safe = location.protocol === "https:";

function Top({ title, children }: { title: string; children?: preact.ComponentChildren }) {
  useEffect(() => { document.title = title; }, [title]);
  const [now, tick] = useState(() => new Date());
  useEffect(() => { const t = setInterval(() => tick(new Date()), 10000); return () => clearInterval(t); }, []);
  return <header class="bar"><div class="wrap"><a href={admin ? "/admin" : "/"} class="name"><span dangerouslySetInnerHTML={{ __html: icon }} /><h1>{title}</h1></a><div class="right"><div class="clock">{now.toLocaleTimeString(language || [], { hour: "numeric", minute: "2-digit" })}</div><small>{now.toLocaleDateString(language || [], { weekday: "long", day: "numeric", month: "long" })}</small></div>{children}</div></header>;
}

/** Everything on the page, in the look that the administrator chose. */
function Hearth({ of, children }: { of: T.HomeView; children: preact.ComponentChildren }) {
  const w = dress(of.look, pictureOf(of.picture)), theme = JSON.stringify(of.theme);
  useEffect(() => follow(of.theme), [theme]);
  return <div class={"hearth " + w.class} style={w.style}>{children}</div>;
}
/** The time in large letters, if the look has it. */
function Great({ of }: { of: T.HomeView }) {
  const [now, tick] = useState(() => new Date());
  useEffect(() => { const t = setInterval(() => tick(new Date()), 10000); return () => clearInterval(t); }, []);
  return of.look?.clock === "large" ? <div class="greatclock">{now.toLocaleTimeString(language || [], { hour: "numeric", minute: "2-digit" })}<small>{now.toLocaleDateString(language || [], { weekday: "long", day: "numeric", month: "long" })}</small></div> : null;
}

function Find({ of, children }: { of: T.HomeShown[]; children: (l: T.HomeShown[]) => preact.ComponentChildren }) {
  const [q, set] = useState(""), w = q.toLowerCase().trim(), l = of.filter(a => `${a.title} ${a.name} ${a.comment ?? ""} ${a.group ?? ""}`.toLowerCase().includes(w));
  return <>{of.length > 8 && <form class="seek" role="search" onSubmit={e => { e.preventDefault(); if (l[0]?.page) open(l[0].page, "_blank", "noreferrer"); }}><Icon name="search" /><Text type="search" aria-label="Search" placeholder="Search" value={q} set={set} /></form>}{children(l)}{of.length > 0 && !l.length && <p class="soft">Nothing here has that name.</p>}</>;
}

/** What everybody at home sees. */
function Everybody() {
  const v = useGet<T.HomeView>("/home", 5), w = useGet<T.HomeWidgets>(v.data ? "/home/widgets" : null, 30), [me, know] = useState<T.Me>(), out = v.error?.status === 401;
  useEffect(() => { // signing in needs the safe connection, which is at the same port
    if (!out) return;
    // Without https:// the server doesn't answer this, unless https:// is switched off for all its pages.
    call<T.Me>("GET", "/auth").then(know, () => { if (!safe) location.protocol = "https:"; });
  }, [out]);
  if (out && me) return <Sign me={{ ...me, setup: false }} done={() => { know(undefined); v.again(); learn(); }} />;
  if (!v.data) return <main class="wrap">{!out && <Wrong error={v.error} />}</main>;
  return <Hearth of={v.data}><Top title={v.data.title}><a class="button" href="/admin">Administrator</a></Top><main class="wrap home"><Great of={v.data} />
    {v.error && v.error.status === 404 ? <Note>There is no home page any more.</Note> : <Wrong error={v.error} />}
    <Laid of={w.data} apps={v.data.apps}><Find of={v.data.apps}>{l => <Apps of={l} />}</Find>{!v.data.apps.length && <p class="soft">Nothing is running at the moment. As soon as a program with a page of its own starts, it's here.</p>}</Laid></main></Hearth>;
}

/** The administrator's: all that run, and who sees them. */
function Admin() {
  const [me, know] = useState<T.Me>(), [error, fail] = useState<Error>(), load = () => call<T.Me>("GET", "/auth").then(m => { know(m); fail(undefined); learn(); }, fail);
  useEffect(() => { onLeft(load); load(); }, []);
  if (!me) return <div class="sign"><Wrong error={error} /></div>;
  if (!me.user) return <Sign me={{ ...me, setup: false }} done={m => { know(m); learn(); }} />;
  const leave = () => call("POST", "/auth/logout").then(load, load);
  if (me.role !== "admin") return <><Top title={me.server}><button type="button" onClick={leave}>Sign out</button></Top><main class="wrap home"><Note>This page is for administrators. <a href="/">Go to the home page</a></Note></main></>;
  return <All leave={leave} />;
}

function All({ leave }: { leave: () => void }) {
  const v = useGet<T.HomeSeen>("/home/all", 5), w = useGet<T.HomeWidgets>("/home/widgets?admin=1", 30), [edit, arrange] = useState(false);
  if (!v.data) return <main class="wrap"><Wrong error={v.error} /></main>;
  if (edit) return <Hearth of={v.data}><Arrange from={v.data} close={x => { if (x) { v.set(x); w.again(); } arrange(false); }} /></Hearth>;
  const { title } = v.data, apps = v.data.apps.filter(a => a.page); // those without a page are only in Arrange, where one can be given
  return <Hearth of={v.data}><Top title={title}><button type="button" onClick={() => arrange(true)}>Arrange</button><a class="button" href="/">As others see it</a><button type="button" onClick={leave}>Sign out</button></Top><main class="wrap home"><Great of={v.data} /><Wrong error={v.error} />
    <Laid of={w.data} apps={apps}><Find of={apps}>{l => <Apps of={l} />}</Find>{!apps.length && <p class="soft">No container with a page of its own is running. Containers without one can be given one under Arrange.</p>}</Laid></main></Hearth>;
}

interface Shelf { id: number; name: string; apps: string[] }
let ids = 1;

/** Moves the icons around: with a finger or the mouse, or with the arrow keys. Nothing is saved before "Done". */
function Arrange({ from, close }: { from: T.HomeSeen; close: (x?: T.HomeSeen) => void }) {
  const s = from.settings, d = useDo(), shown = new Map(from.apps.map(a => [a.name, a]));
  // Containers that don't run now keep their place, so they're here too. The last shelf is for those in no group.
  const [shelves, put] = useState<Shelf[]>(() => {
    const all = [...s.apps.map(a => a.name), ...from.apps.map(a => a.name).filter(n => !s.apps.some(a => a.name === n))], of = (n: string) => s.apps.find(a => a.name === n)?.group ?? "";
    return [...s.groups, ""].map(name => ({ id: name ? ids++ : 0, name, apps: all.filter(n => of(n) === name) }));
  });
  const [laid, lay] = useState({ widgets: s.widgets ?? [], apps_at: s.apps_at, apps_at_everyone: s.apps_at_everyone }), [page, turnPage] = useState("admin");
  const [cards, set] = useState<Record<string, T.HomeCard>>(() => Object.fromEntries(s.apps.map(a => [a.name, a]))), [held, hold] = useState<{ name: string; x: number; y: number }>(), [one, open] = useState<string>(), [said, say] = useState("");
  const card = (n: string): T.HomeCard => cards[n] ?? { name: n }, change = (n: string, y: Partial<T.HomeCard>) => set({ ...cards, [n]: { ...card(n), ...y } }), title = (n: string) => card(n).title || n;
  const move = (n: string, to: number, at: number) => put(l => { // at counts without the one that moves
    const next = l.map(x => ({ ...x, apps: x.apps.filter(a => a !== n) })), x = next.find(y => y.id === to);
    if (!x) return l;
    x.apps.splice(at, 0, n);
    return next.every((y, i) => y.apps.join("\n") === l[i]!.apps.join("\n")) ? l : next;
  });
  const grab = (n: string) => (e: PointerEvent) => {
    if (e.button || (e.target as Element).closest(".mark")) return;
    const x0 = e.clientX, y0 = e.clientY; let moved = false, y = y0, timer = 0;
    const on = (m: PointerEvent) => {
      if (m.pointerId !== e.pointerId) return;
      if (!moved && Math.hypot(m.clientX - x0, m.clientY - y0) < 6) return;
      if (!moved) timer = window.setInterval(() => { if (y < 70) scrollBy(0, -12); else if (y > innerHeight - 50) scrollBy(0, 12); }, 16);
      moved = true; y = m.clientY; hold({ name: n, x: m.clientX, y });
      const under = document.elementFromPoint(m.clientX, y), to = under?.closest<HTMLElement>("[data-shelf]"), over = under?.closest<HTMLElement>("[data-app]");
      if (!to || over?.dataset.app === n) return;
      const names = [...to.querySelectorAll<HTMLElement>("[data-app]")].map(a => a.dataset.app!).filter(a => a !== n);
      if (over) { const r = over.getBoundingClientRect(); move(n, +to.dataset.shelf!, names.indexOf(over.dataset.app!) + (m.clientX > r.left + r.width / 2 ? 1 : 0)); }
      else if (!to.querySelector(`[data-app="${CSS.escape(n)}"]`)) move(n, +to.dataset.shelf!, names.length);
    };
    const off = (m: PointerEvent) => { if (m.pointerId !== e.pointerId) return; clearInterval(timer); removeEventListener("pointermove", on); removeEventListener("pointerup", off); removeEventListener("pointercancel", off); hold(undefined); if (!moved && m.type === "pointerup") open(n); };
    addEventListener("pointermove", on); addEventListener("pointerup", off); addEventListener("pointercancel", off);
  };
  const keys = (n: string, i: number, at: number) => (e: KeyboardEvent) => {
    if (e.key === "Enter" || e.key === " ") { if (e.target === e.currentTarget) { e.preventDefault(); open(n); } return; }
    const [to, where] = e.key === "ArrowLeft" ? [i, at - 1] : e.key === "ArrowRight" ? [i, at + 1] : e.key === "ArrowUp" ? [i - 1, 0] : e.key === "ArrowDown" ? [i + 1, 0] : [-1, 0], x = shelves[to];
    if (!x || where < 0 || to === i && where >= x.apps.length) return;
    e.preventDefault(); move(n, x.id, where); say(`${title(n)}: ${x.name || "no group"}, place ${where + 1}`);
    requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-app="${CSS.escape(n)}"]`)?.focus());
  };
  const groups = shelves.slice(0, -1), turn = (i: number, by: number) => put(l => { const o = [...l]; [o[i], o[i + by]] = [o[i + by]!, o[i]!]; return o; });
  const save = () => d.go(async () => {
    const kept = groups.filter(g => g.name.trim() || g.apps.length);
    if (kept.some(g => !g.name.trim())) { scrollTo(0, 0); throw new Error("Each group needs a name."); }
    close(await call<T.HomeSeen>("PUT", "/home/settings", { ...s, ...laid, groups: kept.map(g => g.name.trim()), apps: shelves.flatMap(g => g.apps.map(n => ({ ...card(n), group: g.name.trim() || undefined }))) }));
  });
  const tile = (n: string) => { const a = shown.get(n); return <><Picture of={{ name: n, title: title(n), icon: a ? a.icon : true }} /><strong>{title(n)}</strong></>; };
  return <><Top title={from.title}><button type="button" onClick={() => close()}>Cancel</button><button type="button" class="main" disabled={d.busy} onClick={save}>Done</button></Top><main class={"wrap home arranging" + (held ? " holding" : "")}>
    <p class="soft">Drag widgets and icons, or select one and use the arrow keys. Shift and the arrow keys change the size of a widget. The eye shows whether everybody sees an icon.</p><Wrong error={d.error} /><div class="unseen" role="status">{said}</div>
    <Boards value={laid} set={y => lay(l => ({ ...l, ...y }))} page={page} turn={turnPage} apps={from.apps}>
    {shelves.map((g, i) => <section key={g.id} class="shelf" data-shelf={g.id}><header>{g.id ? <><Text aria-label="Name of the group" placeholder="Name of the group" value={g.name} maxLength={40} set={name => put(shelves.map(x => x.id === g.id ? { ...x, name } : x))} />
      <span class="does"><button type="button" class="quiet" disabled={!i} aria-label={`Move ${g.name} up`} title="Up" onClick={() => turn(i, -1)}><Icon name="up" size={18} thick={2.2} /></button><button type="button" class="quiet" disabled={i >= groups.length - 1} aria-label={`Move ${g.name} down`} title="Down" onClick={() => turn(i, 1)}><Icon name="down" size={18} thick={2.2} /></button>
        <button type="button" class="quiet" onClick={() => put(shelves.filter(x => x.id !== g.id).map(x => x.id ? x : { ...x, apps: [...g.apps, ...x.apps] }))}>Remove</button></span></> : <h2>In no group</h2>}</header>
      <ul class="doors">{g.apps.map((n, at) => { const c = card(n), a = shown.get(n); return <li key={n} class={(c.hidden ? "hid" : "") + (a ? "" : " away") + (held?.name === n ? " held" : "")} data-app={n} tabIndex={0} role="button" aria-label={`${title(n)}, ${g.name || "no group"}, place ${at + 1}${a ? "" : ", it doesn't run now"}`} onPointerDown={grab(n)} onKeyDown={keys(n, i, at)} onDragStart={e => e.preventDefault()}>
        <div class="door">{tile(n)}</div><button type="button" class="mark quiet" aria-pressed={!c.hidden} aria-label={`Everybody sees ${title(n)}`} title={c.hidden ? "Only you see it" : "Everybody sees it"} onClick={() => change(n, { hidden: !c.hidden || undefined })}><Icon name={c.hidden ? "hidden" : "eye"} size={17} /></button></li>; })}</ul>{!g.apps.length && <p class="soft small">Drag icons here.</p>}</section>)}
    <button type="button" onClick={() => { put([...groups, { id: ids++, name: "", apps: [] }, shelves[shelves.length - 1]!]); requestAnimationFrame(() => [...document.querySelectorAll<HTMLInputElement>(".shelf header input")].pop()?.focus()); }}>Add a group</button></Boards>
    {held && <div class="ghost" style={{ left: held.x + "px", top: held.y + "px" }} aria-hidden="true">{tile(held.name)}</div>}
    {one && <Details of={card(one)} page={shown.get(one)?.page} groups={groups} at={shelves.find(g => g.apps.includes(one))!.id} close={() => open(undefined)} done={(c, to) => { change(one, c); if (to !== shelves.find(g => g.apps.includes(one))!.id) move(one, to, 1e6); open(undefined); }} />}</main></>;
}

function Details({ of, page, groups, at, done, close }: { of: T.HomeCard; page?: string; groups: Shelf[]; at: number; done: (c: T.HomeCard, to: number) => void; close: () => void }) {
  const [c, set] = useState(of), [to, go] = useState(at);
  return <Dialog title={of.title || of.name} close={close} submit={() => done(c, to)}><div class="stack"><Field label="Title"><Text value={c.title ?? ""} placeholder={of.name} maxLength={60} set={title => set({ ...c, title: title || undefined })} /></Field>
    <Field label="Group"><Select value={String(to)} set={x => go(+x)} of={[...groups.map(g => [String(g.id), g.name || "(no name yet)"] as [string, string]), ["0", word("none")]]} /></Field>
    <Field label="Address of its page" help="Empty for the container's own. [IP] is the server's address, [PORT:8080] the outside port for 8080."><Text class="mono" value={c.page ?? ""} placeholder={page} set={x => set({ ...c, page: x || undefined })} /></Field>
    <Check on={!c.hidden} set={on => set({ ...c, hidden: !on || undefined })}>Everybody sees it</Check><footer><button type="button" onClick={close}>Cancel</button><button class="main">OK</button></footer></div></Dialog>;
}

follow(followed());
learn();
render(admin ? <Admin /> : <Everybody />, document.body);
