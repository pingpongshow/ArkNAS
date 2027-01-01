// Containers: the list, and where its parts are.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, percent, sentence, useGet, spell, when } from "./api";
import { makers } from "./gpupick";
import { Icon } from "./icons";
import { Saves } from "./appsave";
import { Compose } from "./dockercompose";
import { Edit, FromLine } from "./dockerform";
import { Images, Networks } from "./dockerimages";
import { at, bunches, type Bunch, Busy, byName, face, Faces, group, howMany, Log, maker, outside, page, Picture, Removing, short, Subs, version, visit } from "./dockerparts";
import { IconDialog } from "./dockericon";
import type * as T from "./types";
import { terminal } from "./terminal";
import { Check, Dialog, Field, go, Link, Menu, Meter, Note, says, State, Sure, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** Docker says "Up 4 hours (healthy)". */
const units: Record<string, number> = { second: 1, minute: 60, hour: 3600, day: 86400, week: 604800, month: 2592000, year: 31536000 };
const uptime = (status: string) => { const m = /(\d+|\ban?) (second|minute|hour|day|week|month|year)/i.exec(status); return m ? word(`for ${spell((+m[1]! || 1) * units[m[2]!]!)}`) : ""; };
const shape = (h: string) => ({ healthy: word("healthy"), unhealthy: word("unhealthy"), starting: word("starting") } as Record<string, string>)[h] ?? h;

export { bunches, type Bunch, face, Faces, howMany, Picture } from "./dockerparts";

export function Docker(p: Page) {
  const [a, b, c] = p.path;
  if (a === "new") return <Edit key={"new" + b} from={b} {...p} />;
  if (a === "copy" && b) return <Edit key={"copy" + b} like={b} {...p} />;
  if (a === "again" && b) return <Edit key={"again" + b} gone={b} {...p} />;
  if (a === "newer" && b) return <Edit key={"newer" + b} name={b} newer {...p} />;
  if (a === "line") return <FromLine {...p} />;
  if (a === "app" && b) return <Edit key={b} name={b} {...p} />;
  if (a === "group") return <Compose key={(b ?? "new") + (b === "new" || !b ? c ?? "" : "")} {...p} />;
  if (a === "backup") return <><Subs now="backup" /><Saves {...p} /></>;
  if (a === "images") return <Images {...p} />;
  if (a === "networks") return <Networks {...p} />;
  return <List {...p} />;
}

// Earlier versions remembered here whether somebody wanted to see few or many details.
try { for (const k of ["more docker", "more container"]) localStorage.removeItem(k); } catch { /* private window */ }

/** The ways to a new container. */
const ways: [string, string, string, string][] = [
  ["/apps", "cubes", "From Apps", "Choose a program. It's ready with its ports and folders, and you only say what can't be guessed."],
  ["/docker/new", "box", "A single container", "Any image, set up by yourself, or from a template."],
  ["/docker/group/new", "lines", "A Compose file", "Several containers that belong together, as many programs have them in their instructions."],
  ["/docker/line", "script", "From a “docker run” line", "Paste the line from a program's instructions. It's taken apart into a form."],
];
const Ways = ({ done }: { done?: () => void }) => <div class="cards ways">{ways.map(([to, icon, name, text]) => <button key={to} type="button" class="choice" onClick={() => { done?.(); go(to); }}><Icon name={icon} size={26} thick={1.6} /><span><strong>{name}</strong><small>{text}</small></span></button>)}</div>;

/** It's set up for a graphics card that this server doesn't have. why says so already if it didn't start for that. */
const Lacks = ({ card, why, to }: { card: string; why?: string; to?: string }) => <div class="warn wraps">{!why && <>It's set up for a graphics card from {makers[card]}, and this server has none. </>}{to && <Link to={to}>Change the graphics card</Link>}</div>;
const News = ({ on, go: renew, may }: { on: boolean; go: () => void; may: boolean }) => on ? may ? <button type="button" class="link warn" onClick={renew} title="Loads the new version and starts it"><Icon name="arrive" size={14} thick={2.2} /> Update now</button> : <span class="warn"><Icon name="arrive" size={14} thick={2.2} /> Update ready</span> : <span class="soft" title="As of the last check">Up to date</span>;
const Load = ({ cpu, memory, name }: { cpu?: number; memory?: number; name: string }) => cpu === undefined ? <span class="soft">–</span> : <div class="use"><div class="row"><span class="nowrap" title="Of the whole processor">{percent(cpu)}</span><span class="nowrap">{bytes(memory)}</span></div><Meter part={cpu} label={`Processor load of ${name}`} /></div>;
const Ports = ({ l, few }: { l: { o: T.DockerSeen; q: T.DockerPortSeen }[]; few?: number }) => !l.length ? <span class="soft">–</span> : <>{l.slice(0, few ?? 99).map(({ o, q }) => <div key={o.name + q.outside + q.protocol} class="nowrap">{o.state === "running" && o.page?.includes(`:${q.outside}/`) ? <a href={o.page} target="_blank" rel="noreferrer" title={`Open the page of ${o.name}`}>{outside(o)}:{q.outside}</a> : <>{outside(o)}:{q.outside}</>}<span class="soft"> → {q.inside}{q.protocol === "udp" && " UDP"}</span></div>)}{few && l.length > few ? <span class="soft">and {l.length - few} more</span> : null}</>;

function List({ me }: Page) {
  const v = useGet<T.DockerView>("/docker", 3), d = useDo(), [gone, drop] = useState<{ app?: T.DockerSeen; group?: T.DockerStackSeen }>(), [log, read] = useState<{ name: string; stack?: boolean }>(), [all, ask] = useState(false), [add, adding] = useState(false), [find, seek] = useState(""), [look, picture] = useState<T.DockerSeen>(), [tie, bind] = useState<{ was?: string; name: string; apps: string[] }>();
  const [busy, step] = useState<string>(), [failed, fail] = useState<string[]>([]);
  const [wide, fold] = useState<string[]>(() => { try { return JSON.parse(localStorage.getItem("open groups") ?? "[]"); } catch { return []; } }), use = useGet<Record<string, T.DockerLoad>>(v.data?.state === "running" && v.data.apps.some(a => a.state === "running") ? "/docker/use" : null, 5);
  const change = me.can.includes("docker:change"), x = v.data;
  const act = (path: string) => d.go(async () => { await call("POST", path); v.again(); });
  if (!x) return <><Subs now="" /><Wrong error={v.error} /></>;
  const updates = x.apps.filter(a => a.app && a.update), newer = x.stacks.filter(s => s.update), stopped = x.apps.filter(a => a.app && a.state === "stopped"), runs = x.apps.filter(a => a.state === "running"), up = x.state === "running";
  const each = (l: T.DockerSeen[], what: string) => d.go(async () => { for (const a of l) await call("POST", at(a.name, what)); v.again(); });
  const start = (a: T.DockerSeen, y: { start?: boolean; wait_seconds?: number }) => d.go(async () => { await call("PUT", at(a.name, "/start"), { start: a.start, order: a.order, wait_seconds: a.wait_seconds ?? 0, ...y }); v.again(); });
  const turn = (key: string) => { const l = wide.includes(key) ? wide.filter(k => k !== key) : [...wide, key]; fold(l); try { localStorage.setItem("open groups", JSON.stringify(l)); } catch { /* private window */ } };
  const words = find.toLowerCase().split(/\s+/).filter(Boolean), fits = (a: T.DockerSeen) => words.every(w => `${a.name} ${a.image} ${a.stack ?? ""} ${a.group ?? ""} ${a.network} ${a.ports.map(p => p.outside).join(" ")}`.toLowerCase().includes(w));
  const row = (a: T.DockerSeen, inside = false) => { const l = use.data?.[a.name], health = /\((healthy|unhealthy|health: starting)\)/.exec(a.status ?? "")?.[1]; return <tr key={a.name} class={inside ? "inside" : ""}>
    <td class="who"><div class="row top"><Menu label={`What to do with ${a.name}`} face={<Picture of={a} />} items={[
      !!a.page && a.state === "running" && ["Open its page", () => visit(a.page), "globe"], me.terminal && a.state === "running" && up && ["Console", () => terminal(a.name), "script"], a.state !== "missing" && up && ["Log", () => read({ name: a.name }), "lines"], "-",
      change && a.state !== "running" && a.state !== "paused" && ["Start", () => act(at(a.name, "/start")), "start"],
      change && a.state === "running" && ["Stop", () => act(at(a.name, "/stop")), "stop"], change && a.state === "running" && ["Pause", () => act(at(a.name, "/pause")), "pause"],
      change && a.state === "paused" && ["Go on", () => act(at(a.name, "/resume")), "start"], change && a.state === "running" && ["Restart", () => act(at(a.name, "/restart")), "restart"], "-",
      change && a.app && ["Edit", () => go(page(a.name)), "tools"], change && a.app && [a.update ? "Update" : "Load it again", () => act(at(a.name, "/update")), "arrive"], change && a.state !== "missing" && ["Change the icon …", () => picture(a), "colours"], change && a.app && ["Make a copy …", () => go("/docker/copy/" + encodeURIComponent(a.name)), "add"], change && a.stack && ["Edit its group", () => go("/docker/group/" + a.stack), "tools"], change && a.app && !a.stack && (a.group ? ["Edit group …", () => bind({ was: a.group, name: a.group!, apps: x.apps.filter(o => o.group === a.group).map(o => o.name) }), "cubes"] : ["Group with others …", () => bind({ name: "", apps: [a.name] }), "cubes"]), change && !a.stack && ["Remove …", () => drop({ app: a }), "trash"], "-",
      a.pages?.project && ["Project page", () => visit(a.pages!.project), "house"], a.pages?.support && ["Support", () => visit(a.pages!.support), "buoy"], a.pages?.more && ["More info", () => visit(a.pages!.more), "info"], a.pages?.registry && ["Registry", () => visit(a.pages!.registry), "box"], a.pages?.donate && ["Donate", () => visit(a.pages!.donate), "heart"]]} />
      <div title={a.comment}>{a.app && change ? <Link to={page(a.name)}>{a.name}</Link> : <strong title={a.name}>{inside ? short(a) : a.name}</strong>}
        <div class="small nowrap"><State of={a.state === "running" ? "started" : a.state} text={a.state === "missing" ? "not made yet" : says(a.state === "running" ? "started" : a.state)} />{a.state === "running" && a.status && <span class="soft"> {uptime(a.status)}</span>}{health && <span class={health === "unhealthy" ? "bad" : "soft"}> · {shape(health)}</span>}</div></div></div>
      <div class="under small"><Busy of={a.task} />{a.why && <div class="warn wraps">{sentence(a.why)}</div>}{a.lacks_card && !a.task && <Lacks card={a.lacks_card} why={a.why} to={change ? page(a.name) : undefined} />}{a.foreign && <div class="soft wraps">Made again without ArkNAS. Its settings here aren't used.</div>}{a.changed && !a.task && <div class="warn">Your last change isn't in use.</div>}</div></td>
    <td data-label="Version" class="small"><div class="ver" title={a.image + (a.made ? `, made ${ago(a.made)}` : "")}>{version(a.image)}<span class="soft"> by {maker(a.image)}</span></div><News on={a.update} may={change && a.app} go={() => act(at(a.name, "/update"))} /></td>
    <td data-label="Network" class="small"><div class="cut">{a.network.startsWith("container:") ? "that of " + a.network.slice(10) : a.network === "host" ? "the server's" : a.network === "none" ? "none" : a.network}</div>{a.address && <div class="mono soft" title={a.mac && `Hardware address ${a.mac}`}>{a.address}</div>}</td>
    <td data-label="Ports" class="mono small"><Ports l={a.ports.map(q => ({ o: a, q }))} /></td>
    <td data-label="Folders" class="mono small"><Folders of={a} /></td>
    <td data-label="Load" class="small num">{<Load cpu={l?.server_percent} memory={l?.memory_bytes} name={a.name} />}</td>
    <td data-label="Starts with the server" class="small">{a.app ? <span class="row auto starts"><input type="checkbox" aria-label={`${a.name} starts with the server`} checked={a.start} disabled={!change || d.busy} onChange={() => start(a, { start: !a.start })} />{a.start && <label title={`Seconds to wait after ${a.name}, before the next one starts`}><input type="number" class="tiny" min={0} value={a.wait_seconds ?? 0} disabled={!change || d.busy} aria-label={`Seconds to wait after ${a.name}`} onChange={e => start(a, { wait_seconds: Math.max(0, Math.round(+e.currentTarget.value) || 0) })} /> s</label>}</span> : a.stack ? <span class="soft">with its group</span> : <span class="soft">–</span>}</td>
  </tr>; };
  const bunch = (b: Bunch) => {
    const on = wide.includes(b.key) || words.length > 0, n = howMany(b), a = face(b), s = b.stack, l = b.apps.map(o => use.data?.[o.name]).filter(o => !!o), mine = b.apps.filter(o => o.app), news = b.apps.some(o => o.update), starts = mine.filter(o => o.start).length, open = "/docker/group/" + b.name;
    // what has no page, such as a database, starts before what people open, and ends after it
    const inTurn = [...b.apps].sort((p, q) => p.order - q.order || +!!p.page - +!!q.page), down = [...inTurn].reverse().filter(o => o.state === "running"), rise = inTurn.filter(o => o.state !== "running" && o.state !== "paused");
    const renew = () => s ? act(group(s.name, "/update")) : each(mine.filter(o => o.update || !news), "/update"), nets = [...new Set(b.apps.map(o => o.network))];
    return [<tr key={b.key} class="bunch">
      <td class="who"><div class="row top"><Menu label={`What to do with ${b.name}`} face={<Faces of={b} />} items={[
        !!a?.page && a.state === "running" && ["Open its page", () => visit(a.page), "globe"], !!s && up && b.apps.length > 0 && ["Log of all", () => read({ name: s.name, stack: true }), "lines"], "-",
        change && (s ? n.of !== "running" : rise.length > 0) && ["Start all", () => s ? act(group(s.name, "/start")) : each(rise, "/start"), "start"], change && (!!s || mine.length > 0) && down.length > 0 && ["Stop all", () => s ? act(group(s.name, "/stop")) : each(down, "/stop"), "stop"], change && !!s && down.length > 0 && ["Restart all", () => act(group(s.name, "/restart")), "restart"], "-",
        change && !!s && ["Edit", () => go(open), "tools"], change && (!!s || mine.length > 0) && ["Update", renew, "arrive"], change && !b.compose && ["Edit group …", () => bind({ was: b.name, name: b.name, apps: b.apps.map(o => o.name) }), "tools"],
        change && !!s && ["Remove …", () => drop({ group: s }), "trash"], change && !b.compose && ["Ungroup", () => d.go(async () => { await call("PUT", "/docker/bundle", { was: b.name, name: "", apps: [] }); v.again(); }), "out"]]} />
        <div title={s?.comment}><span class="row named">{s && change ? <Link class="name" to={open}>{b.name}</Link> : <button type="button" class="link name" onClick={() => turn(b.key)}>{b.name}</button>}<button type="button" class="fold" aria-expanded={on} aria-label={on ? `Hide the containers of ${b.name}` : `Show the containers of ${b.name}`} onClick={() => turn(b.key)}><Icon name={on ? "up" : "down"} size={16} thick={2.2} /></button></span>
          <div class="small"><State of={n.of} text={says(s?.state === "waiting" ? "waiting" : n.text)} />{b.compose && <span class="soft"> · Compose</span>}</div></div></div>
        <div class="under small"><Busy of={s?.task} />{s?.why && <div class="warn wraps">{sentence(s.why)}</div>}{s?.lacks_card && !s.task && <Lacks card={s.lacks_card} to={change ? open + "/values" : undefined} />}{!on && b.apps.map(o => (o.why || o.task) && <div key={o.name}><strong>{short(o)}</strong> <Busy of={o.task} />{o.why && <span class="warn wraps">{sentence(o.why)}</span>}</div>)}</div></td>
      <td data-label="Version" class="small">{b.apps.length ? <News on={news} may={change && (!!s || mine.length > 0)} go={renew} /> : <span class="soft">–</span>}</td>
      <td data-label="Network" class="small">{!b.apps.length ? <span class="soft">–</span> : nets.length === 1 && !s ? nets[0] === "host" ? "the server's" : nets[0] : nets.every(n => n === "host") ? "the server's" : "its own"}</td>
      <td data-label="Ports" class="mono small">{on ? <span class="soft">–</span> : <Ports few={3} l={b.apps.flatMap(o => o.ports.map(q => ({ o, q })))} />}</td><td data-label="Folders" class="small soft">{b.apps.length ? `of ${b.apps.length} containers` : "–"}</td>
      <td data-label="Load" class="small num"><Load cpu={l.length ? l.reduce((t, o) => t + o!.server_percent, 0) : undefined} memory={l.reduce((t, o) => t + o!.memory_bytes, 0)} name={b.name} /></td>
      <td data-label="Starts with the server" class="small">{s ? <input type="checkbox" aria-label={`${b.name} starts with the server`} checked={s.start} disabled={!change || d.busy} onChange={() => d.go(async () => { const o = await call<T.DockerStack>("GET", group(s.name)); await call("PUT", group(s.name), { ...o, start: !s.start, go: false }); v.again(); })} /> : mine.length ? <input type="checkbox" aria-label={`${b.name} starts with the server`} checked={starts === mine.length} ref={e => { if (e) e.indeterminate = starts > 0 && starts < mine.length; }} disabled={!change || d.busy} onChange={() => d.go(async () => { for (const o of mine) await call("PUT", at(o.name, "/start"), { start: starts < mine.length, order: o.order, wait_seconds: o.wait_seconds ?? 0 }); v.again(); })} /> : <span class="soft">–</span>}</td>
    </tr>, ...(on ? byName(b.apps).filter(o => !words.length || fits(o) || words.every(w => b.name.toLowerCase().includes(w))).map(o => row(o, true)) : [])];
  };
  // One after the other: groups, then containers. One that fails doesn't stop the others.
  const updateAll = () => d.go(async () => {
    const l: [string, string][] = [...newer.map((s): [string, string] => [s.name, group(s.name, "/update")]), ...updates.map((a): [string, string] => [a.name, at(a.name, "/update")])], bad: string[] = [];
    fail([]);
    try {
      for (const [i, [name, path]] of l.entries()) {
        step(`Updating ${i + 1} of ${l.length} …`);
        try {
          let t = (await call<{ task?: T.TaskTask }>("POST", path)).task;
          while (t && (t.state === "waiting" || t.state === "running")) { await new Promise(r => setTimeout(r, 2000)); t = await call<T.TaskTask>("GET", "/tasks/" + t.id); }
          if (t?.state === "failed") bad.push(name);
        } catch { bad.push(name); }
      }
    } finally { step(undefined); fail(bad); v.again(); }
  });
  const none = !x.apps.length && !x.stacks.length, ready = updates.length + newer.length, shown = bunches(x.apps, x.stacks).filter(o => !words.length || ("key" in o ? o.apps.some(fits) || words.every(w => o.name.toLowerCase().includes(w)) : fits(o)));
  return <>
    <Subs now="">{change && !none && <div class="row acts"><Menu label="All containers" items={[
      up && stopped.length > 0 && ["Start all that are stopped", () => each(stopped, "/start"), "start"], up && runs.length > 0 && ["Stop all …", () => ask(true), "stop"], "-",
      x.apps.filter(a => a.app && !a.stack).length > 1 && ["Group some …", () => bind({ name: "", apps: [] }), "cubes"]]} />
      {up && <span class="small soft" title={x.checked ? when(x.checked) : undefined}>{x.checking ? "Checking …" : x.checked ? `Checked ${ago(x.checked)}` : ""}</span>}
      {up && !x.checking && x.failed && (!x.checked || Date.parse(x.failed) > Date.parse(x.checked)) && <span class="small warn" title={when(x.failed)}>The last check failed. It's tried again soon.</span>}
      {up && <button type="button" disabled={x.checking || d.busy} onClick={() => act("/docker/updates")}>Check for updates</button>}
      {up && ready > 0 && <button type="button" disabled={d.busy} onClick={updateAll}>{busy ?? `Update all (${ready})`}</button>}
      <button type="button" class="main" onClick={() => adding(true)}>Add</button></div>}</Subs>
    <h1 class="unseen">Docker containers</h1>
    <Wrong error={v.error ?? d.error} />
    {x.state === "off" && <Note>Docker is switched off. <Link to="/settings/docker">Choose a pool and switch it on</Link></Note>}
    {x.state === "held" && <Note kind="warn">Docker waits, because the server was started in safe mode. {change && <><button type="button" class="quiet" disabled={d.busy} onClick={() => act("/docker/begin")}>Start Docker</button><div class="small">Containers that Docker itself starts again run then too. All others stay off until you start them.</div></>}</Note>}
    {x.state === "waiting" && <Note kind="warn">Docker isn't running yet. {x.why && sentence(x.why)}</Note>}{x.state === "starting" && <Note>Docker is starting …</Note>}
    {x.state === "failed" && <Note kind="bad">Docker doesn't run. {x.why && sentence(x.why)}</Note>}
    {x.notes.map(n => <Note key={n} kind="warn">{sentence(n)}</Note>)}
    {failed.length > 0 && <Note kind="bad">These weren't updated: {failed.join(", ")}. The reason is under each one.</Note>}
    {up && ready > 0 && !busy && <p class="small warn">{ready === 1 ? "1 container has an update." : `${ready} containers have updates.`}</p>}
    {none ? <div class="begin"><h2>There are no containers yet</h2><p class="soft">Ways to add a container:</p>{change && <Ways />}</div> : <>
      {x.apps.length + x.stacks.length > 5 && <div class="row sum"><span class="soft">{runs.length} started{x.apps.length > runs.length && `, ${x.apps.length - runs.length} not`}{ready > 0 && <>, <span class="warn">{ready === 1 ? "1 update" : `${ready} updates`} ready</span></>}</span><Text type="search" value={find} set={seek} placeholder="Look for a name, an image or a port" aria-label="Look for a container" /></div>}
      {shown.length ? <div class="over stacked"><table class="boxes"><thead><tr><th>Container</th><th>Version</th><th>Network</th><th>Ports <small>(server → container)</small></th><th>Folders <small>(container → server)</small></th><th>Load</th><th>Autostart</th></tr></thead><tbody>{shown.map(o => "key" in o ? bunch(o) : row(o))}</tbody></table></div> : <p class="soft">No container has that.</p>}</>}
    {add && <Dialog wide cross title="Add containers" close={() => adding(false)}><Ways done={() => adding(false)} /></Dialog>}
    {all && <Sure title="Stop all containers?" yes="Stop all" close={() => ask(false)} go={async () => { for (const a of runs) await call("POST", at(a.name, "/stop")); v.again(); }}><p>{runs.length} containers stop. They stay stopped until you start them, or until the server starts again.</p></Sure>}
    {look && <IconDialog of={look} close={() => picture(undefined)} done={v.again} />}
    {tie && <Bundle {...tie} of={x.apps.filter(a => a.app && !a.stack)} close={() => bind(undefined)} done={name => { if (!wide.includes("own " + name)) turn("own " + name); bind(undefined); v.again(); }} />}
    {log && <Log {...log} close={() => read(undefined)} />}
    {gone && <Removing {...gone} close={() => drop(undefined)} done={v.again} />}
  </>;
}

/** Puts containers together that were made one by one, such as a program and its database. */
function Bundle({ was, name, apps, of, close, done }: { was?: string; name: string; apps: string[]; of: T.DockerSeen[]; close: () => void; done: (name: string) => void }) {
  const [title, call_] = useState(name || (apps.length ? [...apps].sort((a, b) => a.length - b.length)[0]! : "")), [in_, put] = useState(apps), d = useDo(), to = title.trim();
  return <Dialog title={was ? `Group ${was}` : "Group containers"} close={close} submit={() => d.go(async () => { await call("PUT", "/docker/bundle", { was, name: to, apps: in_ }); done(to); })}><div class="stack"><Wrong error={d.error} />
    <p class="small soft">Shown, started, stopped and updated together.</p>
    <Field label="Name of the group"><Text value={title} set={call_} autofocus required placeholder="Photos" /></Field>
    <fieldset class="picks"><legend>Containers</legend>{[...of].sort((a, b) => +apps.includes(b.name) - +apps.includes(a.name)).map(a => <Check key={a.name} on={in_.includes(a.name)} set={y => put(y ? [...in_, a.name] : in_.filter(n => n !== a.name))} help={a.group && a.group !== was ? `Now in the group ${a.group}` : undefined}>{a.name}</Check>)}</fieldset>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !to || !in_.length}>Save</button></footer></div></Dialog>;
}

function Folders({ of }: { of: T.DockerSeen }) {
  const [all, show] = useState(false), l = of.folders, few = all || l.length < 4 ? l : l.slice(0, 2);
  return <>{l.length ? few.map(f => <div key={f.inside}>{f.inside} <Icon name="arrow" size={13} thick={2.2} /> {f.outside}</div>) : "–"}{few !== l && <button type="button" class="link" onClick={() => show(true)}>{l.length - 2} more</button>}</>;
}

