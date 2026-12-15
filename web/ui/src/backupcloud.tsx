// What a cloud needs to be reached: which one, who one is there, the folder, and a test.
import { useEffect, useState } from "preact/hooks";
import { bytes, call, useGet } from "./api";
import { Pick } from "./backupjob";
import type * as T from "./types";
import { Check, Dialog, Field, Note, Select, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

type Values = Record<string, string>;
type Props = { x: T.BackupPlace; change: (y: Partial<T.BackupPlace>) => void; secret: Values; hide: (s: Values | ((was: Values) => Values)) => void; of?: T.BackupPlaceSeen; full: (b: boolean) => void };
const icons: Values = { s3: "cubes", b2: "archive", webdav: "globe", sftp: "server", drive: "globe", onedrive: "globe", dropbox: "globe" };
const tries: Record<string, string> = { bucket: "Bucket", folder: "Folder" };

/** The name of a kind of cloud. */
export const cloudName = (id?: string) => ({ s3: "S3", b2: "Backblaze B2", webdav: "WebDAV", sftp: "SFTP", drive: "Google Drive", onedrive: "OneDrive", dropbox: "Dropbox" } as Values)[id ?? ""] ?? id ?? "";

export function CloudFields({ x, change, secret, hide, of, full }: Props) {
  const kinds = useGet<T.BackupCloudKind[]>("/backup/clouds"), was = useGet<T.BackupCloudAccess>(of ? `/backup/places/${of.id}/access` : null), k = kinds.data?.find(y => y.id === x.cloud);
  const [seen, look] = useState<T.BackupCloudSeen>(), [at, sign] = useState<T.BackupCloudSignIn>(), [back, type] = useState(""), [signed, done] = useState(false), [list, show] = useState<string[]>(), d = useDo();
  const value = (f: T.BackupCloudField) => secret[f.name] ?? was.data?.values[f.name] ?? (f.kind === "choice" ? f.choices![0]!.value : ""), kept = (f: T.BackupCloudField) => !!was.data?.has.includes(f.name) && secret[f.name] === undefined;
  const inside = !k?.sign_in || signed || !!was.data?.signed_in, ready = !!k && inside && k.fields.every(f => !f.needed || kept(f) || !!value(f).trim());
  useEffect(() => full(ready && !!x.path?.trim()), [ready, x.path]);
  // The first choice of a list counts too, so it's sent like something that was chosen.
  const given = (): Values => ({ ...Object.fromEntries((k?.fields ?? []).filter(f => f.kind === "choice").map(f => [f.name, value(f)])), ...secret });
  const put = (y: Values) => { look(undefined); hide(s => ({ ...given(), ...s, ...y })); }; // a password manager fills in several at once
  const body = (more?: Values, path = x.path ?? "") => ({ place: { id: of?.id ?? "", kind: "cloud", name: x.name, cloud: x.cloud, path }, values: { ...given(), ...more } });
  const test = (more?: Values) => d.go(async () => { if (more) hide({ ...given(), ...more }); else hide(given()); look(await call<T.BackupCloudSeen>("POST", "/backup/clouds/test", body(more))); });
  const choose = (path: string) => { look(undefined); change({ path }); };
  if (!kinds.data || of && !was.data) return <Wrong error={kinds.error ?? was.error} />;
  if (!k) return <div class="field" role="group" aria-label="Kind of cloud"><span>Kind of cloud</span><div class="cards">{kinds.data.map(y => <Pick key={y.id} icon={icons[y.id]} title={y.name} set={() => { hide({}); change({ cloud: y.id, path: "" }); }}>{y.help ?? ""}</Pick>)}</div></div>;
  const field = (f: T.BackupCloudField) => f.name === "known" ? null : <Field key={f.name} label={f.label} help={f.help}>
    {f.kind === "choice" ? <Select value={value(f)} set={v => put({ [f.name]: v })} of={f.choices!.map((c): [string, string] => [c.value, c.label])} />
      : f.kind === "secret" ? <input type="password" autocomplete="off" value={secret[f.name] ?? ""} required={f.needed && !kept(f)} placeholder={kept(f) ? word("saved") : ""} onInput={e => { const v = e.currentTarget.value; if (!v && was.data?.has.includes(f.name)) { const { [f.name]: _, ...rest } = given(); look(undefined); hide(rest); } else put({ [f.name]: v }); }} />
      : <Text value={value(f)} set={v => put(f.name === "host" || f.name === "port" ? { [f.name]: v, known: "" } : { [f.name]: v })} required={f.needed} placeholder={f.example} />}</Field>;
  const known = secret.known || was.data?.values.known, strange = !!seen?.known && seen.known !== known, word_ = tries[k.path] ?? "Folder", under = x.path && !x.path.endsWith("/") ? x.path + "/" : x.path ?? "";
  return <>
    <div class="field"><span>Kind of cloud</span><div class="row"><strong>{k.name}</strong>{!of && <button type="button" class="link" onClick={() => { hide({}); look(undefined); done(false); sign(undefined); change({ cloud: undefined, path: "" }); }}>Choose another</button>}</div>{k.help && <p class="small soft">{k.help}</p>}</div>
    {k.fields.filter(f => !f.more).map(field)}
    {k.fields.some(f => f.more) && <details><summary>An own client ID</summary><div class="stack">{k.fields.filter(f => f.more).map(field)}</div></details>}
    {k.sign_in && <div class="field"><span>Sign in</span><div class="stack"><div class="row">{inside && <Tag kind="good">signed in</Tag>}<button type="button" class={inside ? "" : "main"} disabled={d.busy} onClick={() => d.go(async () => { type(""); sign(await call<T.BackupCloudSignIn>("POST", "/backup/clouds/signin", body())); })}>{inside ? "Sign in again …" : `Sign in to ${k.name} …`}</button></div></div></div>}
    {inside && <><Field label={word_} help={k.path === "bucket" ? "The bucket, and a folder in it if you like, such as backups/attic. Each job gets a folder of its own in it." : "Each job gets a folder of its own in it."}><div class="row"><Text value={x.path ?? ""} set={choose} required placeholder={k.path === "bucket" ? "my-bucket/backups" : "backups"} /><button type="button" disabled={d.busy} onClick={() => d.go(async () => show(await call<string[]>("POST", "/backup/clouds/folders", body())))}>Look there</button></div></Field>
      {list && <div class="field"><span /><div class="chips">{x.path && <button type="button" class="quiet" onClick={() => { const up = x.path!.split("/").slice(0, -1).join("/"); choose(up); d.go(async () => show(await call<string[]>("POST", "/backup/clouds/folders", body(undefined, up)))); }}>One up</button>}{list.slice(0, 60).map(f => <button type="button" key={f} onClick={() => { const to = under + f; choose(to); d.go(async () => show(await call<string[]>("POST", "/backup/clouds/folders", body(undefined, to)))); }}>{f}</button>)}{!list.length && <span class="small soft">There are no folders in it yet.</span>}</div></div>}
      <Check on={!!x.encrypt} disabled={!!of} set={encrypt => change({ encrypt, key_saved: false })} help={of ? "This can't be changed for a destination that is there. Make a new one for that." : "Before anything is sent. The cloud sees neither names nor contents. Afterwards you get a key: without it, nobody can read the backup, not even you."}>Encrypt it on this server</Check>
      {!of && x.encrypt && <details><summary>A backup is there already</summary><Field label="Its key" help="Its versions are reused, so nothing is sent twice."><Text class="mono" value={secret.key ?? ""} set={key => hide({ ...given(), key })} autocomplete="off" /></Field></details>}
      <div class="field"><span>Connection</span><div class="stack">
        {(!seen || seen.ok || !strange && !seen.missing) && <div class="row"><button type="button" disabled={d.busy || !ready} onClick={() => test()}>{d.busy ? "Connects …" : seen ? "Test again" : "Test the connection"}</button></div>}
        {seen && strange && <Note><strong>Is this the right server?</strong><p>It says that its key is:</p><p class="mono wraps">{seen.fingerprint}</p><p class="small soft">Compare it with what the company shows. Once you confirm it, no other server can take its place.</p><button type="button" class="main" disabled={d.busy} onClick={() => test({ known: seen.known! })}>Yes, that's it</button></Note>}
        {seen && !strange && !seen.ok && <Note kind="warn">{seen.why && seen.why[0]!.toUpperCase() + seen.why.slice(1)}.{seen.missing && <> <button type="button" class="link" disabled={d.busy} onClick={() => d.go(async () => look(await call<T.BackupCloudSeen>("POST", "/backup/clouds/folder", body())))}>Make it</button></>}{seen.our_key && !value({ name: "pass" } as T.BackupCloudField) && <><p class="small">If it has no password, add this line there to <span class="mono">.ssh/authorized_keys</span>:</p><pre class="mono small wrapline">{seen.our_key}</pre></>}</Note>}
        {seen?.ok && <Note kind="good">It works: a small file was written there, read and deleted.{!!seen.free_bytes && ` There is room for ${bytes(seen.free_bytes)}.`}</Note>}
      </div></div></>}
    <Wrong error={d.error} />
    {at && <Dialog title={`Sign in to ${k.name}`} close={() => sign(undefined)} submit={() => d.go(async () => { await call("POST", "/backup/clouds/signin/" + at.id, { address: back.trim() }); hide({ ...given(), sign_in: at.id }); done(true); sign(undefined); })}><div class="stack"><Wrong error={d.error} />
      <ol class="told"><li><a class="button main" href={at.url} target="_blank" rel="noreferrer">{`Open ${k.name}`}</a><br />Sign in there, and agree.</li><li>The last page can't be opened. That's as it should be. Copy its whole address from the top of the browser.</li></ol>
      <Field label="Address of the last page"><Text class="mono" value={back} set={type} placeholder="http://127.0.0.1:53682/?state=…" required autocomplete="off" /></Field>
      <p class="small soft">ArkNAS gets no password. You can take its access away at any time in your account there.</p>
      <footer><button type="button" onClick={() => sign(undefined)}>Cancel</button><button class="main" disabled={d.busy || !back.trim()}>Done</button></footer></div></Dialog>}</>;
}
