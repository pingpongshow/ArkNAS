// Where backups go: drives, other servers, pools and clouds.
import { copy } from "./dockerparts";
import { useState } from "preact/hooks";
import type { Part } from "./backup";
import { bytes, call, capital, useGet } from "./api";
import { Pick } from "./backupjob";
import { cloudName, CloudFields } from "./backupcloud";
import { Folder } from "./fields";
import type * as T from "./types";
import { Card, Check, Dialog, Field, Note, Select, Tag, Text, useDo, useProof, Wrong } from "./ui";

/** Of each kind: its picture, its name, and what it's for. */
export const kinds: Record<string, [string, string, string]> = {
  drive: ["disk", "A USB drive", "One drive that you plug in now and then."],
  drives: ["disks", "Several USB drives", "For more than fits on one. Folders are spread over them, and each drive can be read on its own."],
  folder: ["folder", "A folder on this server", "On another pool or disk than the originals."],
  pool: ["tree", "A pool with ZFS", "Sends snapshots of datasets, and then only blocks that changed."],
  server: ["server", "Another server", "With ArkNAS or Linux, here or at a friend's."],
  cloud: ["globe", "A cloud", "Encrypted on this server, before anything is sent."],
};

/** Where a destination is, in a few words. */
export function placeSays(p: T.BackupPlaceSeen): string {
  switch (p.kind) {
    case "drive": return `USB drive, ${p.here ? "connected" : "not connected"}`;
    case "drives": return p.drives!.length === 1 ? "1 USB drive" : `${p.drives!.length} USB drives`;
    case "server": return `${p.user}@${p.host}:${p.path}`;
    case "pool": return `Pool ${p.path}`;
    case "cloud": return [cloudName(p.cloud), p.path].filter(Boolean).join(", ");
  }
  return p.path ?? "";
}

type Props = Part & { of?: T.BackupPlaceSeen; kind?: string; serial?: string; done: (id: string) => void; cancel: () => void };
const plain = ({ here, why, free_bytes, size_bytes, seen, spread, has_secret, ...p }: T.BackupPlaceSeen): T.BackupPlace => p;

export function PlaceEditor(p: Props) {
  const [kind, pick] = useState(p.of?.kind ?? (p.kind && kinds[p.kind] ? p.kind : ""));
  if (!kind) return <Card title="New destination" icon="arrive"><p>Where should backups go?</p><div class="cards">{Object.entries(kinds).map(([k, [icon, t, help]]) => <Pick key={k} icon={icon} title={t} set={() => pick(k)}>{help}</Pick>)}</div><div class="row end"><button type="button" onClick={p.cancel}>Cancel</button></div></Card>;
  return <Form {...p} kind={kind} back={p.of ? undefined : () => pick("")} />;
}

