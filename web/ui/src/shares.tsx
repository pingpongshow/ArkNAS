import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, capital, number, sentence, useGet, when } from "./api";
import { address, Exported, NewShare, One, place } from "./share";
import type * as T from "./types";
import { Whole } from "./whole";
import { Icon } from "./icons";
import { Card, go, Link, Note, Tag, useDo, Wrong } from "./ui";
import { word } from "./words";

/** The page that lists the containers' shares. ":" is never part of a share's name. */
export const dockerShares = "/shares/:docker";

/** A share is Docker's or the virtual machines' when it is their folder, or lies only in it. */
const inside = (root: string | undefined, pool: string | undefined, s: T.ShareSeen) => {
  const r = (root ?? "").replace(/\/+$/, "");
  if (!r) return false;
  if (pool && r === "/mnt/" + pool) return s.on.length > 0 && s.on.every(o => o === pool);
  return /^\/mnt\/[^/]+\/([^/]+)$/.exec(r)?.[1] === s.name;
};

export function Shares(p: Page) {
  const { me, array, pools, path: [name] } = p;
  const s = useGet<T.Shares>("/shares", 3), users = useGet<T.People>("/users"), mover = useGet<T.Mover>("/mover", 10);
  const docker = useGet<T.DockerDaemon>(me.can.some(c => c.startsWith("docker:")) ? "/docker/settings" : null), vms = useGet<T.VmService>(me.can.some(c => c.startsWith("vms:")) ? "/vms/settings" : null);
  const [making, make] = useState(false);
  const change = me.can.includes("shares:change"), list = s.data?.shares ?? [], count = useDo(), counting = list.some(x => x.size?.now);
  const size = (shares: string[]) => count.go(async () => s.set(await call<T.Shares>("POST", "/shares/sizes", { shares })));
  const boxes = list.filter(x => !x.system && inside(docker.data?.appdata, docker.data?.pool, x));
  const own = list.filter(x => x.system || !boxes.includes(x) && (inside(vms.data?.folder, vms.data?.pool, x) || inside(vms.data?.discs, vms.data?.pool, x)));
  const people = list.filter(x => !boxes.includes(x) && !own.includes(x)).sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" }));
  const here = name === undefined || name === ":docker" ? undefined : list.find(x => x.name === name);
  if (name !== undefined && !s.data) return <Wrong error={s.error} />;
  if (name !== undefined && name !== ":docker" && !here) return <Note kind="warn">There is no share {name}. <Link to="/shares">All shares</Link></Note>;
  if (here) return <One key={here.name} {...p} share={here} list={list} users={users.data?.users ?? []} set={s.set} size={size} counting={count.error} docker={boxes.includes(here)} />;
  if (making) return <NewShare taken={list.map(x => x.name)} users={users.data?.users ?? []} pools={pools ?? []} array={array} close={() => make(false)} saved={(x, n) => { s.set(x); make(false); go(address(n)); }} />;
  const sizes = (of: T.ShareSeen[]) => change && (counting ? <button onClick={() => count.go(async () => s.set(await call<T.Shares>("POST", "/shares/sizes/stop")))}>Stop calculating</button> : of.length > 0 && <button title="It reads every folder, so it wakes sleeping disks" onClick={() => size(of.map(x => x.name))}>Calculate all sizes</button>);
  if (name === ":docker") return <>
    <div class="head"><h1>Docker shares</h1><div class="right">{sizes(boxes)}<Link to="/shares" class="button">All shares</Link></div></div>
    <Wrong error={count.error ?? s.error ?? docker.error} />
    <p class="soft">{docker.data?.appdata ? <>The folders of the containers, in <span class="mono">{docker.data.appdata}</span>.</> : "The folders of the containers."} <Link to="/docker">Docker</Link></p>
    <Card flat>{!s.data ? <div class="in soft">Looking …</div> : !boxes.length ? <div class="in"><p class="soft">There are none.</p></div> : <Table of={boxes} change={change} size={size} />}</Card>
  </>;
  return <>
    <div class="head"><h1>Shares</h1>{change && <div class="right">{sizes(list)}<button class="main" onClick={() => make(true)}>Make a share</button></div>}</div>
    <Wrong error={count.error ?? s.error} />
    {s.data?.problems.map(p => <Note key={p} kind="warn">{sentence(p)}</Note>)}
    <Card flat>{!s.data ? <div class="in soft">Looking …</div> : !list.length ? <div class="in"><p>A share is a folder that other computers can use. Its files may be spread over several disks, but look like one folder.</p></div> :
      !people.length ? <div class="in"><p class="soft">There are no shares of your own yet.</p></div> : <Table of={people} change={change} size={size} />}</Card>
    {boxes.length > 0 && <Link to={dockerShares} class="docklink"><Icon name="box" /><span><strong>Docker</strong><div class="small soft">The folders of the containers</div></span><Tag>{boxes.length}</Tag></Link>}
    {own.length > 0 && <Card flat title="Server Folders"><Table of={own} change={change} size={size} /></Card>}
    <Whole array={array} pools={pools ?? []} shares={list} users={users.data?.users ?? []} change={me.can.includes("storage:change")} />
    <MoverCard m={mover.data} />
  </>;
}

