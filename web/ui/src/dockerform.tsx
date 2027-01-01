// One container's settings, in parts. What isn't needed often is folded, and says what is in it.
import { SetupNote } from "./appsetup";
import type { Page } from "./main";
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import { at, Copy, outside, Picture, renewals, Risks, Subs, swap } from "./dockerparts";
import { type Chosen, IconPick, saveIcon } from "./dockericon";
import { kindOf } from "./dockerimages";
import { Cores, Options, Templates } from "./dockermore";
import { Folder } from "./fields";
import { GpuPick, makers, useCards } from "./gpupick";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Check, Dialog, Field, go, Link, Note, SaveBar, Select, Text, useDo, Wrong } from "./ui";
import { listed, word } from "./words";

const empty: T.DockerApp = { name: "", image: "", network: "bridge", restart: "crash", start: true };
const hidden = "••••••••";

type Kind = "path" | "port" | "variable" | "label" | "device" | "network";
/** One line of the form: a folder, a port or the like, in the same words for all of them. */
interface Entry { kind: Kind; usual?: string; title?: string; help?: string; required?: boolean; advanced?: boolean; secret?: boolean; empty?: boolean; inside: string; outside: string; mode?: string; choices?: string[]; at?: number; local?: boolean }
const called: Record<Kind, [string, string, string]> = { // what it's called, and its two sides
  path: ["Folder", "Container path", "Path on the server"], port: ["Port", "Container port", "Port of the server"], variable: ["Variable", "Key", "Value"],
  label: ["Label", "Key", "Value"], device: ["Device", "In the container", "Device of the server"], network: ["Network", "Network", "Fixed address"],
};

const lines = (a: T.DockerApp): Entry[] => [
  ...(a.ports ?? []).map((p, at) => ({ ...p, kind: "port" as const, at, inside: String(p.inside || ""), outside: String(p.outside || ""), mode: p.protocol })),
  ...(a.folders ?? []).map((f, at) => ({ ...f, kind: "path" as const, at, mode: (f.read_only ? "ro" : "rw") + (f.share ? "-shared" : f.follow ? "-slave" : "") })),
  ...(a.variables ?? []).map((v, at) => ({ ...v, kind: "variable" as const, at, inside: v.name, outside: v.value })),
  ...(a.devices ?? []).map((v, at) => ({ ...v, kind: "device" as const, at, inside: v.inside ?? "" })),
  ...Object.entries(a.labels ?? {}).map(([k, v], at) => ({ kind: "label" as const, at, inside: k, outside: v, advanced: true })),
  ...(a.more_networks ?? []).map((n, at) => ({ kind: "network" as const, at, inside: n.network, outside: n.address ?? "", advanced: true })),
];

/** Puts a line back where it came from, or at the end. Without x it's removed. */
function store(a: T.DockerApp, e: Entry, x?: Entry): T.DockerApp {
  const i = e.at ?? 1e9, words = x && { title: x.title || undefined, help: x.help || undefined, required: x.required || undefined, advanced: x.advanced || undefined, usual: x.usual || undefined };
  const put = <X,>(l: X[] | undefined, y?: X) => swap(l, Math.min(i, l?.length ?? 0), y);
  switch (e.kind) {
    case "port": return { ...a, ports: put(a.ports, x && { ...words, inside: +x.inside, outside: +x.outside, protocol: x.mode ?? "tcp", local: x.local || undefined }) };
    case "path": return { ...a, folders: put(a.folders, x && { ...words, inside: x.inside, outside: x.outside, read_only: x.mode?.startsWith("ro") || undefined, follow: x.mode?.endsWith("-slave") || undefined, share: x.mode?.endsWith("-shared") || undefined }) };
    case "variable": return { ...a, variables: put(a.variables, x && { ...words, name: x.inside, value: x.outside, secret: x.secret || undefined, empty: x.empty || undefined, choices: x.choices?.length ? x.choices : undefined }) };
    case "device": return { ...a, devices: put(a.devices, x && { ...words, outside: x.outside, inside: x.inside || undefined }) };
    case "label": { const l = Object.entries(a.labels ?? {}); return { ...a, labels: Object.fromEntries(put(l, x && [x.inside, x.outside] as [string, string])) }; }
    case "network": return { ...a, more_networks: put(a.more_networks, x && { network: x.inside, address: x.outside || undefined }) };
  }
}

/** How a folder is given. The last four are for programs that mount something themselves. */
const modes: [string, string][] = [["rw", "Read and write"], ["ro", "Read only"], ["rw-slave", "Read and write, slave"], ["ro-slave", "Read only, slave"], ["rw-shared", "Read and write, shared"], ["ro-shared", "Read only, shared"]];
const modeHelp = (m = "rw") => m.endsWith("-slave") ? "What is mounted below it on the server later is seen in the container too." : m.endsWith("-shared") ? "The same, and the server also sees what the container mounts there, as rclone does for example." : m === "ro" ? "It can't change or delete anything there." : "It can change and delete files there.";

const hint = (e: Entry) => e.kind === "device" ? (e.inside ? `In the container: ${e.inside}` : "") : e.kind === "port" ? `Port ${e.inside} in the container${e.mode === "udp" ? ", UDP" : ""}${e.local ? ", only at 127.0.0.1" : ""}` : e.kind === "path" ? `In the container: ${e.inside}${e.mode?.startsWith("ro") ? " (read only)" : ""}` : e.title ? e.inside : "";

/** Who has a port, and the next one that nobody has. */
interface Ports { by: (port: number, mode: string) => string | undefined; free: (port: number, mode: string) => number }

