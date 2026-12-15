// Adding a machine: which system it will have, and the other ways to get one.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, type Refused, useGet } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";
import { Dialog, Field, go, Link, Note, Select, Sure, Text, useDo, Wrong } from "./ui";
import { Form, Risky } from "./vmform";
import { Sign, size } from "./vmparts";
import { word } from "./words";

const groups: [string, string][] = [["windows", word("Windows")], ["linux", word("Linux")], ["other", word("Others")]];

export function Make(p: Page) {
  const [, how, what] = p.path, v = useGet<T.VMSystems>("/vms/systems");
  if (how === "file") return <Import {...p} />;
  if (how === "template" && what) return <Begin key={what} p={p} os={"template:" + what} title={what} />;
  if (how) { const s = v.data?.systems.find(q => q.key === how); return s ? <Begin key={how} p={p} os={how} system={s} title={s.name} from={s.ready} /> : v.data ? <Note kind="warn">There is no such system. <Link to="/vms/new">Choose one</Link></Note> : <Wrong error={v.error} />; }
  return <div class="one"><Top /><Wrong error={v.error} />{v.data && <>
    <h2 class="vmhead">Which system will it have?</h2><p class="soft">Each begins with values that suit it. You can change everything afterwards.</p>
    {groups.map(([k, t]) => <section key={k} class="vmgroup"><h3>{t}</h3><div class="vmsystems">{v.data!.systems.filter(q => q.group === k).map(q => <button type="button" key={q.key} onClick={() => go("/vms/new/" + q.key)}><Sign of={q.key} large /><span><strong>{q.name}</strong><small>{q.description}</small>{q.warning && <small class="warn">It gets no more repairs.</small>}</span></button>)}</div></section>)}
    <h2 class="vmhead">Other ways</h2><Ways me={p.me} templates={v.data} set={v.set} /></>}</div>;
}

const Top = ({ title }: { title?: string }) => <div class="head"><h1><Link to="/vms" class="up">Virtual machines</Link> <Icon name="right" size={16} /> {title ? <><Link to="/vms/new" class="up">Add</Link> <Icon name="right" size={16} /> {title}</> : "Add"}</h1></div>;

function Begin({ p, os, system, title, from }: { p: Page; os: string; system?: T.VmSystem; title: string; from?: boolean }) {
  const m = useGet<T.VmMachine>("/vms/new?os=" + encodeURIComponent(os));
  return <div class="one"><Top title={title} /><Wrong error={m.error} />{m.data && <Form me={p.me} pools={p.pools} start={m.data} system={system} from={from} />}</div>;
}

/** A disk of another program, or one that a maker offers as a finished disk. */
function Import(p: Page) {
  const v = useGet<T.VMSystems>("/vms/systems"), [os, set] = useState("linux"), m = useGet<T.VmMachine>("/vms/new?os=" + os), s = v.data?.systems.find(q => q.key === os);
  return <div class="one"><Top title={word("A disk file that is there")} /><Wrong error={v.error ?? m.error} />
    <div class="card"><div class="in"><Field label="Which system is on it?"><Select value={os} set={set} of={(v.data?.systems ?? []).map((q): [string, string] => [q.key, q.name])} /></Field></div></div>
    {m.data && s && m.data.system === s.key && <Form key={os} me={p.me} pools={p.pools} start={{ ...m.data, disks: m.data.disks.filter(q => q.kind === "disk") }} system={s} from />}</div>;
}

