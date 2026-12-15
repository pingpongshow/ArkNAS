// The page Config: saving how the server is set up, going back to that, and resetting it.
// None of this touches the files of shares.
import { useEffect, useState } from "preact/hooks";
import { bytes, call, capital, download, sentence, useGet, when } from "./api";
import { Folder } from "./fields";
import { Icon } from "./icons";
import type { Page } from "./main";
import { Restarting } from "./power";
import { useTrial } from "./trial";
import type * as T from "./types";
import { Card, Check, Dialog, Field, go, Link, Note, Sure, Tag, Text, useDo, Wrong } from "./ui";

/** Tells the bar on top to look again at once. */
const changed = () => dispatchEvent(new Event("ending"));

/** "4 users, 12 shares": what is there now. */
const list = (n: Record<string, number>) => {
  const all = ([["users", "user"], ["shares", "share"], ["containers", "container"], ["machines", "virtual machine"], ["scripts", "script"]] as const).filter(([k]) => n[k]).map(([k, w]) => `${n[k]} ${w}${n[k] === 1 ? "" : "s"}`);
  return all.join(", ");
};

/** only leaves what a new server can use: going back to a saved config. */
export function Config(p: Page & { only?: boolean }) {
  const g = useGet<T.ConfigView>(p.me.role === "admin" ? "/system/config" : null), trial = useTrial(), [box, open] = useState<"" | "save" | "use" | "undo" | "part">(""), [from, pick] = useState("");
  if (p.me.role !== "admin") return <Note>Only administrators can do this.</Note>;
  const v = g.data, end = p.path[1];
  if (!v) return <Wrong error={g.error} />;
  if (end === "reset" || end === "erase") return <End v={v} server={p.me.server ?? ""} erase={end === "erase"} me={p.me} again={g.again} />;
  if (p.only) return <><Note>Your files aren't in a config. Connect the disks that belong to it, and then use it.</Note><Use copy="" parts={v.parts} close={() => go("/tools/setup")} /></>;
  const last = v.last.at && +new Date(v.last.at) > 0 ? v.last.at : undefined;
  return <><Note><strong>Config is how your server is set up:</strong> users, shares, network, containers, machines, and which disk is where. It isn't your files. <Link to="/backup">Those are backed up on the page Backup</Link></Note>
    {v.undo && <Note kind="warn"><div class="evens"><span><strong>{sentence(v.undo.what)}</strong> This was done on {when(v.undo.made)}. Until {when(v.undo.until)} you can go back to how it was before.</span><button onClick={() => open("undo")}>Undo it …</button></div></Note>}
    <Card title="Save" icon="archive" right={v.copies.on ? <Tag kind={v.last.error ? "bad" : "good"}>{v.last.error ? "the last copy didn't work" : "copied by itself"}</Tag> : <Tag>only by hand</Tag>}><div class="stack">
      <div class="evens"><div><h3>To your computer</h3><p class="soft">One file with all settings. Keep it off the server, to restore onto a new stick.</p></div><button class="main" onClick={() => open("save")}>Download the config …</button></div>
      {v.stale && <Note>{v.copies.on ? "The newest copy is older than 30 days." : "No copy was made in the last 30 days."} It takes a minute.</Note>}
      <hr /><Copies v={v} set={g.set} last={last} /></div></Card>
    <Card title="Restore" icon="restart"><div class="stack">
      <div class="evens"><div><h3>From a file</h3><p class="soft">First you see what is different, and nothing changes. The present config is kept for 30 days, so that you can go back.</p></div><button disabled={trial?.on} onClick={() => { pick(""); open("use"); }}>Use a file …</button></div>
      {trial?.on && <Note>This isn't possible during the trial.</Note>}
      {v.list.length > 0 && <><hr /><h3>From the copies on this server</h3><Saved list={v.list} off={trial?.on} use={n => { pick(n); open("use"); }} /></>}</div></Card>
    <Card title="Reset and erase" icon="alert" wide><details class="danger"><summary>Show what can be reset</summary><div class="stack">
      <p>Your files stay in each of these. Disks are never emptied here. That is done at each disk on the page Main.</p>
      {trial?.on && <Note>This isn't possible during the trial. There, “Back to Unraid” is what you want.</Note>}
      <ul class="ends">
        <li><div><h3>Reset one part</h3><p>Only the settings of that part are as after installing, such as network or notifications. It can be undone for 30 days.</p></div><button class="danger" disabled={trial?.on} onClick={() => open("part")}>Choose a part …</button></li>
        <li><div><h3>Set up the array anew</h3><p>Resets the disk assignments. Files, settings and pools stay. Parity is rebuilt.</p></div><button onClick={() => go("/main")}>Open Main</button></li>
        <li><div><h3>Reset all settings</h3><p>Removes users, share settings, network, containers, VMs, schedules and keys. Array and pools stay. Can be undone for 30 days.</p></div><button class="danger" disabled={trial?.on} onClick={() => go("/tools/config/reset")}>Go on …</button></li>
        <li><div><h3>Erase everything</h3><p>All of that, and the layout too. The server starts as after installing. <strong>It can't be undone.</strong></p></div><button class="danger" disabled={trial?.on} onClick={() => go("/tools/config/erase")}>Go on …</button></li></ul></div></details></Card>
    {box === "save" && <Make close={() => { open(""); g.again(); }} />}{box === "use" && <Use copy={from} parts={v.parts} close={() => open("")} />}
    {box === "undo" && <Back u={v.undo!} close={() => open("")} />}{box === "part" && <Part v={v} me={p.me} close={() => open("")} />}</>;
}

function Copies({ v, set, last }: { v: T.ConfigView; set: (v: T.ConfigView) => void; last?: string }) {
  const [edit, open] = useState(false), c = v.copies, d = useDo();
  return <div class="evens"><div><h3>By itself</h3>{c.on ? <p class="soft">After changes, at most once a day, to <span class="mono">{c.folder}</span>. The last {c.keep} are kept. They are encrypted.{last && ` The last one was made on ${when(last)}.`}</p>
    : <p class="soft">The server can copy its config to a share or pool after each change, at most once a day. The copies are encrypted.</p>}<Wrong error={d.error} />{v.last.error && <Note kind="bad">{sentence(v.last.error)}</Note>}</div>
    <div class="row">{c.on && <button disabled={d.busy} onClick={() => d.go(async () => set(await call<T.ConfigView>("PUT", "/system/config/copies", { on: false })))}>Stop</button>}<button onClick={() => open(true)}>{c.on ? "Change …" : "Set it up …"}</button></div>
    {edit && <Copying c={c} close={() => open(false)} done={x => { set(x); open(false); }} />}</div>;
}

export function Copying({ c, close, done }: { c: T.Copies; close: () => void; done: (v: T.ConfigView) => void }) {
  const [folder, where] = useState(c.folder), [keep, many] = useState(c.keep || 30), [a, setA] = useState(""), [b, setB] = useState(""), [anew, change] = useState(!c.has_passphrase), d = useDo();
  const save = () => d.go(async () => {
    if (anew && a !== b) throw new Error("The two passphrases are different.");
    done(await call<T.ConfigView>("PUT", "/system/config/copies", { on: true, folder, keep, passphrase: anew ? a : undefined }));
  });
  return <Dialog title="Copy the config by itself" close={close} submit={save}><div class="stack"><Wrong error={d.error} />
    <Folder label="Folder" help="On a pool or in a share. It's best if a backup job takes it out of the house too." value={folder} set={where} of="backup" required />
    <Field label="Keep" help="Older copies are deleted."><span class="row"><input type="number" class="short" min={1} max={1000} value={keep} onInput={e => many(+e.currentTarget.value)} /> copies</span></Field>
    {c.has_passphrase && <Check on={anew} set={change} help="Copies that are there already keep the old one.">Choose another passphrase</Check>}
    {anew && <><Note>Store this passphrase off the server. It can't be shown again.</Note>
      <div class="two"><Field label="Passphrase" help="At least 10 characters."><Text type="password" value={a} set={setA} autocomplete="new-password" /></Field><Field label="Once more"><Text type="password" value={b} set={setB} autocomplete="new-password" /></Field></div></>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !folder || anew && (!a || !b)}>{d.busy ? "Makes the first copy …" : "Save and make the first copy"}</button></footer></div></Dialog>;
}

function Saved({ list, use, off }: { list: T.Copy[]; use: (name: string) => void; off?: boolean }) {
  const [all, show] = useState(false), seen = all ? list : list.slice(0, 5);
  return <><div class="over"><table><tbody>{seen.map(c => <tr key={c.name}><td><strong>{when(c.made)}</strong></td><td class="mono small soft">{c.name}</td><td class="num small">{bytes(c.bytes)}</td><td class="act"><button class="quiet" disabled={off} onClick={() => use(c.name)}>Look at it …</button></td></tr>)}</tbody></table></div>
    {list.length > 5 && <button type="button" class="link" onClick={() => show(!all)}>{all ? "Show fewer" : `Show all ${list.length}`}</button>}</>;
}

/** Downloads the config. then is called when it's on the computer. */
export function Make({ close, then }: { close: () => void; then?: () => void }) {
  const [lock, crypt] = useState(true), [a, setA] = useState(""), [b, setB] = useState(""), [password, set] = useState(""), [missing, miss] = useState(""), d = useDo();
  const end = () => { then?.(); close(); };
  const save = () => d.go(async () => {
    if (lock && a !== b) throw new Error("The two passphrases are different.");
    const without = (await download("/system/backup", { password, passphrase: lock ? a : undefined })).get("X-Without");
    if (without) miss(decodeURIComponent(without)); else end();
  });
  if (missing) return <Dialog title="The config is saved" close={end} submit={end}><Note kind="warn">It doesn't have the firmware settings and the security chip of these virtual machines, because their pool is closed or they are too large: {missing}. If the pool is closed, open it and download the config again.</Note><footer><button class="main">Close</button></footer></Dialog>;
  return <Dialog title="Download the config" close={close} submit={save}><div class="stack"><Wrong error={d.error} />
    <Check on={lock} set={crypt}>Encrypt it with a passphrase</Check>
    {lock ? <><p class="small soft">Nobody can open it without the passphrase, not even you. Don't keep it only on this server.</p><div class="two"><Field label="Passphrase for the file"><Text type="password" value={a} set={setA} autocomplete="new-password" /></Field><Field label="Once more"><Text type="password" value={b} set={setB} autocomplete="new-password" /></Field></div></>
      : <Note kind="warn">Passwords, keys, and what opens encrypted disks are in it. Whoever has the file could use them.</Note>}
    <Field label="Your password" help="The one you sign in with."><Text type="password" value={password} set={set} autocomplete="current-password" /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !password || lock && !a}>Download</button></footer></div></Dialog>;
}

function Use({ copy, parts, close }: { copy: string; parts: T.Part[]; close: () => void }) {
  const [file, choose] = useState<File>(), [passphrase, setPhrase] = useState(""), [ask, asks] = useState(!!copy), [password, set] = useState(""), [v, see] = useState<T.Restored>(), [gone, leave] = useState(false), [some, only] = useState(false), [keys, pick] = useState<string[]>([]), d = useDo();
  const send = (take: boolean, of = some ? keys : []) => d.go(async () => {
    if (!copy && file!.size > 8 << 20) throw new Error("This file is too large for a config.");
    try {
      const x = await call<T.Restored>("POST", "/system/restore", { password, passphrase: passphrase || undefined, ...(copy ? { copy } : { backup: await base64(file!) }), parts: of.length ? of : undefined, take });
      if (take) leave(true); else see(x);
    } catch (e) { if ((e as { code?: string }).code === "passphrase") asks(true); throw e; }
  });
  const take = (k: string, on: boolean) => { const next = on ? [...keys, k] : keys.filter(x => x !== k); pick(next); send(false, next); };
  if (gone) return <Restarting />;
  if (v) return <Dialog wide title="Use this config?" close={close} submit={() => send(true)}><div class="stack"><Wrong error={d.error} />
    <p>It's from <strong>{v.server}</strong>, made on {when(v.made)} with version {v.version}.</p>
    <div><h3>What is different from now</h3>{v.changes.length ? <ul>{v.changes.map(s => <li key={s}>{sentence(s)}</li>)}</ul> : <p class="soft">Nothing. It's the same as now.</p>}</div>
    <Field label="Take"><span class="row"><label class="check"><input type="radio" name="some" checked={!some} onChange={() => { only(false); send(false, []); }} /> Everything</label><label class="check"><input type="radio" name="some" checked={some} onChange={() => { only(true); send(false, keys); }} /> Only some parts</label></span></Field>
    {some && <div class="ticks">{parts.map(p => <Check key={p.key} on={keys.includes(p.key)} set={on => take(p.key, on)}>{p.name}</Check>)}</div>}
    {(!some || keys.length > 0) && <div><h3>This will happen</h3><ol>{v.steps.map(s => <li key={s}>{sentence(s)}</li>)}</ol></div>}
    <Note kind="warn"><p>If this config isn't your own, read this with care:</p><ul>{v.holds.map(s => <li key={s}>{sentence(s)}</li>)}</ul></Note>
    <footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={d.busy || some && !keys.length}>Use it and restart</button></footer></div></Dialog>;
  return <Dialog title="Restore the config" close={close} submit={() => send(false)}><div class="stack"><Wrong error={d.error} />
    {copy ? <p>The copy <span class="mono">{copy}</span></p> : <Field label="The file"><input type="file" accept=".arknas" onChange={e => { choose(e.currentTarget.files?.[0]); asks(false); d.clear(); }} /></Field>}
    {ask && <Field label="Its passphrase" help="The one that was chosen when it was made."><Text type="password" value={passphrase} set={setPhrase} autocomplete="off" /></Field>}
    <Field label="Your password" help="The one you sign in with now."><Text type="password" value={password} set={set} autocomplete="current-password" /></Field>
    <p class="small soft">Nothing changes yet. First you see what it would do.</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !copy && !file || !password}>Look at it</button></footer></div></Dialog>;
}

function Back({ u, close }: { u: T.Undo; close: () => void }) {
  const [password, set] = useState(""), [gone, leave] = useState(false), d = useDo();
  if (gone) return <Restarting />;
  return <Dialog title="Go back to the config from before?" close={close} submit={() => d.go(async () => { await call("POST", "/system/config/undo", { password }); leave(true); })}><div class="stack"><Wrong error={d.error} />
    <p>All settings are again as they were on {when(u.made)}, also the users and their passwords. What was set since then goes away. The present config is kept for 30 days, so this can be undone as well.</p>
    {u.without_firmware && <Note>The firmware settings of virtual machines were too large to be kept. They stay as they are.</Note>}
    <p>The array and the pools stay as they are. The server restarts.</p>
    <Field label="Your password"><Text type="password" value={password} set={set} autocomplete="current-password" /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={d.busy || !password}>Go back and restart</button></footer></div></Dialog>;
}

/** Password and, where it's needed, the code of the app. Sends what has to be reset. */
function useReset() {
  const [password, set] = useState(""), [code, type] = useState(""), [second, ask] = useState(false), d = useDo();
  const send = (x: Partial<T.Reset>) => d.go(async () => {
    try { await call<T.Ending>("POST", "/system/config/reset", { ...x, password, code: code || undefined }); changed(); } catch (e) { if ((e as { code?: string }).code === "second") ask(true); throw e; }
  });
  const fields = <><Field label="Your password"><Text type="password" value={password} set={set} autocomplete="current-password" /></Field>
    {second && <Field label="Code" help="From your authenticator app, or one of the codes for a lost phone."><Text value={code} set={type} inputMode="numeric" autocomplete="one-time-code" /></Field>}</>;
  return { fields, send, ready: !!password && !d.busy && (!second || !!code), error: d.error };
}

const Stops = ({ of }: { of: string[] }) => of.length ? <Note kind="bad"><strong>This can't be done now.</strong><ul>{of.map(s => <li key={s}>{sentence(s)}</li>)}</ul></Note> : null;

function Part({ v, close }: { v: T.ConfigView; me: T.Me; close: () => void }) {
  const [key, pick] = useState(""), r = useReset(), x = v.parts.find(p => p.key === key);
  return <Dialog wide title="Reset one part" close={close} submit={() => r.send({ what: "part", part: key }).then(ok => ok && close())}><div class="stack"><Stops of={v.stops} /><Wrong error={r.error} />
    <div class="ticks" role="radiogroup" aria-label="Part">{v.parts.filter(p => p.alone).map(p => <label class="check" key={p.key}><input type="radio" name="part" checked={key === p.key} onChange={() => pick(p.key)} /> {p.name}</label>)}</div>
    {x && <><Note kind="warn">{sentence(x.says ?? "")}</Note><p>Everything else stays as it is. The server restarts, and for 30 days you can undo this here.</p>{r.fields}</>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="danger" disabled={!x || !r.ready || v.stops.length > 0}>{x ? `Reset: ${x.name}` : "Reset"}</button></footer></div></Dialog>;
}

/** The page before all settings are reset, or everything is erased. */
function End({ v, erase, server, me, again }: { v: T.ConfigView; erase: boolean; server: string; me: T.Me; again: () => void }) {
  const [saved, took] = useState(false), [unsaved, without] = useState(false), [box, open] = useState(false), [name, type] = useState(""), [given, give] = useState<string[]>([]), [keys, know] = useState<Record<string, string>>({}), [wait, count] = useState(10), r = useReset(), a = useGet<T.Array>(erase ? "/array" : null);
  const stops = erase ? v.stops_erase : v.stops, here = list(v.counts), right = name.trim().toLowerCase() === server.toLowerCase(), safe = saved || unsaved, open_ = erase && v.encrypted.every(n => keys[n] || given.includes(n)), able = !stops.length && safe && right && r.ready && (!erase || open_);
  useEffect(() => { scrollTo(0, 0); }, []);
  useEffect(() => { if (able && wait > 0) { const t = setTimeout(() => count(wait - 1), 1000); return () => clearTimeout(t); } }, [able, wait]);
  useEffect(() => { const t = setInterval(again, 10000); return () => clearInterval(t); }, []);
  const yes = erase ? `Erase the config of ${server}` : `Reset all settings of ${server}`;
  return <form class="ending" onSubmit={e => { e.preventDefault(); if (able && !wait) r.send({ what: erase ? "everything" : "settings", name, unsaved: !saved, given_up: given, passphrases: Object.entries(keys).filter(([n]) => !given.includes(n)).map(([, k]) => k) }); }}>
    <Card title={erase ? "Erase everything" : "Reset all settings"} icon="alert"><div class="stack"><Stops of={stops} />
      <div class="fate"><section class="goes"><h3><Icon name="stop" size={17} /> Goes away</h3><ul>{here && <li><strong>{here}</strong>: their settings, not their files</li>}<li>Passwords, keys for programs, and the certificate</li><li>Network, sharing, firewall, VPN and notifications</li><li>Schedules, backup jobs and plugins</li>{erase && <><li><strong>Which disk is in which place,</strong> and what a rebuild needs to know</li>{v.encrypted.length > 0 && <li>Stored keys of encrypted disks</li>}<li>The copy of the config on the boot stick, and what could be undone</li></>}</ul></section>
        <section class="stays"><h3><Icon name="check" size={17} /> Stays</h3><ul><li><strong>All files on all disks</strong></li>{!erase && <li>The layout of array and pools</li>}<li>Copies of the config that you made</li><li>Folders of containers, and drives of virtual machines</li></ul></section></div>
      {erase ? <Note kind="bad"><strong>It can't be undone.</strong> The server starts as after installing. Whoever sets it up then needs the code on its own screen. Before you give the boot stick away, write it anew: old data can't be removed from flash memory for certain.</Note>
        : <Note kind="warn">For 30 days you can undo it on this page. The server starts with no users, and whoever opens its pages first sets it up.</Note>}</div></Card>
    {!stops.length && <><Card title="1. Save the config" icon="archive"><div class="stack">{saved ? <p class="good"><Icon name="check" size={17} /> You have it on your computer.</p> : <><p>With this file, everything can be brought back.</p><div class="row"><button type="button" class="main" onClick={() => open(true)}>Download the config …</button></div><Check on={unsaved} set={without}>I don't need it</Check></>}</div></Card>
      {erase && v.encrypted.length > 0 && <Card title="2. Encrypted disks" icon="lock"><div class="stack"><p>They stay encrypted and can't be read without the passphrase, which is checked now. Save the headers too: a damaged header can only be restored from that file.</p>
        <table class="vaults"><tbody>{v.encrypted.map(n => { const s = a.data?.slots.find(q => q.name === n); return <tr key={n}><td><strong>{capital(n)}</strong></td><td><Text type="password" aria-label={`Passphrase of ${n}`} placeholder="Passphrase" value={keys[n] ?? ""} set={k => know({ ...keys, [n]: k })} disabled={given.includes(n)} autocomplete="off" /></td><td>{s && <a href={"/api/v1/array/header/" + encodeURIComponent(n)}>Save its header</a>}</td><td><Check on={given.includes(n)} set={on => give(on ? [...given, n] : given.filter(x => x !== n))}>Give up its files</Check></td></tr>; })}</tbody></table>
        {v.encrypted.length > 1 && Object.values(keys).filter(Boolean).length === 1 && <button type="button" class="link" onClick={() => know(Object.fromEntries(v.encrypted.map(n => [n, Object.values(keys).find(Boolean)!])))}>Use the same passphrase for all</button>}</div></Card>}
      <Card title={`${erase && v.encrypted.length ? 3 : 2}. Agree`} icon="lock"><div class="stack"><Wrong error={r.error} />
        <Field label="Name of this server" help={<>Type <strong>{server}</strong>.</>}><Text value={name} set={type} autocomplete="off" /></Field>{r.fields}
        <p class="soft">After that you have a minute to stop it, here or on any other open page.</p>
        <div class="row"><button type="button" onClick={() => go("/tools/config")}>Cancel</button><button class="danger" disabled={!able || wait > 0}>{yes}{able && wait > 0 ? ` (${wait})` : ""}</button></div></div></Card></>}
    {stops.length > 0 && <div class="row"><button type="button" onClick={() => go("/tools/config")}>Back</button></div>}
    {box && <Make close={() => open(false)} then={() => took(true)} />}</form>;
}

/** On every page: something is reset in a moment, and can still be stopped. */
export function EndingBar({ me }: { me: T.Me }) {
  const g = useGet<T.Ending>("/system/ending", 5), x = g.data?.what ? g.data : undefined, [now, tick] = useState(Date.now()), [gone, leave] = useState(false), [sure, stop] = useState(false);
  useEffect(() => { addEventListener("ending", g.again); return () => removeEventListener("ending", g.again); }, []);
  const left = x ? Math.max(0, Math.ceil((+new Date(x.at) - now) / 1000)) : 0;
  useEffect(() => { if (!x) return; tick(Date.now()); const t = setInterval(() => tick(Date.now()), 500); return () => clearInterval(t); }, [x?.at]);
  useEffect(() => { if (x && left === 0) { const t = setTimeout(() => leave(true), 1500); return () => clearTimeout(t); } }, [left, x?.at]);
  if (gone && !g.data?.what && !g.error) return null;
  if (gone) return <Restarting />;
  if (!x) return null;
  return <div class="trying ends-now" role="alert"><div class="wrap"><span><strong>{x.what}</strong> begins in {left} {left === 1 ? "second" : "seconds"}. {x.by} asked for it. Then the server restarts.</span>
    {me.role === "admin" && <button onClick={() => stop(true)}>Stop it</button>}</div>
    {sure && <Stop close={() => stop(false)} done={() => { stop(false); g.again(); }} />}</div>;
}

/** Stops at once. It's only a window if that didn't work. */
function Stop({ close, done }: { close: () => void; done: () => void }) {
  const d = useDo();
  useEffect(() => { d.go(() => call("POST", "/system/config/stop")).then(ok => ok && done()); }, []);
  return d.error ? <Sure title="It wasn't stopped" yes="Try again" close={close} go={async () => { await call("POST", "/system/config/stop"); done(); }}><Wrong error={d.error} /></Sure> : null;
}

const base64 = (f: File) => new Promise<string>((yes, no) => { const r = new FileReader(); r.onload = () => yes((r.result as string).split(",")[1] ?? ""); r.onerror = () => no(new Error("The file can't be read.")); r.readAsDataURL(f); });