function Form({ v, set, of, kind, serial, done, cancel, back }: Props & { kind: string; back?: () => void }) {
  const given = serial ? v.drives.find(d => d.serial === serial) : undefined;
  const [x, put] = useState<T.BackupPlace>(() => of ? plain(of) : { id: "", name: given && !given.why ? given.label || given.model : "", kind, drives: given && !given.why && !given.locked ? [asDrive(given)] : undefined, ...(kind === "server" ? { user: "root", port: 22, path: "", host: "", internet: true } : kind === "cloud" ? { internet: true, encrypt: true } : {}) });
  const [named, own] = useState(!!of), [secret, hide] = useState<Record<string, string>>({}), [show, reveal] = useState(false), [whole, full] = useState(false), [fresh, made] = useState<T.BackupPlaceSeen>(), d = useDo(), used = v.jobs.filter(j => j.place === of?.id);
  const change = (y: Partial<T.BackupPlace>) => put(w => ({ ...w, ...y })), guess = (name: string) => { if (!named) change({ name }); };
  const ready = !!x.name.trim() && (kind === "drive" || kind === "drives" ? !!x.drives?.length : kind === "server" ? !!x.host && !!x.path && !!x.known : kind === "cloud" ? whole : !!x.path);
  const save = () => d.go(async () => {
    const { id } = await call<T.BackupMade>("PUT", "/backup/places", x);
    change({ id }); // if the rest fails, the next try is for the same one
    if (kind === "cloud" && (!of || Object.keys(secret).length)) {
      const w = await call<T.BackupView>("PUT", `/backup/places/${id}/secret`, { values: secret }), y = w.places.find(q => q.id === id);
      set(w);
      if (y?.encrypt && !y.key_saved) return made(y);
    }
    done(id);
  });
  return <form onSubmit={e => { e.preventDefault(); save(); }}><Card title={of ? of.name : kinds[kind]![1]} icon={kinds[kind]![0]}><div class="stack"><Wrong error={d.error} />
    <Field label="Name"><Text value={x.name} set={name => { own(true); change({ name }); }} placeholder={kind === "server" ? "Such as Server of my parents" : kind === "cloud" ? "Such as Cloud" : "Such as Blue drive"} required maxLength={80} autofocus={!of && kind !== "drive" && kind !== "drives"} /></Field>
    {(kind === "drive" || kind === "drives") && <Drives v={v} set={set} x={x} change={change} many={kind === "drives"} guess={guess} />}
    {kind === "folder" && <Folder label="Folder" help="Each job gets its own folder. Use another pool or disk than the originals." value={x.path ?? ""} set={path => change({ path })} of="backup" required />}
    {kind === "pool" && <Pools x={x} change={change} />}
    {kind === "server" && <Server x={x} change={change} of={of} />}
    {kind === "cloud" && <CloudFields x={x} change={change} secret={secret} hide={hide} of={of} full={full} />}
    {(kind === "server" || kind === "cloud") && <><Check on={!!x.internet} set={internet => change({ internet })} help="Then the limit for each month, the hours and the highest speed count for it.">It's reached through the internet</Check>
      {kind === "server" && <Check on={!!x.compress} set={compress => change({ compress })} help="Good for slow connections and documents. It's of no use for photos and films.">Compress while sending</Check>}</>}
    {of?.encrypt && <div class="field"><span>Key</span><div class="row">{of.key_saved ? <Tag kind="good">saved elsewhere</Tag> : <Tag kind="warn">not saved yet</Tag>}<button type="button" onClick={() => reveal(true)}>{of.key_saved ? "Show the key" : "Save the key"}</button></div></div>}
    {used.length > 0 && kind !== of?.kind && <Note kind="warn">{used.map(j => j.name).join(", ")}</Note>}
  </div></Card>
    <div class="save wizard"><button type="button" onClick={cancel}>Cancel</button>{back && <button type="button" onClick={back}>Another kind</button>}<span class="end" /><button class="main" disabled={d.busy || !ready}>{of ? "Save" : "Make this destination"}</button></div>
    {fresh && <Key of={fresh} close={() => done(fresh.id)} saved={key_saved => d.go(async () => { await call("PUT", "/backup/places", { ...plain(fresh), key_saved }); done(fresh.id); })} />}
    {show && of && <Key of={of} close={() => reveal(false)} saved={key_saved => { change({ key_saved }); d.go(async () => { await call("PUT", "/backup/places", { ...plain(of), key_saved }); set(await call<T.BackupView>("GET", "/backup")); }); reveal(false); }} />}</form>;
}

// ---- USB drives

const asDrive = (p: T.BackupPlugged): T.BackupDrive => ({ serial: p.serial, name: p.label || p.model, bytes: p.bytes, encrypted: p.locked || undefined });

