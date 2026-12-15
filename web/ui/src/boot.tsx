// How the server starts: options for the kernel in groups, devices kept for machines, and the menu at the start.
import type { Page } from "./main";
import { useEffect, useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import { Icon } from "./icons";
import { Power } from "./power";
import type * as T from "./types";
import { Card, Check, Choice, Field, Link, Note, SaveBar, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";
export { CoreGrid } from "./cores";

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
const own = (s: T.BootoptSettings): T.BootoptOwn[] => s.own ?? (s.more ? [{ options: s.more, note: "" }] : []);
const sorted = (s: T.BootoptSettings) => ({ use: [...s.use].sort(), own: own(s).filter(o => o.options.trim()), cores: s.cores, devices: [...s.devices].sort((a, b) => a.at < b.at ? -1 : 1) });

export function BootSettings({ me }: Page) {
  const g = useGet<T.BootView>("/system/boot"), [mine, edit] = useState<T.BootoptSettings>(), [menu, turn] = useState<T.BootoptMenu>(), d = useDo(), [off, ask] = useState(false), [line, tell] = useState<T.BootLine>(), [saved, mark] = useState(false);
  const v = g.data, s = mine ?? v?.settings, body = s && { ...s, more: own(s).map(o => o.options).join(" "), own: own(s) }, text = JSON.stringify(body);
  useEffect(() => { if (!mine) return tell(undefined); let end = false; const t = setTimeout(() => call<T.BootLine>("POST", "/system/boot/look", JSON.parse(text)).then(l => end || tell(l), () => {}), 300); return () => { end = true; clearTimeout(t); }; }, [text, !mine]);
  if (!v || !s || !body) return <Wrong error={g.error} />;
  const change = me.role === "admin" && me.can.includes("system:change"), set = (x: Partial<T.BootoptSettings>) => { edit({ ...body, ...x }); mark(false); }, held = (x: T.VmDevice) => s.devices.some(h => h.at === x.id), m = menu ?? v.menu;
  const a = sorted(s), b = sorted(v.settings), changes = [...(same(a.use, b.use) ? [] : [word("options")]), ...(same(a.own, b.own) ? [] : [word("own options")]), ...(same(a.devices, b.devices) ? [] : [word("devices kept for machines")]), ...(a.cores === b.cores ? [] : [word("cores kept for machines")]), ...(menu && !same(menu, v.menu) ? [word("start menu")] : [])];
  const kernel = changes.some(c => c !== word("start menu"));
  const save = () => d.go(async () => { if (kernel || !menu) g.set(await call<T.BootView>("PUT", "/system/boot", body)); if (menu) g.set(await call<T.BootView>("PUT", "/system/boot/menu", menu)); edit(undefined); turn(undefined); mark(true); });
  const gone = s.devices.filter(h => !v.unknown && !v.devices.some(x => x.id === h.at && x.number === h.is)), groups = [...new Set(v.devices.map(x => x.group || x.id))].map(k => v.devices.filter(x => (x.group || x.id) === k)), usable = groups.filter(xs => xs.every(x => !x.busy)), empty = !a.use.length && !a.own.length && !a.devices.length && !a.cores;
  const put = (i: number, y?: Partial<T.BootoptOwn>) => { const l = [...body.own]; if (y) l[i] = { ...l[i]!, ...y }; else l.splice(i, 1); set({ own: l }); };
  const one = (o: T.BootoptOption) => <div class="bootone" key={o.key}><Check on={s.use.includes(o.key)} set={y => set({ use: y ? [...s.use, o.key] : s.use.filter(k => k !== o.key) })} help={<>{o.description}{o.warning && <span class="warn"> {o.warning}</span>}</>}>{o.name}</Check><code class="small soft">{o.options}</code></div>;
  return <><p>New options are tried once. If the server doesn't come up, it restarts with the previous ones.</p><Wrong error={g.error} />
    {v.state === "waiting" && <Note kind="warn">These settings count from the next start on.{change && <div class="row"><button type="button" onClick={() => ask(true)}>Restart …</button></div>}</Note>}
    {v.state === "trial" && <Note>The server was started with new options. In a few minutes it's known whether it runs well with them.</Note>}
    {v.state === "failed" && <Note kind="bad">The server didn't run well with these settings, or it was switched off too early. The former ones are used now. Change them, or save them again for another try.{change && <div class="row"><button type="button" disabled={d.busy} onClick={save}>Try them again</button></div>}</Note>}
    {v.state === "other" && <Note kind="warn">{v.why ? sentence(v.why) : "The server was started with other options than these. Save them to use them from the next start on."}{change && <div class="row"><button type="button" disabled={d.busy} onClick={save}>Save them</button></div>}</Note>}
    <form onSubmit={e => { e.preventDefault(); if (changes.length) save(); }}><fieldset disabled={!change}>
      <Card title="If something doesn't work" icon="buoy"><p class="soft">Most servers need none of these. Choose one only if you have the trouble that it names.</p><div class="bootlist">{v.all.filter(o => o.group !== "machines").map(one)}</div></Card>
      <Card title="For machines" icon="screens"><p class="soft">They help when a machine gets a card or another device of the server.</p><div class="bootlist">{v.all.filter(o => o.group === "machines").map(one)}</div>
        <h3 class="boothead">Devices kept for machines</h3><p class="soft">Bound to VFIO at boot, mostly for graphics cards.</p>
        {v.unknown ? <p class="soft">They can't be listed now. {sentence(v.unknown)}</p> : usable.length ? <div class="bootlist">{usable.map(xs => <div class="bootone" key={xs[0]!.id}><Check on={xs.some(held)} set={y => set({ devices: y ? [...s.devices, ...xs.map(x => ({ at: x.id, is: x.number ?? "" }))] : s.devices.filter(h => !xs.some(x => x.id === h.at)) })} help={xs.map(x => `${x.class} at ${x.id}`).join(", ") + (xs[0]!.by ? `. ${xs[0]!.by} has it` : "")}>{xs.map(x => x.name).join(" + ")}</Check><code class="small soft">{xs.map(x => x.number).filter(Boolean).join(" ")}</code></div>)}</div> : <p class="soft">{v.devices[0]?.busy?.includes("VT-d") ? sentence(v.devices[0].busy) : "The server needs all of its devices itself."}</p>}
        {gone.map(h => <div key={h.at} class="row"><Tag kind="warn">not there</Tag><span class="mono small">{h.at}</span><button type="button" onClick={() => set({ devices: s.devices.filter(x => x !== h) })}>Forget it</button></div>)}
        <p class="small soft">Why others aren't here is on the page <Link to="/tools/devices">System devices</Link>. Cores kept for machines are chosen on the page <Link to="/settings/cores">CPU pinning</Link>{s.cores ? <>. Now these are kept: <span class="num">{s.cores}</span>.</> : "."}</p></Card>
      <Card title="Own options" right={<button type="button" class="iconed" onClick={() => set({ own: [...body.own, { options: "", note: "" }] })}><Icon name="add" size={16} />Add</button>}><p class="soft">Anything else that the kernel understands. Write down what each is for, so that you still know it in a year.</p>
        {body.own.length ? <div class="bootown">{body.own.map((o, i) => <div key={i} class="row"><Text class="mono" aria-label="Option" placeholder="Option, such as pci=nomsi" value={o.options} set={options => put(i, { options })} /><Text aria-label="What it's for" placeholder="What it's for" value={o.note} set={note => put(i, { note })} maxLength={200} /><button type="button" class="quiet" aria-label={`Remove ${o.options || word("this option")}`} title="Remove it" onClick={() => put(i)}><Icon name="trash" size={17} /></button></div>)}</div> : <p class="soft">There are none.</p>}
        <p class="small soft">Names that the system needs to start are refused.</p></Card>
      {m && <Card title="Start menu"><div class="stack"><p class="soft">It stands on the screen of the server before it starts. With a keyboard there you can choose another entry.</p><Field label="It waits" help="In seconds, from 1 to 600."><input type="number" class="short" min={1} max={600} value={m.wait_seconds} onInput={e => { turn({ ...m, wait_seconds: +e.currentTarget.value }); mark(false); }} /></Field>
        <Choice label="Without a choice it starts" value={m.usual} set={usual => { turn({ ...m, usual }); mark(false); }} of={[["", "ArkNAS"], ["safe", "ArkNAS in safe mode", "Without plugins, and no container, machine or script starts by itself. It stays so until you change this again."]]} />
        <p class="small soft aligned">{m.memory ? "The menu also has the safe mode and a test of the memory." : "The menu also has the safe mode. The test of the memory comes with the next update of this stick."}</p></div></Card>}
      <Card title="What the next start uses"><div class="stack">{line?.error ? <Note kind="bad">{sentence(line.error)}</Note> : <pre class="bootline">{(mine ? line?.line : v.coming) ?? "…"}{!(mine ? line?.line : v.coming) && (mine && !line ? "" : word("no options"))}</pre>}<p class="small soft">Running now with: <span class="mono wraps">{v.running || "none"}</span></p>
        <div class="row"><button type="button" disabled={empty} onClick={() => set({ use: [], own: [], more: "", cores: "", devices: [] })}>Back to how it came</button>{v.former && <button type="button" disabled={same(sorted(v.former), a)} onClick={() => set(v.former!)}>Back to the former ones</button>}</div>
        <p class="small soft">Both only fill in this page. They count once you save.{!!s.cores && " “How it came” also has no cores kept for machines."}</p></div></Card></fieldset></form>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} yes={kernel ? "Save for the next start" : "Save"} save={save} undo={() => { edit(undefined); turn(undefined); d.clear(); }} />}
    {off && <Power close={() => ask(false)} what="restart" />}</>;
}
