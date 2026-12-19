// The picture of a container: that of its description or of the list, or one that its owner chose.
import { useRef, useState } from "preact/hooks";
import { call, Refused, sentence, useGet } from "./api";
import { at, Picture, renewed } from "./dockerparts";
import { Icon } from "./icons";
import type * as T from "./types";
import { Dialog, Field, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** What somebody chose, before it's saved. "usual" goes back to the one that came with it. */
export type Chosen = { file: Blob; shown: string } | { address: string } | { program: string } | "usual";

/** Draws a picture small and whole, also a drawing (SVG), as the server only takes points. */
async function small(f: File): Promise<Chosen> {
  const wrong = () => new Error(word("This file can't be read as a picture."));
  const p = new Image(), data = await new Promise<string>((yes, no) => { const r = new FileReader(); r.onload = () => yes(String(r.result)); r.onerror = () => no(wrong()); r.readAsDataURL(f); });
  await new Promise((yes, no) => { p.onload = yes; p.onerror = () => no(wrong()); p.src = data; });
  const w = p.naturalWidth || 256, h = p.naturalHeight || 256, vector = /svg/i.test(f.type), to = vector ? 256 : Math.min(256, Math.max(w, h)), k = to / Math.max(w, h), c = document.createElement("canvas"); c.width = c.height = to;
  const g = c.getContext("2d")!; g.imageSmoothingQuality = "high"; g.drawImage(p, (to - w * k) / 2, (to - h * k) / 2, w * k, h * k);
  const file = await new Promise<Blob>((yes, no) => c.toBlob(b => b ? yes(b) : no(wrong()), "image/png"));
  return { file, shown: c.toDataURL("image/png") };
}

export async function saveIcon(name: string, x: Chosen) {
  const to = at(name, "/icon");
  if (x === "usual") await call("DELETE", to);
  else if ("file" in x) {
    const r = await fetch("/api/v1" + to, { method: "PUT", headers: { "Content-Type": "image/png" }, body: x.file });
    if (!r.ok) { const p = await r.json().catch(() => ({ error: r.statusText, code: "failed" })); throw new Refused(sentence(p.error), p.code, r.status); }
  } else await call("POST", to, x);
  renewed(name);
}

const logo = (id: string) => `/api/v1/docker/store/${encodeURIComponent(id)}/logo`;

/** The picture as it is or will be, and the ways to another one. from is what a new container is made from. */
export function IconPick({ of, name, from, value, set }: { of?: T.DockerSeen; name: string; from?: string; value?: Chosen; set: (c?: Chosen) => void }) {
  const why = useGet<{ why?: string }>(of && !of.own_icon ? at(of.name, "/icon/why") : null).data?.why;
  const file = useRef<HTMLInputElement>(null), d = useDo(), [way, choose] = useState<"list" | "address">(), [over, drag] = useState(false), [address, type] = useState("");
  const take = (f?: File | null) => f && d.go(async () => set(await small(f))), id = !from || !from.includes("/") ? "" : from.startsWith("arknas/") ? from.slice(7) : from.replace("/", "."), own = of?.own_icon && value !== "usual", letter = <span class="app" aria-hidden="true">{name[0]?.toUpperCase() ?? "?"}</span>;
  const now = value && value !== "usual" ? "file" in value ? <img class="app" alt="" src={value.shown} /> : "program" in value ? <img class="app" alt="" src={logo(value.program)} /> : letter : value === "usual" ? id ? <img class="app" alt="" src={logo(id)} /> : letter : of?.icon ? <Picture of={of} /> : id ? <img class="app" alt="" src={logo(id)} /> : letter;
  return <div class={"iconpick" + (over ? " over" : "")} onDragOver={e => { e.preventDefault(); drag(true); }} onDragLeave={() => drag(false)} onDrop={e => { e.preventDefault(); drag(false); take(e.dataTransfer?.files[0]); }}>{now}
    <div><div class="row"><button type="button" disabled={d.busy} onClick={() => file.current?.click()}>Upload …</button><button type="button" onClick={() => choose("list")}>From the list …</button><button type="button" onClick={() => choose("address")}>From an address …</button>{value ? <button type="button" class="link" onClick={() => set(undefined)}>As it was</button> : own && <button type="button" class="link" onClick={() => set("usual")}>Use the usual one</button>}</div>
      <div class="small soft">{value === "usual" ? "The one that came with it is used again." : value && "address" in value ? <>Is loaded from <span class="mono">{value.address}</span> when you save.</> : own ? "You chose this one." : "PNG, JPEG, WebP, GIF or SVG. You can also drop a file here."}</div>{why && !value && <div class="small warn">The icon of its description isn't used: {sentence(why)}</div>}<Wrong error={d.error} /></div>
    <input ref={file} type="file" aria-label="Picture" accept="image/png,image/jpeg,image/gif,image/webp,image/svg+xml" hidden onChange={e => { take(e.currentTarget.files?.[0]); e.currentTarget.value = ""; }} />
    {way === "list" && <FromList close={() => choose(undefined)} take={program => { set({ program }); choose(undefined); }} />}
    {way === "address" && <Dialog title="Icon from an address" close={() => choose(undefined)} submit={() => { set({ address: address.trim() }); choose(undefined); }}><div class="stack"><Field label="Address" help="Of a PNG, JPEG or GIF file on the internet, or on this container's own port here. The server loads it once and keeps a copy. For an SVG file, save it and upload it."><Text type="url" value={address} set={type} required autofocus placeholder="https://" pattern="https?://.+" /></Field></div><footer><button type="button" onClick={() => choose(undefined)}>Cancel</button><button class="main" disabled={!address.trim()}>Take it</button></footer></Dialog>}</div>;
}

function FromList({ close, take }: { close: () => void; take: (id: string) => void }) {
  const g = useGet<T.AppstoreView>("/docker/store"), [q, seek] = useState(""), l = (g.data?.apps ?? []).filter(a => a.title.toLowerCase().includes(q.toLowerCase().trim()));
  return <Dialog title="Icon of a program in the list" close={close} cross><div class="stack"><input type="search" aria-label="Search" placeholder="Search" value={q} onInput={e => seek(e.currentTarget.value)} /><Wrong error={g.error} />
    <div class="icongrid">{l.map(a => <button type="button" key={a.id} class="quiet" onClick={() => take(a.id)}><img class="app" alt="" src={logo(a.id)} /><span class="small">{a.title}</span></button>)}</div>{g.data && !l.length && <p class="soft">Nothing in the list has that name.</p>}</div></Dialog>;
}

/** The same in a window, for every container, also those of a Compose group. */
export function IconDialog({ of, close, done }: { of: T.DockerSeen; close: () => void; done: () => void }) {
  const [x, set] = useState<Chosen>(), d = useDo();
  return <Dialog title={`Icon of ${of.name}`} close={close} submit={() => d.go(async () => { if (x) await saveIcon(of.name, x); done(); close(); })}><div class="stack"><IconPick of={of} name={of.name} from={of.from} value={x} set={set} /><Wrong error={d.error} /></div>
    <footer><button type="button" onClick={close}><Icon name="cross" size={14} thick={2.2} /> Cancel</button><button class="main" disabled={d.busy || !x}>Save</button></footer></Dialog>;
}
