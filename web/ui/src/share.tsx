// The page of one share, and copying settings between shares.
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { ago, bytes, call, capital, number, sentence, useGet } from "./api";
import { Icon } from "./icons";
import type { Page } from "./main";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, go, Link, Note, SaveBar, Select, Sides, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

export const address = (name: string) => "/shares/" + encodeURIComponent(name);
export const level = { public: word("everybody"), secure: word("everybody reads"), private: word("chosen users") } as Record<string, string>;
export const place = (p: string) => p === "array" ? word("Array") : p === "none" ? word("nowhere") : word(`Pool ${p.replace(/^pool:/, "")}`);
const rights: Record<string, string> = { no: word("nothing"), read: word("reads"), write: word("reads and writes") };
export const right = (s: T.ShareShare, user: string) => s.smb.write.includes(user) ? "write" : s.smb.read.includes(user) ? "read" : "no";

export const fresh: T.ShareShare = {
  name: "", comment: "",
  placement: { primary: "array", secondary: "none", mover: "off", allocation: "high-water", split_level: "any", minimum_free: "0", include_disks: [], exclude_disks: [] },
  smb: { export: "yes", security: "private", write: [], read: [], names: "auto", time_machine: false, time_machine_size: "0" },
  nfs: { export: "no", security: "private", write: [], read: [], keep_owners: false, trust_root: false },
};

const splits: [string, string][] = [["any", word("Any folder may be spread over disks")], ["1", word("Those on the first level")], ["2", word("Those down to the second level")], ["3", word("Those down to the third level")], ["manual", word("Never choose another disk for a folder that exists")]];
const fills: [string, string][] = [["high-water", word("Fill the disks in large steps (usual)")], ["most-free", word("The one with the most free space")], ["fill-up", word("One after the other")]];
const letters: [string, string][] = [["auto", word("As Windows and Macs expect")], ["exact", word("“A” and “a” are different files")], ["lower", word("All names become small letters")]];
const said = (of: [string, string][], v: string) => of.find(x => x[0] === v)?.[1] ?? v;
const yes = (b: boolean) => b ? word("yes") : word("no");

type Part = "general" | "place" | "smb" | "rights" | "nfs";
const parts: [Part, string][] = [["place", word("Where files are kept")], ["smb", word("Windows and Mac")], ["rights", word("Rights of users")], ["nfs", word("NFS")]];

/** Every setting in words, so that people see what a change means. */
function told(x: T.ShareShare): [Part, string, string][] {
  const p = x.placement, disks = p.include_disks.length ? word(`only ${p.include_disks.join(", ")}`) : p.exclude_disks.length ? word(`all but ${p.exclude_disks.join(", ")}`) : word("all");
  return [
    ["general", word("comment"), x.comment], ["place", word("least free space"), p.minimum_free],
    ["place", word("new files go to"), place(p.primary)], ["place", word("second place"), place(p.secondary)],
    ["place", word("mover"), { "to-secondary": word("moves files to the second place"), "to-primary": word("brings files from the second place") }[p.mover] ?? word("leaves them")],
    ["place", word("which disk gets a new file"), said(fills, p.allocation)], ["place", word("folders that stay together"), said(splits, p.split_level)], ["place", word("disks"), disks],
    ["smb", word("shown in the network"), { yes: word("yes"), hidden: word("yes, but not listed") }[x.smb.export] ?? word("no")], ["smb", word("who may use it"), level[x.smb.security] ?? x.smb.security],
    ["smb", word("Time Machine"), yes(x.smb.time_machine)], ["smb", word("limit for Time Machine"), x.smb.time_machine_size === "0" ? word("none") : x.smb.time_machine_size], ["smb", word("letters in names"), said(letters, x.smb.names)],
    ...[...new Set([...x.smb.write, ...x.smb.read])].sort().map((u): [Part, string, string] => ["rights", u, rights[right(x, u)]!]),
    ["nfs", word("offered over NFS"), yes(x.nfs.export === "yes")], ["nfs", word("which computers"), x.nfs.security === "private" ? word("chosen computers") : level[x.nfs.security] ?? ""],
    ["nfs", word("computers that read and write"), x.nfs.write.join(", ")], ["nfs", word("computers that only read"), x.nfs.read.join(", ")], ["nfs", word("owners of files are kept"), yes(x.nfs.keep_owners)], ["nfs", word("administrators are trusted"), yes(x.nfs.trust_root)],
  ];
}