function Line({ of: e, put, edit, drop, ports }: { of: Entry; put: (s: string) => void; edit: () => void; drop: () => void; ports?: Ports }) {
  const name = e.title || (e.kind === "port" ? `Port ${e.inside}` : e.inside || called[e.kind][0]), by = e.kind === "port" && e.outside ? ports?.by(+e.outside, e.mode ?? "tcp") : undefined, says = `${name}: ${called[e.kind][2].toLowerCase()}`;
  return <div class="field entry"><span>{name}</span><div class="value">{e.kind === "path" ? <div class="grow"><Folder bare label={says} value={e.outside} set={put} of="docker" required /></div> : e.choices?.length ? <Select value={e.outside} set={put} of={e.choices.includes(e.outside) ? e.choices : [e.outside, ...e.choices]} aria-label={says} /> : <input type={(e.secret ? "password" : e.kind === "port" ? "number" : "text") as "text"} min={0} max={e.kind === "port" ? 65535 : undefined} class={e.kind === "port" ? "short" : e.kind === "device" ? "mono" : ""} value={e.outside} required={e.required} aria-label={says} placeholder={e.usual && e.usual !== e.outside ? e.usual : undefined} autocomplete={e.secret ? "new-password" : "off"} spellcheck={false} onFocus={x => { if (x.currentTarget.value === hidden) x.currentTarget.select(); }} onInput={x => put(x.currentTarget.value)} />}
      {!!e.usual && e.outside !== e.usual && <button type="button" class="link" title={`The default value is ${e.usual}`} onClick={() => put(e.usual!)}>default</button>}<button type="button" class="quiet" aria-label={`Change everything about ${name}`} title="Change everything about it" onClick={edit}><Icon name="tools" size={17} /></button><button type="button" class="quiet" aria-label={`Remove ${name}`} title="Remove it" onClick={drop}><Icon name="trash" size={17} /></button></div>
    {by && <small class="bad">{by === "this" ? "It's here twice." : `In use by ${by}.`} <button type="button" class="link" onClick={() => put(String(ports!.free(+e.outside, e.mode ?? "tcp")))}>Take {ports!.free(+e.outside, e.mode ?? "tcp")}</button></small>}
    {hint(e) && <small class="mono">{hint(e)}</small>}{e.help && <small>{e.help}</small>}</div>;
}

