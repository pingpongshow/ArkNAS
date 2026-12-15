// The people who may use the server: the list, and a page for each.
import { useRef, useState } from "preact/hooks";
import { call, Refused, sentence, useGet } from "./api";
import { Icon } from "./icons";
import type { Page } from "./main";
import { address, level, May, right } from "./share";
import type * as T from "./types";
import { Card, Check, Choice, Dialog, Field, go, Link, Note, SaveBar, Select, Sure, Tag, Text, useDo, useProof, Wrong } from "./ui";
import { word } from "./words";

export const roles: Record<string, string> = { admin: word("Administrator"), viewer: word("May look at these pages"), share: word("Only shares") };
export const person = (name: string) => "/users/" + encodeURIComponent(name);
const picture = (name: string) => `/users/${encodeURIComponent(name)}/picture`;

/** Somebody's picture, or a sign with their first letter. */
export const Face = ({ name, stamp, size = 28 }: { name: string; stamp?: string; size?: number }) => stamp
  ? <img class="person" style={{ width: size, height: size }} alt="" src={`/api/v1${picture(name)}?${stamp}`} />
  : <span class="person" style={{ width: size, height: size, fontSize: size * .46 }} aria-hidden="true">{name[0]?.toUpperCase()}</span>;

/** Makes a picture small in the browser, because phones take very large ones. The server draws it anew in any case. */
async function small(f: File): Promise<Blob> {
  if (/svg/i.test(f.type)) throw new Error(word("This kind of file can't be used as a picture."));
  const p = await createImageBitmap(f, { imageOrientation: "from-image" }).catch(() => { throw new Error(word("This file can't be read as a picture.")); });
  const side = Math.min(p.width, p.height), to = Math.min(512, side), c = document.createElement("canvas"); c.width = c.height = to;
  const g = c.getContext("2d")!; g.fillStyle = "#fff"; g.fillRect(0, 0, to, to); g.drawImage(p, (p.width - side) / 2, (p.height - side) / 2, side, side, 0, 0, to, to);
  return new Promise((yes, no) => c.toBlob(b => b ? yes(b) : no(new Error(word("This file can't be read as a picture."))), "image/jpeg", .92));
}

/** A picture that can be changed by a click or by dropping a file on it. */
export function Portrait({ name, stamp, changed }: { name: string; stamp?: string; changed: () => void }) {
  const d = useDo(), file = useRef<HTMLInputElement>(null), [over, drag] = useState(false);
  const take = (f?: File | null) => f && d.go(async () => {
    const r = await fetch("/api/v1" + picture(name), { method: "PUT", headers: { "Content-Type": "image/jpeg" }, body: await small(f) });
    if (!r.ok) { const p = await r.json().catch(() => ({ error: r.statusText, code: "failed" })); throw new Refused(sentence(p.error), p.code, r.status); }
    changed();
  });
  return <div class="portrait"><button type="button" class={over ? "over" : ""} disabled={d.busy} aria-label={`Choose a picture for ${name}`} title="Choose a picture, or drop one here" onClick={() => file.current?.click()}
    onDragOver={e => { e.preventDefault(); drag(true); }} onDragLeave={() => drag(false)} onDrop={e => { e.preventDefault(); drag(false); take(e.dataTransfer?.files[0]); }}><Face name={name} stamp={stamp} size={88} /></button>
    <input ref={file} type="file" accept="image/png,image/jpeg,image/gif,image/webp,image/heic" hidden onChange={e => { take(e.currentTarget.files?.[0]); e.currentTarget.value = ""; }} />
    {stamp ? <button type="button" class="quiet small" disabled={d.busy} onClick={() => d.go(async () => { await call("DELETE", picture(name)); changed(); })}>Back to the letter</button> : <span class="small soft">Click, or drop a picture here</span>}<Wrong error={d.error} /></div>;
}

/** A new password: once if it can be seen, otherwise twice. */
function Fresh({ first, again, setFirst, setAgain, help, required }: { first: string; again: string; setFirst: (s: string) => void; setAgain: (s: string) => void; help?: string; required?: boolean }) {
  const [seen, see] = useState(false), show = (on: boolean) => { see(on); setAgain(on ? first : ""); };
  return <div class="two"><Field label="New password" help={help}><span class="eye"><Text type={seen ? "text" : "password"} value={first} set={s => { setFirst(s); if (seen) setAgain(s); }} autocomplete="new-password" required={required} /><button type="button" class="quiet" aria-pressed={seen} aria-label={seen ? "Hide the password" : "Show the password"} title={seen ? "Hide the password" : "Show the password"} onClick={() => show(!seen)}><Icon name={seen ? "eye" : "blind"} size={18} /></button></span></Field>
    {!seen && first && <Field label="Once more" help={again && again !== first ? <span class="bad">The two passwords are different.</span> : undefined}><Text type="password" value={again} set={setAgain} autocomplete="new-password" required /></Field>}</div>;
}

