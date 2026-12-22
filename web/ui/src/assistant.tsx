// The setup assistant: short steps for a new server. Each does the same as a usual page, so
// nothing is only possible here, and each can be left out.
import type { Page } from "./main";
import { useEffect, useRef, useState } from "preact/hooks";
import { bytes, call, capital, sentence, useGet } from "./api";
import { Config, Copying, Make } from "./config";
import { Icon } from "./icons";
import { choice, common } from "./look";
import { NoticeSettings } from "./notify";
import { Plan } from "./plan";
import { fresh } from "./share";
import type * as T from "./types";
import { languages, word } from "./words";
import { Card, Check, Choice, Field, go, Link, Meter, Note, Select, Text, useDo, Wrong } from "./ui";

const names: Record<string, string> = { server: "This server", network: "Network", storage: "Storage", shares: "Shares and people", notices: "Notifications", docker: "Programs", safe: "Updates and saving", end: "Ready" };
const here = "/tools/setup";
const says = (s: string) => s === "done" ? "done" : s === "left" ? "left out" : "open";

export function Assistant(p: Page) {
  const g = useGet<T.Assistant>("/assistant"), at = p.path[1];
  if (p.me.role !== "admin") return <Note>Only administrators can do this.</Note>;
  if (!g.data) return <Wrong error={g.error} />;
  if (!at) return <Begin a={g.data} />;
  if (at === "config") return <><div class="row"><Link to={here}>Back to the choice</Link></div><Config {...p} path={["config"]} only /></>;
  const steps = g.data.steps, i = at === "end" ? steps.length : steps.findIndex(s => s.key === at);
  if (i < 0) return <Note kind="warn">There is no such page.</Note>;
  const to = (n: number) => { go(`${here}/${steps[n]?.key ?? "end"}`); scrollTo(0, 0); };
  const next = async (how: "seen" | "left") => { g.set(await call<T.Assistant>("PUT", "/assistant", { [how]: at })); to(i + 1); };
  const part: Part = { ...p, next, back: i > 0 ? () => to(i - 1) : undefined, state: steps[i]?.state ?? "open", look: g.again };
  const Body = { server: Self, network: Net, storage: Storage, shares: Shares, notices: Notices, docker: Programs, safe: Safe }[at];
  return <div class="guide"><ol class="legs" aria-label="Steps">{[...steps, { key: "end", state: "open" }].map((s, n) => <li key={s.key} class={s.state}><Link to={`${here}/${s.key}`} aria-current={n === i ? "step" : undefined}><span class="nr">{s.state === "done" ? <Icon name="check" size={14} thick={3} /> : n + 1}</span>{names[s.key]}{n < steps.length && <span class="unseen">, {says(s.state)}</span>}</Link></li>)}</ol>
    {Body ? <Body {...part} key={at} /> : <End {...p} a={g.data} />}</div>;
}

interface Part extends Page { next: (how: "seen" | "left") => Promise<void>; back?: () => void; state: string; look: () => void }

/** Back, later, and on. What on does is the step's own. */
function Foot({ back, next, go: on, yes = "Continue", off, busy, later = true }: { back?: () => void; next: (how: "seen" | "left") => Promise<void>; go: () => void; yes?: string; off?: boolean; busy?: boolean; later?: boolean }) {
  return <footer class="on">{back ? <button type="button" onClick={back}>Back</button> : <button type="button" onClick={() => go(here)}>Back</button>}<span />{later && <button type="button" class="quiet" onClick={() => next("left")}>Not now</button>}<button type="button" class="main" disabled={off || busy} onClick={on}>{yes}</button></footer>;
}