/** What is different, in words: the setting, what it is and what it would be. */
export function differs(a: T.ShareShare, b: T.ShareShare): [string, string, string][] {
  const x = told(a), y = told(b), nothing = word("nothing"), out: [string, string, string][] = [];
  for (const [part, label, was] of x) { const now = y.find(q => q[0] === part && q[1] === label)?.[2] ?? (part === "rights" ? nothing : ""); if (now !== was) out.push([label, was, now]); }
  for (const [part, label, now] of y) if (part === "rights" && !x.some(q => q[0] === part && q[1] === label)) out.push([label, nothing, now]);
  return out;
}

const plain = (s: T.ShareShare): T.ShareShare => ({ name: s.name, comment: s.comment, placement: { ...s.placement }, smb: { ...s.smb }, nfs: { ...s.nfs } });
/** One share with parts of another's settings. The name and the comment always stay. */
const mixed = (to: T.ShareShare, from: T.ShareShare, of: Part[]): T.ShareShare => ({
  ...plain(to), placement: of.includes("place") ? { ...from.placement } : { ...to.placement }, nfs: of.includes("nfs") ? { ...from.nfs } : { ...to.nfs },
  smb: { ...(of.includes("smb") ? from.smb : to.smb), read: of.includes("rights") ? from.smb.read : to.smb.read, write: of.includes("rights") ? from.smb.write : to.smb.write },
});

const Changes = ({ list }: { list: [string, string, string][] }) => <div class="over"><table><thead><tr><th>Setting</th><th>Now</th><th>Then</th></tr></thead><tbody>{list.map(([l, a, b]) => <tr key={l}><td>{l}</td><td class="soft">{a || "–"}</td><td><strong>{b || "–"}</strong></td></tr>)}</tbody></table></div>;
const Which = ({ of, set }: { of: Part[]; set: (p: Part[]) => void }) => <div class="field"><span>Which settings</span><div class="row">{parts.map(([k, t]) => <Check key={k} on={of.includes(k)} set={on => set(on ? [...of, k] : of.filter(x => x !== k))}>{t}</Check>)}</div></div>;

function CopyFrom({ share, shares, close, take }: { share: T.ShareShare; shares: T.ShareSeen[]; close: () => void; take: (x: T.ShareShare) => void }) {
  const [from, set] = useState(""), [of, pick] = useState<Part[]>(parts.map(p => p[0])), f = shares.find(s => s.name === from), x = f && mixed(share, f, of), list = x ? differs(share, x) : [];
  return <Dialog wide title={`Copy settings to ${share.name} from …`} close={close} submit={() => x && take(x)}><div class="stack">
    <Field label="Copy from"><Select value={from} set={set} of={[["", word("Choose a share")], ...shares.filter(s => s.name !== share.name).map((s): [string, string] => [s.name, s.name])]} /></Field><Which of={of} set={pick} />
    {f && (list.length ? <Changes list={list} /> : <p class="soft">These settings are the same already.</p>)}
    <p class="small soft">The name and the comment stay. Nothing counts before you save.</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={!list.length}>Fill them in</button></footer></div></Dialog>;
}

function CopyTo({ share, shares, close, done }: { share: T.ShareSeen; shares: T.ShareSeen[]; close: () => void; done: (x: T.Shares) => void }) {
  const [to, set] = useState<string[]>([]), [of, pick] = useState<Part[]>(parts.map(p => p[0])), d = useDo(), others = shares.filter(s => s.name !== share.name);
  const all = others.filter(s => to.includes(s.name)).map(s => { const x = mixed(s, share, of); return { x, list: differs(s, x) }; }), some = all.filter(a => a.list.length);
  return <Dialog wide title={`Copy settings of ${share.name} to …`} close={close} submit={() => d.go(async () => done(await call<T.Shares>("PUT", "/shares", { shares: some.map(a => a.x) })))}><div class="stack"><Wrong error={d.error} />
    <div class="field"><span>Copy to</span><div class="row">{others.map(s => <Check key={s.name} on={to.includes(s.name)} set={on => set(on ? [...to, s.name] : to.filter(n => n !== s.name))}>{s.name}</Check>)}</div></div><Which of={of} set={pick} />
    {all.map(a => <div key={a.x.name}><h3>{a.x.name}</h3>{a.list.length ? <Changes list={a.list} /> : <p class="soft">These settings are the same already.</p>}</div>)}
    <p class="small soft">Names and comments stay. Files that are there already stay where they are. Either all of these shares change, or none.</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !some.length}>{some.length < 2 ? "Change 1 share" : `Change ${some.length} shares`}</button></footer></div></Dialog>;
}

