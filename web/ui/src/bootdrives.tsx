// "Boot drives" on the page Main: every drive with ArkNAS, and other systems' boot sticks.
import { useState } from "preact/hooks";
import { ago, bytes, call, useGet } from "./api";
import type * as T from "./types";
import { Card, go, Link, Menu, type Choosable, Sure, Tag, Text, Field, useDo, Wrong } from "./ui";
import { word } from "./words";

const foreign = (p: T.GuestPart) => /^another system starts/.test(p.read_only ?? "");

/** One row per drive: what it is to this server, the copies of the system on it, and its room. */
export function BootDrives({ change }: { change: boolean }) {
  const l = useGet<T.SpareListed[]>("/system/start/list"), st = useGet<T.StartDrive>("/system/start", 60), guests = useGet<T.GuestView>("/guests", 60), d = useDo();
  const [ask, set] = useState<"" | "alone" | "stay">(""), [wipe, choose] = useState<T.GuestDrive>(), [typed, type] = useState("");
  if (!l.data || !st.data) return null; // only for those who may see the boot drive
  const s = st.data.spare, others = (guests.data?.drives ?? []).filter(x => x.serial && x.parts.some(foreign));
  const again = () => { l.again(); st.again(); guests.again(); };
  const role = (x: T.SpareListed) => x.role === "running" ? <Tag kind="good">{word("Starts the server")}</Tag> : x.role === "spare" ? <Tag>{word("Spare")}</Tag> : <Tag kind="soft">{word("Another ArkNAS stick (not in use)")}</Tag>;
  const state: Record<string, [string, string]> = { same: ["good", word("In step")], absent: ["warn", word("Not connected")], failed: ["bad", word("Can't be kept the same")], newer: ["warn", word("Has newer settings")], "": ["", word("Being compared")] };
  const menu = (x: T.SpareListed): Choosable[] => [
    [word("Boot drive …"), () => go("/tools/drive"), "disk"],
    change && x.role === "spare" && s && !s.takes && [word("Bring up to date now"), () => d.go(async () => { st.set(await call<T.StartDrive>("POST", "/system/start/spare/sync")); l.again(); }), "restart"],
    change && x.role === "spare" && s && !s.takes && [word("Stop keeping it the same …"), () => set("alone"), "cross"],
    change && x.role === "running" && s?.takes && [word("Start from it from now on …"), () => set("stay"), "check"],
  ];
  return <Card title="Boot drives" icon="disk" right={<Link to="/tools/drive">{word("Boot drive")}</Link>}>
    <Wrong error={l.error ?? d.error} />
    <div class="over"><table><thead><tr><th>Drive</th><th>Role</th><th>Copies of the system</th><th class="n">Free</th><th /></tr></thead><tbody>
      {l.data.map(x => <tr key={x.device}>
        <td>{x.model || x.device} <span class="soft small">{x.serial}, {bytes(x.bytes)}</span>{x.usb && <> <Tag>USB</Tag></>}
          {(x.damage?.length ?? 0) > 0 && <div class="small warn">{word("A check of its first partition found faults:")} <span class="mono">{x.damage!.slice(0, 3).join(" · ")}</span></div>}
          {(x.errors ?? 0) > 0 && <div class="small warn">{x.errors === 1 ? word("Reading or writing it failed once since the start. If that happens again, replace it.") : word(`Reading or writing it failed ${x.errors} times since the start. Replace it soon.`)}</div>}
          {x.why && <div class="small soft">{x.why}</div>}</td>
        <td>{role(x)}{x.role === "spare" && s && !s.takes && <div class="small"><Tag kind={state[s.state]?.[0]}>{state[s.state]?.[1] ?? s.state}</Tag>{s.seen && <span class="soft"> {ago(s.seen)}</span>}</div>}</td>
        <td class="small">{x.slots.map(c => <div key={c.name}><strong>{c.name.toUpperCase()}</strong> {c.version || <span class="soft">{word("none")}</span>}{c.starts && <> <Tag kind="good">{x.role === "running" ? word("running") : word("starts")}</Tag></>}{c.confirmed && !c.starts && <span class="soft"> {word("confirmed")}</span>}{c.starts && !c.confirmed && <> <Tag kind="warn">{word("on trial")}</Tag></>}{c.failed && <> <Tag kind="bad">{word("failed")}</Tag></>}</div>)}</td>
        <td class="n">{x.size ? <>{bytes(x.free)}<div class="small soft">{word("of")} {bytes(x.size)}</div></> : "–"}</td>
        <td class="act"><Menu quiet label="Actions" items={menu(x)} /></td></tr>)}
      {others.map(x => <tr key={x.device}>
        <td>{x.model || x.device} <span class="soft small">{x.serial}, {bytes(x.bytes)}</span>{x.usb && <> <Tag>USB</Tag></>}</td>
        <td><Tag kind="warn">{word("Unraid boot stick")}</Tag></td><td class="small soft">{word("Another system starts from it.")}</td><td class="n">–</td>
        <td class="act">{change && <Menu quiet label="Actions" items={[[word("Erase it and use as spare …"), () => { type(""); choose(x); }, "trash"]]} />}</td></tr>)}
    </tbody></table></div>
    {wipe && <Sure title={`Erase ${wipe.model || "the drive"} ${wipe.serial}?`} yes="Erase it and use as spare" danger off={typed.trim() !== wipe.serial} close={() => choose(undefined)} go={async () => { await call("POST", "/system/start/copy", { drive: wipe.serial, erase: typed.trim(), spare: true }); go("/tools/drive"); }}>
      <p>Another system starts from this stick. Everything on it is lost for good, also its key file and settings. Then it gets the system and all settings, and stays the same as the boot drive.</p>
      <Field label="Its serial number, to confirm"><Text value={typed} set={type} placeholder={wipe.serial} /></Field></Sure>}
    {ask === "alone" && s && <Sure title="End the spare?" yes="End it" close={() => set("")} go={async () => { st.set(await call<T.StartDrive>("DELETE", "/system/start/spare")); again(); }}><p>{s.name} isn't kept the same any more. It still has the system and the settings of now, with passwords and keys. Erase it before you give it away.</p></Sure>}
    {ask === "stay" && s && <Sure title="Let the spare be the boot drive?" yes="Let it be the boot drive" close={() => set("")} go={async () => { st.set(await call<T.StartDrive>("POST", "/system/start/spare/stay")); again(); }}><p>The server goes on with this drive. {s.name} isn't used any more, and there is no spare until you make a new one.</p></Sure>}
  </Card>;
}