export function Users(p: Page) {
  const { me, reload, path: [name] } = p, u = useGet<T.People>("/users"), shares = useGet<T.Shares>("/shares"), more = useGet<T.UserMore[]>("/users/more"), [making, make] = useState(false);
  const change = me.can.includes("users:change") && me.role === "admin", list = u.data?.users ?? [], m = (n: string) => more.data?.find(x => x.name === n);
  const uses = (n: string) => (shares.data?.shares ?? []).filter(s => s.smb.export !== "no" && s.smb.security !== "public" && (s.smb.read.includes(n) || s.smb.write.includes(n)));
  if (name !== undefined) {
    const x = list.find(q => q.name === name);
    if (!u.data || !shares.data && !shares.error) return <Wrong error={u.error} />;
    return x ? <One key={x.name} {...p} user={x} list={list} more={m(x.name)} shares={shares.data?.shares ?? []} change={change} set={u.set} setShares={shares.set} again={() => { more.again(); if (x.name === me.user) reload(); }} /> : <Note kind="warn">There is no user {name}. <Link to="/users">All users</Link></Note>;
  }
  return <>
    <div class="head"><h1>Users</h1>{change && <div class="right"><button class="main" onClick={() => make(true)}>Add a user</button></div>}</div>
    <Wrong error={u.error} />
    <Card flat><div class="over"><table><thead><tr><th>Name</th><th>These pages</th><th>Sign-in</th><th>Shares</th></tr></thead><tbody>
      {list.map(x => <tr key={x.name}><td><div class="row"><Face name={x.name} stamp={m(x.name)?.picture} /><span><Link to={person(x.name)}><strong>{x.name}</strong></Link>{x.comment && <div class="small soft">{x.comment}</div>}</span></div></td>
        <td>{roles[x.role] ?? x.role}</td><td>{!x.password ? <Tag kind="warn">no password</Tag> : x.role === "share" ? <span class="soft">password</span> : m(x.name)?.second ? "password and code" : "password"}</td>
        <td>{x.shares ? uses(x.name).map((s, i) => <>{i > 0 && ", "}<Link to={address(s.name)}>{s.name}</Link></>) : <span class="soft">has no password for shares</span>}{x.shares && !uses(x.name).length && <span class="soft">only public ones</span>}</td></tr>)}</tbody></table></div></Card>
    {change && u.data && <Least least={u.data.least_password || 8} set={u.set} />}
    {making && <Add least={u.data?.least_password || 8} close={() => make(false)} saved={(x, n) => { u.set(x); make(false); go(person(n)); }} />}
  </>;
}

/** How long a password for the pages has to be. */
function Least({ least, set }: { least: number; set: (p: T.People) => void }) {
  const d = useDo(), of = [4, 6, 8, 10, 12, 14, 16, 20, 24, 32, 64].map((n): [string, string] => [String(n), String(n)]);
  return <Card flat title="Passwords"><div class="in"><Field label="Minimum length" help="For these pages. Existing passwords stay valid until they're changed."><Select value={String(least)} disabled={d.busy} set={v => d.go(async () => set(await call<T.People>("PUT", "/users", { least_password: +v })))} of={of} /></Field><Wrong error={d.error} /></div></Card>;
}

const role: [string, string, string][] = [["share", word("No"), word("Only uses shares over the network.")], ["viewer", word("May look"), word("Sees how the server does, but changes nothing.")], ["admin", word("Administrator"), word("May do everything.")]];
const passwords = word("Windows and Macs need the password stored in an older form. For administrators it's safer to use another user for shares.");