export function Drives({ v, set, x, change, many, guess }: { v: T.BackupView; set: Part["set"]; x: T.BackupPlace; change: (y: Partial<T.BackupPlace>) => void; many: boolean; guess: (n: string) => void }) {
  const [wipe, prepare] = useState<T.BackupPlugged>(), [lock, unlock] = useState<T.BackupPlugged>(), mine = x.drives ?? [], taken = new Map(v.places.filter(p => p.id !== x.id).flatMap(p => (p.drives ?? []).map(d => [d.serial, p.name] as const)));
  const take = (d: T.BackupDrive, saved?: boolean) => { change({ drives: many ? [...mine.filter(m => m.serial !== d.serial), d] : [d], ...(d.encrypted ? { encrypt: true, key_saved: saved ?? false } : many ? {} : { encrypt: false, key_saved: false }) }); if (!many) guess(d.name ?? ""); };
  const drop = (serial: string) => { const rest = mine.filter(m => m.serial !== serial); change({ drives: rest, encrypt: rest.some(m => m.encrypted) }); };
  const away = mine.filter(m => !v.drives.some(p => p.serial === m.serial));
  return <div class="field" role="group" aria-label={many ? "Drives" : "Drive"}><span>{many ? "Drives" : "Drive"}</span><div class="picklist drives">
    {v.drives.map(p => { const on = mine.some(m => m.serial === p.serial), other = taken.get(p.serial); return <div class="pickline" key={p.serial}>
      <Check on={on} disabled={!!p.why || !!other && !on} set={b => b ? p.locked && !p.ours ? unlock(p) : take(asDrive(p), p.locked ? x.key_saved : undefined) : drop(p.serial)} help={<>{[p.label && p.model, bytes(p.bytes), p.free_bytes ? `${bytes(p.free_bytes)} free` : ""].filter(Boolean).join(", ")}{p.locked && " · encrypted"}{other && <> · <span class="warn">{`used by ${other}`}</span></>}{p.why && <> · <span class="warn">{p.why}</span></>}{on && p.risk && <><br /><span class="warn">{p.risk}</span></>}</>}>{p.label || p.model}</Check>
      {!other && !on && <button type="button" class="quiet" onClick={() => prepare(p)}>Erase and prepare …</button>}{many && on && <input type="text" class="short" aria-label={`Name of ${p.label || p.model}`} value={mine.find(m => m.serial === p.serial)!.name} maxLength={80} onInput={e => change({ drives: mine.map(m => m.serial === p.serial ? { ...m, name: e.currentTarget.value } : m) })} />}</div>; })}
    {away.map(m => <div class="pickline" key={m.serial}><Check on set={() => drop(m.serial)} help={`${bytes(m.bytes)}, not connected now`}>{m.name ?? m.serial}</Check></div>)}
    {!v.drives.length && !away.length && <p>Plug in the drive now. It appears here after a moment.</p>}
    <p class="small soft">{many ? "Each drive has whole folders on it, with their names. If one drive is lost, the others are still complete." : "Files that are on the drive already stay. Backups get a folder of their own."}</p>
    {wipe && <Prepare of={wipe} close={() => prepare(undefined)} done={(d, saved) => { prepare(undefined); take(d, saved); call<T.BackupView>("GET", "/backup").then(set, () => {}); }} />}
    {lock && <Unlock of={lock} close={() => unlock(undefined)} done={w => { set(w); take(asDrive(lock), true); unlock(undefined); }} />}
  </div></div>;
}

function Prepare({ of, close, done }: { of: T.BackupPlugged; close: () => void; done: (d: T.BackupDrive, saved: boolean) => void }) {
  const [label, name] = useState(of.label && of.label.length <= 12 ? of.label : "Backup"), [typed, type] = useState(""), [encrypt, lock] = useState(false), [made, show] = useState<T.BackupPrepared>(), [saved, mark] = useState(false), d = useDo();
  if (made?.key) return <Dialog title="Save this key now" close={() => {}} submit={() => done(made.drive, true)}><div class="stack"><KeyBox keys={{ [made.drive.name ?? ""]: made.key }} /><Check on={saved} set={mark}>I have saved it somewhere else than on this server</Check><footer><button class="main" disabled={!saved}>Go on</button></footer></div></Dialog>;
  return <Dialog title={`Erase ${of.model}?`} close={close} submit={() => d.go(async () => { const m = await call<T.BackupPrepared>("POST", "/backup/drives/prepare", { serial: of.serial, model: typed, label, encrypt }); if (m.key) show(m); else done(m.drive, false); })}><div class="stack"><Wrong error={d.error} />
    <Note kind="bad">Everything on this drive is lost: {bytes(of.bytes)}, {of.label ? `“${of.label}”` : "without a name"}, serial number {of.serial}.</Note>
    <Field label="New name of the drive" help="At most 12 letters or numbers."><Text value={label} set={name} maxLength={12} required class="short" /></Field>
    <Check on={encrypt} set={lock} help="Nobody who finds the drive can read it. You need the key if this server is lost.">Encrypt it</Check>
    <Field label={`Type ${of.model} to erase it`}><Text value={typed} set={type} required autocomplete="off" /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={d.busy || typed.trim() !== of.model.trim() || !label.trim()}>{d.busy ? "Is being prepared …" : "Erase and prepare"}</button></footer></div></Dialog>;
}