function Table({ of, change, size }: { of: T.ShareSeen[]; change: boolean; size: (shares: string[]) => void }) {
  return <div class="over"><table><thead><tr><th>Name</th><th>SMB</th><th>NFS</th><th>New files go to</th><th class="n">Size</th><th class="n">Free</th><th>Files are on</th></tr></thead><tbody>
    {of.map(x => <tr key={x.name}>
      <td><Link to={address(x.name)}><strong>{x.name}</strong></Link>{x.system ? <div class="small soft">The server's own packages. Not shared</div> : x.comment && <div class="small soft">{x.comment}</div>}{!x.ready && <div class="small warn">{x.why ? sentence(x.why) : "It can't be used now."}</div>}</td>
      <td><Exported x={x} /></td>
      <td>{x.nfs.export === "no" || x.system ? <span class="soft">disabled</span> : <strong class="good">enabled</strong>}</td>
      <td>{place(x.placement.primary)}{x.placement.secondary !== "none" && <div class="small soft">{x.placement.mover === "off" ? "then " + place(x.placement.secondary) : x.placement.mover === "to-primary" ? "moved here from " + place(x.placement.secondary) : "moved to " + place(x.placement.secondary)}</div>}</td>
      <td class="n">{x.size?.now ? <span class="small soft">{x.size.now === "waiting" ? word("waiting") : word("calculating")} …</span> : x.size?.ended ? <span title={`${number(x.size.files)} files\n${x.size.on.map(p => `${p.name}: ${bytes(p.bytes)}`).join("\n")}`}>{bytes(x.size.bytes)}<div class="small soft">{ago(x.size.ended)}{x.size.why && ", not complete"}</div></span> : change ? <button class="quiet" aria-label={`Calculate the size of ${x.name}`} onClick={() => size([x.name])}>Calculate</button> : ""}</td>
      <td class="n">{x.ready || x.free_bytes ? bytes(x.free_bytes) : ""}</td>
      <td class="small">{x.on.map(n => capital(n.replace(/^disk(\d+)$/, "disk $1"))).join(", ") || <span class="soft">nowhere yet</span>}</td>
    </tr>)}</tbody></table></div>;
}

function MoverCard({ m }: { m?: T.Mover }) {
  const r = m?.now ?? m?.last;
  if (!r) return null;
  return <Card title="Mover" right={<Tag kind={r.state === "failed" ? "bad" : r.state === "moving" ? "good" : ""}>{r.state}</Tag>}>
    <p>{m?.now ? "Began" : "Last run"} {when(r.began)}, started by {r.by}: {r.files} files, {bytes(r.bytes)}.{r.why && ` ${sentence(r.why)}`}</p>
    {r.file && <p class="small mono">{r.file}</p>}
    {r.stayed > 0 && <details><summary>{r.stayed} {r.stayed === 1 ? "file" : "files"} stayed where they were</summary><table><tbody>{r.stayed_files.map(f => <tr key={f.path}><td class="small">{f.path}</td><td class="small soft">{sentence(f.why)}</td></tr>)}</tbody></table></details>}
  </Card>;
}

