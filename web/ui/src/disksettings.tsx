// Everything about disks, the array and pools that counts for all of them.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { bytes, call, capital, degrees, useGet } from "./api";
import { type Care, MoverPart, Num, ParityPart, ScrubPart, TestPart, Together, TrimPart, useCare } from "./care";
import type * as T from "./types";
import { Card, Check, Field, Link, Note, SaveBar, Select, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const parts = [["start", "Start and stop"], ["sleep", "Sleep"], ["limits", "Heat and space"], ["health", "Health"], ["parity", "Parity check"], ["pools", "Pools"], ["mover", "Mover"], ["expert", "For experts"]] as const;
/** In which part a group of settings is, for the line that says what isn't saved. */
const named: Partial<Record<keyof T.Settings, string>> = { autostart: "Start and stop", writes: "Start and stop", filesystem: "Start and stop", disks: "Disks", parity_check: "Parity check", pools: "Pools", mover: "Mover", expert: "For experts" };

export function DiskSettings({ me, array }: Page) {
  const c = useCare(), drives = useGet<T.Drive[]>("/drives"), [at, see] = useState<string>("start"), change = me.can.includes("storage:change");
  useEffect(() => {
    const o = new IntersectionObserver(es => { const e = es.filter(e => e.isIntersecting).sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)[0]; if (e) see(e.target.id); }, { rootMargin: "-70px 0px -60% 0px" });
    parts.forEach(([id]) => { const e = document.getElementById(id); if (e) o.observe(e); });
    return () => o.disconnect();
  }, [!!c.x]);
  if (!c.x) return <Wrong error={c.error} />;
  const p: Care = { x: c.x, put: c.put }, ds = drives.data ?? [];
  const jump = (id: string) => document.getElementById(id)?.scrollIntoView({ block: "start", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  return <div class="chapters"><nav aria-label="On this page"><ul>{parts.map(([id, n]) => <li key={id}><button type="button" aria-current={at === id || undefined} onClick={() => jump(id)}>{n}</button></li>)}</ul></nav>
    <div><fieldset disabled={!change}>
      <section id="start"><Card title="Start and stop" icon="power"><Start {...p} /></Card></section>
      <section id="sleep"><Card title="Sleep" icon="moon"><div class="stack"><Sleeping {...p} /><Together x={c.x.disks} put={groups => c.put({ disks: { groups } })} /></div></Card></section>
      <section id="limits"><Card title="Heat and space" icon="gauge"><Limits {...p} drives={ds} slots={array?.slots ?? []} /></Card></section>
      <section id="health"><Card title="Health" icon="heart"><Health {...p} drives={ds} change={change} again={drives.again} /></Card></section>
      <section id="parity"><Card title="Parity check" icon="shield" right={<Link class="small" to="/settings/schedules">All schedules</Link>}><ParityPart {...p} /></Card></section>
      <section id="pools"><Card title="Pools" icon="disks"><Pools {...p} /></Card></section>
      <section id="mover"><Card title="Mover" icon="move"><MoverPart {...p} /></Card></section>
      <section id="expert"><Card title="For experts" icon="tools"><Expert {...p} drives={ds} /></Card></section></fieldset>
      {change && <SaveBar changes={[...new Set(c.changed.map(k => named[k] ?? k))]} busy={c.busy} error={c.error} saved={c.saved} save={c.save} undo={c.undo} />}</div></div>;
}

const Start = ({ x, put }: Care) => <div class="stack"><Check on={x.autostart} set={autostart => put({ autostart })} help="Only if all disks are there. Otherwise it waits for you.">Start the array when the server starts</Check>
  <Field label="Filesystem for new disks" help="It's only a suggestion. You can choose another one for each disk."><Select value={x.filesystem} set={filesystem => put({ filesystem })} of={[["xfs", "XFS"], ["btrfs", "Btrfs"], ["zfs", "ZFS"], ["luks:xfs", "XFS, encrypted"], ["luks:btrfs", "Btrfs, encrypted"], ["luks:zfs", "ZFS, encrypted"]]} /></Field>
  <Field label="Writing to the array" help="Fast writes (reconstruct write) are up to 3× faster for large files, but every disk spins."><Select value={x.writes} set={writes => put({ writes })} of={[["usual", "Only wake the disks that are needed"], ["awake", "Fast while all disks are awake anyway"], ["fast", "Always fast"]]} /></Field></div>;

const Sleeping = ({ x, put }: Care) => <Field label="Hard disks sleep after" help={<>Without being read or written. A single disk can have its own time: click on it on the page <Link to="/main">Main</Link>.</>}><Select value={String(x.disks.sleep_after_minutes)} set={v => put({ disks: { sleep_after_minutes: +v } })} of={[["0", word("never")], ["15", "15 minutes"], ["30", "30 minutes"], ["45", "45 minutes"], ["60", "1 hour"], ["120", "2 hours"], ["180", "3 hours"], ["300", "5 hours"], ["540", "9 hours"]]} /></Field>;

function Limits({ x, put, drives, slots }: Care & { drives: T.Drive[]; slots: T.Slot[] }) {
  const d = x.disks, own = d.full_of ?? {}, left = slots.filter(s => !s.parity && s.disk && !own[s.disk]), name = (id: string) => { const s = slots.find(s => s.disk === id); return s ? capital(s.name) : id; };
  const set = (id: string, l?: number[]) => { const next = { ...own }; if (l) next[id] = l; else delete next[id]; put({ disks: { full_of: next } }); };
  return <div class="stack"><p class="soft">You get a message when a drive is hotter or fuller than this. Single drives can have limits of their own.</p>
    <div class="over"><table class="limits"><thead><tr><th>How hot</th><th>Too hot, °C</th><th>Far too hot, °C</th><th>Now</th></tr></thead><tbody>{([["hdd", "Hard disks"], ["ssd", "SSDs"], ["nvme", "NVMe"]] as const).map(([k, n]) => {
      const l = d.too_hot[k] ?? [0, 0], to = (i: number, v: number) => put({ disks: { too_hot: { ...d.too_hot, [k]: l.map((o, j) => j === i ? v : o) } } }), ts = drives.filter(y => y.kind === k && y.celsius).map(y => y.celsius!);
      return <tr key={k}><td><strong>{n}</strong></td>{[0, 1].map(i => <td key={i}><Num value={l[i]!} min={30} max={110} set={v => to(i, v)} aria-label={`${n}, ${i ? "far too hot" : "too hot"}`} /></td>)}<td class="soft small">{ts.length ? <>the hottest has {degrees(Math.max(...ts))}</> : "no reading"}</td></tr>; })}</tbody></table></div>
    <div class="over"><table class="limits"><thead><tr><th>How full</th><th>Nearly full, %</th><th>Far too full, %</th><th /></tr></thead><tbody>
      <tr><td><strong>Disks of the array</strong></td><td><Num value={d.full_percent} min={0} max={100} set={full_percent => put({ disks: { full_percent } })} aria-label="Disks of the array, nearly full" /></td><td><Num value={d.urgent_percent} min={0} max={100} set={urgent_percent => put({ disks: { urgent_percent } })} aria-label="Disks of the array, far too full" /></td><td class="soft small">0 gives no message</td></tr>
      {Object.entries(own).map(([id, l]) => <tr key={id}><td class="sub">{name(id)}</td>{[0, 1].map(i => <td key={i}><Num value={l[i] ?? 0} min={0} max={100} set={v => set(id, l.map((o, j) => j === i ? v : o))} aria-label={`${name(id)}, ${i ? "far too full" : "nearly full"}`} /></td>)}<td><button type="button" class="quiet" onClick={() => set(id)}>As the others</button></td></tr>)}
      <tr><td><strong>Pools</strong></td><td><Num value={x.pools.full_percent} min={1} max={100} set={full_percent => put({ pools: { full_percent } })} aria-label="Pools, nearly full" /></td><td><Num value={x.pools.urgent_percent} min={1} max={100} set={urgent_percent => put({ pools: { urgent_percent } })} aria-label="Pools, far too full" /></td><td /></tr></tbody></table></div>
    {left.length > 0 && <Field label="Own limits for one disk" help="Such as for a disk that may be filled to the top because nothing is added to it."><Select value="" set={id => id && set(id, [d.full_percent, d.urgent_percent])} of={[["", "choose a disk …"], ...left.map((s): [string, string] => [s.disk!, `${capital(s.name)}${s.room_bytes ? `, ${bytes(s.room_bytes)}` : ""}`])]} /></Field>}</div>;
}

const signs: [string, string, string][] = [
  ["replaced", "Replaced sectors", "The drive found bad places and uses others instead. A few are no harm. If they grow, it's wearing out."],
  ["pending", "Unreadable sectors", "Data that the drive can't read at the moment. Parity or a second copy can repair it."],
  ["lost", "Data that was lost", "The drive itself says that something couldn't be corrected."],
  ["slow", "Commands that took too long", "At least five new ones. Often a cable or the power is the cause."],
  ["cable", "Damaged transfers", "Between drive and server. Nearly always the cable."],
  ["test", "A health test that failed", "The drive tested itself and found a place that it can't read."]];

function Health({ x, put, drives, change, again }: Care & { drives: T.Drive[]; change: boolean; again: () => void }) {
  const quiet = x.disks.quiet_signs ?? [], also = x.disks.more_signs ?? [], [n, type] = useState(""), d = useDo();
  const worn = drives.filter(y => y.alerts?.some(a => ["sectors", "cable", "slow", "mark"].includes(a.what)));
  const add = () => { const v = Math.round(+n); if (v > 0 && v < 256 && !also.includes(v)) put({ disks: { more_signs: [...also, v].sort((a, b) => a - b) } }); type(""); };
  return <div class="stack"><TestPart x={x} put={put} />
    <h3>Which signs of wear give a message</h3>
    <p class="soft">Only when a value has grown. A drive reporting failure is always notified.</p>
    <div class="ticks">{signs.map(([k, t, help]) => <Check key={k} on={!quiet.includes(k)} set={on => put({ disks: { quiet_signs: on ? quiet.filter(q => q !== k) : [...quiet, k] } })} help={help}>{t}</Check>)}</div>
    {worn.length > 0 && change && <Note kind="warn"><strong>There are signs of wear now</strong><ul>{worn.map(y => <li key={y.id}><div class="row"><span>{capital(y.name ?? y.device)}: {y.alerts!.map(a => a.text).join(", ")}</span><button type="button" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", `/drives/${encodeURIComponent(y.id)}/accept`); again(); })}>I know about these</button></div></li>)}</ul><p class="small">Then you only hear about it again when there are more.</p><Wrong error={d.error} /></Note>}
    <details open={also.length > 0}><summary>More numbers to watch{also.length > 0 && `: ${also.join(", ")}`}</summary><div class="stack"><p class="soft small">SATA drives give many numbers about themselves, each with a number of its own, such as 22 for the helium of some large drives or 10 for a motor that didn't start at once. They're under “All readings” of each drive on the page Main. You get a message when one that you choose grows.</p>
      <div class="chips">{also.map(a => <button key={a} type="button" onClick={() => put({ disks: { more_signs: also.filter(b => b !== a) } })} aria-label={`Don't watch ${a} any more`}>{a} ×</button>)}</div>
      <div class="row"><input type="number" class="short" min={1} max={255} value={n} aria-label="Number, 1 to 255" onInput={e => type(e.currentTarget.value)} onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); add(); } }} /><button type="button" disabled={!n} onClick={add}>Watch it</button></div></div></details></div>;
}

const Pools = ({ x, put }: Care) => <div class="stack"><ScrubPart x={x} put={put} /><TrimPart x={x} put={put} />
  <Field label="Memory for ZFS" help="Memory ZFS may use as read cache (ARC)."><Select value={String(x.pools.zfs_memory_percent)} set={v => put({ pools: { zfs_memory_percent: +v } })} of={[["0", "as ZFS likes"], ["10", "at most 10%"], ["15", "at most 15%"], ["25", "at most 25%"], ["35", "at most 35%"], ["50", "at most 50%"], ["75", "at most 75%"]]} /></Field></div>;

function Expert({ x, put, drives }: Care & { drives: T.Drive[] }) {
  const e = x.expert, ask = x.disks.controllers ?? {}, [who, pick] = useState(""), [how, type] = useState("");
  const own = !!(e.stripes || e.requests || e.order || Object.keys(ask).length), name = (id: string) => { const d = drives.find(d => d.id === id); return d ? `${capital(d.name ?? d.device)}, ${d.id.replaceAll("_", " ")}` : id; };
  return <details open={own}><summary>{own ? "Something here was changed" : "Everything is as it came"}</summary><div class="stack"><p class="soft">The system chooses well by itself. Change one thing at a time, and measure whether it helps.</p>
    <Field label="Memory for writing to the array" help={x.expert.stripes ? "For each disk of the array, parity too." : undefined}><Select value={String(e.stripes)} set={v => put({ expert: { stripes: +v } })} of={[["0", "as it came"], ["2048", "8 MB for each disk"], ["4096", "16 MB for each disk"], ["8192", "32 MB for each disk"], ["16384", "64 MB for each disk"]]} /></Field>
    <Field label="Requests that can wait at a hard disk"><Select value={String(e.requests)} set={v => put({ expert: { requests: +v } })} of={[["0", "as it came"], ...["32", "64", "128", "256", "512"].map((n): [string, string] => [n, n])]} /></Field>
    <Field label="Which request comes first" help="Only for hard disks. SSDs keep the way that's best for them."><Select value={e.order} set={order => put({ expert: { order } })} of={[["", "as it came"], ["mq-deadline", "the one that has waited longest (mq-deadline)"], ["bfq", "shared fairly among programs (bfq)"], ["none", "as they come (none)"]]} /></Field>
    <div><h3>Drives behind a controller</h3><p class="soft small">Some controllers hide drive health. If “All readings” is empty, set the controller type, such as <code>megaraid,3</code> or <code>sat,12</code>.</p></div>
    {Object.keys(ask).length > 0 && <div class="over"><table><tbody>{Object.entries(ask).map(([id, h]) => <tr key={id}><td>{name(id)}</td><td class="mono">{h}</td><td class="act"><button type="button" class="quiet" onClick={() => { const next = { ...ask }; delete next[id]; put({ disks: { controllers: next } }); }}>Remove</button></td></tr>)}</tbody></table></div>}
    <div class="two"><Field label="Drive"><Select value={who} set={pick} of={[["", "choose a drive …"], ...drives.filter(d => !ask[d.id]).map((d): [string, string] => [d.id, name(d.id)])]} /></Field>{who && <Field label="Way to ask it"><span class="row"><Text class="short mono" value={how} set={type} placeholder="megaraid,3" /><button type="button" disabled={!how.trim()} onClick={() => { put({ disks: { controllers: { ...ask, [who]: how.trim() } } }); pick(""); type(""); }}>Add</button></span></Field>}</div>
    {own && <div><button type="button" onClick={() => put({ expert: { stripes: 0, requests: 0, order: "" }, disks: { controllers: {} } })}>As it came</button></div>}</div></details>;
}