function Unlock({ of, close, done }: { of: T.BackupPlugged; close: () => void; done: (v: T.BackupView) => void }) {
  const [key, type] = useState(""), d = useDo();
  return <Dialog title={`Key of ${of.label || of.model}`} close={close} submit={() => d.go(async () => done(await call<T.BackupView>("POST", "/backup/drives/key", { serial: of.serial, key })))}><div class="stack"><Wrong error={d.error} /><p>This drive is encrypted. With its key, backups open and close it by themselves.</p><Field label="Key"><Text class="mono" value={key} set={type} required autofocus autocomplete="off" /></Field><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !key.trim()}>Try it</button></footer></div></Dialog>;
}

// ---- keys

/** A key, with ways to take it away from here. */
export function KeyBox({ keys }: { keys: Record<string, string> }) {
  const all = Object.entries(keys), text = all.map(([n, k]) => `${n}: ${k}`).join("\n"), [copied, mark] = useState(false);
  const keep = () => { const a = document.createElement("a"); a.href = URL.createObjectURL(new Blob([`ArkNAS backup key\n\n${text}\n`], { type: "text/plain" })); a.download = "backup-key.txt"; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000); };
  return <><p>Without it the backup can't be read if this server is lost. Store it in your password manager.</p>
    {all.map(([n, k]) => <div key={n}><div class="small soft">{n}</div><div class="mono keybox">{k}</div></div>)}
    <div class="row"><button type="button" onClick={() => copy(text).then(mark)}>{copied ? "Copied" : "Copy"}</button><button type="button" onClick={keep}>Save as a file</button></div></>;
}

function Key({ of, close, saved }: { of: T.BackupPlaceSeen; close: () => void; saved: (b: boolean) => void }) {
  const [keys, show] = useState<Record<string, string>>(), [on, mark] = useState(!!of.key_saved), d = useDo(), [ask, proof] = useProof();
  const get = () => d.go(async () => show((await proof(own => call<T.BackupKeys>("POST", `/backup/places/${of.id}/key`, { own_password: own ?? "" }))).keys));
  return <><Dialog title={`Key of ${of.name}`} close={close} submit={() => keys ? saved(on) : get()}><div class="stack"><Wrong error={d.error} />
    {keys ? <><KeyBox keys={keys} /><Check on={on} set={mark}>I have saved it somewhere else than on this server</Check></> : <p>The key opens the whole backup, so make sure that nobody else sees your screen.</p>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !!keys && !on}>{keys ? "Done" : "Show it"}</button></footer></div></Dialog>{ask}</>;
}

// ---- pools

function Pools({ x, change }: { x: T.BackupPlace; change: (y: Partial<T.BackupPlace>) => void }) {
  const z = useGet<T.ZFSView>("/zfs"), sets = (z.data?.datasets ?? []).filter(s => !s.volume && !s.system && !s.locked && s.name.split("/").length <= 2);
  return <><Wrong error={z.error} />{z.data && !sets.length ? <Note kind="warn">There is no pool with ZFS.</Note> : <Field label="Pool or dataset" help="Each job gets its own dataset. Copies are read-only and not shared. Encrypted data stays encrypted."><Select value={x.path ?? ""} set={path => change({ path })} of={[["", "Choose one"], ...sets.map((s): [string, string] => [s.name, `${s.name}, ${bytes(s.free_bytes)} free`])]} /></Field>}</>;
}