function Add({ least, close, saved }: { least: number; close: () => void; saved: (p: T.People, name: string) => void }) {
  const [name, setName] = useState(""), [comment, setComment] = useState(""), [of, setRole] = useState("share"), [shares, setShares] = useState(true), [first, setFirst] = useState(""), [again, setAgain] = useState(""), [own, setOwn] = useState(""), d = useDo();
  return <Dialog title="Add a user" close={close} submit={() => d.go(async () => { if (first !== again) throw new Error(word("The two passwords are different.")); saved(await call<T.People>("PUT", "/users/" + encodeURIComponent(name), { comment, role: of, shares, password: first, own_password: own }), name); })}><div class="stack"><Wrong error={d.error} />
    <Field label="Name" help="Small letters and digits. It can't be changed later."><Text value={name} set={s => setName(s.toLowerCase())} autofocus autocomplete="off" required /></Field>
    <Field label="Description"><Text value={comment} set={setComment} /></Field>
    <Choice label="These pages" value={of} set={setRole} of={role} />
    <Check on={shares} set={setShares} help={passwords}>May use shares with this password</Check>
    <Fresh first={first} again={again} setFirst={setFirst} setAgain={setAgain} required help={of === "share" ? undefined : `At least ${least} characters.`} />
    <Field label="Your own password" help="To make sure that it's you."><Text type="password" value={own} set={setOwn} autocomplete="current-password" required /></Field>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !name}>Add</button></footer></div></Dialog>;
}

