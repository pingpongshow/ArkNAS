// What Docker keeps: images, places of its own, and networks.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { bytes, call, useGet, when } from "./api";
import { Subs } from "./dockerparts";
import type * as T from "./types";
import { Card, Link, Note, Sure, Tag, useDo, Wrong } from "./ui";

type Got<X> = { data?: X; again: () => void };
/** What the server said last, so that it's there at once when the page is opened again. */
let kept: T.DockerSpace | undefined;

/** Where Docker's space goes. Docker takes a while to add it up, so the server keeps what it said, and adds it up again in the background. */
export function Space({ v, change, done }: { v: Got<T.DockerSpace> & { set: (x: T.DockerSpace) => void }; change: boolean; done?: () => void }) {
  const [sure, ask] = useState(false), s = v.data ?? kept;
  if (v.data) kept = v.data;
  useEffect(() => { if (v.data?.busy) { const t = setTimeout(v.again, 3000); return () => clearTimeout(t); } }, [v.data]);
  const one = (name: string, p: T.DockerPart | undefined, what: string, more?: preact.ComponentChildren) => <div><span>{name}</span><strong>{p ? bytes(p.bytes) : "…"}</strong><small>{p && what}{p && p.free > 0 && <><br />{bytes(p.free)} of it isn't used</>}</small>{more}</div>;
  return <><div class="stats">
    {one("Images", s?.images, s?.images.count === 1 ? "1 image" : `${s?.images.count} images`)}
    {one("Written inside containers", s?.containers, "outside of your folders. It's lost when a container is updated")}
    {one("Docker's own places", s?.volumes, s?.volumes.count === 1 ? "1 place" : `${s?.volumes.count} places`)}
    {!!s?.builds.bytes && one("Kept to build faster", s.builds, "from making images here", change && <div><button type="button" class="link" onClick={() => ask(true)}>Empty it</button></div>)}
  </div>{sure && <Sure title="Empty the store for making images?" yes="Empty it" close={() => ask(false)} go={async () => { v.set(await call<T.DockerSpace>("DELETE", "/docker/builds")); done?.(); }}><p>Only the next time that an image is made here takes longer.</p></Sure>}</>;
}

export function Images({ me }: Page) {
  const state = useGet<T.DockerView>("/docker"), on = state.data?.state === "running";
  const v = useGet<T.ImageSeen[]>(on ? "/docker/images" : null), w = useGet<T.DockerVolumeSeen[]>(on ? "/docker/volumes" : null), s = useGet<T.DockerSpace>(on ? "/docker/space" : null), d = useDo();
  const [sure, ask] = useState<"images" | "volumes">(), [one, pick] = useState<T.DockerVolumeSeen>(), change = me.can.includes("docker:change"), free = v.data?.filter(i => !i.used.length && !i.base) ?? [], mine = free.filter(i => i.here && !i.loose).map(i => i.names[0]).join(", "), bare = w.data?.filter(x => x.bare && !x.used.length) ?? [];
  const drop = async (id: string) => { v.set(await call<T.ImageSeen[]>("DELETE", "/docker/images/" + encodeURIComponent(id))); s.again(); };
  const empty = async (name: string) => { w.set(await call<T.DockerVolumeSeen[]>("DELETE", "/docker/volumes/" + encodeURIComponent(name))); s.again(); };
  return <><Subs now="images" /><h1 class="unseen">Images and volumes</h1><Wrong error={v.error ?? w.error ?? d.error} />
    {state.data && !on ? <Note>Docker doesn't run, so what it keeps can't be seen. <Link to="/settings/docker">Docker's settings</Link></Note> : <>
      <Space v={s} change={change} />
      <Card flat title="Images" icon="cubes" right={change && free.length > 0 && <button type="button" onClick={() => ask("images")}>Remove {free.length} that {free.length === 1 ? "isn't" : "aren't"} used …</button>}>{!v.data ? <div class="in soft">Looking …</div> : !v.data.length ? <div class="in soft">There are none. An image is what a container is made from. It's loaded when you add one.</div> : <div class="over stacked"><table><thead><tr><th>Name</th><th>Used by</th><th class="n">Size</th><th>Made</th><th /></tr></thead><tbody>{v.data.map(i => <tr key={i.id}>
        <td class="who wordy">{i.names.join(", ") || <span class="mono soft">{i.id.slice(7, 19)}</span>}</td><td data-label="Used by">{i.used.join(", ") || (i.base ? <span class="soft">base of {i.base.join(", ")}</span> : <span class="soft">nobody</span>)}</td><td data-label="Size" class="n">{bytes(i.bytes)}</td><td data-label="Made" class="small nowrap">{when(i.made)}</td><td class="act">{change && !i.used.length && !i.base && <button type="button" class="quiet" disabled={d.busy} onClick={() => d.go(() => drop(i.id))}>Remove</button>}</td></tr>)}</tbody></table></div>}</Card>
      <p class="small soft">Images without a name are what is left after an update or a new build. ArkNAS removes them by itself when no container uses them.</p>
      <Card flat title="Volumes" icon="archive" right={change && bare.length > 0 && <button type="button" onClick={() => ask("volumes")}>Remove {bare.length} left behind …</button>}>
        <p class="in soft">Docker volumes, kept on Docker's pool outside the shares.</p>
        {!!w.data?.length && <div class="over stacked"><table><thead><tr><th>Name</th><th>Used by</th><th>Belongs to</th><th class="n">Size</th><th /></tr></thead><tbody>{w.data.map(x => <tr key={x.name}>
          <td class="who wordy">{x.bare ? <><span class="mono" title={x.name}>{x.name.slice(0, 12)}…</span> <Tag>without a name</Tag></> : x.name}</td><td data-label="Used by">{x.used.join(", ") || <span class="soft">nobody</span>}</td><td data-label="Belongs to">{x.stack ?? <span class="soft">–</span>}</td><td data-label="Size" class="n">{x.bytes < 0 ? "?" : bytes(x.bytes)}</td><td class="act">{change && !x.used.length && <button type="button" class="quiet" onClick={() => pick(x)}>Remove …</button>}</td></tr>)}</tbody></table></div>}{w.data && !w.data.length && <p class="in soft">There are none.</p>}</Card></>}
    {sure === "images" && <Sure title="Remove the images that nobody uses?" yes="Remove them" close={() => ask(undefined)} go={() => drop("unused")}><p>They need {bytes(free.reduce((n, i) => n + i.bytes, 0))}. If a container needs one later, it's downloaded again.</p>{mine && <Note kind="warn">Made on this server, so they can't be downloaded again: <span class="mono" translate={false}>{mine}</span></Note>}</Sure>}
    {sure === "volumes" && <Sure title="Remove what was left behind?" yes="Remove it" danger close={() => ask(undefined)} go={() => empty("unused")}><p>{bare.length === 1 ? "One place has no name and isn't used" : `${bare.length} places have no name and aren't used`} by any container. What is in them is gone then. Those with a name stay.</p></Sure>}
    {one && <Sure title={`Remove ${one.bare ? "this place" : one.name}?`} yes="Remove it" danger close={() => pick(undefined)} go={() => empty(one.name)}><p>Everything in it is gone then{one.bytes > 0 && <>, which is {bytes(one.bytes)}</>}. {one.stack && <>It was made for the group {one.stack}. </>}If it was the place of a database that you may want again, keep it.</p></Sure>}</>;
}

