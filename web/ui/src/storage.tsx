import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { ago, bytes, call, capital, degrees, sentence, span, useGet, when, lasting, spell } from "./api";
import { ArrayTable, type Do, guarded, kinds, poolState, PoolTable, type Turn, useTotal, useTraffic, type Wish } from "./drives";
import { Operation } from "./operation";
import { arrayActs, ArrayChanges, Fact, OneStorage, poolActs, PoolChanges, Used } from "./onestorage";
import { stateOf } from "./main";
import { ZFSPart } from "./zfs";
import type * as T from "./types";
import { Card, Check, Choice, type Choosable, Dialog, Field, Link, Meter, Note, Select, Tag, Text, useDo, Wrong } from "./ui";
import { Guests, Unready } from "./guests";
import { Plan } from "./plan";
import { Alerts } from "./dashboard";
import { word } from "./words";
import { DriveHistory } from "./history";
import { BootDrives } from "./bootdrives";

export function Main({ me, path, array, pools, again }: Page) {
  const drives = useGet<T.Drive[]>("/drives", 30), unlock = useGet<T.Unlocking>("/unlock", 10), mover = useGet<T.Mover>("/mover", 5);
  const [wish, plan] = useState<Wish>(), [box, open] = useState<"" | "pool" | "array" | "unlock">(path[0] === "unlock" ? "unlock" : ""), [look, at] = useState<T.Drive>(), [form, show] = useState<{ kind: string; slot?: T.Slot; pool?: T.Pool }>(), spin = useDo(), [stay, kept] = useState<Record<string, string>>({});
  const change = me.can.includes("storage:change"), flow = useTraffic(), [total, button] = useTotal();
  if (!array) return <p class="soft">Looking at the drives …</p>;
  const can = (c: string) => change && array.commands.includes(c);
  const health = (id?: string) => id ? drives.data?.find(d => d.id === id || d.id.endsWith(id) || id.endsWith(d.id)) : undefined;
  const turn: Turn = (ids, asleep) => spin.go(async () => { kept((await call<T.Spun>("POST", "/drives/spin", { drives: ids, asleep })).stay); for (const t of [0, 1500, 4000, 9000]) setTimeout(drives.again, t); });
  const discs = drives.data?.filter(d => d.kind === "hdd" && d.power) ?? [], label = (id: string) => { const d = drives.data?.find(x => x.id === id); return capital(d?.name ?? d?.device ?? id); };
  const done = () => { again(); drives.again(); unlock.again(); };
  const ds = array.slots.filter(s => !s.parity);
  const more: Choosable[] = !change ? [] : [
    can("array rescan") && ["Look for the disks again", () => plan({ title: "Look for the disks again", ask: { command: "array rescan" } })],
    can("array settle") && ["Look into the change that was cut short", () => plan({ title: "Look into the change", ask: { command: "array settle" } })],
    can("config new") && [array.state === "empty" ? "Set up an array …" : "Set up the array anew …", () => open("array")],
    can("config restore") && ["Back to the array's earlier layout …", () => plan({ title: "Back to the earlier layout", ask: { command: "config restore" } })],
    can("parity swap --stop") && array.alerts.some(a => a.text.includes("parity swap --stop")) && ["Give up copying parity …", () => plan({ title: "Give up copying parity", ask: { command: "parity swap --stop" } })], "-",
    can("key change") && ds.some(s => s.encrypted) && ["Change the passphrase …", () => show({ kind: "key change" })],
    can("lock") && ds.some(s => s.encrypted) && ["Lock the encrypted disks", () => plan({ title: "Lock the encrypted disks", ask: { command: "lock" } })],
  ];
  const boxes = <>
    {wish && <Plan {...wish} close={() => plan(undefined)} done={done} />}
    {box === "pool" && <NewPool close={() => open("")} plan={w => { open(""); plan(w); }} />}
    {box === "array" && <NewArray array={array} close={() => open("")} plan={w => { open(""); plan(w); }} />}
    {box === "unlock" && <Unlock ways={unlock.data?.ways ?? []} close={() => open("")} done={done} />}
    {look && <DriveBox turn={turn} d={drives.data?.find(x => x.id === look.id) ?? look} close={() => at(undefined)} change={change} plan={w => { at(undefined); plan(w); }} />}
    {form && <Form {...form} close={() => show(undefined)} plan={w => { show(undefined); plan(w); }} />}
  </>;
  const one = path[0] ?? "", ways = { d: health, plan, look: at, show, change, turn, flow, total };
  if (one === "array" && array.slots.length) {
    const parity = array.slots.length - ds.length, sum = (k: "room_bytes" | "used_bytes") => ds.reduce((n, s) => n + (s[k] ?? 0), 0), last = array.last_check, [kind, text] = stateOf(array, pools);
    return <><Wrong error={spin.error} /><OneStorage key="array" under="/main/array" path={path} name="Array" acts={change ? arrayActs(array, can, plan, show, () => open("array")) : []} changes={<ArrayChanges array={array} />}
      facts={<><Fact name="State"><span class={kind}>{text}</span></Fact><Fact name="Protection">{capital(guarded(parity))}</Fact><Fact name="Space used"><Used used={sum("used_bytes")} all={sum("room_bytes")} /></Fact><Fact name="Disks">{ds.length} for files, {parity} for parity</Fact><Fact name="Encryption">{ds.some(s => s.encrypted) ? ds.every(s => s.encrypted) ? "On" : "On some disks" : "Off"}</Fact>
        <Fact name="Parity last checked">{!last ? "Never" : <>{when(last.ended || last.began)}<div class={last.errors ? "bad" : "good"}>{last.errors ? `${last.errors} errors` : "no errors"}</div></>}</Fact></>}
      table={<ArrayTable {...ways} alone array={array} pools={pools} can={can} right={[button, []]} />} />{boxes}</>;
  }
  if (one.startsWith("pool:")) {
    const p = pools?.find(x => x.name === one.slice(5));
    if (!pools) return <p class="soft">Looking at the drives …</p>;
    if (p) {
      const [kind, text] = poolState[p.state] ?? ["", p.state], s = p.scrub?.ended ? p.scrub : undefined, under = "/main/pool:" + encodeURIComponent(p.name);
      return <><Wrong error={spin.error} /><OneStorage key={p.name} under={under} path={path} name={p.name} acts={change ? poolActs(p, plan, show) : []} changes={<PoolChanges pool={p} />}
        facts={<><Fact name="State"><span class={kind}>{capital(text)}</span>{p.work && <div class="soft">{sentence(p.work)}{p.work_percent !== undefined && ` ${p.work_percent}%`}</div>}</Fact><Fact name="Protection">{capital(p.profile && p.filesystem !== "xfs" ? kinds[p.profile] ?? p.profile : "no protection")}</Fact><Fact name="Space used"><Used used={p.used_bytes} all={p.bytes} /></Fact><Fact name="Filesystem">{({ zfs: "ZFS", btrfs: "Btrfs", xfs: "XFS" } as Record<string, string>)[p.filesystem] ?? p.filesystem}</Fact><Fact name="Encryption">{p.encrypted ? "On" : "Off"}</Fact>
          <Fact name="Folder">{p.mounted ? me.role === "admin" ? <Link to={"/tools/files#" + p.mounted}><span class="mono">{p.mounted}</span></Link> : <span class="mono">{p.mounted}</span> : "–"}</Fact><Fact name="Opens with the server">{p.open_at_start ? "Yes" : "No"}</Fact>
          {p.filesystem !== "xfs" && <Fact name="Files last checked">{!s ? "Never" : <>{when(s.ended)}<div class={s.lost ? "bad" : "good"}>{s.lost ? `${s.lost} damaged` : s.fixed_bytes ? `${bytes(s.fixed_bytes)} repaired` : "all right"}</div></>}</Fact>}</>}
        table={<PoolTable {...ways} alone pools={[p]} right={button} make={() => open("pool")} />} />{boxes}</>;
    }
  }
  return <>
    <h1 class="unseen">Storage</h1>
    {(one === "array" || one.startsWith("pool:")) && <Note kind="warn">This storage isn't there any more.</Note>}
    <Alerts array={array} again={done} change={change} />
    <Wrong error={spin.error} />
    {Object.keys(stay).length > 0 && <Note>{Object.entries(stay).map(([id, why]) => <div key={id}><strong>{label(id)}</strong> stays awake: {sentence(why)}</div>)}<p><button class="quiet" onClick={() => kept({})}>All right</button></p></Note>}
    {!!unlock.data?.waiting.length && <Note kind="warn"><strong>Encrypted storage is waiting for its key: {unlock.data.waiting.join(", ")}.</strong>{change && <p><button class="main" onClick={() => open("unlock")}>Unlock</button></p>}</Note>}
    {array.recovery && <Recover r={array.recovery} can={change} plan={plan} />}
    {mover.data?.now?.what && <Note>{mover.data.now.what === "plan" ? "The server is looking what would have to be moved between disks." : `Files are being moved between disks of the array. So far ${bytes(mover.data.now.bytes)} of ${bytes(mover.data.now.total)}.`} <Link to="/tools/shift">Show it</Link></Note>}
    {mover.data?.now && !mover.data.now.what && <Note>The mover is {mover.data.now.state === "waiting" ? `waiting: ${mover.data.now.why}.` : `moving files${mover.data.now.file ? `: ${mover.data.now.file}` : ""}.`} So far {mover.data.now.files} files, {bytes(mover.data.now.bytes)}.</Note>}
    {array.state === "empty" && !array.slots.length ? <Card title="Array">
      <p>Disks of different sizes protected by parity. Each disk keeps its own files and can spin down.</p>
      {can("config new") && <div class="row"><button class="main" onClick={() => open("array")}>Set up an array</button></div>}
    </Card> : <ArrayTable array={array} pools={pools} d={health} can={can} plan={plan} look={at} show={show} change={change} turn={turn} flow={flow} total={total} right={[<>{can("array start") && <button class="main" onClick={() => plan({ title: "Start the array", yes: "Start", ask: { command: "array start" } })}>Start the array</button>}{button}</>, change ? [can("disk add") && ["Add a disk to the array …", () => show({ kind: "add" })], ...more] : []]} />}
    {array.jobs.filter(j => !j.ended || j.problem).map(j => <Note key={j.what + j.disk} kind={j.problem ? "bad" : ""}><div class="row"><strong>{capital(j.what)}</strong><span class="mono small">{j.disk}</span><Meter part={j.percent} label={j.what} /><span class="num">{j.percent}%</span></div>{j.problem && sentence(j.problem)}</Note>)}
    {pools && <PoolTable pools={pools} d={health} plan={plan} look={at} show={show} change={change} turn={turn} flow={flow} total={total} right={button} make={() => open("pool")} />}
    <ZFSPart me={me} pools={pools} />
    <Unready change={change} />
    <Guests change={change} me={me} plan={plan} pool={() => open("pool")} />
    <BootDrives change={me.can.includes("system:change")} />
    {(change || me.can.includes("shares:change") || me.can.includes("system:change")) && <Operation me={me} array={array} pools={pools} can={can} plan={plan} turn={turn} spinning={spin.busy} mover={mover} discs={discs} more={more} />}
    {boxes}
  </>;
}

/** Everything the drive says about itself, with what it means. */
function Values({ d }: { d: T.Drive }) {
  const [on, show] = useState(false), g = useGet<T.Readings>(on ? `/drives/${encodeURIComponent(d.id)}/readings` : null), vs = g.data?.values ?? [], many = vs.some(v => v.value);
  return <details onToggle={e => show(e.currentTarget.open)}><summary>All readings</summary><Wrong error={g.error} />{g.data && (!vs.length ? <p class="soft">The drive tells nothing more, or it slept since the server was started.</p> : <><p class="small soft">As the drive told it {ago(g.data.read)}.{many && " Its own marks fall when something gets worse. Below the limit it counts as failed."}</p>
    <div class="over"><table class="values"><thead><tr><th>Reading</th><th class="n">Number</th>{many && <><th class="n">Mark</th><th class="n">Worst</th><th class="n">Limit</th></>}</tr></thead><tbody>{vs.map(v => <tr key={v.name + v.id}><td><strong>{capital(v.name)}</strong>{v.failed && <> <Tag kind={v.failed === "now" ? "bad" : "warn"}>{v.failed === "now" ? "failed" : "failed once"}</Tag></>}{v.says && <div class="small soft">{sentence(v.says)}</div>}</td><td class="n mono small">{v.raw}</td>{many && <><td class="n">{v.value || ""}</td><td class="n">{v.worst || ""}</td><td class="n">{v.threshold || ""}</td></>}</tr>)}</tbody></table></div></>)}</details>;
}

/** When one drive sleeps, and how hot it may get, if that differs from the others. */
function Own({ d }: { d: T.Drive }) {
  const g = useGet<T.Settings>("/array/settings"), go = useDo(), [saved, mark] = useState(false), c = g.data?.disks;
  if (!c) return null;
  const usual = c.too_hot[d.kind] ?? [45, 55], own = c.too_hot_of?.[d.id], hot = own ?? usual, rest = c.sleep_after?.[d.id];
  const put = (x: Partial<T.Care>) => { mark(false); g.set({ ...g.data!, disks: { ...c, ...x } }); }, without = <X,>(m: Record<string, X> | undefined) => Object.fromEntries(Object.entries(m ?? {}).filter(([k]) => k !== d.id)) as Record<string, X>;
  const save = () => go.go(async () => { g.set(await call<T.Settings>("PUT", "/array/settings", { disks: { sleep_after: c.sleep_after, too_hot_of: c.too_hot_of } })); mark(true); });
  return <details><summary>Settings for this drive{(own || rest !== undefined) && <> <Tag>its own</Tag></>}</summary><div class="stack"><Wrong error={go.error} /><div class="two">
    {d.kind === "hdd" && <Field label="Sleeps after"><Select value={rest === undefined ? "" : String(rest)} set={v => put({ sleep_after: { ...without(c.sleep_after), ...(v ? { [d.id]: +v } : {}) } })} of={[["", "as the others"], ["0", word("never")], ["15", "15 minutes"], ["30", "30 minutes"], ["60", "1 hour"], ["120", "2 hours"], ["300", "5 hours"]]} /></Field>}
    <div class="stack"><Check on={!!own} set={on => put({ too_hot_of: { ...without(c.too_hot_of), ...(on ? { [d.id]: [...usual] } : {}) } })} help={`Otherwise ${usual[0]} and ${usual[1]} °C, as for all of its kind.`}>Its own temperature limits</Check>
      {own && <div class="row">{["Too hot", "Far too hot"].map((n, i) => <Field key={n} label={n + ", °C"}><input type="number" class="short" min={30} max={110} value={hot[i]} onInput={e => { const v = +e.currentTarget.value || 0; put({ too_hot_of: { ...c.too_hot_of, [d.id]: hot.map((o, j) => j === i ? v : o) } }); }} /></Field>)}</div>}</div></div>
    <div class="row"><button type="button" disabled={go.busy} onClick={save}>Save these settings</button>{saved && <span class="good" role="status">Saved</span>}</div></div></details>;
}

function DriveBox({ d, close, change, plan, turn }: { turn: Turn; d: T.Drive; close: () => void; change: boolean; plan: Do }) {
  const row = (t: string, v: unknown, bad?: boolean) => v === undefined || v === "" ? null : <><dt>{t}</dt><dd class={bad ? "bad" : ""}>{String(v)}</dd></>;
  return <Dialog title={d.name ? capital(d.name) : "Drive"} close={close} wide>
    <p class="mono small">{d.id}</p>
    {d.alerts.map(a => <Note key={a.what} kind="warn"><strong>{sentence(a.text)}</strong> {sentence(a.do)}</Note>)}
    {d.trouble && <Note kind="warn">{sentence(d.trouble)}</Note>}
    <div class="two"><dl class="facts">{row("Kind", d.kind)}{row("Device", d.device)}{row("Now", d.power && d.since ? `${d.power} for ${lasting(d.since)}` : d.power)}{row("Temperature", d.celsius !== undefined ? degrees(d.celsius) : undefined)}{row("Switched on for", d.hours !== undefined ? span(d.hours * 3600) : undefined)}{row("Last read", when(d.read))}</dl>
      <dl class="facts">{row("Replaced sectors", d.sectors_replaced, d.sectors_replaced > 0)}{row("Unreadable sectors", d.sectors_unreadable, d.sectors_unreadable > 0)}{row("Errors it couldn't correct", d.errors_uncorrected, d.errors_uncorrected > 0)}{row("Transfer errors (cable)", d.transfer_errors, d.transfer_errors > 0)}{row("Worn", d.wear_percent !== undefined ? d.wear_percent + "%" : undefined, (d.wear_percent ?? 0) > 90)}</dl></div>
    {d.testing && <p>A {d.testing} test is running, {d.test_percent_left}% left.</p>}
    {d.tests.length > 0 && <><h3>Tests</h3><table><tbody>{d.tests.slice(-5).reverse().map(t => <tr key={t.began}><td>{when(t.ended || t.began)}</td><td>{t.kind}</td><td class={t.outcome === "passed" ? "good" : "warn"}>{t.outcome}</td><td class="small">{t.text}</td></tr>)}</tbody></table></>}
    {d.wakes.length > 0 && <><h3>Woken by</h3><table><tbody>{d.wakes.slice(-5).reverse().map(w => <tr key={w.time}><td>{when(w.time)}</td><td>{w.who ?? "unknown"}</td><td class="small soft">after {spell(w.slept_seconds)} of sleep</td></tr>)}</tbody></table></>}
    <Values d={d} />
    {!d.silent && <DriveHistory id={d.id} ssd={d.kind !== "hdd"} />}
    {change && !d.silent && <Own d={d} />}
    <footer>{change && d.kind === "hdd" && !d.silent && (d.power === "asleep" ? <button type="button" onClick={() => turn([d.id], false)}>Wake it</button> : <button type="button" onClick={() => turn([d.id], true)}>Let it sleep</button>)}{change && <><button type="button" onClick={() => plan({ title: "Short test", yes: "Start", ask: { command: "disk test", disk: d.id } })}>Short test</button><button type="button" onClick={() => plan({ title: "Long test", yes: "Start", ask: { command: "disk test", disk: d.id, test: "long" } })}>Long test</button></>}<button type="button" class="main" onClick={close}>Close</button></footer>
  </Dialog>;
}

function Unlock({ ways, close, done }: { ways: T.Way[]; close: () => void; done: () => void }) {
  const d = useDo(), [key, set] = useState(""), [pin, setPin] = useState("");
  const send = (body: object) => d.go(async () => { const r = await call<T.Unlocking>("POST", "/unlock", body); done(); if (!r.waiting.length) close(); else throw new Error(`Still locked: ${r.waiting.join(", ")}. ${(r.notes ?? []).map(sentence).join(" ")}`); });
  return <Dialog title="Unlock storage" close={close} submit={() => send({ key })}><div class="stack"><Wrong error={d.error} />
    <Field label="Passphrase" help="It's only kept in the server's memory, until the server is switched off."><Text type="password" value={key} set={set} autofocus autocomplete="off" /></Field>
    {ways.length > 0 && <div><p class="small">Or with {ways.map(w => w.name).join(", ")}:</p>{ways.some(w => w.pin) && <Field label="PIN"><Text type="password" class="short" value={pin} set={setPin} autocomplete="off" /></Field>}<p><button type="button" disabled={d.busy} onClick={() => send({ pin: pin || undefined })}>Use what is set up</button></p></div>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !key}>Unlock</button></footer></div></Dialog>;
}

function Recover({ r, can, plan }: { r: T.Recovery; can: boolean; plan: Do }) {
  return <Note kind="bad"><strong>{sentence(r.text)}</strong>
    <dl class="facts small">{r.safe.length > 0 && <><dt>Safe</dt><dd>{r.safe.join(", ")}</dd></>}{r.from_parity.length > 0 && <><dt>From parity</dt><dd>{r.from_parity.join(", ")}</dd></>}{r.doubtful.length > 0 && <><dt>Doubtful</dt><dd>{r.doubtful.join(", ")}</dd></>}</dl>
    <ol>{r.options.map(o => <li key={o.text}>{o.best && <Tag kind="good">best</Tag>} {sentence(o.text)} {can && o.command && <button type="button" onClick={() => plan({ title: capital(o.command!), ask: { ...o.args, command: o.command! } })}>Show what it does</button>}</li>)}</ol></Note>;
}

/** Chooses drives that aren't in use. What is on them is only lost if someone says so. */
export function Pick({ picked, set, one, least = 0 }: { picked: T.Disk[]; set: (d: T.Disk[]) => void; one?: boolean; least?: number }) {
  const d = useGet<T.Disk[]>("/disks");
  if (d.error) return <Wrong error={d.error} />;
  if (!d.data) return <p class="soft">Looking at the drives …</p>;
  const list = d.data.filter(x => !x.refuse?.some(r => /belongs to|in use|starts from it/.test(r)));
  if (!list.length) return <Note kind="warn">There is no drive that isn't in use.</Note>;
  return <div class="over"><table><tbody>{list.map(x => { const on = picked.some(p => p.serial === x.serial), no = !!x.refuse?.length || x.bytes < least; return <tr key={x.device}>
    <td><label class="check"><input type={one ? "radio" : "checkbox"} name="drive" checked={on} disabled={no} onChange={() => set(one ? [x] : on ? picked.filter(p => p.serial !== x.serial) : [...picked, x])} /><span><span class="mono small">{x.id || x.serial}</span><small>{x.holds.length ? "On it: " + x.holds.join(", ") : "Nothing is on it"}{x.refuse?.map(r => ". " + sentence(r))}{x.bytes < least && ". It's too small"}</small></span></label></td><td class="n">{bytes(x.bytes)}</td></tr>; })}</tbody></table></div>;
}

export const lost = (ds: T.Disk[]) => ds.filter(d => d.holds.length).map(d => d.serial);

function NewPool({ close, plan }: { close: () => void; plan: Do }) {
  const [name, setName] = useState(""), [fs, setFs] = useState("btrfs"), [profile, setProfile] = useState(""), [ds, pick] = useState<T.Disk[]>([]), [crypt, encrypt] = useState(false), [key, setKey] = useState(""), [again, setAgain] = useState("");
  const n = ds.length;
  const ways: [string, string][] = fs === "xfs" ? [] : fs === "btrfs" ? (n < 2 ? [["single", "No protection"]] : [["raid1", "Two copies of everything (raid1)"], ...(n > 2 ? [["raid1c3", "Three copies (raid1c3)"]] as [string, string][] : []), ...(n > 3 ? [["raid10", "Two copies, striped (raid10)"]] as [string, string][] : []), ["single", "No protection, all the space"]])
    : n < 2 ? [["single", "No protection"]] : [["mirror", "Mirror: every drive has everything"], ...(n > 2 ? [["raidz1", "RAIDZ1: one drive may fail"]] as [string, string][] : []), ...(n > 3 ? [["raidz2", "RAIDZ2: two drives may fail"]] as [string, string][] : []), ...(n > 4 ? [["raidz3", "RAIDZ3: three drives may fail"]] as [string, string][] : [])];
  const kind = ways.some(w => w[0] === profile) ? profile : ways[0]?.[0] ?? "";
  const ok = /^[a-z][a-z0-9_-]*$/.test(name) && n > 0 && (fs !== "xfs" || n === 1) && (!crypt || key.length > 7 && key === again);
  return <Dialog wide title="Make a pool" close={close} submit={() => plan({ title: `Make the pool ${name}`, yes: "Make it", ask: { command: "pool create", pool: name, fs, profile: kind && kind !== "single" || fs === "btrfs" ? kind || undefined : undefined, drives: ds.map(d => d.serial), erase_drives: lost(ds), ...(crypt ? { key } : {}) } })}><div class="stack">
    <p>Fast drives such as SSDs, as a cache or on their own.</p>
    <Field label="Name" help="Small letters, digits, - and _"><Text value={name} set={s => setName(s.toLowerCase())} autofocus placeholder="cache" /></Field>
    <fieldset><legend>Drives</legend><Pick picked={ds} set={pick} /></fieldset>
    <Choice label="Filesystem" value={fs} set={setFs} of={[["btrfs", "Btrfs", "Finds damaged files. Drives of different sizes can be added and removed later."], ["zfs", "ZFS", "Finds damaged files. Best for several equal drives that stay together."], ["xfs", "XFS", "For a single drive. Simple and fast, without checksums."]]} />
    {ways.length > 0 && n > 0 && <Field label="Protection"><Select value={kind} set={setProfile} of={ways} /></Field>}
    <Check on={crypt} set={encrypt} help="Needed after every start. All encrypted storage uses the same one.">Encrypt it</Check>
    {crypt && <div class="two"><Field label="Passphrase"><Text type="password" value={key} set={setKey} autocomplete="new-password" /></Field><Field label="Once more"><Text type="password" value={again} set={setAgain} autocomplete="new-password" /></Field></div>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={!ok}>Continue</button></footer></div></Dialog>;
}

function NewArray({ array, close, plan }: { array: T.Array; close: () => void; plan: Do }) {
  const d = useGet<T.Disk[]>("/disks");
  const [at, set] = useState<Record<string, string>>(() => Object.fromEntries(array.slots.map(s => [s.name, s.disk])));
  const free = d.data?.filter(x => !x.refuse?.length) ?? [], names = ["parity", "parity 2", ...Array.from({ length: Math.max(6, array.slots.length + 1) }, (_, i) => `disk ${i + 1}`)];
  const size = (s: string) => free.find(f => f.serial === s)?.bytes ?? array.slots.find(x => x.disk === s)?.bytes ?? 0, data = names.filter(n => n.startsWith("disk") && at[n]);
  const small = ["parity", "parity 2"].filter(p => at[p] && data.some(n => size(at[n]!) > size(at[p]!)));
  const places = names.filter(n => at[n]).map(n => { const f = free.find(x => x.serial === at[n]); return { slot: n, disk: at[n]!, ...(f?.holds.length ? { erase: f.serial } : {}) }; });
  return <Dialog wide title={array.state === "empty" ? "Set up an array" : "Set up the array anew"} close={close} submit={() => plan({ title: "Set up the array", yes: "Set it up", ask: { command: "config new", places } })}><div class="stack">
    <p>Parity must be the largest drive. One parity survives one failed drive, two survive two.</p>
    <Wrong error={d.error} />{!d.data && !d.error && <p class="soft">Looking at the drives …</p>}
    {d.data && <table><tbody>{names.map(n => <tr key={n}><td><strong>{capital(n)}</strong></td><td><Select aria-label={n} value={at[n] ?? ""} set={v => set({ ...at, [n]: v })} of={[["", word("none")], ...[...array.slots.filter(s => s.disk).map(s => [s.disk, `${s.disk} (now ${s.name}, ${bytes(s.bytes)})`] as [string, string]), ...free.map(f => [f.serial, `${f.id || f.serial} (${bytes(f.bytes)}${f.holds.length ? ", " + f.holds.join(", ") : ", empty"})`] as [string, string])].filter(([v]) => at[n] === v || !Object.values(at).includes(v))]} /></td></tr>)}</tbody></table>}
    {small.length > 0 && <Note kind="bad">A parity drive has to be at least as large as the largest data disk.</Note>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={!data.length || small.length > 0}>Continue</button></footer></div></Dialog>;
}

function Form({ kind, slot, pool, close, plan }: { kind: string; slot?: T.Slot; pool?: T.Pool; close: () => void; plan: Do }) {
  const [ds, pick] = useState<T.Disk[]>([]), [old, setOld] = useState(pool?.drives[0]?.id ?? ""), [fs, setFs] = useState("xfs"), [profile, setProfile] = useState(pool?.profile ?? ""), [key, setKey] = useState(""), [again, setAgain] = useState(""), [now, setNow] = useState("");
  const wish = useGet<T.Settings>(kind === "format" ? "/array/settings" : null);
  useEffect(() => { if (wish.data?.filesystem) setFs(wish.data.filesystem); }, [wish.data]);
  const one = ds[0], erase = one?.holds.length ? one.serial : undefined, p = pool?.name;
  const title = { add: "Add a disk to the array", replace: `Replace ${slot?.name}`, swap: `Replace ${slot?.name} with a larger one than parity`, format: `Prepare ${slot?.name} for files`, "pool add": `Add drives to ${p}`, "pool replace": `Replace a drive of ${p}`, "pool remove": `Remove a drive from ${p}`, "pool convert": `Change the protection of ${p}`, "pool encrypt": `Encrypt ${p}`, "disk encrypt": `Encrypt ${slot?.name}`, "key change": "A new passphrase for the array", "pool key": `A new passphrase for ${p}` }[kind] ?? kind;
  const drives = kind === "add" || kind === "replace" || kind === "swap" || kind === "pool add" || kind === "pool replace", single = kind !== "pool add";
  const ask = (): T.Ask => {
    switch (kind) {
      case "add": return { command: "disk add", disk: one!.serial, erase };
      case "replace": return { command: "disk replace", slot: slot!.name, disk: one!.serial, erase };
      case "swap": return { command: "parity swap", slot: slot!.name, disk: one!.serial, erase };
      case "format": return { command: "disk format", slot: slot!.name, fs, ...(fs.startsWith("luks") ? { key } : {}) };
      case "pool add": return { command: kind, pool: p, drives: ds.map(d => d.serial), erase_drives: lost(ds) };
      case "pool replace": return { command: kind, pool: p, old, drives: [one!.serial], erase_drives: lost(ds) };
      case "pool remove": return { command: kind, pool: p, old };
      case "pool convert": return { command: kind, pool: p, profile };
    }
    return kind === "disk encrypt" ? { command: kind, slot: slot!.name, key } : { command: kind, pool: p, key, ...(renew ? { key: now, new_key: key } : {}) };
  };
  const renew = kind === "key change" || kind === "pool key", secret = renew || kind === "pool encrypt" || kind === "disk encrypt" || kind === "format" && fs.startsWith("luks");
  return <Dialog wide={drives} title={title} close={close} submit={() => plan({ title, ask: ask() })}><div class="stack">
    {kind === "swap" && <p>The new drive becomes the parity disk, and the old parity disk takes the place of {slot?.name}. Parity is copied first. The array can't be used during that time.</p>}
    {(kind === "pool replace" || kind === "pool remove") && <Field label={kind === "pool remove" ? "Which one" : "The drive that leaves"}><Select value={old} set={setOld} of={[...pool!.drives.map(d => d.id), ...pool!.missing]} /></Field>}
    {drives && <fieldset><legend>{single ? "The new drive" : "Drives"}</legend><Pick one={single} picked={ds} set={pick} least={slot?.parity ? slot.bytes : 0} /></fieldset>}
    {kind === "format" && <Choice label="Filesystem" value={fs} set={setFs} of={[["xfs", "XFS", "The usual choice for the array."], ["btrfs", "Btrfs", "With checksums, so damaged files are noticed."], ["zfs", "ZFS", "With checksums, snapshots and compression. Uses more memory."], ["luks:xfs", "XFS, encrypted"], ["luks:btrfs", "Btrfs, encrypted"], ["luks:zfs", "ZFS, encrypted"]]} />}
    {kind === "pool convert" && <Field label="Protection"><Select value={profile} set={setProfile} of={[["single", "None, all the space"], ["raid1", "Two copies (raid1)"], ["raid1c3", "Three copies (raid1c3)"], ["raid10", "Two copies, striped (raid10)"]]} /></Field>}
    {renew && <Field label="Present passphrase"><Text type="password" value={now} set={setNow} autocomplete="off" autofocus /></Field>}
    {secret && <div class="two"><Field label={renew ? "New passphrase" : "Passphrase"} help="At least 8 characters. Without it the files are lost."><Text type="password" value={key} set={setKey} autocomplete="new-password" /></Field><Field label="Once more"><Text type="password" value={again} set={setAgain} autocomplete="new-password" /></Field></div>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={drives && !ds.length || secret && (key.length < 8 || key !== again || renew && !now)}>Continue</button></footer></div></Dialog>;
}
