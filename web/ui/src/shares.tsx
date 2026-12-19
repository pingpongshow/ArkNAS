import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, capital, number, sentence, useGet, when } from "./api";
import { address, Exported, NewShare, One, place } from "./share";
import type * as T from "./types";
import { Whole } from "./whole";
import { Card, go, Link, Note, Tag, useDo, Wrong } from "./ui";
import { word } from "./words";

export function Shares(p: Page) {
  const { me, array, pools, path: [name] } = p;
  const s = useGet<T.Shares>("/shares", 3), users = useGet<T.People>("/users"), mover = useGet<T.Mover>("/mover", 10);
  const [making, make] = useState(false);
  const change = me.can.includes("shares:change"), list = s.data?.shares ?? [], count = useDo(), counting = list.some(x => x.size?.now);
  const size = (shares: string[]) => count.go(async () => s.set(await call<T.Shares>("POST", "/shares/sizes", { shares })));
  const here = name === undefined ? undefined : list.find(x => x.name === name);
  if (name !== undefined && !s.data) return <Wrong error={s.error} />;
  if (name !== undefined && !here) return <Note kind="warn">There is no share {name}. <Link to="/shares">All shares</Link></Note>;
  if (here) return <One key={here.name} {...p} share={here} list={list} users={users.data?.users ?? []} set={s.set} size={size} counting={count.error} />;
  if (making) return <NewShare taken={list.map(x => x.name)} users={users.data?.users ?? []} pools={pools ?? []} array={array} close={() => make(false)} saved={(x, n) => { s.set(x); make(false); go(address(n)); }} />;
  return <>
    <div class="head"><h1>Shares</h1>{change && <div class="right">{counting ? <button onClick={() => count.go(async () => s.set(await call<T.Shares>("POST", "/shares/sizes/stop")))}>Stop counting</button> : list.length > 0 && <button title="It reads every folder, so it wakes sleeping disks" onClick={() => size([])}>Count all sizes</button>}<button class="main" onClick={() => make(true)}>Make a share</button></div>}</div>
    <Wrong error={count.error ?? s.error} />
    {s.data?.problems.map(p => <Note key={p} kind="warn">{sentence(p)}</Note>)}
    <Card flat>{!s.data ? <div class="in soft">Looking …</div> : !list.length ? <div class="in"><p>A share is a folder that other computers can use. Its files may be spread over several disks, but look like one folder.</p></div> :
      <div class="over"><table><thead><tr><th>Name</th><th>SMB</th><th>NFS</th><th>New files go to</th><th class="n">Size</th><th class="n">Free</th><th>Files are on</th></tr></thead><tbody>
        {list.map(x => <tr key={x.name}>
          <td><Link to={address(x.name)}><strong>{x.name}</strong></Link>{x.system ? <div class="small soft">The server's own packages. Not shared</div> : x.comment && <div class="small soft">{x.comment}</div>}{!x.ready && <div class="small warn">{x.why ? sentence(x.why) : "It can't be used now."}</div>}</td>
          <td><Exported x={x} /></td>
          <td>{x.nfs.export === "no" || x.system ? <span class="soft">disabled</span> : "enabled"}</td>
          <td>{place(x.placement.primary)}{x.placement.secondary !== "none" && <div class="small soft">{x.placement.mover === "off" ? "then " + place(x.placement.secondary) : x.placement.mover === "to-primary" ? "moved here from " + place(x.placement.secondary) : "moved to " + place(x.placement.secondary)}</div>}</td>
          <td class="n">{x.size?.now ? <span class="small soft">{x.size.now === "waiting" ? word("waiting") : word("counting")} …</span> : x.size?.ended ? <span title={`${number(x.size.files)} files\n${x.size.on.map(p => `${p.name}: ${bytes(p.bytes)}`).join("\n")}`}>{bytes(x.size.bytes)}<div class="small soft">{ago(x.size.ended)}{x.size.why && ", not complete"}</div></span> : change ? <button class="quiet" aria-label={`Count the size of ${x.name}`} onClick={() => size([x.name])}>Count</button> : ""}</td>
          <td class="n">{x.ready || x.free_bytes ? bytes(x.free_bytes) : ""}</td>
          <td class="small">{x.on.map(n => capital(n.replace(/^disk(\d+)$/, "disk $1"))).join(", ") || <span class="soft">nowhere yet</span>}</td>
        </tr>)}</tbody></table></div>}</Card>
    <Whole array={array} pools={pools ?? []} shares={list} users={users.data?.users ?? []} change={me.can.includes("storage:change")} />
    <MoverCard m={mover.data} />
  </>;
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

