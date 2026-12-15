// The case from the front: which drive is in which bay, and which one blinks.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, capital, degrees, useGet } from "./api";
import type * as T from "./types";
import { Card, Dialog, Field, Note, Select, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

export function Bays({ me, array, pools }: Page) {
  const g = useGet<T.BayView>("/system/bays", 5), drives = useGet<T.Drive[]>("/drives", 30), disks = useGet<T.Disk[]>("/disks", 60), d = useDo(), change = me.can.includes("storage:change");
  const [edit, open] = useState<number>(), [bay, pick] = useState<[number, number]>();
  if (!g.data) return <Wrong error={g.error} />;
  const v = g.data, save = async (x: Partial<T.BaysSettings>) => g.set(await call<T.BayView>("PUT", "/system/bays", { racks: v.racks, notes: v.notes, ...x })), here = (id: string) => v.connected.find(c => c.id === id), placed = new Set(v.racks.flatMap(r => r.drives)), loose = v.connected.filter(c => !placed.has(c.id));
  const health = (id: string) => drives.data?.find(x => x.id === id), name = (id: string) => { const x = health(id), p = pools?.find(p => p.drives.some(y => y.id === id)); return x?.name ? capital(x.name) : p ? p.name : ""; };
  const size = (id: string) => disks.data?.find(x => x.id === id)?.bytes || array?.slots.find(s => s.disk === id)?.bytes || pools?.flatMap(p => p.drives).find(x => x.id === id)?.bytes;
  const blink = (id: string, on: boolean) => d.go(async () => g.set(await call<T.BayView>("POST", "/system/bays/light", { drive: id, on })));
  const light = (id: string) => { const c = here(id); return change && c && <button type="button" class={c.lit ? "main" : ""} disabled={d.busy} onClick={() => blink(id, !c.lit)}>{c.lit ? "Stop blinking" : "Let it blink"}</button>; };
  const Face = ({ id, r, i }: { id: string; r: number; i: number }) => { const x = health(id), c = here(id), bad = !!id && (!c || x?.failing || !!x?.alerts.length); return <button type="button" class={"bay" + (id ? "" : " free") + (bad ? " bad" : "") + (c?.lit ? " lit" : "")} aria-label={`Bay ${i + 1}: ${id || "empty"}`} onClick={() => pick([r, i])}><span class="small soft">{i + 1}</span>{id ? <><strong>{name(id) || "not in use"}</strong><span class="small cut">{id}</span><span class="small num">{[bytes(size(id)), x?.power === "asleep" ? "asleep" : degrees(x?.celsius)].filter(Boolean).join(", ")}</span>{!c && <Tag kind="bad">not connected</Tag>}</> : <span class="soft small">empty</span>}</button>; };
  const at = bay && v.racks[bay[0]], id = bay && at ? at.drives[bay[1]]! : "";
  return <><Wrong error={d.error ?? g.error} /><p class="soft">So you take out the right drive when one fails. Let a drive blink, look which one it is, and put it in its bay here.</p>
    {v.racks.map((r, i) => <Card key={i} title={r.name || "Drives"} right={change && <button onClick={() => open(i)}>Change …</button>}><div class="over"><div class="bays" style={{ gridTemplateColumns: `repeat(${r.columns}, minmax(${r.columns > 6 ? 90 : 130}px, 1fr))` }}>{r.drives.map((x, k) => <Face key={k} id={x} r={i} i={k} />)}</div></div></Card>)}
    {change && <p><button class={v.racks.length ? "" : "main"} onClick={() => open(-1)}>{v.racks.length ? "Another group of bays …" : "Draw the bays of your case …"}</button></p>}
    {loose.length > 0 && <Card flat title="Not in a bay yet"><div class="over"><table><thead><tr><th>Drive</th><th>Used for</th><th>Plugged in at</th><th class="n">Size</th><th /></tr></thead><tbody>{loose.map(c => <tr key={c.id}><td class="mono small">{c.id}<div class="soft">{c.device}</div></td><td>{name(c.id) || "–"}</td><td>{c.port || "–"}{!!c.bay && `, bay ${c.bay}`}</td><td class="n num">{bytes(size(c.id))}</td><td class="act">{light(c.id)}</td></tr>)}</tbody></table></div></Card>}
    {edit !== undefined && <Rack of={v.racks[edit]} close={() => open(undefined)} save={async r => { await save({ racks: edit < 0 ? [...v.racks, r] : v.racks.map((x, i) => i === edit ? r : x) }); open(undefined); }} remove={edit < 0 ? undefined : async () => { await save({ racks: v.racks.filter((_, i) => i !== edit) }); open(undefined); }} />}
    {bay && at && <Dialog title={`${at.name || "Drives"}, bay ${bay[1] + 1}`} close={() => pick(undefined)}><Bay id={id} note={v.notes[id] ?? ""} drives={[...(id ? [id] : []), ...loose.map(c => c.id)]} label={x => [name(x), x, here(x)?.port].filter(Boolean).join(" – ")} change={change} light={id ? light(id) : null} save={async (x, note) => { const notes = { ...v.notes }; if (x) notes[x] = note; await save({ racks: v.racks.map((r, i) => i === bay[0] ? { ...r, drives: r.drives.map((y, k) => k === bay[1] ? x : y) } : r), notes }); pick(undefined); }} /></Dialog>}</>;
}

function Bay({ id, note, drives, label, change, light, save }: { id: string; note: string; drives: string[]; label: (id: string) => string; change: boolean; light: preact.ComponentChildren; save: (id: string, note: string) => Promise<unknown> }) {
  const [x, set] = useState(id), [n, say] = useState(note), d = useDo();
  return <form class="stack" onSubmit={e => { e.preventDefault(); d.go(() => save(x, n)); }}><Wrong error={d.error} /><fieldset class="stack" disabled={!change}>
    <Field label="Drive in this bay"><Select value={x} set={set} of={[["", word("none")], ...drives.map((y): [string, string] => [y, label(y)])]} /></Field>
    {x && <Field label="Note" help="Such as when it was bought, or until when it has a warranty."><Text value={n} set={say} maxLength={200} /></Field>}</fieldset>
    {light && <div>{light}</div>}{!drives.length && <Note>All connected drives have a bay already.</Note>}
    {change && <footer><button class="main" disabled={d.busy}>Save</button></footer>}</form>;
}

function Rack({ of, close, save, remove }: { of?: T.BaysRack; close: () => void; save: (r: T.BaysRack) => Promise<unknown>; remove?: () => Promise<unknown> }) {
  const [r, set] = useState(of ?? { name: "", rows: 4, columns: 1, drives: [] }), d = useDo(), lost = (of?.drives ?? []).filter((x, i) => x && (Math.floor(i / of!.columns) >= r.rows || i % of!.columns >= r.columns)).length;
  // A drive stays in its row and column when the size changes.
  const laid = () => Array.from({ length: r.rows * r.columns }, (_, i) => { const row = Math.floor(i / r.columns), col = i % r.columns; return of && row < of.rows && col < of.columns ? of.drives[row * of.columns + col]! : ""; });
  return <Dialog title={of ? "Change these bays" : "New group of bays"} close={close} submit={() => d.go(() => save({ ...r, drives: laid() }))}><div class="stack"><Wrong error={d.error} />
    <Field label="Name" help="Such as Front or Inside."><Text value={r.name} set={name => set({ ...r, name })} maxLength={40} /></Field>
    <div class="two"><Field label="Rows"><input type="number" class="short" min={1} max={30} value={r.rows} onInput={e => set({ ...r, rows: +e.currentTarget.value })} /></Field><Field label="Columns"><input type="number" class="short" min={1} max={30} value={r.columns} onInput={e => set({ ...r, columns: +e.currentTarget.value })} /></Field></div>
    {lost > 0 && <Note kind="warn">{lost} drives would be without a bay again.</Note>}
    <footer>{remove && <button type="button" class="danger" disabled={d.busy} onClick={() => d.go(remove)}>Remove this group</button>}<button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Save</button></footer></div></Dialog>;
}
