// Moving a pool to a new drive: to replace an old one, or to have more room.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes } from "./api";
import { Plan } from "./plan";
import { lost, Pick } from "./storage";
import type * as T from "./types";
import { Card, Choice, Field, Link, Meter, Note, Select } from "./ui";

export function NewDrive({ me, pools, again }: Page) {
  const change = me.role === "admin" && me.can.includes("storage:change");
  const all = (pools ?? []).filter(p => p.known && p.state === "open" || p.moving);
  const [name, choose] = useState(""), [ds, pick] = useState<T.Disk[]>([]), [old, leave] = useState(""), [ask, plan] = useState<{ ask: T.Ask; title: string; yes?: string }>();
  const p = all.find(x => x.name === name) ?? all[0];
  const data = (p?.drives ?? []).filter(d => !d.role), out = data.find(d => d.id === old) ?? data[0];
  const copy = p?.filesystem === "xfs", one = ds[0];
  const need = copy ? Math.ceil((p?.used_bytes ?? 0) * 1.05 + 2 ** 30) : out?.bytes ?? 0;
  const go = () => p && one && plan(copy ? { title: `Move ${p.name} to ${one.id || one.serial}`, yes: "Begin", ask: { command: "pool move", pool: p.name, drives: [one.serial], erase_drives: lost(ds) } }
    : { title: `Replace ${out!.id} in ${p.name}`, yes: "Replace it", ask: { command: "pool replace", pool: p.name, old: out!.id, drives: [one.serial], erase_drives: lost(ds) } });
  const done = () => { again(); pick([]); };
  return <>
    {ask && <Plan {...ask} close={() => plan(undefined)} done={done} />}
    {!all.length ? <Card title="Move to a new drive"><p class="soft">There is no open pool.</p></Card> : <>
      <Card title="Which pool"><div class="stack">
        {all.length > 1 && <Choice label="Pool" value={p!.name} set={n => { choose(n); pick([]); leave(""); }} of={all.map((x): [string, string, string] => [x.name, x.name, `${x.filesystem}${x.profile ? " " + x.profile : ""}, ${x.drives.length === 1 ? "1 drive" : `${x.drives.length} drives`}${x.used_bytes ? `, ${bytes(x.used_bytes)} used of ${bytes(x.bytes ?? 0)}` : ""}`])} />}
        <dl class="facts"><dt>Folder</dt><dd class="mono">/mnt/{p!.name}</dd><dt>Filesystem</dt><dd>{p!.filesystem}{p!.profile ? ` (${p!.profile})` : ""}{p!.encrypted ? ", encrypted" : ""}</dd>
          {!!p!.used_bytes && <><dt>Used</dt><dd>{bytes(p!.used_bytes)} of {bytes(p!.bytes ?? 0)}</dd></>}
          <dt>Drives</dt><dd>{p!.drives.map(d => <div key={d.id}><span class="mono small">{d.id}</span> {bytes(d.bytes)}{d.role && ` (${d.role})`}</div>)}</dd></dl></div></Card>
      {p!.moving ? <Moving p={p!} change={change} plan={plan} /> : p!.work ? <Note>It's being changed already: {p!.work}.</Note> : <Card title="The new drive"><div class="stack">
        {copy ? <p>Every file is copied to the new drive while the pool is used. When that has ended, you switch over when it suits you: containers and shares that use the pool stop for a few minutes, what changed is copied once more, and the pool opens from the new drive. Its name and folder stay the same. The old drive isn't changed.</p>
          : <p>The new drive takes the place of the old one while the pool is used. The old one stays connected until the end. A larger drive gives more room: at once for a pool with one drive, otherwise once all its drives are as large.</p>}
        {!copy && data.length > 1 && <Field label="The drive that leaves"><Select value={out?.id ?? ""} set={leave} of={data.map(d => [d.id, `${d.id} (${bytes(d.bytes)})`] as [string, string])} /></Field>}
        <fieldset><legend>{copy ? `At least ${bytes(need)}` : `At least ${bytes(need)}, as large as the drive that leaves`}</legend><Pick one picked={ds} set={pick} least={need} /></fieldset>
        {one && <p class="small">{one.bytes > (copy ? p!.drives[0]?.bytes ?? 0 : out?.bytes ?? 0) ? "It's larger, so the pool grows." : "It's not larger, so the pool keeps its size."}</p>}
        {change && <footer class="row"><button class="main" disabled={!one} onClick={go}>Continue …</button></footer>}</div></Card>}
      <Card flat title="If the new drive can't be connected beside the old one"><div class="in stack small">
        <p>For example with a single M.2 slot: copy the files to another pool or to a backup, keep that copy, make the pool anew on the new drive with the same name, and copy them back. Programs find their files at the same place then.</p>
        <p>Disks of the array are replaced on <Link to="/main">Main</Link>: "Replace it with another drive …" in the disk's menu. Parity fills the new one.</p></div></Card></>}
  </>;
}

function Moving({ p, change, plan }: { p: T.Pool; change: boolean; plan: (x: { ask: T.Ask; title: string; yes?: string }) => void }) {
  const ready = p.moving === "copied";
  return <Card title={ready ? "Ready to switch over" : "Copying to the new drive"}><div class="stack">
    {ready ? <p>Every file is copied. Switching over stops the containers and shares that use /mnt/{p.name} for a few minutes, copies what changed since, and opens the pool from the new drive. Shut down virtual machines with disks there first.</p>
      : <><Meter part={p.work_percent ?? 0} label="Copied" /><p class="small soft">The pool can be used meanwhile. After a restart the copying goes on, except for an encrypted pool.</p></>}
    {change && <footer class="row">{ready && <button class="main" onClick={() => plan({ title: `Switch ${p.name} over`, yes: "Switch over", ask: { command: "pool move", pool: p.name } })}>Switch over …</button>}
      <button onClick={() => plan({ title: `Stop moving ${p.name}`, yes: "Stop", ask: { command: "pool move --stop", pool: p.name } })}>Stop the move …</button></footer>}</div></Card>;
}