function Rename({ share, close, done }: { share: T.ShareSeen; close: () => void; done: (x: T.Shares, to: string) => void }) {
  const [to, set] = useState(share.name), d = useDo();
  return <Dialog title={`Rename ${share.name}`} close={close} submit={() => d.go(async () => done(await call<T.Shares>("POST", `/shares/${encodeURIComponent(share.name)}/rename`, { to }), to))}><div class="stack"><Wrong error={d.error} />
    <Field label="New name" help="Other computers and programs that use the share have to be told the new name."><Text value={to} set={set} autofocus /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !to || to === share.name}>Rename</button></footer></div></Dialog>;
}

const words = (s: string) => s.split(/[\s,]+/).filter(Boolean);

/** People and groups of an Active Directory domain who may use a share. */
function FromDomain({ smb, can, allow }: { smb: T.ShareSMB; can: (n: string) => string; allow: (n: string, w: string) => void }) {
  const v = useGet<T.LanDomainView>("/domain"), n = useGet<T.LanDomainNames>(v.data?.works ? "/domain/names" : null), [name, set] = useState("");
  const mine = [...new Set([...smb.write, ...smb.read])].filter(q => q.includes("\\")).sort();
  if (!v.data?.short && !mine.length) return null;
  const all = [...(n.data?.groups ?? []), ...(n.data?.people ?? [])], it = all.find(q => q.toLowerCase() === name.toLowerCase() || q.split("\\")[1]!.toLowerCase() === name.toLowerCase()) ?? name;
  return <fieldset><legend>From the domain {v.data?.realm}</legend><div class="stack"><Wrong error={n.error} />{!v.data?.short && <Note kind="warn">The server isn't in a domain any more, so these people can't use the share.</Note>}
    {mine.length > 0 && <table><tbody>{mine.map(q => <tr key={q}><td>{q.replace("@", "")}{q.startsWith("@") && <div class="small soft">a group</div>}</td><td><May who={q} value={can(q)} set={w => allow(q, w)} /></td></tr>)}</tbody></table>}
    {v.data?.short && <div class="row"><input list="from-domain" aria-label="Person or group" placeholder="Person or group" value={name} onInput={e => set(e.currentTarget.value)} /><datalist id="from-domain">{all.map(q => <option key={q} value={q} />)}</datalist><button type="button" disabled={!it.includes("\\") || mine.includes(it)} onClick={() => { allow(it, "write"); set(""); }}>Add</button></div>}</div></fieldset>;
}

/** What somebody may do in a share, as three buttons. In some shares everybody may read. */
export const May = ({ who, value, set, all, off }: { who: string; value: string; set: (w: string) => void; all?: boolean; off?: boolean }) =>
  <Sides off={off} label={`What ${who} may do`} value={all && value === "no" ? "read" : value} set={w => set(all && w === "read" ? "no" : w)} of={[["no", word("Nothing"), all ? word("Everybody may read this share") : undefined], ["read", word("Reads")], ["write", word("Reads and writes")]]} />;

/** Whether the share is backed up. */
function Saved({ name, admin }: { name: string; admin: boolean }) {
  const v = useGet<Record<string, T.BackupCover>>("/backup/shares", 60), c = v.data?.[name];
  if (!v.data) return null;
  return <Fact name="Backup">{!c ? <><span class="warn">not backed up</span>{admin && <div><Link to="/backup/new">Set up a backup</Link></div>}</> : <>{c.last ? <>complete {ago(c.last)}</> : <span class="warn">no complete backup yet</span>}{c.part && <div class="soft">only some of its folders</div>}{c.off && <div class="warn">its job is switched off</div>}<div class="small soft">{admin ? <Link to="/backup/jobs">{c.jobs.join(", ")}</Link> : c.jobs.join(", ")}</div></>}</Fact>;
}

