// Disks and pools themselves, beside the shares: what is on each, and who may see all of it.
import { useState } from "preact/hooks";
import { call, capital, useGet } from "./api";
import { Room } from "./dashboard";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Dialog, Note, Select, Tag, useDo, Wrong } from "./ui";

interface One { key: string; name: string; used?: number; all?: number; on: string[] }

export function Whole({ array, pools, shares, users, change, off }: { off?: boolean; array?: T.Array; pools: T.Pool[]; shares: T.ShareSeen[]; users: T.UsersUser[]; change: boolean }) {
  const g = useGet<T.Settings>("/array/settings"), [edit, open] = useState<One>();
  const on = (k: string) => shares.filter(s => s.on.includes(k)).map(s => s.name);
  const ps: One[] = pools.filter(p => p.known && p.mounted).map(p => ({ key: p.name, name: p.name, used: p.used_bytes, all: p.bytes, on: on(p.name) }));
  const ds: One[] = (array?.slots ?? []).filter(s => !s.parity && s.mounted).map(s => { const k = s.name.replace(" ", ""); return { key: k, name: capital(s.name), used: s.used_bytes, all: s.room_bytes, on: on(k) }; });
  const direct = g.data?.direct ?? [], some = direct.length, sum = (f: (o: One) => number | undefined) => ds.reduce((n, o) => n + (f(o) ?? 0), 0);
  if (!ps.length && !ds.length) return null;
  const row = (o: One, kind: string) => { const x = direct.find(q => q.name === o.key); return <tr key={o.key}><td class={"name" + (kind ? "" : " sub")}><strong>{kind}{o.name}</strong></td><td><Room used={o.used} all={o.all} what={o.name} /></td>
    <td class="small">{o.on.length ? o.on.join(", ") : <span class="soft">no share</span>}</td>
    <td class="small">{x ? <>{[...x.write, ...x.read.map(r => r + " (reads)")].join(", ")}</> : <span class="soft">nobody</span>}</td><td class="act">{change && <button class="quiet" onClick={() => open(o)}>Access …</button>}</td></tr>; };
  const few = ds.length < 7, [show, fold] = useState<boolean>(), wide = show ?? (few || ds.some(o => direct.some(q => q.name === o.key)));
  return <Card flat title="Disks and pools" right={some ? (off ?? g.data?.direct_off) ? <Tag>not offered now</Tag> : <Tag kind="warn">{some} shared as a whole</Tag> : <span class="small soft">none is shared as a whole</span>}>
    <p class="in soft">Single disks and pools, for when the shares aren't enough.</p>
    <div class="over"><table><thead><tr><th>Name</th><th>Used</th><th>Shares on it</th><th>Sees all of it</th><th /></tr></thead>
      {ps.length > 0 && <tbody>{ps.map(o => row(o, "Pool "))}</tbody>}
      {ds.length > 0 && <tbody><tr class="group"><td class="name"><button type="button" class="link" aria-expanded={wide} onClick={() => fold(!wide)}><Icon name={wide ? "up" : "down"} size={16} /> <strong>Array</strong></button></td><td><Room used={sum(o => o.used)} all={sum(o => o.all)} what="the array" /></td><td colSpan={3} class="small soft">{ds.length} {ds.length === 1 ? "disk" : "disks"}{!wide && ". Click on Array to see them"}</td></tr>{wide && ds.map(o => row(o, ""))}</tbody>}</table></div>
    {edit && <Access one={edit} users={users} all={direct} close={() => open(undefined)} saved={x => { g.set(x); open(undefined); }} />}</Card>;
}

function Access({ one, users, all, close, saved }: { one: One; users: T.UsersUser[]; all: T.LanDirect[]; close: () => void; saved: (x: T.Settings) => void }) {
  const now = all.find(x => x.name === one.key), [w, write] = useState(now?.write ?? []), [r, read] = useState(now?.read ?? []), d = useDo(), some = users.filter(u => u.shares);
  const level = (n: string) => w.includes(n) ? "write" : r.includes(n) ? "read" : "", set = (n: string, l: string) => { write([...w.filter(x => x !== n), ...(l === "write" ? [n] : [])]); read([...r.filter(x => x !== n), ...(l === "read" ? [n] : [])]); };
  const save = () => d.go(async () => saved(await call<T.Settings>("PUT", "/array/settings", { direct: [...all.filter(x => x.name !== one.key), ...(w.length + r.length ? [{ name: one.key, write: w, read: r }] : [])] })));
  return <Dialog title={`Who sees all of ${one.name.toLowerCase()}?`} close={close} submit={save}><div class="stack"><Wrong error={d.error} />
    <p>It appears in Windows and on Macs as <span class="mono">{one.key}</span>, with all shares that have files on it.</p>
    <Note kind="warn">The limits of the shares don't count here: whoever you choose sees every share on it, also private ones. Never copy a file from here to the share that it belongs to. It could overwrite itself.</Note>
    {some.length ? <table><tbody>{some.map(u => <tr key={u.name}><td><strong>{u.name}</strong>{u.comment && <span class="soft small"> {u.comment}</span>}</td><td><Select aria-label={`What ${u.name} may do`} value={level(u.name)} set={l => set(u.name, l)} of={[["", "Nothing"], ["read", "Only read"], ["write", "Read and write"]]} /></td></tr>)}</tbody></table> : <p class="soft">There is nobody who may use shares. Add someone on the page Users first.</p>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Save</button></footer></div></Dialog>;
}