const kinds: Record<string, [string, string]> = {
  usual: ["Usual", "Containers are reached through ports of the server."],
  host: ["The server's", "Containers use the server's own address and all of its ports."],
  none: ["None", "Containers reach nothing."],
  own: ["Yours", "Made in Docker's settings."],
  compose: ["Compose", "Made by a Compose file. It vanishes with its group."],
  other: ["Left behind", "Made by something else."],
};
export const kindOf = (n: T.DockerNetSeen) => kinds[n.kind] ?? kinds.other!;

export function Networks({ me }: Page) {
  const v = useGet<T.DockerNetSeen[]>("/docker/networks", 10), d = useDo(), change = me.can.includes("docker:change");
  return <><Subs now="networks">{change && <Link class="button main" to="/settings/docker#networks">Add a network</Link>}</Subs><h1 class="unseen">Networks</h1><Wrong error={v.error ?? d.error} />
    <p class="soft">Containers in the same network reach each other by name.</p>
    <Card flat title="Networks" icon="mesh"><div class="over stacked"><table><thead><tr><th>Network</th><th>Kind</th><th>Addresses</th><th>Containers</th><th /></tr></thead><tbody>{v.data?.map(n => { const [kind, why] = kindOf(n); return <tr key={n.name}>
      <td class="who"><strong>{n.name}</strong><div class="small soft">{why}</div></td><td data-label="Kind"><Tag kind={n.kind === "own" ? "good" : ""}>{kind}</Tag>{n.parent && <div class="small soft">{n.driver} on {n.parent}</div>}{!n.there && n.kind === "own" && <div class="small warn">not made yet</div>}</td>
      <td data-label="Addresses" class="mono small">{n.subnet ?? <span class="soft">–</span>}{n.gateway && <div class="soft">gateway {n.gateway}</div>}{n.range && <div class="soft">gives out {n.range}</div>}</td>
      <td data-label="Containers" class="small">{n.used.length ? n.used.map(u => <div key={u.name}>{u.name}{u.address && <span class="mono soft"> {u.address}</span>}</div>) : <span class="soft">nobody</span>}</td>
      <td class="act">{change && n.there && !n.used.length && (n.kind === "other" || n.kind === "compose") && <button type="button" class="quiet" disabled={d.busy} onClick={() => d.go(async () => v.set(await call<T.DockerNetSeen[]>("DELETE", "/docker/networks/" + encodeURIComponent(n.name))))}>Remove</button>}</td></tr>; })}</tbody></table></div></Card></>;
}