/** The parts of the settings, for a share that is there and for a new one. */
function Parts({ x, set, share, isNew, exists, users, pools, array, readers, writers, setReaders, setWriters }: { x: T.ShareShare; set: (x: T.ShareShare) => void; share: T.ShareShare; isNew: boolean; exists?: boolean; users: T.UsersUser[]; pools: T.Pool[]; array?: T.Array; readers: string; writers: string; setReaders: (s: string) => void; setWriters: (s: string) => void }) {
  const at = (p: Partial<T.SharePlace>) => set({ ...x, placement: { ...x.placement, ...p } }), smb = (p: Partial<T.ShareSMB>) => set({ ...x, smb: { ...x.smb, ...p } }), nfs = (p: Partial<T.ShareNFS>) => set({ ...x, nfs: { ...x.nfs, ...p } });
  const p = x.placement, hasArray = !!array?.slots.length, onArray = p.primary === "array" || p.secondary === "array";
  const places: [string, string][] = [...(hasArray || onArray ? [["array", word("The array")]] as [string, string][] : []), ...pools.filter(q => q.known).map(q => ["pool:" + q.name, word(`The pool ${q.name}`)] as [string, string])];
  const way = p.secondary === "none" ? "stay" : p.mover === "to-secondary" ? "move" : p.mover === "to-primary" ? "back" : "over";
  const other = places.filter(q => q[0] !== p.primary), disks = (array?.slots ?? []).filter(s => !s.parity).map(s => s.name.replace(" ", "")), mode = p.include_disks.length ? "include" : p.exclude_disks.length ? "exclude" : "all";
  const allow = (n: string, w: string) => smb({ write: [...x.smb.write.filter(u => u !== n), ...(w === "write" ? [n] : [])], read: [...x.smb.read.filter(u => u !== n), ...(w === "read" ? [n] : [])] });
  useEffect(() => { if (isNew && places.length && !places.some(q => q[0] === p.primary)) at({ primary: places[0]![0] }); }, [places.length]);
  return <>
    <Card title="General"><div class="two">
      {isNew && <Field label="Name" help={exists ? <span class="bad">There is a share with this name.</span> : "It's also the name of the folder."}><Text value={x.name} set={name => set({ ...x, name })} autofocus required /></Field>}
      <Field label="Comment" help="Other computers show it next to the name."><Text value={x.comment} set={comment => set({ ...x, comment })} /></Field>
      <Field label="Least free space" help="Below this, new files go elsewhere. Set it higher than your largest file."><Text class="short" value={p.minimum_free} set={minimum_free => at({ minimum_free })} placeholder="50GB" /></Field></div></Card>
    <Card title="Where its files are kept"><div class="stack">
      {!places.length && <Note kind="warn">There is no array and no pool yet. Set one up first.</Note>}
      <div class="two">
        <Field label="New files go to"><Select value={p.primary} set={v => at({ primary: v, ...(v === p.secondary || v === "array" ? { secondary: "none", mover: "off" } : {}) })} of={places} /></Field>
        {other.length > 0 && p.primary !== "array" && <Field label="And later"><Select value={way} set={w => at(w === "stay" ? { secondary: "none", mover: "off" } : { secondary: p.secondary !== "none" ? p.secondary : other[0]![0], mover: { move: "to-secondary", back: "to-primary" }[w] ?? "off" })} of={[["stay", word("They stay there")], ["move", word("The mover takes them to a second place")], ["back", word("The mover brings files from the second place here")], ["over", word("Use a second place only when the first is full")]]} /></Field>}
        {way !== "stay" && <Field label="Second place"><Select value={p.secondary} set={secondary => at({ secondary })} of={other} /></Field>}
      </div>
      {onArray && <><h3>On the array's disks</h3><div class="two">
        <Field label="Which disk gets a new file"><Select value={p.allocation} set={allocation => at({ allocation })} of={fills} /></Field>
        <Field label="Folders that stay together" help="For example 1: everything in a folder directly below the share stays on one disk."><Select value={p.split_level} set={split_level => at({ split_level })} of={splits} /></Field>
        <Field label="Disks"><Select value={mode} set={m => at({ include_disks: m === "include" ? disks.slice(0, 1) : [], exclude_disks: m === "exclude" ? disks.slice(0, 1) : [] })} of={[["all", word("Use all of them")], ["include", word("Only these")], ["exclude", word("All but these")]]} /></Field></div>
        {mode !== "all" && <div class="row">{disks.map(n => { const k = mode === "include" ? "include_disks" : "exclude_disks"; return <Check key={n} on={p[k].includes(n)} set={on => at({ [k]: on ? [...p[k], n] : p[k].filter(q => q !== n) })}>{capital(n)}</Check>; })}</div>}</>}
    </div></Card>
    <Card title="Windows and Mac (SMB)"><div class="stack">
      <div class="two"><Choice label="Show it in the network" value={x.smb.export} set={v => smb({ export: v })} of={[["yes", word("Yes")], ["hidden", word("Yes, but don't list it"), word("It opens for those who type its name.")], ["no", word("No")]]} />
        {x.smb.export !== "no" && <Choice label="Who may use it" value={x.smb.security} set={v => smb({ security: v })} of={[["private", word("Only the users below")], ["secure", word("Everybody reads, the users below also write")], ["public", word("Everybody reads and writes"), word("Even without a password. Everyone in your network can change and delete these files.")]]} />}</div>
      {x.smb.export !== "no" && x.smb.security !== "public" && (users.length ? <div class="over"><table class="rights"><tbody>{users.map(u => <tr key={u.name}><td><Link to={"/users/" + encodeURIComponent(u.name)}>{u.name}</Link>{!u.shares && <div class="small soft">Has no password for shares yet. Set it under Users.</div>}</td><td><May who={u.name} value={right(x, u.name)} all={x.smb.security === "secure"} set={w => allow(u.name, w)} /></td></tr>)}</tbody></table></div> : <p class="soft">There are no users yet.</p>)}
      {x.smb.export !== "no" && x.smb.security !== "public" && <FromDomain smb={x.smb} can={n => right(x, n)} allow={allow} />}
      {x.smb.export !== "no" && <div class="two"><Check on={x.smb.time_machine} set={v => smb({ time_machine: v })} help="Macs offer it as a place for their backups.">For Time Machine</Check>
        {x.smb.time_machine && <Field label="At most" help="Empty for no limit. Without one, a Mac fills the whole share."><Text class="short" value={x.smb.time_machine_size === "0" ? "" : x.smb.time_machine_size} set={v => smb({ time_machine_size: v || "0" })} placeholder="500GB" /></Field>}
        <Field label="Large and small letters in names"><Select value={x.smb.names} set={v => smb({ names: v })} of={letters} /></Field></div>}
    </div></Card>
    <Card title="Linux and others (NFS)"><div class="stack">
      <Check on={x.nfs.export === "yes"} set={v => nfs({ export: v ? "yes" : "no" })} help="NFS knows computers, not people: whoever uses an allowed computer may use the share.">Offer it over NFS</Check>
      {x.nfs.export === "yes" && <><div class="two"><Choice label="Which computers" value={x.nfs.security} set={v => nfs({ security: v })} of={[["private", word("Only those below")], ["secure", word("All read, those below also write")], ["public", word("All read and write")]]} />
        {x.nfs.security !== "public" && <div class="stack"><Field label="These read and write" help="Addresses, networks or names, such as 192.168.1.20 or 192.168.1.0/24"><Text value={writers} set={setWriters} /></Field>{x.nfs.security === "private" && <Field label="These only read"><Text value={readers} set={setReaders} /></Field>}</div>}</div>
        <Check on={x.nfs.keep_owners} set={v => nfs({ keep_owners: v })} help="Otherwise all files belong to the same user, which avoids trouble between computers.">Keep the owners of files</Check>
        {x.nfs.keep_owners && <Check on={x.nfs.trust_root} set={v => nfs({ trust_root: v })} help="Whoever is administrator there may then change every file in this share.">Trust the administrators of those computers</Check>}</>}
    </div></Card></>;
}