/** The first question. */
function Begin({ a }: { a: T.Assistant }) {
  const open = a.steps.find(s => s.state === "open"), some = a.steps.some(s => s.state !== "open"), ready = a.steps.filter(s => s.state === "done").length;
  const pick = (icon: string, title: string, text: string, to: string) => <button type="button" class="pick" onClick={() => go(to)}><Icon name={icon} size={34} thick={1.5} /><strong>{title}</strong><span>{text}</span></button>;
  return <Card title={some ? "Go on setting up" : "How do you begin?"} icon="wand"><div class="stack">
    <p>{some ? `${ready} of ${a.steps.length} steps are done. Each can be done again, and nothing changes before you say so.` : "It takes about ten minutes. Each step can be left out, and everything can be changed later."}</p>
    <div class="cards three">{pick("server", "A new server", "Storage, the first shares and people, notifications and programs.", `${here}/${open?.key ?? "server"}`)}
      {pick("arrive", "Coming from Unraid", "Your disks are used as they are. Shares, users, containers and machines are taken over. You can try it first and go back.", "/tools/unraid")}
      {pick("archive", "I have a saved config", "From this server or an earlier one, such as after its boot stick broke.", `${here}/config`)}</div>
    {a.offer && <p><button type="button" class="link" onClick={() => call("PUT", "/assistant", { away: true }).then(() => go("/"))}>I'll do it myself</button> <span class="soft small">You find the assistant under Tools later.</span></p>}</div></Card>;
}

const own = Intl.DateTimeFormat().resolvedOptions().timeZone;

function Self({ me, reload, next, state }: Part) {
  const s = useGet<T.System>("/system"), m = useGet<T.Machine>("/system/settings"), z = useGet<string[]>("/system/zones"), d = useDo();
  const [name, call_] = useState<string>(), [about, tell] = useState<string>(), [zone, move] = useState<string>(), guess = languages.find(l => navigator.language.startsWith(l[0]))?.[0] ?? "en", [tongue, speak] = useState(choice().everybody?.language || (state === "done" ? "en" : guess));
  if (!s.data || !m.data) return <Wrong error={s.error ?? m.error} />;
  // A new server has no zone of its own yet, so this computer's is the best guess.
  const zoned = zone ?? (state !== "done" && /^(Etc\/)?(UTC|GMT)?$/.test(m.data.time_zone) && z.data?.includes(own) ? own : m.data.time_zone), named = name ?? s.data.name;
  const on = () => d.go(async () => {
    if (named !== s.data!.name) await call("PUT", "/system/name", { name: named });
    const y = { ...(about !== undefined && about !== m.data!.description ? { description: about } : {}), ...(zoned !== m.data!.time_zone ? { time_zone: zoned } : {}) };
    if (Object.keys(y).length) await call("PUT", "/system/settings", y);
    if (tongue !== (choice().everybody?.language || "en")) await common({ language: tongue });
    reload(); await next("seen");
  });
  return <Card title={names.server} icon="server"><div class="stack"><Wrong error={d.error} />
    <Field label="Name" help="Computers find the server by it. Letters, digits and -."><Text value={named} set={call_} maxLength={15} /></Field>
    <Field label="Description" help="Only for yourself, such as “In the cellar”."><Text value={about ?? m.data.description} set={tell} maxLength={80} /></Field>
    <Field label="Language" help="For everybody who hasn't chosen one."><Select value={tongue} set={speak} of={languages.map(([l, n]): [string, string] => [l, n])} /></Field>
    <Field label="Time zone" help="Schedules and messages go by it."><Select value={zoned} set={move} of={[...new Set([zoned, ...(z.data ?? [])])].map((n): [string, string] => [n, n.replace(/_/g, " ")])} /></Field>
    <Foot next={next} go={on} busy={d.busy} /></div></Card>;
}

function Net({ back, next, me }: Part) {
  const v = useGet<T.NetworkView>("/network", 5), d = useDo(), x = v.data;
  if (!x) return <Wrong error={v.error} />;
  const cable = x.cards.find(c => c.plugged && !c.wifi), slow = cable?.mbit && cable.mbit < 1000;
  return <Card title={names.network} icon="globe"><div class="stack"><Wrong error={d.error} />
    {x.problem ? <Note kind="bad">{sentence(x.problem)}</Note> : <Note kind="good"><strong>The network works.</strong> You are connected to the server through it.</Note>}
    {slow && <Note kind="warn">The cable only runs at {cable!.mbit} Mbit/s. Often that's the cable or the switch. Copying is slow until then.</Note>}
    <dl class="facts"><dt>Address</dt><dd class="mono">{x.addresses.join(", ")}</dd><dt>In the browser</dt><dd class="mono">{location.protocol}//{me.server}.local</dd></dl>
    <p>If the address changes, the name above still works. For a fixed address, reserve one in your router.</p>
    <p><Link to="/settings/net">Choose an address yourself</Link></p>
    <Foot back={back} next={next} go={() => d.go(() => next("seen"))} busy={d.busy} later={false} /></div></Card>;
}

// ---- storage

/** Drives that can be used here, or could if their contents may be lost. */
const usable = (ds: T.Disk[]) => ds.filter(d => !d.refuse?.length);
const sum = (ds: T.Disk[]) => ds.reduce((n, d) => n + d.bytes, 0), alike = (ds: T.Disk[]) => ds.length > 0 && Math.min(...ds.map(d => d.bytes)) > 0.98 * Math.max(...ds.map(d => d.bytes));

interface Idea { ok: boolean; why?: string; room: number; parity?: T.Disk; data: T.Disk[]; pool: T.Disk[]; fs: string; profile?: string; name: string; text: string }

/** What fits these drives, for what matters to somebody. */
function idea(way: string, ds: T.Disk[], fast: (d: T.Disk) => boolean): Idea {
  const none = { room: 0, data: [], pool: [], fs: "", name: "", text: "" };
  if (way === "array") {
    const ssd = ds.filter(fast), slow = ds.filter(d => !fast(d)), all = (slow.length > 1 ? slow : ds).slice().sort((a, b) => b.bytes - a.bytes), rest = slow.length > 1 ? ssd : [];
    if (all.length < 2) return { ok: false, why: "This needs at least two drives.", ...none };
    const [parity, ...data] = all as [T.Disk, ...T.Disk[]];
    return { ok: true, room: sum(data), parity, data, pool: rest, fs: "btrfs", profile: rest.length > 1 ? "raid1" : "single", name: "cache", text: "If one of these drives fails, its files are worked out from the others." };
  }
  if (way === "fast") {
    if (ds.length < 2) return { ok: false, why: "This needs at least two drives.", ...none };
    if (ds.length > 2 && alike(ds)) { const two = ds.length > 5; return { ok: true, room: ds[0]!.bytes * (ds.length - (two ? 2 : 1)), data: [], pool: ds, fs: "zfs", profile: two ? "raidz2" : "raidz1", name: "tank", text: two ? "Any two of these drives may fail." : "Any one of these drives may fail." }; }
    const big = Math.max(...ds.map(d => d.bytes));
    return { ok: true, room: Math.min(sum(ds) / 2, sum(ds) - big), data: [], pool: ds, fs: "btrfs", profile: "raid1", name: "pool", text: "Everything is there twice, so any one of these drives may fail." };
  }
  if (ds.length !== 1) return { ok: false, why: "Choose the one drive.", ...none };
  return { ok: true, room: ds[0]!.bytes, data: [], pool: ds, fs: "btrfs", profile: "single", name: "pool", text: "If this drive fails, its files are lost. Parity or a second drive can be added later." };
}

function Storage({ array, pools, again, back, next, look }: Part) {
  const g = useGet<T.Disk[]>("/disks"), drives = useGet<T.Drive[]>("/drives"), sys = useGet<T.SystemFolderView>("/system/folder"), [way, choose] = useState(""), [out, leave] = useState<string[]>(), [run, begin] = useState<Idea>(), [home, keep] = useState<string>(), d = useDo();
  if (!g.data || !array) return g.error ? <Wrong error={g.error} /> : <Card title={names.storage} icon="disks"><p class="soft">Looking at the drives …</p></Card>;
  const known = pools?.filter(p => p.known) ?? [], there = array.slots.length > 0 || known.length > 0;
  if (run) return <Building idea={run} array={array} pools={pools ?? []} again={again} done={() => { begin(undefined); look(); g.again(); }} />;
  if (there) {
    // Where ArkNAS keeps its own files: on a pool, so that the array's disks can sleep.
    const v = sys.data, now = v?.now.match(/^\/mnt\/([^/]+)\/system$/)?.[1] ?? "", pick = home ?? (v?.pools.includes(now) ? now : v?.pools[0] ?? ""), to = pick ? `/mnt/${pick}/system` : "";
    const on = () => d.go(async () => { if (v && to && (to !== v.now || v.folder !== to) && !v.moving) await call("PUT", "/system/folder", { folder: to }); await next("seen"); });
    return <Card title={names.storage} icon="disks"><div class="stack"><Note kind="good"><strong>Storage is set up.</strong> {[array.slots.length > 0 && `The array has ${array.slots.length} ${array.slots.length === 1 ? "drive" : "drives"}`, known.length > 0 && (known.length === 1 ? `There is the pool ${known[0]!.name}` : `There are the pools ${known.map(p => p.name).join(", ")}`)].filter(Boolean).join(". ")}.</Note>
      {v && v.pools.length > 0 && <Field label="Where ArkNAS keeps its own files" help="Logs, histories and drivers, in the folder “system” on this pool, which is never shared. Choose one that is always on, such as an SSD. What is there already moves along."><Select value={pick} set={keep} of={v.pools.map((x): [string, string] => [x, x])} /></Field>}
      {v && !v.pools.length && v.now && <p class="small soft">ArkNAS keeps its own files on {v.now} for now. Once there is a pool, they move there by themselves.</p>}
      <Wrong error={d.error} />
      <p>More drives, other pools and everything about them are on the page <Link to="/main">Main</Link>.</p><Foot back={back} next={next} go={on} busy={d.busy} later={false} /></div></Card>;
  }
  const all = usable(g.data), never = g.data.filter(x => x.refuse?.length), fast = (x: T.Disk) => { const k = drives.data?.find(q => q.id === x.id)?.kind; return !!k && k !== "hdd"; };
  // Drives with something on them are only used if somebody ticks them.
  const off = out ?? all.filter(x => x.holds.length).map(x => x.serial), used = all.filter(x => !off.includes(x.serial)), i = way ? idea(way, used, fast) : undefined, full = used.filter(x => x.holds.length);
  const best = used.filter(x => !fast(x)).length > 1 || used.length > 2 && !alike(used) ? "array" : used.length > 1 ? "fast" : "one";
  return <Card title={names.storage} icon="disks"><div class="stack">
    {!all.length && <Note kind="warn">There is no free drive. Connect one, then look again. <button type="button" onClick={g.again}>Look again</button></Note>}
    {all.length > 0 && <><fieldset><legend>Which drives may be used?</legend><div class="over"><table><tbody>{all.map(x => <tr key={x.serial}><td><label class="check"><input type="checkbox" checked={!off.includes(x.serial)} onChange={e => leave(e.currentTarget.checked ? off.filter(s => s !== x.serial) : [...off, x.serial])} /><span><strong>{x.model || x.id}</strong> <span class="mono small soft">{x.serial}</span><small class={x.holds.length ? "warn" : ""}>{x.holds.length ? `On it: ${x.holds.join(", ")}. That would be lost` : "Nothing is on it"}</small></span></label></td><td class="small soft">{fast(x) ? "SSD" : "Hard disk"}</td><td class="num">{bytes(x.bytes)}</td></tr>)}</tbody></table></div></fieldset>
      <Choice label="What matters to you?" value={way} set={choose} of={[["array", "Many drives, also of different sizes" + (best === "array" ? " (fits best)" : ""), "An array with parity. One drive may fail. Others sleep while one is read."], ["fast", "Fast and safe" + (best === "fast" ? " (fits best)" : ""), "A pool in which drives work together. It finds and repairs damaged files. All drives run at the same time."], ["one", "A single drive" + (best === "one" ? " (fits best)" : ""), "Simple, but without protection if it fails."]]} />
      {i && !i.ok && <Note kind="warn">{i.why}</Note>}
      {i?.ok && <div class="plan"><h3>The proposal</h3><table><tbody>
        {i.parity && <tr><td><strong>Parity</strong></td><td>{i.parity.model} <span class="soft">{bytes(i.parity.bytes)}</span></td></tr>}{i.data.map((x, n) => <tr key={x.serial}><td><strong>Disk {n + 1}</strong></td><td>{x.model} <span class="soft">{bytes(x.bytes)}</span></td></tr>)}
        {i.pool.length > 0 && <tr><td><strong>Pool {i.name}</strong></td><td>{i.pool.map(x => x.model).join(", ")} <span class="soft">{bytes(sum(i.pool))}</span>{i.parity && <small>For new files, which are moved to the array at night, and for containers</small>}</td></tr>}</tbody></table>
        <p><strong>{bytes(i.room)} for your files.</strong> {i.text} It's no backup: deleted files are gone.</p></div>}
      {full.length > 0 && <Note kind="bad"><strong>Everything on these drives would be lost:</strong> {full.map(x => `${x.model} (${x.holds.join(", ")})`).join("; ")}. You are asked once more before that.</Note>}</>}
    {never.length > 0 && <details><summary>{never.length === 1 ? "One drive can't be used" : `${never.length} drives can't be used`}</summary><ul>{never.map(x => <li key={x.device}>{x.model || x.device}: {x.other ? x.other + ". " + word("It can be erased under Main, Unassigned drives.") : x.refuse!.map(sentence).join(" ")}</li>)}</ul></details>}
    <p class="small soft">For encryption, ZFS datasets or two parity drives, set it up on the page <Link to="/main">Main</Link>.</p>
    <Foot back={back} next={next} yes="Set it up" off={!i?.ok} go={() => begin(i)} /></div></Card>;
}

/** Does one step after the other. What's next is always seen from the storage itself, so that it also goes on after a fault or a restart. */
function Building({ idea: i, array, pools, again, done }: { idea: Idea; array: T.Array; pools: T.Pool[]; again: () => void; done: () => void }) {
  const [ask, show] = useState<{ ask: T.Ask; title: string }>(), [doing, say] = useState(""), [error, fail] = useState<Error>(), [rest, pause] = useState(false), busy = useRef(false), over = useRef(false), asked = useRef(false);
  useEffect(() => () => { over.current = true; }, []);
  const erase = (x: T.Disk) => x.holds.length ? { erase: x.serial } : {}, data = array.slots.filter(s => !s.parity), bare = data.find(s => !s.filesystem && !s.mounted), pool = pools.find(p => p.known && p.name === i.name);
  const all = (i.parity ? 2 + i.data.length : 0) + (i.pool.length ? 1 : 0);
  const step = ((): { ask: T.Ask; title: string; n: number } | undefined => {
    if (i.parity && !array.slots.length) return { n: 0, title: "Set up the array", ask: { command: "config new", places: [{ slot: "parity", disk: i.parity.serial, ...erase(i.parity) }, ...i.data.map((x, n) => ({ slot: `disk ${n + 1}`, disk: x.serial, ...erase(x) }))] } };
    if (i.parity && array.commands.includes("array start")) return { n: 1, title: "Start the array", ask: { command: "array start" } };
    if (i.parity && bare) return { n: 2 + data.filter(s => s.filesystem).length, title: `Prepare ${bare.name} for files`, ask: { command: "disk format", slot: bare.name, fs: "xfs" } };
    if (i.pool.length && !pool) return { n: all - 1, title: `Make the pool ${i.name}`, ask: { command: "pool create", pool: i.name, fs: i.fs, profile: i.profile, drives: i.pool.map(x => x.serial), erase_drives: i.pool.filter(x => x.holds.length).map(x => x.serial) } };
    return undefined;
  })();
  const key = step ? JSON.stringify(step.ask) : "", last = useRef("");
  const work = async () => {
    if (!step || busy.current || over.current) return;
    busy.current = true; say(step.title); fail(undefined);
    try {
      if (last.current === key) throw new Error("This step was done, but the server doesn't show it yet. Try again in a moment.");
      const p = await call<T.Plan>("POST", "/array/plans", step.ask);
      // The first step is always shown, and later ones if they would lose something.
      if (!asked.current || p.erases.length) { asked.current = true; show({ ask: step.ask, title: step.title }); return; }
      let o = await call<T.Operation>("POST", "/array/plans/" + encodeURIComponent(p.token));
      while (o.state === "running" && !over.current) o = await call<T.Operation>("GET", `/array/operations/${o.id}?wait=20`);
      if (o.state === "failed") throw new Error(sentence(o.error ?? "It failed"));
      last.current = key; again();
    } catch (e) { if (!over.current) { fail(e as Error); last.current = ""; } } finally { busy.current = false; }
  };
  useEffect(() => { if (!ask && !rest && !error && !array.busy) { if (step) { const t = setTimeout(work, last.current === key ? 4000 : 300); return () => clearTimeout(t); } else done(); } }, [key, ask, rest, error, array.busy, array]);
  return <Card title={names.storage} icon="disks"><div class="stack"><h3>{step ? `${capital(step.title)} …` : "Done"}</h3><Meter part={step ? step.n / all * 100 : 100} label="Setting up storage" /><p class="soft">{step ? `Step ${step.n + 1} of ${all}.` : ""} {doing && "You can leave this page. Come back to go on."}</p>
    {error && <><Wrong error={error} /><div class="row"><button type="button" class="main" onClick={() => fail(undefined)}>Try again</button><Link to="/main">Look at Main</Link></div></>}
    {rest && <div class="row"><button type="button" onClick={done}>Back</button><button type="button" class="main" onClick={() => pause(false)}>Go on</button></div>}
    {ask && <Plan {...ask} yes="Do it" done={() => { last.current = JSON.stringify(ask.ask); again(); }} close={() => { if (last.current !== JSON.stringify(ask.ask)) pause(true); show(undefined); asked.current = last.current === JSON.stringify(ask.ask); }} />}</div></Card>;
}

// ---- shares

const usual: [string, string][] = [["Documents", "Letters, tables, scans"], ["Photos", "Pictures and videos of your own"], ["Films", "Films and series"], ["Music", "Music and audio books"], ["Downloads", "What is loaded by programs"], ["Backups", "Copies of other computers"]];

function Shares({ array, pools, me, back, next, look }: Part) {
  const s = useGet<T.Shares>("/shares"), u = useGet<T.People>("/users"), [pick, set] = useState<string[]>(["Documents", "Photos"]), [own_, type] = useState(""), [who, name] = useState(""), [password, secret] = useState(""), [all, everybody] = useState(false), d = useDo();
  const open = (pools ?? []).filter(p => p.known && p.state === "open"), disks = array?.slots.some(x => !x.parity && x.mounted), fast = open.find(p => p.name === "cache"), place = disks ? fast ? { primary: "pool:" + fast.name, secondary: "array", mover: "to-secondary" } : { primary: "array" } : open[0] ? { primary: "pool:" + open[0].name } : undefined;
  if (!s.data || !u.data) return <Wrong error={s.error ?? u.error} />;
  const taken = s.data.shares.map(x => x.name.toLowerCase()), extra = own_.trim(), list = [...pick, ...(extra ? [extra] : [])].filter(n => !taken.includes(n.toLowerCase()));
  const people = u.data.users.filter(x => x.shares).map(x => x.name), writers = [...people, ...(who ? [who] : [])];
  const on = () => d.go(async () => {
    if (who) { await call("PUT", "/users/" + encodeURIComponent(who), { password, role: "share", shares: true }); u.again(); }
    for (const n of list) await call("PUT", "/shares/" + encodeURIComponent(n), { ...fresh, name: n, placement: { ...fresh.placement, ...place }, smb: { ...fresh.smb, security: all ? "public" : "private", write: all ? [] : writers } });
    look(); await next("seen");
  });
  return <Card title={names.shares} icon="folder"><div class="stack">{!place ? <Note kind="warn">Shares need storage that is set up and running. <Link to={`${here}/storage`}>Go to that step</Link></Note> : <><Wrong error={d.error} />
    <p>A share is a folder that computers in your home see. Choose what you need; more can be added at any time.</p>
    {taken.length > 0 && <p class="soft">There already: {s.data.shares.map(x => x.name).join(", ")}</p>}
    <div class="ticks">{usual.filter(([n]) => !taken.includes(n.toLowerCase())).map(([n, t]) => <Check key={n} on={pick.includes(n)} set={yes => set(yes ? [...pick, n] : pick.filter(x => x !== n))} help={t}>{n}</Check>)}</div>
    <Field label="Another one"><Text value={own_} set={type} placeholder="Projects" /></Field><hr />
    <Choice label="Who may use them" value={all ? "all" : "some"} set={v => everybody(v === "all")} of={[["some", "People with a name and a password", people.length ? `So far: ${people.join(", ")}` : "Best for nearly everybody."], ["all", "Everybody in the network", "Without a password, also for guests and infected devices. Some versions of Windows refuse such shares."]]} />
    {!all && <><div class="two"><Field label="Add a person" help={people.length ? "Can be left empty." : `A name of its own for shares. ${me.user} stays for these pages.`}><Text value={who} set={v => name(v.toLowerCase())} autocomplete="off" /></Field><Field label="Password for shares"><Text type="password" value={password} set={secret} autocomplete="new-password" /></Field></div></>}</>}
    <Foot back={back} next={next} yes={list.length ? `Make ${list.length} ${list.length === 1 ? "share" : "shares"}` : "Continue"} off={!place || !all && !writers.length && list.length > 0 || !!who && !password} busy={d.busy} go={on} /></div></Card>;
}

// ---- the rest

function Notices(p: Part) {
  const d = useDo();
  return <><Note>The server tells you when a drive gets weak, storage fills up or an update is there. <strong>Choose one way that reaches you,</strong> such as ntfy on your phone (free, without an account) or email. Press Test afterwards.</Note><NoticeSettings {...p} only />
    <Wrong error={d.error} /><Foot back={p.back} next={p.next} go={() => d.go(() => p.next("seen"))} busy={d.busy} /></>;
}

function Programs({ pools, back, next, look }: Part) {
  const g = useGet<T.DockerDaemon>("/docker/settings"), open = (pools ?? []).filter(p => p.known && p.state === "open").map(p => p.name), [on, turn] = useState<boolean>(), [pool, put] = useState(""), d = useDo();
  if (!g.data) return <Wrong error={g.error} />;
  const yes = on ?? true, to = pool || g.data.pool || open.find(n => n === "cache") || open[0] || "", same = yes === g.data.enabled && to === g.data.pool;
  const save = () => d.go(async () => { if (!same) await call("PUT", "/docker/settings", { enabled: yes, pool: to }); look(); await next(yes ? "seen" : "left"); });
  return <Card title={names.docker} icon="box"><div class="stack"><Wrong error={d.error} /><p>Apps run in containers. Thousands are ready under Apps.</p>
    {open.length ? <><Check on={yes} set={turn} help="It can be switched on or off at any time.">Run programs in containers</Check>
      {yes && <Field label="Their files are on" help="An SSD is best. Your own files stay in the shares."><Select value={to} set={put} of={open} /></Field>}</>
      : <Note>Containers need a pool for their files, best on an SSD. There is none yet. You can make one on the page <Link to="/main">Main</Link> and come back.</Note>}
    <Foot back={back} next={next} off={!open.length} busy={d.busy} go={save} /></div></Card>;
}

function Safe({ back, next, look }: Part) {
  const n = useGet<T.NotifySettings>("/notices/settings"), c = useGet<T.ConfigView>("/system/config"), [box, open] = useState<"" | "save" | "copy">(""), d = useDo();
  if (!n.data || !c.data) return <Wrong error={n.error ?? c.error} />;
  const l = n.data.look_for_updates;
  return <Card title={names.safe} icon="restart"><div class="stack"><Wrong error={d.error} />
    <Field label="Look for new versions" help="You are told about them. Nothing is installed by itself."><Select value={l.system} set={system => d.go(async () => n.set(await call<T.NotifySettings>("PUT", "/notices/settings", { look_for_updates: { ...l, system } })))} of={[["", "every day"], ["weekly", "every week"], ["never", word("never")]]} /></Field><hr />
    <div class="evens"><div><h3>Save the config</h3><p class="soft">If the boot stick breaks, you have the server back in minutes with this file. Your files are on the disks anyway.</p></div><button type="button" class="main" onClick={() => open("save")}>Download it …</button></div>
    <div class="evens"><div><h3>Copy it by itself</h3><p class="soft">{c.data.copies.on ? <>To <span class="mono">{c.data.copies.folder}</span> after changes.</> : "After changes, encrypted, to a share of yours."}</p></div><button type="button" onClick={() => open("copy")}>{c.data.copies.on ? "Change …" : "Set it up …"}</button></div>
    <Note>Parity and pools protect against a broken drive, not against deleted files, fire or theft. For those, make a job on the page <Link to="/backup">Backup</Link> once files are here.</Note>
    <Foot back={back} next={next} go={() => d.go(() => next("seen"))} busy={d.busy} />
    {box === "save" && <Make close={() => open("")} then={() => { c.again(); look(); }} />}{box === "copy" && <Copying c={c.data.copies} close={() => open("")} done={v => { c.set(v); open(""); look(); }} />}</div></Card>;
}

function End({ me, a }: Page & { a: T.Assistant }) {
  const s = useGet<T.Shares>("/shares"), left = a.steps.filter(x => x.state !== "done"), n = me.server;
  return <Card title="Your server is ready" icon="check"><div class="stack">
    {left.length > 0 && <Note><strong>Left for later:</strong> {left.map((x, i) => <span key={x.key}>{i > 0 && ", "}<Link to={`${here}/${x.key}`}>{names[x.key]}</Link></span>)}</Note>}
    <h3>Open your shares</h3>{s.data && !s.data.shares.length && <p class="soft">There are none yet. This is how they are opened later.</p>}
    <dl class="facts"><dt>Windows</dt><dd>In the Explorer, type <span class="mono">\\{n}</span> in the line with the address</dd><dt>Mac</dt><dd>In the Finder, press ⌘K and type <span class="mono">smb://{n}.local</span></dd><dt>iPhone, iPad</dt><dd>In the app Files: the three dots, “Connect to Server”, <span class="mono">smb://{n}.local</span></dd><dt>Android</dt><dd>A file manager with SMB, with the address <span class="mono">{n}.local</span></dd></dl>
    <p>They ask for the name and password that you chose for shares.</p>
    <h3>What now?</h3><ul><li><Link to="/apps">Find programs</Link>, for films, photos and much more</li><li><Link to="/backup">Make a backup job</Link> for what can't be replaced</li><li><Link to="/settings/vpn">Reach the server from outside</Link>, without opening it to the internet</li><li><Link to="/settings/account">Protect your account</Link> with a second factor</li></ul>
    <footer class="on"><span /><button type="button" class="main" onClick={() => call("PUT", "/assistant", { away: true }).finally(() => go("/"))}>To the dashboard</button></footer></div></Card>;
}

/** On the dashboard, until it's done or put away. */
export function Finish({ me }: { me: T.Me }) {
  const g = useGet<T.Assistant>(me.role === "admin" ? "/assistant" : null);
  if (!g.data?.offer) return null;
  const n = g.data.steps.filter(s => s.state !== "open").length, all = g.data.steps.length;
  return <div class="note finish"><Icon name="wand" size={24} /><div><strong>Finish the setup</strong><div class="small soft">{n} of {all} steps are done</div></div><Meter part={n / all * 100} label="Setup" /><button type="button" class="main" onClick={() => go(here)}>Go on</button><button type="button" class="quiet" onClick={() => call<T.Assistant>("PUT", "/assistant", { away: true }).then(g.set)}>Don't show this</button></div>;
}