/** Adds a line, or changes everything about it. */
function Entering({ of, kind, ports, done, close }: { of?: Entry; kind: Kind; ports: Ports; done: (e: Entry) => void; close: () => void }) {
  const [e, set] = useState<Entry>(of ?? { kind, inside: "", outside: kind === "path" ? "/mnt/user/" : "", mode: kind === "port" ? "tcp" : "rw" }), put = (y: Partial<Entry>) => set({ ...e, ...y }), [word, inner, outer] = called[e.kind], words = e.kind !== "label" && e.kind !== "network", by = e.kind === "port" && e.outside && e.outside !== of?.outside ? ports.by(+e.outside, e.mode ?? "tcp") : undefined;
  const kinds: [Kind, string][] = [["path", "Path: a folder or a file"], ["port", "Port"], ["variable", "Variable"], ["label", "Label"], ["device", "Device"]], begin: Record<Kind, Partial<Entry>> = { path: { outside: "/mnt/user/", mode: "rw" }, port: { mode: "tcp" }, variable: {}, label: {}, device: {}, network: {} };
  return <Dialog wide title={of ? `Change ${of.title || (of.kind === "port" ? `port ${of.inside}` : of.inside) || word.toLowerCase()}` : "Add a path, port, variable, label or device"} close={close} submit={() => done({ ...e, choices: e.choices?.map(c => c.trim()).filter(Boolean) })}><div class="stack form">
    {!of && <Field label="Type"><Select value={e.kind} set={k => set({ title: e.title, help: e.help, inside: "", outside: "", ...begin[k as Kind], kind: k as Kind })} of={kinds} /></Field>}
    {words && <Field label="Name" help="What it's called on this page."><Text value={e.title ?? ""} set={title => put({ title })} /></Field>}
    <Field label={inner} help={e.kind === "device" ? "Empty if it's the same as on the server." : e.kind === "path" ? "The folder that the program uses, such as /config." : e.kind === "port" ? "The port that the program uses." : undefined}><input type={(e.kind === "port" ? "number" : "text") as "text"} min={1} max={e.kind === "port" ? 65535 : undefined} class={e.kind === "port" ? "short" : "mono"} spellcheck={false} value={e.inside} required={e.kind !== "device"} autofocus={!of} onInput={x => put({ inside: x.currentTarget.value, ...(e.kind === "port" && (e.outside === e.inside || !e.outside) ? { outside: x.currentTarget.value } : {}) })} /></Field>
    {e.kind === "path" ? <Folder label={outer} value={e.outside} set={outside => put({ outside })} of="docker" required /> : <Field label={outer} help={by ? <span class="bad">In use by {by}. <button type="button" class="link" onClick={() => put({ outside: String(ports.free(+e.outside, e.mode ?? "tcp")) })}>Take {ports.free(+e.outside, e.mode ?? "tcp")}</button></span> : e.kind === "device" ? "Such as /dev/dri." : e.kind === "port" ? "The port of the server that leads there." : undefined}><input type={(e.secret ? "password" : e.kind === "port" ? "number" : "text") as "text"} min={0} max={e.kind === "port" ? 65535 : undefined} class={e.kind === "port" ? "short" : "mono"} spellcheck={false} autocomplete="off" value={e.outside} required={e.kind === "device"} onInput={x => put({ outside: x.currentTarget.value })} /></Field>}
    {e.kind === "port" && <Field label="Connection type"><Select value={e.mode ?? "tcp"} set={mode => put({ mode })} of={[["tcp", "TCP, as nearly all programs"], ["udp", "UDP"]]} /></Field>}
    {e.kind === "path" && <Field label="Access mode" help={modeHelp(e.mode)}><Select value={e.mode ?? "rw"} set={mode => put({ mode })} of={modes} /></Field>}
    {words && <><Field label="Default value" help={e.kind === "variable" ? "You can go back to it with one click. Several with | between them become a list to choose from." : "You can go back to it with one click."}><Text value={e.choices?.length ? e.choices.join("|") : e.usual ?? ""} set={v => put(e.kind === "variable" && v.includes("|") ? { choices: v.split("|"), usual: v.split("|")[0]!.trim() } : { usual: v, choices: undefined })} /></Field>
      <Field label="Description"><textarea rows={2} value={e.help ?? ""} onInput={x => put({ help: x.currentTarget.value })} /></Field>
      <Field label="Display"><Select value={e.advanced ? "advanced" : "always"} set={v => put({ advanced: v === "advanced" })} of={[["always", "Always"], ["advanced", "Folded, as it's seldom changed"]]} /></Field>
      <Check on={!!e.required} set={required => put({ required })}>Required: it can't be empty</Check></>}
    {e.kind === "variable" && <Check on={!!e.secret} set={secret => put({ secret })} help="For passwords and keys. It's never shown again, and templates leave it out.">Masked</Check>}
    <footer><button type="button" onClick={close}>Cancel</button><button class="main">{of ? "Change it" : "Add it"}</button></footer></div></Dialog>;
}

/** A part of the form. Folded, it says in a line what is in it. */
function Part({ title, icon, sum, open, children, right }: { title: string; icon: string; sum: string; open?: boolean; children: ComponentChildren; right?: ComponentChildren }) {
  const [on, set] = useState(() => !!open || matchMedia("(min-width: 900px)").matches);
  return <section class={"card part" + (on ? "" : " shut")}><header><h2><button type="button" aria-expanded={on} onClick={() => set(!on)}><Icon name={icon} />{title}<Icon name={on ? "up" : "down"} size={16} thick={2.2} /></button></h2>{on ? right && <div class="right">{right}</div> : <span class="small soft sum">{sum}</span>}</header>{on && <div class="in"><div class="stack form">{children}</div></div>}</section>;
}

const list = (l: (string | false | undefined)[], none: string) => l.filter(Boolean).join(" · ") || none;
const nvidia = /\s*--(?:gpus|runtime)(?:=|\s+)\S+/g;
const isPage = (e: Entry) => !e.advanced;

export interface Given { app: T.DockerApp; notes?: string[]; risks?: string[] }

export function Edit({ name, from, like, gone, newer, given, me }: Page & { name?: string; from?: string; like?: string; gone?: string; newer?: boolean; given?: Given }) {
  const ready = useGet<T.AppstoreReady>(from ? "/docker/store/" + from : null), old = useGet<T.AppSeen>(name || like ? at(name ?? like!) : null), past = useGet<T.DockerGone[]>(name ? null : "/docker/gone");
  const set = useGet<T.DockerDaemon>("/docker/settings"), nets = useGet<T.DockerNetSeen[]>("/docker/networks"), used = useGet<T.PortUse[]>("/docker/ports"), others = useGet<T.DockerView>("/docker"), sys = useGet<T.System>("/system");
  const [x, put] = useState<T.DockerApp | undefined>(given?.app), [notes, note] = useState<string[]>(given?.notes ?? []), [risks, risk] = useState<string[]>(given?.risks ?? []), [agreed, agree] = useState(false), [differs, tell] = useState<string[]>();
  const [line, edit] = useState<{ of?: Entry; kind: Kind }>(), [box, open] = useState<"template" | "copy" | "ports">(), [found, find] = useState<T.DockerFound>(), [leave, off] = useState(""), [sign, choose] = useState<Chosen>(), d = useDo(), l = useDo();
  const judge = (app: T.DockerApp) => call<T.AppSeen>("POST", "/docker/risks", app).then(y => risk(y.risks), () => risk([]));
  const port = (p: number, mode: string, a: T.DockerApp, self?: number) => { const who = used.data?.find(u => u.port === p && u.protocol === mode && u.by !== name); return (who && (who.app ? who.by : `the server (${who.by})`)) ?? ((a.ports ?? []).filter((q, i) => i !== self && q.outside === p && q.protocol === mode).length ? "this" : undefined); };
  const freeOf = (p: number, mode: string, a: T.DockerApp) => { let n = p + 1; while (n < 65535 && port(n, mode, a, -1)) n++; return n; };
  useEffect(() => { if (name && old.data && !x) { if (newer) call<T.Merged>("POST", "/docker/newer", { name, stack: false }).then(m => { put(m.app ?? old.data!.app); tell(m.differs); }, e => { put(old.data!.app); note([(e as Error).message]); }); else put(old.data.app); risk(old.data.risks); } }, [old.data]);
  useEffect(() => {
    if (!like || !old.data || !used.data || !others.data || !set.data || x) return;
    let n = 2; const there = others.data.apps.map(a => a.name);
    while (there.includes(`${like}-${n}`)) n++;
    const a: T.DockerApp = { ...old.data.app, name: `${like}-${n}`, address: undefined, mac: undefined }, own = set.data.appdata + "/" + like;
    a.folders = a.folders?.map(f => f.outside === own || f.outside.startsWith(own + "/") ? { ...f, outside: set.data!.appdata + "/" + a.name + f.outside.slice(own.length) } : f);
    put(a); judge(a); note([`Its own files are in a new folder, so it begins empty. All other folders and its ports are the same as before: choose other ports below while ${like} has them.`]);
  }, [old.data, used.data, others.data, set.data]);
  useEffect(() => { const a = past.data?.find(g => g.app && g.name === gone)?.app; if (a && !x) { put({ ...a, variables: a.variables?.map(v => v.secret && !v.value ? { ...v, required: true } : v) }); judge(a); } }, [past.data]);
  useEffect(() => { const r = ready.data; if (r?.app && !x) { put(r.app); judge(r.app); } }, [ready.data]);
  useEffect(() => { if (leave) { const t = setTimeout(() => go(leave)); return () => clearTimeout(t); } }, [leave]);
  const choice = useCards(x?.from, x?.image);
  if ((name || from || like || gone) && !x) return <><Subs now="" /><Wrong error={old.error ?? ready.error ?? (gone ? past.error : undefined)} />{gone && past.data && !past.data.some(g => g.app && g.name === gone) && <Note kind="warn">The description of {gone} isn't kept any more.</Note>}</>;
  const a = x ?? empty, ch = (y: Partial<T.DockerApp>) => { put({ ...a, ...y }); agree(false); }, can = me.can.includes("docker:change"), title = name ?? (ready.data ? `Install ${ready.data.title}` : like ? `A copy of ${like}` : gone ? `Install ${gone} again` : "Add a container");
  const all = lines(a), of = (...k: Kind[]) => all.filter(e => k.includes(e.kind)), mine = nets.data?.filter(n => n.kind === "own" || n.kind === "compose" || n.kind === "other") ?? [], net = mine.find(n => n.name === a.network), shared = a.network.startsWith("container:") ? a.network.slice(10) : "", lone = a.network === "host" || a.network === "none" || a.network.startsWith("container:"), home = !!net && net.driver !== "bridge", own = !!net || !lone && a.network !== "bridge";
  const ports: Ports = { by: (p, mode) => port(p, mode, { ...a, ports: [] }), free: (p, mode) => freeOf(p, mode, a) };
  // A port that somebody else has: it isn't saved before it's another one.
  const clashes = lone ? [] : (a.ports ?? []).map((q, i) => ({ q, by: q.outside ? port(q.outside, q.protocol || "tcp", a, i) : undefined })).filter(c => c.by);
  const draw = (e: Entry) => <Line key={e.kind + e.at} of={e} put={s => ch(store(a, e, { ...e, outside: s }))} edit={() => edit({ of: e, kind: e.kind })} drop={() => ch(store(a, e))} ports={e.kind === "port" ? { by: (p, m) => port(p, m, a, e.at), free: ports.free } : undefined} />;
  const some = (l: Entry[], what: string) => { const few = l.filter(isPage), rest = l.filter(e => !isPage(e)); return <>{few.map(draw)}{rest.length > 0 && <Rest n={rest.length} what={what}>{rest.map(draw)}</Rest>}</>; };
  const base = old.data?.app, changed = leave ? [] : name && base ? JSON.stringify(a) === JSON.stringify(base) ? [] : labels.filter(([, ks]) => ks.some(k => JSON.stringify(a[k]) !== JSON.stringify(base[k]))).map(([n]) => n) : a.name || a.image ? [a.name || "the new container"] : [];
  if (sign && name && !leave) changed.push("Icon");
  const save = () => d.go(async () => {
    const form = document.querySelector<HTMLFormElement>("form.container");
    // What is folded can't be seen by the browser's own check.
    const missing = all.find(e => e.required && !e.outside);
    if (missing && !(missing.kind === "port" && lone)) throw new Error(`${missing.title || missing.inside} is missing.`);
    if (form && !form.reportValidity()) return;
    if (clashes.length) { scrollTo(0, 0); throw new Error("A port is in use. Choose another one first."); }
    const r = await call<T.AppSeen>("POST", "/docker/risks", a);
    if (r.risks.some(k => !risks.includes(k)) && !agreed) { risk(r.risks); agree(true); scrollTo(0, 0); throw new Error("Please read above what this container can do. Do it again if that's what you want."); }
    if (changed.some(c => c !== "Icon") || !name) await call("PUT", "/docker/apps", { app: a, was: name, like });
    if (sign) await saveIcon(a.name, sign).catch((e: Error) => { throw name ? e : new Error(`The container was made, but without its icon: ${e.message} You can change the icon on the page Docker.`); });
    off("/docker");
  });
  const look = () => l.go(async () => {
    const f = await call<T.DockerFound>("POST", "/docker/look", { image: a.image, name: a.name }), y: T.DockerApp = { ...a, name: a.name || f.image.split(/[:@]/)[0]!.split("/").pop()!, comment: a.comment || f.about };
    const add = { ports: f.ports.filter(p => !a.ports?.some(q => q.inside === p.inside && q.protocol === p.protocol)), folders: f.folders.filter(p => !a.folders?.some(q => q.inside === p.inside)) };
    let next = y;
    for (const p of add.ports) next = { ...next, ports: [...(next.ports ?? []), p] };
    ch({ ...next, folders: [...(a.folders ?? []), ...add.folders] }); find({ ...f, ports: add.ports, folders: add.folders });
  });
  const cards = sys.data?.graphics ?? [], green = cards.some(c => /nvidia/i.test(c.name + c.driver)), other = cards.some(c => !/nvidia|nouveau|ast|mga/i.test(c.name + c.driver)), dri = (a.devices ?? []).some(v => v.outside.startsWith("/dev/dri")), gpu = /--(gpus|runtime)\b/.test(a.options ?? "");
  // Without a choice in the lists, it's up to the switches.
  const free = !a.gpu || a.gpu.card === "none" && !choice?.options.length;
  const setGpu = (on: boolean) => { const vs = (a.variables ?? []).filter(v => v.name !== "NVIDIA_DRIVER_CAPABILITIES" || v.value !== "all"), o = ((a.options ?? "").replace(nvidia, "") + (on ? " --gpus=all" : "")).trim(); ch({ gpu: undefined, options: o || undefined, variables: on ? [...vs, { name: "NVIDIA_DRIVER_CAPABILITIES", value: "all", advanced: true }] : vs }); };
  const me_ = others.data?.apps.find(o => o.name === name);
  const add = (kind: Kind, text: string) => <div class="field"><span /><button type="button" class="link" onClick={() => edit({ kind })}><Icon name="add" size={15} thick={2.4} /> {text}</button></div>;
  const choices: [string, string, string][] = [["bridge", "Bridge", "The usual one. It's reached through the ports below."], ["host", "Host", "It uses the server's address and all of its ports. Some programs need this to find devices at home."], ...mine.filter(n => n.kind !== "other").map((n): [string, string, string] => [n.name, `Custom: ${n.name}`, n.kind === "compose" ? `Made by the Compose group ${n.stack}. It vanishes when that group is removed.` : n.driver === "bridge" ? "A network of your own inside the server. Containers in it reach each other by name." : "It gets an address of its own in your home network."]), ["container:", "Container", "That of another container. Both have one address. For a program that should only go out through a VPN, for example."], ["none", "None", "It can't reach anything, and can't be reached."]];
  return <><Subs now="" />
    <div class="head"><h1>{me_?.icon ? <Picture of={me_} /> : <Icon name="box" />}{title}</h1><div class="right">{me_?.page && me_.state === "running" && <a class="button" href={me_.page} target="_blank" rel="noreferrer">Open its page</a>}</div></div>
    {notes.length > 0 && <Note kind={like ? "" : "warn"}>{like ? notes.map(n => <p key={n}>{n}</p>) : <><p>Please look at this:</p><ul>{notes.map(n => <li key={n}>{sentence(n)}</li>)}</ul></>}</Note>}
    {differs && <Note><p>The list has a newer description. This is in the form below, and nothing is saved yet:</p><ul>{differs.map(n => <li key={n}>{n}</li>)}</ul></Note>}
    {gone && <Note>Its old settings and folders are used again. Passwords weren't kept, so please type them again.</Note>}
    {ready.data?.note && <Note>{ready.data.note}</Note>}
    {name && !!x?.from && <SetupNote name={name} boxes={me_?.state === "running" ? [name] : []} me={me} />}
    {clashes.length > 0 && <Note kind="warn"><p><strong>{clashes.length === 1 ? "A port is in use." : "Ports are in use."}</strong> Choose another one below before you save.</p>{clashes.map(({ q, by }) => <p key={q.protocol + q.outside + q.inside}>{portName(q.outside, q.protocol || "tcp")} is used by {by === "this" ? "another of its ports" : by}. Free is {freeOf(q.outside, q.protocol || "tcp", a)}, for example.</p>)}</Note>}
    {a.needs && !name && <Note><strong>It needs:</strong> {a.needs}</Note>}<Risks of={risks} />
    <form class="container" onSubmit={e => { e.preventDefault(); save(); }}><fieldset disabled={!can} class="plain">
      <Part title="Program" icon="box" open sum={list([a.name, a.image], "")}>
        {!name && <Templates now={from ? "from:" + from : like ? "like:" + like : gone ? "gone:" + gone : ""} apps={others.data?.apps ?? []} gone={past.data} open={open} />}
        <Field label="Name"><Text value={a.name} set={v => ch({ name: v })} required /></Field>
        <Field label="Repository" help="The image and its version, such as lscr.io/linuxserver/jellyfin:latest."><span class="value"><Text class="mono" value={a.image} set={v => { ch({ image: v.trim() }); find(undefined); }} required /><button type="button" disabled={l.busy || !a.image} onClick={look} title="Asks the image for its ports, folders and values">{l.busy ? "Looking …" : "Look it up"}</button></span></Field>
        {(l.error || found) && <div class="field"><span /><div><Wrong error={l.error} />{found && <Note kind="good"><p>{found.title && <><strong>{found.title}</strong>{found.version && ` ${found.version}`}. </>}{found.here ? `It's on the server already (${bytes(found.bytes)}).` : `${bytes(found.bytes)} are loaded when it starts.`} {found.ports.length + found.folders.length ? `Added below: ${listed([found.ports.length && (found.ports.length === 1 ? "1 port" : `${found.ports.length} ports`), found.folders.length && (found.folders.length === 1 ? "1 folder" : `${found.folders.length} folders`)].filter(Boolean))}.` : "It names no other ports or folders."}</p>{found.variables.some(v => !a.variables?.some(w => w.name === v.name)) && <><p class="small">It also knows these values. Add one only if you want to change it:</p><div class="chiprow">{found.variables.filter(v => !a.variables?.some(w => w.name === v.name)).map(v => <button key={v.name} type="button" class="chip mono" title={v.value ? `Usually ${v.value}` : "Usually empty"} onClick={() => ch({ variables: [...(a.variables ?? []), v] })}>{v.name}</button>)}</div></>}</Note>}</div></div>}
        <div class="field"><span>Icon</span><IconPick of={me_} name={a.name} from={a.from} value={sign} set={choose} /></div>
        <Field label="Overview"><textarea rows={a.comment && a.comment.length > 120 ? 3 : 2} value={a.comment ?? ""} onInput={e => ch({ comment: e.currentTarget.value })} /></Field>
        <Field label="WebUI" help="[IP] is the server's address, [PORT:8080] the outside port for 8080."><Text class="mono" value={a.web ?? ""} set={v => ch({ web: v || undefined })} placeholder="http://[IP]:[PORT:8080]/" /></Field>
        <Field label="Console shell" help="Some images have bash, and nearly all have sh."><Select class="short" value={a.shell ?? ""} set={v => ch({ shell: v || undefined })} of={[["", "Shell (sh)"], ["bash", "Bash"], ["ash", "ash"], ["zsh", "zsh"]]} /></Field>
        <Field label="Category"><><input type="text" class="short" list="categories" value={a.category ?? ""} onInput={e => ch({ category: e.currentTarget.value || undefined })} /><datalist id="categories">{[...new Set(["Media", "Downloads", "Photos", "Home automation", "Backup", "Cloud", "Databases", "Network", "Office", "Security", "Tools", "Games", "AI"])].filter(Boolean).map(c => <option key={c} value={c} />)}</datalist></></Field>
        <Field label="Requirements" help="What has to be there before it works, as a note for later."><textarea rows={a.needs ? 2 : 1} value={a.needs ?? ""} onInput={e => ch({ needs: e.currentTarget.value || undefined })} /></Field>
        <Rest n={Object.values(a.pages ?? {}).filter(Boolean).length} what={`its links${Object.values(a.pages ?? {}).some(Boolean) ? "" : ", none yet"}`} plain>{([["project", "Project page", "Such as the one at GitHub."], ["support", "Support", "Where its users help each other."], ["more", "Read me", "Its instructions."], ["registry", "Registry", "The page of the image, such as at Docker Hub."], ["donate", "Donate", "How to support its author."]] as [keyof T.DockerPages, string, string][]).map(([k, n, h]) => <Field key={k} label={n} help={h}><Text type="url" value={a.pages?.[k] ?? ""} set={v => ch({ pages: { ...a.pages, [k]: v || undefined } })} placeholder="https://" pattern="https?://.+" /></Field>)}</Rest>
      </Part>
      <Part title="Network and ports" icon="mesh" open sum={list([choices.find(c => c[0] === a.network)?.[1] ?? a.network, a.ports?.length ? `ports ${a.ports.map(p => p.outside).join(", ")}` : "no ports"], "")}>
        <Field label="Network type" help={choices.find(c => c[0] === (shared || a.network === "container:" ? "container:" : a.network))?.[2] ?? "It isn't there now. Make it in Docker's settings, or choose another one."}><Select value={a.network.startsWith("container:") ? "container:" : a.network} set={v => ch({ network: v, address: undefined, ...(v === "host" || v === "none" || v === "container:" ? { mac: undefined, more_networks: undefined, tailscale: undefined, tailscale_web: undefined } : {}) })} of={choices.map(c => [c[0], c[1]] as [string, string])} /></Field>
        {a.network.startsWith("container:") && <Field label="Which container" help="The ports have to be set there. It's started anew together with that one."><Select value={shared} set={v => ch({ network: "container:" + v })} of={[...(shared ? [] : [["", "Choose one"] as [string, string]]), ...(others.data?.apps.filter(o => o.name !== name && !o.network.startsWith("container:")).map((o): [string, string] => [o.name, o.name]) ?? [])]} /></Field>}
        {own && <Field label="Fixed IP address" help={net?.range ? `Empty for any. Docker gives out ${net.range}.` : net?.subnet ? `Empty for any. The network is ${net.subnet}.` : "Empty for any."}><Text class="short" value={a.address ?? ""} set={v => ch({ address: v || undefined })} /></Field>}
        {!lone && <>
          <div class="field"><span>Additional networks</span><div class="stack tight">{mine.filter(n => n.name !== a.network).map(n => { const i = (a.more_networks ?? []).findIndex(q => q.network === n.name); return <div key={n.name} class="row"><Check on={i >= 0} set={on => ch({ more_networks: on ? [...(a.more_networks ?? []), { network: n.name }] : swap(a.more_networks, i) })} help={kindOf(n)[1]}>{n.name}</Check>{i >= 0 && <Text class="short" value={a.more_networks![i]!.address ?? ""} set={v => ch({ more_networks: swap(a.more_networks, i, { network: n.name, address: v || undefined }) })} placeholder="any address" aria-label={`Fixed address in ${n.name}`} />}</div>; })}{!mine.some(n => n.name !== a.network) && <span class="soft">There are no others. <Link to="/settings/docker#networks">Docker's settings</Link> can make some.</span>}</div></div>
          <Field label="Fixed MAC address" help="Empty for a random one."><Text class="short mono" value={a.mac ?? ""} set={v => ch({ mac: v || undefined })} placeholder="02:42:ac:11:00:02" pattern="([0-9A-Fa-f]{2}[:\-]){5}[0-9A-Fa-f]{2}" /></Field></>}
        {a.network === "host" ? <p class="field"><span>Ports</span><span class="soft">The program's own ones, at the server's address. They can't be changed here.</span></p> : a.network === "none" ? null : shared || a.network === "container:" ? null : <>{home && <p class="field"><span>Ports</span><span class="soft">All of its ports are at its own address, so none has to be opened. These only say where its page is.</span></p>}{some(of("port"), "ports")}{add("port", "Add a port")}</>}
        <div class="field"><span /><button type="button" class="link" onClick={() => open("ports")}><Icon name="table" size={15} thick={2} /> Show which ports are in use</button></div>
        {!lone && <TailPart of={a} ch={ch} me={me} />}
      </Part>
      <Part title="Paths" icon="folder" open sum={list([a.folders?.length ? `${a.folders.length} folders` : ""], "none")}>
        {!of("path").length && <p class="field"><span /><span class="soft">It has none. What it stores is lost when it's updated.</span></p>}{some(of("path"), "folders")}{add("path", "Add a path")}
      </Part>
      <Part title="Variables" icon="key" open sum={list([a.variables?.length ? `${a.variables.length} variables` : ""], "none")}>
        {!of("variable").length && <p class="field"><span /><span class="soft">It has none. The program's instructions say which it knows, such as a password or a time zone.</span></p>}{some(of("variable"), "variables")}{add("variable", "Add a variable")}
      </Part>
      <Part title="Hardware" icon="chip" open={a.privileged || (a.devices?.length ?? 0) > 0 || gpu || !!choice?.options.length} sum={list([a.gpu ? makers[a.gpu.card] : gpu && "Nvidia graphics card", !a.gpu && dri && "graphics chip", (a.devices?.length ?? 0) - +dri > 0 && `${a.devices!.length - +dri} devices`, a.memory_mb ? `at most ${a.memory_mb} MB` : "", a.cpus && `processors ${a.cpus}`, a.privileged && "full access"], "nothing special")}>
        <GpuPick of={choice} now={a.gpu} image={a.image} set={(gpu, image) => ch({ gpu, image: image ?? a.image, options: (a.options ?? "").replace(nvidia, "").trim() || undefined, devices: a.devices?.filter(v => !/^\/dev\/(dri|kfd|nvidia)/.test(v.outside)) })} />
        {free && (other || dri) && <Check on={dri} set={on => ch({ gpu: undefined, devices: on ? [...(a.devices ?? []), { outside: "/dev/dri" }] : a.devices?.filter(v => !v.outside.startsWith("/dev/dri")) })} help={cards.filter(c => !/nvidia/i.test(c.name)).map(c => c.name).join(", ") || "It isn't in this server now."}>It may use the graphics chip, for example to convert films</Check>}
        {free && (green || gpu) && <Check on={gpu} set={setGpu} help={cards.filter(c => /nvidia/i.test(c.name)).map(c => c.name).join(", ") || "It isn't in this server now."}>It may use the Nvidia card</Check>}
        {sys.data && !cards.length && !dri && !gpu && !a.gpu && !choice?.options.length && <p class="field"><span>Graphics card</span><span class="soft">There is none in this server.</span></p>}
        {of("device").filter(e => !e.outside.startsWith("/dev/dri")).map(draw)}{add("device", "Add a device, such as a USB stick for radio")}
        <Field label="Memory limit, in MB" help="0 for no limit. If it wants more, it's ended and started again."><input type="number" class="short" min={0} value={a.memory_mb ?? 0} onInput={e => ch({ memory_mb: +e.currentTarget.value || undefined })} /></Field>
        <Cores value={a.cpus} set={cpus => ch({ cpus })} />
        <Field label="Process limit" help={`0 is as in Docker's settings${set.data ? `, which say ${set.data.processes || "no limit"}` : ""}. -1 is no limit.`}><input type="number" class="short" min={-1} value={a.processes ?? 0} onInput={e => ch({ processes: +e.currentTarget.value || undefined })} /></Field>
        <Check on={!!a.privileged} set={on => ch({ privileged: on || undefined })} help={a.privileged ? "It could change anything on this server." : "Very few programs need it. If one only needs a device, add that one above."}>Privileged: full access to the server's hardware</Check>
      </Part>
      <Part title="Start and updates" icon="start" sum={list([a.start ? "starts with the server" : "doesn't start by itself", a.restart === "always" ? "always starts again" : a.restart === "never" ? "isn't started again" : "", a.updates === "yes" ? "updates by itself" : a.updates === "no" ? "no updates by itself" : ""], "")}>
        <Check on={a.start} set={start => ch({ start })} help="As soon as its folders are there.">Autostart</Check>
        {a.start && <><Field label="Order" help="Smaller numbers start first."><input type="number" class="short" value={a.order ?? 0} onInput={e => ch({ order: +e.currentTarget.value })} /></Field><Field label="Seconds before the next one"><input type="number" class="short" min={0} value={a.wait_seconds ?? 0} onInput={e => ch({ wait_seconds: +e.currentTarget.value })} /></Field></>}
        <Field label="Restart policy" help="If it ends by itself."><Select value={a.restart} set={v => ch({ restart: v })} of={[["crash", "start it again after a fault"], ["always", "always start it again"], ["never", "leave it"]]} /></Field>
        <Field label="Stop timeout (seconds)" help="After that, it's ended by force. 0 for the usual time."><input type="number" class="short" min={0} value={a.stop_seconds ?? 0} onInput={e => ch({ stop_seconds: +e.currentTarget.value || undefined })} /></Field>
        <Field label="Updates by themselves"><Select value={a.updates ?? ""} set={v => ch({ updates: v || undefined })} of={renewals} /></Field>
      </Part>
      <Part title="More settings" icon="tools" open={!!a.command || !!(a.options ?? "").replace(nvidia, "").trim()} sum={list([a.command && "its own command", (a.options ?? "").replace(nvidia, "").trim() && "other options", Object.keys(a.labels ?? {}).length > 0 && `${Object.keys(a.labels!).length} labels`], "nothing")}>
        <Options of={a} ch={ch} />
        <Field label="Extra parameters" help="As for “docker run”, such as --cap-add=NET_ADMIN."><Text class="mono" value={a.options ?? ""} set={v => ch({ options: v || undefined })} /></Field>
        <Field label="Post arguments" help="Replaces the image's command."><Text class="mono" value={a.command ?? ""} set={v => ch({ command: v || undefined })} /></Field>
        {of("label").map(draw)}{add("label", "Add a label")}
      </Part>
      <Shown of={a} />
      {can && !name && !changed.length ? <p class="small soft">Give at least a name and an image.</p> : can ? <SaveBar changes={name && base || !a.name ? changed : []} own={name && base || !a.name ? [] : [a.name]} busy={d.busy || a.network === "container:"} error={d.error} undo={() => name ? (put(base), choose(undefined), agree(false), d.clear()) : off("/docker")} save={save} yes={agreed ? "Do it anyway" : name ? "Save and apply" : "Make and start it"} /> : <Wrong error={d.error} />}
    </fieldset></form>
    {line && <Entering of={line.of} kind={line.kind} ports={ports} close={() => edit(undefined)} done={e => { ch(store(a, line.of ?? { ...e, at: undefined }, e)); edit(undefined); }} />}
    {box === "template" && <Template close={() => open(undefined)} done={r => { put({ ...r.app, start: true }); note(r.notes); risk(r.risks); open(undefined); }} />}
    {box === "copy" && <Dialog title="Begin with one of your containers" close={() => open(undefined)} cross><div class="picklist">{others.data?.apps.filter(o => o.app).map(o => <button key={o.name} type="button" class="choice slim" onClick={() => go("/docker/copy/" + encodeURIComponent(o.name))}><Picture of={o} /><span><strong>{o.name}</strong><small>{o.image}</small></span></button>)}{!others.data?.apps.some(o => o.app) && <p class="soft">There is none yet.</p>}</div></Dialog>}
    {box === "ports" && <Allocations ports={used.data ?? []} apps={others.data?.apps ?? []} close={() => open(undefined)} />}
  </>;
}

/** The container as a device of its own at Tailscale. */
function TailPart({ of: a, ch, me }: { of: T.DockerApp; ch: (y: Partial<T.DockerApp>) => void; me: T.Me }) {
  const on = a.tailscale !== undefined, t = useGet<T.TailnetView>(on && me.tailscale ? "/tailscale" : null), outs = (t.data?.devices ?? []).filter(x => x.exit);
  if (!me.tailscale) return <div class="field"><span>Use Tailscale</span><span class="soft">It can be a device of its own in your Tailscale network. {me.role === "admin" && <Link to="/plugins/get">Install the plugin Tailscale first</Link>}</span></div>;
  return <><Check on={on} set={is => ch({ tailscale: is ? a.name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "app" : undefined, tailscale_web: undefined, tailscale_open: undefined, tailscale_exit: undefined, tailscale_exit_home: undefined, tailscale_accept: undefined })} help="The container becomes its own Tailscale device, reachable from anywhere.">Use Tailscale</Check>
    {on && <><Field label="Tailscale host name" help="After it's started, sign in under Settings, Tailscale, Containers."><Text class="short" value={a.tailscale!} set={v => ch({ tailscale: v.toLowerCase() })} pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" required /></Field>
      <Field label="Tailscale serve" help="Gets an https:// address. Funnel makes it public on the internet."><Select value={!a.tailscale_web ? "no" : a.tailscale_open ? "funnel" : "serve"} set={v => ch({ tailscale_web: v === "no" ? undefined : a.tailscale_web || a.ports?.find(p => p.protocol === "tcp")?.inside || 80, tailscale_open: v === "funnel" || undefined })} of={[["no", "No"], ["serve", "Serve: for your own devices"], ["funnel", "Funnel: for the whole internet"]]} /></Field>
      {!!a.tailscale_web && <Field label="Serve port" help="The port of its page in the container."><input type="number" class="short" min={1} max={65535} required value={a.tailscale_web} onInput={e => ch({ tailscale_web: +e.currentTarget.value || undefined, ...(+e.currentTarget.value ? {} : { tailscale_open: undefined }) })} /></Field>}
      <Field label="Use an exit node" help="All internet traffic goes through that device. If it's off, the container has no internet."><Select value={a.tailscale_exit ?? ""} set={v => ch({ tailscale_exit: v || undefined, tailscale_exit_home: v ? a.tailscale_exit_home : undefined })} of={[["", outs.length || a.tailscale_exit ? "No" : "No, as no device offers it"], ...outs.map((x): [string, string] => [x.ip, x.name]), ...(a.tailscale_exit && !outs.some(x => x.ip === a.tailscale_exit) ? [[a.tailscale_exit, a.tailscale_exit] as [string, string]] : [])]} /></Field>
      {!!a.tailscale_exit && <Check on={!!a.tailscale_exit_home} set={v => ch({ tailscale_exit_home: v || undefined })}>But reach networks nearby directly</Check>}
      <Check on={!!a.tailscale_accept} set={v => ch({ tailscale_accept: v || undefined })} help="Such as your home network, if another place offers it.">Use the networks that other devices offer</Check></>}</>;
}

/** What belongs to which words, for what isn't saved yet. */
const labels: [string, (keyof T.DockerApp)[]][] = [[word("name"), ["name"]], [word("image"), ["image"]], [word("what it does"), ["comment", "web", "icon", "shell", "pages", "category", "needs"]], [word("network"), ["network", "address", "more_networks", "mac"]], [word("Tailscale"), ["tailscale", "tailscale_web", "tailscale_open", "tailscale_exit", "tailscale_exit_home", "tailscale_accept"]], [word("ports"), ["ports"]], [word("paths"), ["folders"]], [word("variables"), ["variables"]], [word("hardware"), ["gpu", "devices", "memory_mb", "cpus", "processes", "privileged"]], [word("start and updates"), ["start", "order", "wait_seconds", "restart", "stop_seconds", "updates"]], [word("more"), ["options", "command", "labels", "recipe"]]];

/** What is seldom needed. */
function Rest({ n, what, children, plain, open }: { n: number; what: string; children: ComponentChildren; plain?: boolean; open?: boolean }) {
  const [on, set] = useState(!!open);
  return <><div class="field"><span /><button type="button" class="link" aria-expanded={on} onClick={() => set(!on)}><Icon name={on ? "up" : "down"} size={15} thick={2.2} /> {on ? "Hide" : "Show"} {plain ? what : n === 1 ? `1 more that is seldom changed` : `${n} more ${what} that are seldom changed`}</button></div>{on && children}</>;
}

/** The same in the words of others, to look at or to take along. */
function Shown({ of: a }: { of: T.DockerApp }) {
  const [on, set] = useState(false), [kind, turn] = useState<"line" | "file" | "template">("line"), [v, show] = useState<T.Shown>(), [error, fail] = useState<Error>(), text = JSON.stringify(a);
  useEffect(() => { if (!on) return; const t = setTimeout(() => call<T.Shown>("POST", "/docker/shown", a).then(x => { show(x); fail(undefined); }, fail), v ? 500 : 0); return () => clearTimeout(t); }, [on, text]);
  const s = v && (kind === "line" ? v.line : kind === "file" ? v.file : v.template), secret = !!s?.includes(hidden);
  return <section class={"card part" + (on ? "" : " shut")}><header><h2><button type="button" aria-expanded={on} onClick={() => set(!on)}><Icon name="script" />What will be run<Icon name={on ? "up" : "down"} size={16} thick={2.2} /></button></h2>{on ? <div class="right">{s && <><Copy text={s} />{kind === "template" && <a class="button" download={`${a.name || "container"}.toml`} href={URL.createObjectURL(new Blob([s], { type: "text/plain" }))}>Download</a>}</>}</div> : <span class="small soft sum">as a “docker run” line, a Compose file or a template, to take along</span>}</header>
    {on && <div class="in"><div class="sides" role="radiogroup" aria-label="As what"><button type="button" role="radio" aria-checked={kind === "line"} onClick={() => turn("line")}>A “docker run” line</button><button type="button" role="radio" aria-checked={kind === "file"} onClick={() => turn("file")}>A Compose file</button><button type="button" role="radio" aria-checked={kind === "template"} onClick={() => turn("template")}>A template</button></div>{kind === "template" && <p class="small soft">Without passwords or this server's addresses. Check the folders before sharing it.</p>}{error ? <Wrong error={error} /> : <pre class="log short">{s ?? "…"}</pre>}{secret && <p class="small soft">Secret values aren't shown here. Put them in yourself.</p>}</div>}</section>;
}

/** Who uses which port, and what every container has. */
/** The server's ports by what they're for, with runs such as 5900–5999 in one. */
function kept(ports: T.PortUse[]): [string, string][] {
  const by = new Map<string, T.PortUse[]>();
  for (const p of ports) by.set(p.by, [...by.get(p.by) ?? [], p]);
  return [...by].map(([who, l]) => {
    const parts: string[] = [];
    for (const proto of ["tcp", "udp"]) {
      const n = l.filter(p => p.protocol === proto).map(p => p.port).sort((a, b) => a - b);
      for (let i = 0; i < n.length;) { let j = i; while (j + 1 < n.length && n[j + 1] === n[j]! + 1) j++; parts.push((j > i ? `${n[i]}–${n[j]}` : `${n[i]}`) + (proto === "udp" ? " UDP" : "")); i = j + 1; }
    }
    return [who, parts.join(", ")];
  });
}

function Allocations({ ports, apps, close }: { ports: T.PortUse[]; apps: T.DockerSeen[]; close: () => void }) {
  const [find, seek] = useState(""), n = +find, at_ = ports.filter(p => p.port === n), next = (() => { let i = n; while (i > 0 && i < 65535 && ports.some(p => p.port === i)) i++; return i; })(), w = find.toLowerCase();
  const of = (a: T.DockerSeen) => a.network === "none" ? "none, as it has no network" : a.network === "host" ? "those of the program, at the server" : a.network.startsWith("container:") ? `those of ${a.network.slice(10)}` : a.ports.map(q => q.outside + (q.protocol === "udp" ? " UDP" : "")).join(", ") || "none";
  return <Dialog wide cross title="Ports in use" close={close}><div class="stack"><Field label="Look for a port or a name"><Text value={find} set={seek} autofocus placeholder="8080" /></Field>
    {n > 0 && <p>{at_.length ? <><span class="warn">Port {n} is in use by {listed([...new Set(at_.map(p => p.by))])}.</span> {next} is free.</> : <span class="good">Port {n} is free.</span>}</p>}
    <div class="over tallest"><table class="small"><thead><tr><th>Container</th><th>Address</th><th>Ports of the server</th></tr></thead><tbody>{apps.filter(a => !w || n || a.name.toLowerCase().includes(w)).map(o => <tr key={o.name}><td>{o.name}</td><td class="mono">{o.network === "none" ? "none" : o.network === "host" ? outside(o) : o.address || "–"}</td><td>{of(o)}</td></tr>)}
      {kept(ports.filter(p => !p.app && (!w || n || p.by.toLowerCase().includes(w)))).map(([by, l]) => <tr key={by}><td class="soft">{by}</td><td class="soft">the server</td><td>{l}</td></tr>)}</tbody></table></div>
    <p class="small soft">The server keeps its own ports, also for what is switched off now. No container can have them.</p></div></Dialog>;
}

function Template({ close, done }: { close: () => void; done: (r: T.AppSeen) => void }) {
  const [xml, set] = useState(""), [address, at_] = useState(""), d = useDo();
  return <Dialog wide title="Use a template" close={close} submit={() => d.go(async () => done(await call<T.AppSeen>("POST", "/docker/template", xml ? { xml } : { address })))}><div class="stack"><Wrong error={d.error} />
    <p>Image, ports, folders and variables of a container. Community XML templates work too.</p>
    <Field label="The file"><input type="file" accept=".toml,.xml" onChange={async e => set(await e.currentTarget.files?.[0]?.text() ?? "")} /></Field><Field label="Or its address" help="Such as the one of the file at GitHub."><Text value={address} set={at_} placeholder="https://" disabled={!!xml} /></Field><details><summary>Or its text</summary><textarea class="mono small" rows={8} style={{ maxWidth: "none" }} aria-label="The template's text" value={xml} onInput={e => set(e.currentTarget.value)} spellcheck={false} /></details>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !xml && !address}>Use it</button></footer></div></Dialog>;
}

/** Takes a line from a program's instructions apart. */
export function FromLine(p: Page) {
  const [line, set] = useState(""), [r, show] = useState<T.AppSeen>(), d = useDo();
  if (r) return <Edit {...p} given={{ app: { ...r.app, start: true }, notes: r.notes, risks: r.risks }} />;
  return <><Subs now="" /><div class="head"><h1><Icon name="script" />From a “docker run” line</h1></div><form class="lineform" onSubmit={e => { e.preventDefault(); d.go(async () => show(await call<T.AppSeen>("POST", "/docker/line", { line }))); }}><Card><div class="stack narrow">
    <Field label="The line" help="Paste it from the app's instructions. Nothing is run; it fills in the form."><textarea class="mono" rows={10} autofocus required spellcheck={false} value={line} onInput={e => set(e.currentTarget.value)} placeholder={"docker run -d \\\n  --name=example \\\n  -p 8080:80 \\\n  -v ./data:/data \\\n  example/program:latest"} /></Field>
    <Wrong error={d.error} /></div></Card><div class="save"><button class="main" disabled={d.busy || !line.trim()}>Take it apart</button><button type="button" onClick={() => go("/docker")}>Cancel</button></div></form></>;
}

/** "Port 53 UDP". */
export const portName = (n: number, protocol: string) => protocol === "udp" ? `Port ${n} UDP` : `Port ${n}`;