/** The form's state. The lists of computers stay as somebody types them. */
function useShare(share: T.ShareShare) {
  const [x, set] = useState(() => plain(share)), [readers, setReaders] = useState(share.nfs.read.join(", ")), [writers, setWriters] = useState(share.nfs.write.join(", "));
  const put = (s: T.ShareShare) => { set(plain(s)); setReaders(s.nfs.read.join(", ")); setWriters(s.nfs.write.join(", ")); };
  return { x, set, put, readers, setReaders, writers, setWriters, whole: { ...x, nfs: { ...x.nfs, read: words(readers), write: words(writers) } } as T.ShareShare };
}

export function NewShare({ taken, users, pools, array, close, saved }: { taken: string[]; users: T.UsersUser[]; pools: T.Pool[]; array?: T.Array; close: () => void; saved: (x: T.Shares, name: string) => void }) {
  const g = useGet<T.Settings>("/array/settings"), [first, begin] = useState<T.ShareShare>();
  useEffect(() => { if (first || !g.data && !g.error) return; begin(asUsual(g.data?.shares.new_share)); }, [g.data, g.error]);
  return first ? <NewForm first={first} taken={taken} users={users} pools={pools} array={array} close={close} saved={saved} /> : null;
}
/** A new share with the values that the owner usually wants. */
const asUsual = (n?: T.ShareNew): T.ShareShare => !n ? fresh : { ...fresh, smb: { ...fresh.smb, security: n.security || "private", export: n.hidden ? "hidden" : "yes" },
  placement: { ...fresh.placement, primary: n.primary || "array", minimum_free: n.minimum_free || "0", ...(n.secondary && n.secondary !== "none" && n.primary && n.primary !== "array" ? { secondary: n.secondary, mover: "to-secondary" } : {}) } };