function One({ user, list, more, shares, me, change, set, setShares, again, reload }: Page & { user: T.UsersUser; list: T.UsersUser[]; more?: T.UserMore; shares: T.ShareSeen[]; change: boolean; set: (p: T.People) => void; setShares: (s: T.Shares) => void; again: () => void }) {
  const [comment, setComment] = useState(user.comment), [of, setRole] = useState(user.role), [uses, setUses] = useState(user.shares), [first, setFirst] = useState(""), [twice, setTwice] = useState(""), [may, allow] = useState<Record<string, string>>({});
  const [ask, about] = useState<"remove" | "second">(), [saved, done] = useState(false), [left, gone] = useState(false), [like, setLike] = useState(""), d = useDo(), [proof, sure] = useProof();
  const self = user.name === me.user, rights = me.can.includes("shares:change"), last = user.role === "admin" && !list.some(u => u.name !== user.name && u.role === "admin" && u.password);
  const now = (s: T.ShareSeen, who = user.name) => right(s, who), then = (s: T.ShareSeen) => may[s.name] ?? now(s), other = shares.filter(s => then(s) !== now(s));
  const needs = uses && !user.shares || of !== "share" && user.role === "share";
  const person = [comment !== user.comment && word("description"), of !== user.role && word("role"), uses !== user.shares && word("use of shares"), first && word("password")].filter(Boolean) as string[];
  const changes = left ? [] : [...person, ...(other.length ? [other.length === 1 ? word(`right in ${other[0]!.name}`) : word(`rights in ${other.length} shares`)] : [])];
  const reset = () => { setComment(user.comment); setRole(user.role); setUses(user.shares); setFirst(""); setTwice(""); allow({}); d.clear(); };
  const save = () => d.go(async () => {
    if (first !== twice) throw new Error(word("The two passwords are different."));
    if (needs && !first) throw new Error(user.shares || !uses ? word("The new role needs a new password.") : word("Type the password again, so that it can be used for shares too."));
    // Each of the two parts counts as a whole. The rights come first, because they need no password.
    if (other.length) { setShares(await call<T.Shares>("PUT", "/shares/access/" + encodeURIComponent(user.name), { shares: Object.fromEntries(other.map(s => [s.name, then(s)])) })); allow({}); }
    if (person.length) {
      const p = await sure(own => call<T.People>("PUT", "/users/" + encodeURIComponent(user.name), { ...(comment !== user.comment ? { comment } : {}), ...(of !== user.role ? { role: of } : {}), ...(uses !== user.shares || first ? { shares: uses } : {}), ...(first ? { password: first } : {}), own_password: own ?? "" }));
      set(p); const u = p.users.find(q => q.name === user.name); if (u) { setComment(u.comment); setRole(u.role); setUses(u.shares); } setFirst(""); setTwice(""); if (self) reload();
    }
    done(true);
  });
  const put = (f: () => void) => { f(); done(false); };
  const all = (w: string) => put(() => allow(Object.fromEntries(shares.map(s => [s.name, w])))), same = (who: string) => put(() => allow(Object.fromEntries(shares.map(s => [s.name, now(s, who)]))));
  return <div class="one">
    <div class="head"><h1><Link to="/users" class="up">Users</Link> <Icon name="right" size={16} /> {user.name}</h1></div>
    <Card title="The person"><div class="who">{change || self ? <Portrait name={user.name} stamp={more?.picture} changed={again} /> : <Face name={user.name} stamp={more?.picture} size={88} />}<dl class="facts">
      <div><dt>Name</dt><dd><strong>{user.name}</strong>{self && <> <Tag>you</Tag></>}</dd></div><div><dt>Role</dt><dd>{roles[user.role] ?? user.role}</dd></div>
      <div><dt>Password</dt><dd>{user.password ? <span class="good">set</span> : <span class="warn">none, so nobody can use this name</span>}<div class="small soft">{user.shares ? "also for shares" : "not for shares"}</div></dd></div>
      <div><dt>Second factor</dt><dd>{user.role === "share" ? <span class="soft">not needed, as these pages can't be opened</span> : more?.second ? <span class="good">on</span> : "off"}{change && !self && more?.second && <div><button type="button" onClick={() => about("second")}>Remove it …</button></div>}{self && <div><Link to="/settings/account">My account</Link></div>}</dd></div></dl></div></Card>
    <fieldset class="plain" disabled={!change}><Card title="Settings"><div class="stack">
      <Field label="Description"><Text value={comment} set={s => put(() => setComment(s))} /></Field>
      <Choice label="These pages" value={of} set={v => put(() => setRole(v))} of={role} />
      {last && of !== "admin" && <Note kind="warn">{user.name} is the only administrator. Make someone else one first.</Note>}{self && of !== "admin" && user.role === "admin" && !last && <Note kind="warn">You won't be able to change anything here afterwards.</Note>}
      <Check on={uses} set={v => put(() => setUses(v))} help={passwords}>May use shares with this password</Check>
      {change && <Fresh first={first} again={twice} setFirst={s => put(() => setFirst(s))} setAgain={setTwice} help={needs ? "It's needed for this change." : "Empty to keep the present one."} />}</div></Card></fieldset>
    <Card title="Shares" flat right={rights && shares.length > 0 && <><Select aria-label="Set all shares to" value="" set={all} of={[["", word("Set all to …")], ["no", word("Nothing")], ["read", word("Reads")], ["write", word("Reads and writes")]]} />{list.length > 1 && <Select aria-label="Same rights as" value={like} set={v => { setLike(""); if (v) same(v); }} of={[["", word("Same rights as …")], ...list.filter(u => u.name !== user.name).map((u): [string, string] => [u.name, u.name])]} />}</>}>
      {!shares.length ? <div class="in soft">There are no shares yet.</div> : <div class="over"><table class="rights"><thead><tr><th>Share</th><th>Who may use it</th><th>What {user.name} may do</th></tr></thead><tbody>{shares.map(s => <tr key={s.name}><td><Link to={address(s.name)}>{s.name}</Link></td><td>{s.smb.export === "no" ? <span class="soft">not in the network</span> : level[s.smb.security]}</td>
        <td>{s.smb.security === "public" ? <span class="soft">Everybody reads and writes, so this doesn't matter here.</span> : <May who={user.name} value={then(s)} all={s.smb.security === "secure"} off={!rights} set={w => put(() => allow({ ...may, [s.name]: w }))} />}</td></tr>)}</tbody></table></div>}
      {!user.shares && shares.length > 0 && <div class="in"><Note kind="warn">{user.name} has no password for shares, so these rights don't work yet.</Note></div>}</Card>
    {change && <Card title="Remove"><div class="row"><button type="button" class="danger" disabled={self || last} onClick={() => about("remove")}>Remove …</button><span class="small soft">{last ? "The only administrator can't be removed." : self ? "You can't remove yourself." : "Files stay."}</span></div></Card>}
    {(change || rights) && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} save={save} undo={reset} />}{proof}
    {ask === "remove" && <Sure title={`Remove ${user.name}?`} yes="Remove" danger close={() => about(undefined)} go={async () => { const p = await call<T.People>("DELETE", "/users/" + encodeURIComponent(user.name)); gone(true); setTimeout(() => { go("/users"); set(p); }); }}><p>{user.name} can't sign in or use private shares any more, and is taken out of the settings of all shares. Files stay.</p></Sure>}
    {ask === "second" && <Sure title={`Remove the second factor of ${user.name}?`} yes="Remove it" close={() => about(undefined)} go={async () => { await call("DELETE", "/auth/second/" + encodeURIComponent(user.name)); again(); }}><p>Do this when their phone is lost. Until they set it up again, the password alone is enough to sign in.</p></Sure>}
  </div>;
}
export { sentence };