// ---- another server

function Server({ x, change, of }: { x: T.BackupPlace; change: (y: Partial<T.BackupPlace>) => void; of?: T.BackupPlaceSeen }) {
  const [seen, look] = useState<T.BackupServerSeen>(), [password, type] = useState(""), [by, way] = useState("password"), d = useDo();
  const edit = (y: Partial<T.BackupPlace>) => { look(undefined); change(y); };
  const test = (known?: string, word?: string) => d.go(async () => { const s = await call<T.BackupServerSeen>("POST", "/backup/server", { place: { ...x, known: known ?? x.known }, password: word }); look(s); type(""); if (known) change({ known }); });
  const sure = !!x.known && (!seen || seen.known === x.known);
  return <>
    <Field label="Address" help="A name or IP address. Outside your network, use a VPN between the servers."><Text value={x.host ?? ""} set={host => edit({ host: host.trim(), known: of?.host === host.trim() ? of.known : undefined })} placeholder="backup.example.org" required /></Field>
    <Field label="Port of SSH"><input type="number" class="short" min={1} max={65535} required value={x.port ?? 22} onInput={e => edit({ port: +e.currentTarget.value })} /></Field>
    <Field label="User there" help="With root, owners and permissions are kept. With another user they're stored alongside and restored."><Text class="short" value={x.user ?? ""} set={user => edit({ user: user.trim() })} required /></Field>
    <Field label="Folder there" help="The whole path. On ArkNAS it begins with /mnt/user/ and the name of a share."><Text class="mono" value={x.path ?? ""} set={path => edit({ path })} placeholder="/mnt/user/backups" required /></Field>
    <div class="field"><span>Connection</span><div class="stack"><Wrong error={d.error} />
      {!seen && <div class="row"><button type="button" disabled={d.busy || !x.host || !x.path} onClick={() => test()}>{d.busy ? "Connects …" : "Test the connection"}</button>{sure && <Tag kind="good">its key is confirmed</Tag>}</div>}
      {seen && !sure && <Note><strong>Is this the right server?</strong><p>It says that its key is:</p><p class="mono wraps">{seen.fingerprint}</p><p class="small soft">You see the same on that server with the command <span class="mono">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</span>. Once you confirm it, no other server can take its place.</p><button type="button" class="main" disabled={d.busy} onClick={() => test(seen.known)}>Yes, that's it</button></Note>}
      {seen && sure && !seen.in && <div class="sub"><p>That server doesn't let this one in yet.</p><div class="chips" role="radiogroup">{[["password", "With its password"], ["key", "By hand"]].map(([k, t]) => <label key={k} class={by === k ? "on" : ""}><input type="radio" name="way" checked={by === k} onChange={() => way(k!)} />{t}</label>)}</div>
        {by === "password" ? <><p class="small soft">The password is used once, to add this server's key there. It isn't kept.</p><div class="row"><input type="password" class="short" autocomplete="off" aria-label={`Password of ${x.user} there`} placeholder="Password" value={password} onInput={e => type(e.currentTarget.value)} onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); if (password) test(x.known, password); } }} /><button type="button" disabled={d.busy || !password} onClick={() => test(x.known, password)}>Let this server in</button></div></>
          : <><p class="small soft">Add this line there to the file <span class="mono">.ssh/authorized_keys</span> of the user. On ArkNAS: Settings, Management access.</p><pre class="mono small wrapline">{seen.our_key}</pre><button type="button" disabled={d.busy} onClick={() => test()}>Test again</button></>}</div>}
      {seen?.in && <Note kind={seen.why ? "warn" : "good"}>{seen.why ? capital(seen.why) : <>It works.{!!seen.free_bytes && ` There is room for ${bytes(seen.free_bytes)}.`}</>} <button type="button" class="link" disabled={d.busy} onClick={() => test()}>Test again</button></Note>}
    </div></div></>;
}