function NewForm({ first, taken, users, pools, array, close, saved }: { first: T.ShareShare; taken: string[]; users: T.UsersUser[]; pools: T.Pool[]; array?: T.Array; close: () => void; saved: (x: T.Shares, name: string) => void }) {
  const f = useShare(first), d = useDo(), exists = taken.some(t => t.toLowerCase() === f.x.name.toLowerCase());
  return <form onSubmit={e => { e.preventDefault(); d.go(async () => saved(await call<T.Shares>("PUT", "/shares/" + encodeURIComponent(f.x.name), f.whole), f.x.name)); }}>
    <div class="head"><h1>A new share</h1><div class="right"><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !f.x.name || exists}>Make it</button></div></div>
    <Wrong error={d.error} /><Parts {...f} share={first} isNew exists={exists} users={users} pools={pools} array={array} /></form>;
}

const Fact = ({ name, children }: { name: string; children?: ComponentChildren }) => <div><dt>{name}</dt><dd>{children}</dd></div>;

export function One({ share, list, me, users, pools, array, set, size, counting, docker }: Page & { share: T.ShareSeen; list: T.ShareSeen[]; users: T.UsersUser[]; set: (x: T.Shares) => void; size: (names: string[]) => Promise<unknown>; counting: Error | undefined; docker?: boolean }) {
  const [base, begin] = useState<T.ShareShare>(() => plain(share)), f = useShare(share), d = useDo(), m = useDo(), e = useGet<T.Hollow>(`/shares/${encodeURIComponent(share.name)}/empty`);
  const [ask, about] = useState<"rename" | "remove" | "from" | "to">(), [saved, done] = useState(false), [left, gone] = useState(false), mover = useGet<T.Mover>("/mover", 5);
  const change = me.can.includes("shares:change") && !share.system, i = list.findIndex(s => s.name === share.name), before = list[i - 1], after = list[i + 1];
  const people = new Set([...base.smb.write, ...base.smb.read, ...f.whole.smb.write, ...f.whole.smb.read]), changes = change && !left ? differs(base, f.whole).map(c => c[0]) : [], there = JSON.stringify(plain(share)), moved = there !== JSON.stringify(base);
  useEffect(() => { if (moved && !changes.length) { begin(plain(share)); f.put(share); } }, [there]);
  const save = () => d.go(async () => { const x = await call<T.Shares>("PUT", "/shares/" + encodeURIComponent(share.name), f.whole), s = x.shares.find(q => q.name === share.name); if (s) { begin(plain(s)); f.put(s); } set(x); done(true); });
  const on = share.on.map(n => capital(n.replace(/^disk(\d+)$/, "disk $1"))).join(", "), z = share.size;
  return <div class="one">
    <div class="head"><h1><Link to="/shares" class="up">Shares</Link> <Icon name="right" size={16} /> {docker && <><Link to="/shares/:docker" class="up">Docker</Link> <Icon name="right" size={16} /> </>}{share.name}</h1><div class="right">
      <button type="button" class="step" disabled={!before} aria-label={before ? `Previous share: ${before.name}` : "Previous share"} title={before?.name} onClick={() => go(address(before!.name))}><Icon name="left" thick={2.4} /></button>
      <button type="button" class="step" disabled={!after} aria-label={after ? `Next share: ${after.name}` : "Next share"} title={after?.name} onClick={() => go(address(after!.name))}><Icon name="right" thick={2.4} /></button></div></div>
    <Wrong error={m.error ?? counting} />
    {share.system && <Note>The server keeps its own packages here, such as drivers. It isn't shared on the network, and its settings stay as they are.</Note>}
    <Card title="The share" right={<>{me.role === "admin" && share.ready && <Link class="button" to={"/tools/files#/mnt/user/" + encodeURIComponent(share.name)}>Look at its files</Link>}{change && share.placement.mover !== "off" && <button type="button" disabled={m.busy || !!mover.data?.now} onClick={() => m.go(() => call("POST", "/mover/start", { shares: [share.name] })).then(mover.again)}>{mover.data?.now ? "The mover is running" : "Move its files now"}</button>}</>}><dl class="facts">
      <Fact name="State">{share.ready ? <span class="good">ready</span> : <span class="warn">{share.why ? sentence(share.why) : "It can't be used now."}</span>}{e.data && <div>{e.data.empty ? "It's empty" : "It has files"}</div>}{!share.set && <div class="soft">It has no settings of its own yet</div>}</Fact>
      <Fact name="Size">{z?.now ? <span class="soft">{z.now === "waiting" ? word("waiting") : word("calculating")} …</span> : z?.ended ? <>{bytes(z.bytes)}<div class="soft">{number(z.files)} files, calculated {ago(z.ended)}{z.why && ", not complete"}</div>{z.on.length > 1 && <div class="small soft">{z.on.map(p => `${p.name}: ${bytes(p.bytes)}`).join(", ")}</div>}</> : <span class="soft">not calculated yet</span>}{change && !z?.now && <div><button type="button" title="It reads every folder, so it wakes sleeping disks" onClick={() => size([share.name])}>{z?.ended ? "Calculate again" : "Calculate"}</button></div>}</Fact>
      <Fact name="Free">{share.ready || share.free_bytes ? bytes(share.free_bytes) : "–"}</Fact>
      <Fact name="Files are on">{on || <span class="soft">nowhere yet</span>}</Fact>
      <Saved name={share.name} admin={me.role === "admin"} /></dl></Card>
    {moved && changes.length > 0 && <Note kind="warn">Somebody else has changed this share meanwhile. Saving replaces that. <button type="button" onClick={() => { begin(plain(share)); f.put(share); }}>Show the present settings</button></Note>}
    <fieldset class="plain" disabled={!change}>{change && list.length > 1 && <div class="row copies"><button type="button" onClick={() => about("from")}>Copy settings from …</button><button type="button" disabled={changes.length > 0} title={changes.length ? "Save your changes first" : undefined} onClick={() => about("to")}>Copy settings to …</button></div>}
      <Parts {...f} set={x => { f.set(x); done(false); }} share={share} isNew={false} users={users} pools={pools ?? []} array={array} /></fieldset>
    {change && <Card title="Rename or remove"><div class="row"><button type="button" disabled={changes.length > 0} onClick={() => about("rename")}>Rename …</button><button type="button" class="danger" onClick={() => about("remove")}>Remove …</button><span class="small soft">Only an empty share can be removed.</span></div></Card>}
    {change && <SaveBar changes={changes.filter(c => !people.has(c))} own={changes.filter(c => people.has(c))} busy={d.busy} error={d.error} saved={saved} save={save} undo={() => { f.put(base); d.clear(); }} />}
    {ask === "from" && <CopyFrom share={f.whole} shares={list} close={() => about(undefined)} take={x => { f.put(x); done(false); about(undefined); }} />}
    {ask === "to" && <CopyTo share={share} shares={list} close={() => about(undefined)} done={x => { set(x); about(undefined); }} />}
    {ask === "rename" && <Rename share={share} close={() => about(undefined)} done={(x, to) => { go(address(to)); set(x); }} />}
    {ask === "remove" && <Sure title={`Remove the share ${share.name}?`} yes="Remove it" danger close={() => about(undefined)} go={async () => { const x = await call<T.Shares>("DELETE", "/shares/" + encodeURIComponent(share.name)); gone(true); setTimeout(() => { go(docker ? "/shares/:docker" : "/shares"); set(x); }); }}><p>Only an empty share can be removed. If files are in it, the server refuses, and nothing is deleted.</p></Sure>}
  </div>;
}

export const Exported = ({ x }: { x: T.ShareSeen }) => x.smb.export === "no" || x.system ? <span class="soft">disabled</span> : <><strong class="good">enabled</strong>{x.smb.export === "hidden" && <> <Tag>hidden</Tag></>}{x.smb.time_machine && <> <Tag>Time Machine</Tag></>}</>;
