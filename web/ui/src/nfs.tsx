// The page "Linux and others (NFS)".
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, number, useGet } from "./api";
import { Fold, Line } from "./netparts";
import { address } from "./share";
import { Connected } from "./smb";
import type * as T from "./types";
import { Card, Check, Field, Link, Note, SaveBar, Select, Sure, Tag, useDo, Wrong } from "./ui";

const changesOf = (a: T.LanNFS, b: T.LanNFS): string[] => [a.enabled !== b.enabled && (b.enabled ? "NFS on" : "NFS off"), a.version_3 !== b.version_3 && "Version 3", (a.threads || 8) !== (b.threads || 8) && "Helpers"].filter(x => !!x) as string[];

/** Which computers may use a share, and how. */
export function rules(n: T.ShareNFS): string[] {
  const w = n.write.map(h => `${h} reads and writes`), r = n.read.map(h => `${h} reads`);
  return n.security === "public" ? ["Every computer reads and writes"] : n.security === "secure" ? [...w, w.length ? "all others read" : "Every computer reads"] : [...w, ...r];
}
/** A name as a shell takes it. */
const shell = (s: string) => /^[\w./:@-]+$/.test(s) ? s : `'${s.replace(/'/g, `'\\''`)}'`;

const fstab = (s: string) => s.replace(/\\/g, "\\134").replace(/ /g, "\\040").replace(/\t/g, "\\011");

export function NFS({ me }: Page) {
  const g = useGet<T.Settings>("/array/settings"), v = useGet<T.Sharing>("/network/sharing", 10), s = useGet<T.Shares>("/shares", 30), [mine, set] = useState<T.LanNFS>(), d = useDo(), [saved, mark] = useState(false), [sure, ask] = useState(false), [pick, choose] = useState("");
  if (!g.data) return <Wrong error={g.error} />;
  const was = g.data.nfs, x = mine ?? was, put = (y: Partial<T.LanNFS>) => { set({ ...x, ...y }); mark(false); }, change = me.can.includes("storage:change"), now = v.data?.nfs, offered = (s.data?.shares ?? []).filter(q => q.nfs.export !== "no"), n = now?.clients.length ?? 0, share = offered.find(q => q.name === pick) ?? offered[0];
  const send = async () => { g.set(await call<T.Settings>("PUT", "/array/settings", { nfs: x })); set(undefined); mark(true); v.again(); };
  const cut = was.enabled && n > 0 && (!x.enabled || x.version_3 !== was.version_3), short = now && now.busy_percent >= 10;
  return <><Card title="State" icon="link" right={<Tag kind={!was.enabled ? "" : now?.running ? "good" : now && offered.length ? "bad" : ""}>{!was.enabled ? "off" : !now ? "…" : now.running ? "running" : offered.length ? "doesn't run" : "waits for a share"}</Tag>}><div class="stack">
      <p>{!was.enabled ? "No share is offered over NFS now." : !now ? "" : !now.running ? offered.length ? <>The service should run, but doesn't. Its part of the <Link to="/tools/logs">log</Link> says why.</> : "It starts by itself as soon as a share is offered over NFS." : n ? `${n === 1 ? "One computer is" : number(n) + " computers are"} connected.` : "It runs, and no computer is connected now."}</p>
      <p class="soft">NFS knows no passwords: it goes by the number of the computer. Whoever sits at a computer that you allow gets in.</p></div></Card>
    {was.enabled && now?.running && <Connected busy list={now.clients} />}
    <form onSubmit={e => e.preventDefault()}><fieldset disabled={!change}><Card title="How it works"><Check on={x.enabled} set={enabled => put({ enabled })}>Offer shares over NFS</Check>{x.enabled && <Check on={x.version_3} set={version_3 => put({ version_3 })} help="Version 4 is always there. The old one is only for older devices and televisions.">Also version 3</Check>}</Card>
      {x.enabled && <Fold title="For experts" icon="tune" open={short} right={<Tag kind={short ? "warn" : ""}>{number(x.threads || 8)} helpers</Tag>}><div class="stack"><Field label="Requests at once" help="Parallel requests. 8 is default."><Select value={String(x.threads || 8)} set={t => put({ threads: +t })} of={[4, 8, 16, 32, 64, 128].map((t): [string, string] => [String(t), t === 8 ? "8, as usual" : String(t)])} /></Field>
        {now?.running && (short ? <Note kind="warn">Since it started, {number(now.busy_percent)} of 100 requests had to wait because all helpers were busy. Try {number(Math.min(128, (x.threads || 8) * 2))}.</Note> : <p class="soft">There are enough now: hardly any request had to wait.</p>)}</div></Fold>}</fieldset>
      {change && <SaveBar changes={changesOf(was, x)} busy={d.busy} error={d.error} saved={saved} undo={() => { set(undefined); d.clear(); }} save={() => cut ? ask(true) : d.go(send)} />}</form>
    {sure && <Sure title={x.enabled ? "Start NFS again?" : "Switch NFS off?"} yes={x.enabled ? "Start it again" : "Switch it off"} danger={!x.enabled} close={() => ask(false)} go={send}><p>{n === 1 ? "One computer is" : `${n} computers are`} connected. {x.enabled ? "The versions only change when the service starts again. Programs that use a file there wait meanwhile, up to one and a half minutes, and then go on." : "Programs that use a file there stop and wait until NFS is on again."}</p></Sure>}
    <Card flat title="Shares over NFS" icon="folder">{offered.length ? <div class="over"><table><thead><tr><th>Share</th><th>Which computers</th><th>Files belong to</th></tr></thead><tbody>{offered.map(q => { const r = rules(q.nfs); return <tr key={q.name}><td><Link to={address(q.name)}>{q.name}</Link></td><td>{r.length ? r.map(t => <div key={t}>{t}</div>) : <span class="soft">none was chosen, so it isn't offered</span>}</td><td class="small">{q.nfs.trust_root ? <>who wrote them <Tag kind="warn">root may do everything</Tag></> : q.nfs.keep_owners ? "who wrote them" : "everybody alike"}</td></tr>; })}</tbody></table></div> : <div class="in soft">There are none. Whether a share is offered is on the page of each <Link to="/shares">share</Link>.</div>}</Card>
    {share && <Card title="Connect from Linux" icon="script"><div class="stack">{offered.length > 1 && <Field label="Share"><Select value={share.name} set={choose} of={offered.map(q => q.name)} /></Field>}
      <p>Once, in a terminal of the other computer:</p><Line text={`sudo mkdir -p ${shell("/mnt/" + share.name)} && sudo mount -t nfs ${shell(`${location.hostname}:${s.data!.at}/${share.name}`)} ${shell("/mnt/" + share.name)}`} />
      <p>At every start of it, as a line in its file /etc/fstab:</p><Line text={`${location.hostname}:${fstab(s.data!.at + "/" + share.name)} ${fstab("/mnt/" + share.name)} nfs defaults,_netdev,nofail 0 0`} /></div></Card>}</>;
}
