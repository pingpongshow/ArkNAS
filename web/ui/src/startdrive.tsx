// "Boot drive": the drive from which the server starts, another one to start from, and a spare.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, sentence, useGet, when } from "./api";
import { Icon } from "./icons";
import { Power } from "./power";
import type * as T from "./types";
import { Card, Check, Field, Note, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const least = 4e9;

export function StartDrive({ me }: Page) {
  const [busy, hurry] = useState(false), g = useGet<T.StartDrive>("/system/start", busy ? 2 : 30), [list, set] = useState<T.StartPlace[]>(), d = useDo(), [pick, choose] = useState<T.StartPlace>(), [spare, as] = useState(false), [typed, type] = useState(""), [first, put] = useState(true), [off, ask] = useState(false), [end, finish] = useState<"" | "alone" | "stay">("");
  const v = g.data; if (!v) return <Wrong error={g.error} />;
  const w = v.work, running = !!w && !w.ended; if (running !== busy) hurry(running);
  const change = me.can.includes("system:change"), s = v.spare, ready = !!w?.ended && !w.error, step = running || ready && !w!.spare ? 3 : list ? 2 : 1, sorted = [...list ?? []].sort((a, b) => a.bytes - b.bytes), good = sorted.filter(p => p.bytes >= least), small = sorted.filter(p => p.bytes < least);
  const states: Record<string, [string, preact.ComponentChildren]> = { same: ["good", word("The same as the boot drive")], absent: ["warn", word("Not connected")], failed: ["bad", word("Can't be kept the same")], newer: ["warn", word("Has newer settings")], "": ["", word("Being compared")] };
  const begin = (p: T.StartPlace) => { type(""); as(!s); choose(p); };
  return <><Wrong error={g.error ?? d.error} />
    {v.moved && <Note kind="good"><strong>This worked: the server started from the new drive.</strong> Keep the former one. It still starts this server, and asks before it opens the array with its older settings.</Note>}
    {s?.takes && <Note kind="warn"><strong>The server runs from the spare.</strong> The computer didn't start from {s.name}. {s.state === "same" ? "That drive is there and can be read, so perhaps only the order in the BIOS is another one." : "That drive can't be found. If it's broken, let the spare be the boot drive from now on, and then make a new spare."}{change && <div class="row"><button type="button" onClick={() => finish("stay")}>Let it be the boot drive …</button></div>}</Note>}
    <section class="card big bootNow"><Pair inside={v.inside} spare={!!s} state={s?.state ?? ""} /><div class="stack"><h2>{v.inside ? "The server starts from an internal drive" : "The server starts from a USB stick"}</h2><p><strong>{v.name && v.name !== v.device ? v.name : word("The drive")}</strong> <span class="soft">{v.device.replace("/dev/", "")}, {bytes(v.bytes)}</span></p>
      {s && !s.takes && <p><strong>Spare: {s.name}</strong> <Tag kind={states[s.state]?.[0]}>{states[s.state]?.[1] ?? s.state}</Tag>{s.seen && <span class="small soft"> {s.state === "absent" ? "last seen" : "compared"} {ago(s.seen)}</span>}{s.why && <span class="small warn"><br />{sentence(s.why)}</span>}</p>}
      {s && !s.takes && change && <div class="row"><button type="button" class="quiet" onClick={() => finish("alone")}>End the spare …</button></div>}</div></section>
    {running && <Card title={w.spare ? "The spare is being written" : "The new drive is being written"}><div class="stack"><p>{w.drive} is written, and then read again to see whether it keeps everything.</p><progress max={100} value={w.percent} aria-label="Progress" /><p class="small soft num">{w.percent} %</p></div></Card>}
    {w?.error && <Note kind="bad">{w.drive} can't be used to start. {sentence(w.error)}</Note>}
    {ready && w!.spare && <Note kind="good"><strong>{w!.drive} is the spare now.</strong> It gets every change of the settings, and each update as soon as that is known to work. {w!.note ? sentence(w!.note) : v.uefi ? "If the boot drive fails, the computer starts from it." : "If the boot drive fails, choose it in the computer's boot menu, or put it second in the BIOS."}</Note>}
    {ready && !w!.spare && <Note kind="good"><strong>{w!.drive} is ready since {when(w!.ended)}.</strong> Restart now. If the computer doesn't start from it by itself, choose it in the boot menu. {w!.note && sentence(w!.note)}{change && <div class="row"><button type="button" class="main" onClick={() => ask(true)}>Restart …</button></div>}</Note>}
    {change && !running && <Card title={s ? "Start from another drive" : "Another drive to start from"} icon="disk"><ol class="phases" aria-label="Steps">{[word("Why"), word("Choose a drive"), word("Copy and restart")].map((t, i) => <li key={t} class={i + 1 === step ? "on" : i + 1 < step ? "did" : ""} aria-current={i + 1 === step ? "step" : undefined}>{t}</li>)}</ol><div class="stack">
      {!s && <p><strong>A spare</strong> stays the same as the boot drive. If that one fails, the server goes on with the spare: no settings are lost, and nothing has to be restored. A second stick is enough.</p>}
      <p><strong>An internal drive instead of the stick</strong> needs no USB socket, starts quicker, and lasts longer than a cheap stick. A good stick that has worked for years is fine, and can be pulled out and used in another computer.</p>
      {!list ? <div class="row"><button type="button" class="main" disabled={d.busy} onClick={() => d.go(async () => set(await call<T.StartPlace[]>("GET", "/system/start/drives")))}>{d.busy ? "Looking …" : "Look for drives"}</button><span class="small soft">Sleeping drives wake up for it.</span></div> : <>
        {good.length ? <div class="pickDrives">{good.map(p => <button type="button" key={p.serial} onClick={() => begin(p)}><Icon name="disk" size={26} /><span class="name"><strong>{p.model || "Drive"}</strong><span class="small soft">{p.serial}, {p.device}</span>{p.other ? <span class="small warn">{p.other}</span> : p.holds.length ? <span class="small warn">{p.holds.join(", ")}</span> : <span class="small soft">Nothing that is known is on it</span>}</span><strong class="num">{bytes(p.bytes)}</strong></button>)}</div> : <Note>There is no free drive with at least 4 GB.</Note>}
        <p class="small soft">{small.length > 0 && <>{small.map(p => p.model || p.serial).join(", ")}: too small. </>}Drives of the array and pools aren't here, because they're in use, and neither is a drive that is open under "Other drives". Close it there first.</p>
        <div class="row"><button type="button" class="quiet" onClick={() => set(undefined)}>Back</button></div></>}</div></Card>}
    {pick && <Sure title={`Erase ${pick.model || "the drive"} ${pick.serial}?`} yes={pick.other ? "Erase it and use it" : "Erase it and copy the system"} danger off={typed.trim() !== pick.serial} close={() => choose(undefined)} go={async () => { g.set(await call<T.StartDrive>("POST", "/system/start/copy", { drive: pick.serial, erase: typed.trim(), first: v.uefi && first && !spare, spare })); hurry(true); set(undefined); }}>
      {pick.other ? <p><strong>This is the {pick.other}.</strong> Another system starts from it. Everything on it is lost for good, also its key file and settings. The present boot drive and all others stay as they are.</p> : <p>Everything on this drive is lost for good{pick.holds.length ? `: ${pick.holds.join(", ")}` : ""}. The present boot drive and all others stay as they are.</p>}
      <fieldset class="radios"><legend>What is it for?</legend><label class="check"><input type="radio" name="what" checked={spare} onChange={() => as(true)} /><span>A spare, beside the present boot drive{s && <small>It takes the place of {s.name}.</small>}</span></label><label class="check"><input type="radio" name="what" checked={!spare} onChange={() => as(false)} /><span>The new boot drive<small>The present one stays as a way back.</small></span></label></fieldset>
      {pick.bytes > 16e9 && <p class="small">{bytes(pick.bytes - least)} of it stay unused. The rest of a large drive can't be used for files yet, so a small one is the better choice.</p>}
      {!spare && (v.uefi ? <Check on={first} set={put} help="Changes the computer's boot order. Otherwise choose it in the BIOS.">Start from it from now on</Check> : <p class="small soft">Choose it in the BIOS afterwards, as the first drive.</p>)}
      <Field label="Its serial number, to confirm"><Text value={typed} set={type} placeholder={pick.serial} /></Field></Sure>}
    {end === "alone" && s && <Sure title="End the spare?" yes="End it" close={() => finish("")} go={async () => g.set(await call<T.StartDrive>("DELETE", "/system/start/spare"))}><p>{s.name} isn't kept the same any more. It still has the system and the settings of now, with passwords and keys. Erase it before you give it away.</p></Sure>}
    {end === "stay" && s && <Sure title="Let the spare be the boot drive?" yes="Let it be the boot drive" close={() => finish("")} go={async () => g.set(await call<T.StartDrive>("POST", "/system/start/spare/stay"))}><p>The server goes on with this drive. {s.name} isn't used any more, and there is no spare until you make a new one.</p></Sure>}
    {off && <Power close={() => ask(false)} what="restart" />}</>;
}

/** The boot drive, and beside it the spare. */
function Pair({ inside, spare, state }: { inside: boolean; spare: boolean; state: string }) {
  const One = ({ at, second }: { at: number; second?: boolean }) => <g transform={`translate(${at} 0)`} class={second ? "second " + state : ""}>{inside || second ? <><rect x="4" y="22" width="52" height="38" rx="5" /><path d="M12 50h22M44 50h4" /></> : <><rect x="17" y="26" width="26" height="40" rx="4" /><path d="M21 26V12h18v14M26 17v4M34 17v4" /></>}</g>;
  return <svg class="bootPair" viewBox={`0 0 ${spare ? 152 : 60} 76`} width={spare ? 152 : 60} height="76" aria-hidden="true"><One at={0} />{spare && <><path class="way" d="M66 42h20m-6-6 6 6-6 6" /><One at={92} second /></>}</svg>;
}