/** The ways that don't begin with a system. They also stand on the page that has no machine yet. */
export function Ways({ me, templates, set }: { me: T.Me; templates?: T.VMSystems; set?: (v: T.VMSystems) => void }) {
  const [ask, about] = useState<"text" | "copy">(), [drop, dropping] = useState<string>(), v = useGet<T.VmView>("/vms"), can = v.data?.machines.filter(m => m.state === "stopped") ?? [], there = !!v.data?.machines.length;
  return <><div class="vmsystems">
    {!templates && <Way icon="disc" name="Install a system" says="Choose Windows, a Linux or another system, and take its disc." go={() => go("/vms/new")} />}
    <Way icon="disk" name="A disk file that is there" says="From another program, such as VirtualBox, VMware, Hyper-V or Proxmox. It's copied and converted, and the original stays." go={() => go("/vms/new/file")} />
    {there && <Way icon="copy" name="A copy of a machine" says="A second one with the same content and addresses of its own." go={() => about("copy")} />}
    {me.role === "admin" && <Way icon="script" name="A description (XML)" says="In libvirt's format, such as one from another server." go={() => about("text")} />}</div>
    {!!templates?.templates.length && <section class="vmgroup"><h3>Your own templates</h3><div class="vmsystems">{templates.templates.map(t => <div class="vmown" key={t.name}><button type="button" onClick={() => go("/vms/new/template/" + encodeURIComponent(t.name))}><Sign of={t.machine.system} os={t.machine.os} large /><span><strong>{t.name}</strong><small>{`${size(t.machine.memory_mb)}, ${t.machine.cpus === 1 ? "1 processor" : `${t.machine.cpus} processors`}`}</small></span></button><button type="button" class="quiet" aria-label={`Remove the template ${t.name}`} title="Remove it" onClick={() => dropping(t.name)}><Icon name="trash" size={17} /></button></div>)}</div></section>}
    {ask === "text" && <Words close={() => about(undefined)} />}
    {ask === "copy" && <From list={can} close={() => about(undefined)} />}
    {drop && <Sure title={`Remove the template ${drop}?`} yes="Remove it" danger close={() => dropping(undefined)} go={async () => set?.(await call<T.VMSystems>("DELETE", "/vms/templates/" + encodeURIComponent(drop)))}><p>Machines that were made with it stay as they are.</p></Sure>}</>;
}
const Way = ({ icon, name, says, go }: { icon: string; name: string; says: string; go: () => void }) => <button type="button" onClick={go}><span class="vmsign large plain"><Icon name={icon} size={34} thick={1.5} /></span><span><strong>{name}</strong><small>{says}</small></span></button>;

function From({ list, close }: { list: T.VmSeen[]; close: () => void }) {
  const [id, set] = useState(list[0]?.id ?? ""), m = list.find(q => q.id === id), [name, call_] = useState<string>(), [whole, offer] = useState(false), d = useDo();
  const make = (all: boolean) => m && d.go(async () => { try { await call("POST", `/vms/machines/${encodeURIComponent(id)}/copy`, { name: name ?? m.name + " 2", whole: all }); go("/vms"); } catch (e) { if ((e as Refused).code === "whole") offer(true); else throw e; } });
  return <Dialog title="A copy of a machine" close={close} submit={() => make(false)}><div class="stack"><Wrong error={d.error} />{!list.length ? <p>Only a machine that is off can be copied. Shut it down first.</p> : <>
    <Field label="Machine"><Select value={id} set={v => { set(v); offer(false); }} of={list.map((q): [string, string] => [q.id, q.name])} /></Field><Field label="Name of the copy"><Text value={name ?? (m ? m.name + " 2" : "")} set={call_} required /></Field>
    {whole && <Note kind="warn">The filesystem of its disks can't make copies that share their data. A complete copy is possible. It needs the same room again and takes a while.<div class="row"><button type="button" disabled={d.busy} onClick={() => make(true)}>Copy it completely</button></div></Note>}
    <p class="small soft">The system in it is the same, with the same name in the network and the same passwords. Change its name before both run at once.</p></>}
    <footer><button type="button" onClick={close}>{list.length ? "Cancel" : "Close"}</button>{list.length > 0 && <button class="main" disabled={d.busy || !m}>Make the copy</button>}</footer></div></Dialog>;
}

function Words({ close }: { close: () => void }) {
  const [text, put] = useState(""), [risks, warn] = useState<string[]>(), d = useDo(), set = (s: string) => { put(s); warn(undefined); };
  return <Dialog wide title="Make a machine from its description" close={close} submit={() => d.go(async () => {
    if (!risks) { const l = (await call<T.MachineSeen>("PUT", "/vms/text", { text, look: true })).risks; if (l.length) return warn(l); }
    const r = await call<T.MachineSeen>("PUT", "/vms/text", { text }); go("/vms/machine/" + r.machine.id);
  })}><div class="stack"><Wrong error={d.error} /><Risky list={risks} />
    <p>Paste a description in libvirt's format (XML), such as one from another server.</p><Area text={text} set={set} rows={16} />
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !text}>{risks ? "Make it anyway" : "Make it"}</button></footer></div></Dialog>;
}

export const Area = ({ text, set, rows }: { text: string; set: (s: string) => void; rows: number }) => <label class="field vmxml"><span>Description</span><textarea class="mono small" rows={rows} value={text} onInput={e => set(e.currentTarget.value)} spellcheck={false} /></label>;
