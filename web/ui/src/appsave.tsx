// Backups of what containers have stored: the plan, what is part of them, and bringing it back.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, sentence, useGet, when, spell } from "./api";
import { Folder, Often } from "./fields";
import type * as T from "./types";
import { Card, Check, Dialog, Field, Menu, Meter, Note, SaveBar, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";

const without = (l: string[] | undefined, x: string, add: boolean) => [...(l ?? []).filter(y => y !== x), ...(add ? [x] : [])];

export function Saves({ me }: Page) {
  const v = useGet<T.AppsaveView>("/docker/backup", 4), tasks = useGet<T.TaskTask[]>("/tasks", 2), [mine, set] = useState<Partial<T.AppsaveSettings>>({}), [saved, mark] = useState(false), d = useDo();
  const [back, bring] = useState<T.AppsaveBackup>(), [gone, drop] = useState<T.AppsaveBackup>();
  if (!v.data) return <Wrong error={v.error} />;
  const x = { ...v.data.settings, ...mine }, change = me.can.includes("docker:change"), put = (y: Partial<T.AppsaveSettings>) => { set({ ...mine, ...y }); mark(false); };
  const now = tasks.data?.find(t => (t.kind === "docker backup" || t.kind === "docker restore") && (t.state === "running" || t.state === "waiting")), bad = [...(tasks.data ?? [])].reverse().find(t => t.kind === "docker restore"), last = v.data.last;
  const folder = (f: string, on: boolean, own: boolean) => own ? put({ skip: without(x.skip, f, !on) }) : put({ also: without(x.also, f, on) });
  const within = (f: string) => { const p = f.split("/"); return p.length > 4 && p[3] === x.share; };
  const was = v.data.settings as unknown as Record<string, unknown>, names: Record<string, string> = { to: "Folder", on: "Plan", when: "When", keep: "Keep", server: "The server's settings", share: "Share", leave: "Containers", skip: "Left out", also: "Folders", run: "Stop meanwhile" };
  const changes = [...new Set(Object.entries(mine).filter(([k, y]) => JSON.stringify(y ?? []) !== JSON.stringify(was[k] ?? [])).map(([k]) => names[k] ?? k))];
  const save = () => d.go(async () => { v.set(await call<T.AppsaveView>("PUT", "/docker/backup", { ...x, skip: x.skip?.map(s => s.trim()).filter(s => s) })); set({}); mark(true); });
  return <>
    <div class="head"><h1>Backup of containers</h1><div class="right">{change && <button class="main" disabled={d.busy || !!now || !v.data.settings.to} onClick={() => d.go(async () => { await call("POST", "/docker/backup"); tasks.again(); })}>Back up now</button>}</div></div>
    <p class="soft">Backs up container settings and databases. Each container is stopped only while its folders are read.</p>
    <Wrong error={d.error ?? v.error} />
    {now && <Card title={now.kind === "docker restore" ? "Bringing back" : "Making a backup"} right={change && <button onClick={() => d.go(async () => { await call("DELETE", "/tasks/" + now.id); tasks.again(); })}>Cancel</button>}><p>{now.text || "Waiting …"}</p>{!!now.total_bytes && <Meter part={100 * (now.done_bytes ?? 0) / now.total_bytes} label="Done" />}</Card>}
    {!now && bad?.state === "failed" && <Note kind="bad">It couldn't be brought back. {sentence(bad.error ?? "")}</Note>}
    {!now && last?.error && <Note kind="bad">The last backup didn't work ({when(last.ended)}). {sentence(last.error)}</Note>}
    {!now && last && !last.error && !!last.notes?.length && <Note kind="warn">{last.notes.map(n => <p key={n}>{sentence(n)}</p>)}</Note>}
    {v.data.why && <Note kind="warn">{sentence(v.data.why)}</Note>}
    <Card flat title="Backups">{!v.data.backups.length ? <p class="in soft">There are none yet.</p> : <div class="over"><table><thead><tr><th>Made</th><th>Containers and groups</th><th class="n">Size</th><th /></tr></thead><tbody>{v.data.backups.map(b => <tr key={b.id}>
      <td class="nowrap">{when(b.made)}</td><td>{b.units.length}{!!b.notes?.length && <> <Tag kind="warn">notes</Tag></>}</td><td class="n">{bytes(b.bytes)}</td><td class="act">{change && <Menu label="More" items={[["Bring something back …", () => bring(b), "undo"], "-", ["Delete …", () => drop(b), "bin"]]} />}</td></tr>)}</tbody></table></div>}</Card>
    <form onSubmit={e => { e.preventDefault(); save(); }}><fieldset disabled={!change}>
      <Card title="Plan" right={v.data.next && <Tag kind="good">next {when(v.data.next)}</Tag>}><div class="stack">
        <Folder label="Folder for the backups" help="Preferably on another drive than the containers. Only administrators can read it, as it holds container passwords." value={x.to} set={to => put({ to })} of="docker" placeholder="/mnt/user/backups/containers" />
        <Check on={x.on} set={on => put({ on })}>Make backups by a plan</Check>
        <Often value={x.when} set={w => put({ when: w })} only={["day", "week", "month", "own"]} />
        <Field label="Keep" help="The oldest one goes when there's a new one. One that failed doesn't count."><input type="number" class="short" min={1} max={365} value={x.keep} onInput={e => put({ keep: +e.currentTarget.value })} /></Field>
        <Check on={x.server} set={server => put({ server })} help="So that everything can be set up again on a new stick. The file isn't encrypted.">The server's settings too</Check></div></Card>
      <Card flat title="What is part of it">
        <div class="in stack"><Field label="Share with the folders of containers" help="Included in the backup. Other container folders only if you choose them."><Text class="short" value={x.share} set={share => put({ share })} /></Field></div>
        {v.data.units_why ? <p class="in soft">{sentence(v.data.units_why)}</p> : <div class="over"><table><thead><tr><th>Container or group</th><th>Folders</th><th>Stop it meanwhile</th></tr></thead><tbody>{v.data.units.map(u => { const on = !x.leave?.includes(u.name); return <tr key={u.name}>
          <td><Check on={on} set={y => put({ leave: without(x.leave, u.name, !y) })}>{u.title}</Check>{u.group && <div class="small soft">Compose group</div>}</td>
          <td>{on && u.folders.map(f => f.why ? <div key={f.path} class="small soft"><span class="mono">{f.path}</span>: {f.why}</div> : <Check key={f.path} on={within(f.path) ? !x.skip?.includes(f.path) : !!x.also?.includes(f.path)} set={y => folder(f.path, y, within(f.path))}><span class="mono small">{f.path}</span></Check>)}{on && !u.folders.length && <span class="soft">none</span>}{on && u.volumes > 0 && <div class="small warn">It also keeps files in Docker's own volumes. They aren't part of the backup.</div>}</td>
          <td><input type="checkbox" aria-label={`Stop ${u.title} meanwhile`} checked={!x.run?.includes(u.name)} disabled={!on || !change} onChange={e => put({ run: without(x.run, u.name, !e.currentTarget.checked) })} /></td></tr>; })}</tbody></table></div>}
        <div class="in stack"><Field label="Leave out" help="One per line, such as Cache or *.log. A full path excludes just that folder."><textarea class="mono" rows={3} value={(x.skip ?? []).join("\n")} onInput={e => put({ skip: e.currentTarget.value.split("\n") })} spellcheck={false} /></Field>
          <p class="small soft">A database that isn't stopped may not fit together in the copy.</p></div></Card>
      {change && <SaveBar changes={changes} busy={d.busy} saved={saved} save={save} undo={() => { set({}); d.clear(); }} />}
    </fieldset></form>
    {back && <Bring of={back} close={() => bring(undefined)} done={() => { bring(undefined); tasks.again(); }} />}
    {gone && <Sure title={`Delete the backup of ${when(gone.made)}?`} yes="Delete" danger close={() => drop(undefined)} go={async () => v.set(await call<T.AppsaveView>("DELETE", "/docker/backup/" + gone.id))}><p>It can't be brought back.</p></Sure>}
  </>;
}

function Bring({ of, close, done }: { of: T.AppsaveBackup; close: () => void; done: () => void }) {
  const [unit, pick] = useState(of.units[0]?.name ?? ""), d = useDo(), u = of.units.find(y => y.name === unit), age = (Date.now() - +new Date(of.made)) / 1000;
  return <Dialog title="Bring something back" close={close} submit={() => d.go(async () => { await call("POST", "/docker/backup/restore", { id: of.id, unit }); done(); })}><div class="stack"><Wrong error={d.error} />
    <Field label="Container or group"><Select value={unit} set={pick} of={of.units.map(y => [y.name, y.title] as [string, string])} /></Field>
    {u && (u.parts.length ? <><p>These folders get back what was in them on {when(of.made)}, {spell(age)} ago:</p><ul class="mono small">{u.parts.map(i => <li key={i}>{of.parts[i]!.path}</li>)}</ul><p class="small soft">The current contents are moved aside with “.before-” and the date in the name. Containers using them are stopped briefly.</p></> : <p>No folders of it are in this backup. If the container isn't there any more, it's made again.</p>)}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !u}>Bring it back</button></footer></div></Dialog>;
}
