import { useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import type * as T from "./types";
import type { Do } from "./drives";
import { Card, Check, type Choosable, Choice, Dialog, Field, Menu, Meter, Note, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";

type Part = T.GuestPart;

const stick = (p: Part) => /^another system starts/.test(p.read_only ?? ""), other = (x: T.GuestDrive) => x.parts.some(stick);

/** Drives that belong to nothing, such as USB disks and new ones. */
export function Guests({ change, me, plan, pool }: { change: boolean; me: T.Me; plan: Do; pool: () => void }) {
  const g = useGet<T.GuestView>("/guests", 10), d = useDo(), [edit, at] = useState<Part>(), [risk, ask] = useState<Part>(), [gone, wipe] = useState<T.GuestDrive>(), [typed, type] = useState("");
  const v = g.data;
  if (!v) return g.error ? <Wrong error={g.error} /> : null;
  const open = async (p: Part, write: boolean, sure = false) => g.set(await call<T.GuestView>("POST", `/guests/drives/${encodeURIComponent(p.id)}/open`, { write, sure }));
  const shut = (p: Part) => d.go(async () => g.set(await call<T.GuestView>("POST", `/guests/drives/${encodeURIComponent(p.id)}/close`)));
  // What is done with a whole drive. Each asks first and says what is lost. Not while something on it is open.
  const whole = (x: T.GuestDrive): Choosable[] => x.parts.some(p => p.at) || !x.serial ? [] : other(x) ? ["-", ["Erase it and use it …", () => { type(""); wipe(x); }, "trash"]] : ["-", ["Make a pool …", pool, "add"], ["Test its health …", () => plan({ title: "Test the drive", ask: { command: "disk test", disk: x.serial } }), "check"], ["Test it, and write zeros …", () => plan({ title: "Clear the drive", ask: { command: "disk clear", disk: x.serial, erase: x.serial } }), "shield"]];
  return <>
    {v.problems.map(p => <Note key={p} kind="warn">{sentence(p)}</Note>)}<Wrong error={d.error} />
    <Card flat={v.drives.length > 0} title="Unassigned drives">
      {!v.drives.length ? <p class="soft">There are none.</p> :
        <div class="over"><table><thead><tr><th>Drive</th><th>On it</th><th class="n">Size</th><th>Folder</th><th /></tr></thead><tbody>
          {v.drives.flatMap(x => x.parts.length ? x.parts.map((p, i) => <tr key={p.device}>
            <td>{x.model || x.device} <span class="soft small">{p.device}</span>{x.usb && <> <Tag>USB</Tag></>}</td>
            <td class="small">{stick(p) && <Tag kind="warn">Unraid boot stick</Tag>} {p.label && <strong>{p.label} </strong>}{p.filesystem}{p.why && <div class="soft">{sentence(p.why)}</div>}{p.read_only && <div class="soft">It can only be read. {sentence(p.read_only)}</div>}</td>
            <td class="n">{bytes(p.bytes)}</td>
            <td class="small">{p.at ? <><span class="mono">{p.at}</span> <Tag kind={p.write ? "warn" : "good"}>{p.write ? "can be changed" : "only read"}</Tag><div class="soft">{bytes(p.used_bytes)} used</div></> : <span class="soft">not open</span>}</td>
            <td class="act">{change && (!p.why || !i) && <span class="row">{!p.why && (p.at ? <button disabled={d.busy} onClick={() => shut(p)}>Close</button> : <button disabled={d.busy} onClick={() => d.go(() => open(p, false))}>Open to read</button>)}
              <Menu quiet label="Actions" items={[!p.why && !p.at && !p.read_only && ["Open, and allow changes", () => p.risk ? ask(p) : d.go(() => open(p, true)), "eye"], !p.why && ["Settings …", () => at(p), "gear"], ...(i ? [] : whole(x))]} /></span>}</td></tr>) :
            [<tr key={x.device}><td>{x.model || x.device} <span class="soft small">{x.device}</span>{x.usb && <> <Tag>USB</Tag></>}</td><td class="small soft">empty, or nothing that can be opened</td><td class="n">{bytes(x.bytes)}</td><td /><td class="act">{change && <Menu quiet label="Actions" items={whole(x)} />}</td></tr>])}
          {v.drives.some(x => x.parts.some(p => p.at)) && <tr><td colSpan={5} class="small soft">Close a drive before you unplug it, or the newest files on it may be lost.</td></tr>}
        </tbody></table></div>}
    </Card>
    {edit && <Settings p={edit} me={me} close={() => at(undefined)} done={g.set} />}
    {gone && <Sure title={`Erase ${gone.model || "the drive"} ${gone.serial}?`} yes="Erase it" danger off={typed.trim() !== gone.serial} close={() => wipe(undefined)} go={async () => { await call("POST", `/disks/${encodeURIComponent(gone.serial)}/erase`, { erase: typed.trim() }); g.again(); }}>
      <p>Another system starts from this stick. Everything on it is lost for good, also its key file and settings. Keep a copy first if you may need them again.</p>
      <p>Afterwards it's an empty drive, for example a spare boot drive under Tools, Boot drive.</p>
      <Field label="Its serial number, to confirm"><Text value={typed} set={type} placeholder={gone.serial} /></Field></Sure>}
    {risk && <Sure title="Allow changes on this drive" yes="Allow changes" danger go={() => open(risk, true, true)} close={() => ask(undefined)}><p>{sentence(risk.risk ?? "")}</p><p>If the disk never was in such a server, or never goes back into one, there is no danger.</p></Sure>}
  </>;
}

/** Drives that Linux can't read as they're formatted, such as with sectors of 520 bytes from a disk shelf. They can be formatted anew. Shown only if there are some. */
export function Unready({ change }: { change: boolean }) {
  const g = useGet<T.Disk[]>("/disks/unready", 15), [one, pick] = useState<T.Disk>(), [typed, type] = useState("");
  const v = g.data;
  if (!v?.length) return null;
  return <><Card flat title="Drives that can't be read"><div class="over"><table><thead><tr><th>Drive</th><th>Why</th><th class="n">Size</th><th /></tr></thead><tbody>
    {v.map(x => <tr key={x.device}><td>{x.model || x.device} <span class="mono small soft">{x.serial}</span> <span class="soft small">{x.device}</span></td>
      <td class="small">{x.formatting !== undefined ? <div class="row"><span>Being formatted anew …</span>{x.formatting >= 0 && <><Meter part={x.formatting} label="Formatting" /><span class="num">{Math.floor(x.formatting)}%</span></>}</div> : (x.refuse ?? []).map(sentence).join(" ")}</td>
      <td class="n">{x.bytes ? bytes(x.bytes) : "–"}</td>
      <td class="act">{change && !!x.reformat && x.formatting === undefined && <button onClick={() => { type(""); pick(x); }}>Format anew …</button>}</td></tr>)}
  </tbody></table></div></Card>
    {one && <Sure title={`Format ${one.model || "the drive"} ${one.serial} anew?`} yes="Format it" danger off={typed.trim() !== one.serial} close={() => pick(undefined)} go={async () => { g.set(await call<T.Disk[]>("POST", `/disks/${encodeURIComponent(one.serial)}/reformat`, { erase: typed.trim() })); pick(undefined); }}>
      <p>The drive formats itself to sectors of {one.reformat} bytes. Everything on it is lost for good.</p>
      <p>That takes hours, for a large drive more than a day. Until then it can't be used. If the server restarts in between, format it again.</p>
      <Field label="Its serial number, to confirm"><Text value={typed} set={type} placeholder={one.serial} /></Field></Sure>}</>;
}

function Settings({ p, me, close, done }: { p: Part; me: T.Me; close: () => void; done: (v: T.GuestView) => void }) {
  const [x, set] = useState({ name: p.settings.name, auto: p.settings.auto, write: p.settings.write, smb: p.settings.smb }), d = useDo();
  const users = useGet<T.People>(me.can.includes("users:read") || me.can.includes("users:change") ? "/users" : null);
  const smb = (y: Partial<T.ShareSMB>) => set({ ...x, smb: { ...x.smb, ...y } });
  const allow = (n: string, w: string) => smb({ write: [...x.smb.write.filter(u => u !== n), ...(w === "write" ? [n] : [])], read: [...x.smb.read.filter(u => u !== n), ...(w === "read" ? [n] : [])] });
  return <Dialog title={p.label || "Drive"} close={close} submit={() => d.go(async () => { done(await call<T.GuestView>("PUT", `/guests/drives/${encodeURIComponent(p.id)}`, x)); close(); })}><div class="stack">
    <Field label="Name of the folder" help={p.at ? "Close the drive before you change it." : "The drive is found again by its own number, also in another socket."}><Text value={x.name} set={name => set({ ...x, name })} disabled={!!p.at} required /></Field>
    <Check on={x.auto} set={auto => set({ ...x, auto })}>Open it as soon as it's plugged in</Check>
    {x.auto && !p.read_only && <Check on={x.write} set={write => set({ ...x, write })} help={p.risk && sentence(p.risk)}>And allow changes</Check>}
    <Choice label="Show it in the network (Windows and Mac)" value={x.smb.export} set={v => smb({ export: v })} of={[["no", "No"], ["yes", "Yes, while it's open"], ["hidden", "Yes, but don't list it"]]} />
    {x.smb.export !== "no" && <Choice label="Who may use it" value={x.smb.security} set={v => smb({ security: v })} of={[["private", "Only the users below"], ["secure", "Everybody reads, the users below also write"], ["public", "Everybody reads and writes", "Even without a password."]]} />}
    {x.smb.export !== "no" && x.smb.security !== "public" && users.data && <table><tbody>{users.data.users.map(u => <tr key={u.name}><td>{u.name}</td><td><Select aria-label={`What ${u.name} may do`} value={x.smb.write.includes(u.name) ? "write" : x.smb.read.includes(u.name) ? "read" : "no"} set={w => allow(u.name, w)} of={x.smb.security === "secure" ? [["no", "Reads"], ["write", "Reads and writes"]] : [["no", "Nothing"], ["read", "Reads"], ["write", "Reads and writes"]]} /></td></tr>)}</tbody></table>}
    <Wrong error={d.error} /><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy}>Save</button></footer></div></Dialog>;
}
