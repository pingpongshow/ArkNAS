// What counts for all shares, and how a new one begins.
import type { Page } from "./main";
import { bytes, capital, useGet } from "./api";
import { useCare } from "./care";
import type * as T from "./types";
import { Card, Check, Choice, Field, Link, Meter, Note, SaveBar, Select, Text, Wrong } from "./ui";
import { Whole } from "./whole";

const named: Partial<Record<keyof T.Settings, string>> = { shares: "Disks and new shares", direct_off: "Whole disks and pools" };

export function ShareSettings({ me, array, pools }: Page) {
  const c = useCare(), shares = useGet<T.Shares>("/shares"), users = useGet<T.People>(me.role === "admin" ? "/users" : null), change = me.can.includes("storage:change");
  if (!c.x) return <Wrong error={c.error} />;
  const s = c.x.shares, n = s.new_share, put = (y: Partial<T.ShareCare>) => c.put({ shares: y }), fresh = (y: Partial<T.ShareNew>) => put({ new_share: { ...n, ...y } });
  const disks = (array?.slots ?? []).filter(d => !d.parity && d.disk), ps = (pools ?? []).filter(p => p.known), key = (d: T.Slot) => d.name.replace(" ", "");
  const way = s.include_disks.length ? "include" : s.exclude_disks.length ? "exclude" : "all", list = way === "include" ? s.include_disks : s.exclude_disks, empty = s.being_emptied ?? [];
  const flip = (l: string[], k: string, on: boolean) => on ? [...l, k] : l.filter(x => x !== k);
  const used = (d: T.Slot) => empty.includes(key(d)) ? false : way === "include" ? list.includes(key(d)) : !list.includes(key(d));
  const places: [string, string][] = [...(disks.length ? [["array", "The array"]] as [string, string][] : []), ...ps.map((p): [string, string] => ["pool:" + p.name, `The pool ${p.name}`])], first = n.primary || places[0]?.[0] || "array";
  return <><fieldset disabled={!change}>
    {disks.length > 0 && <Card title="Disks for shares" icon="disks"><div class="stack">
      <Choice label="New files of shares may go to" value={way} set={v => put({ include_disks: v === "include" ? disks.filter(used).map(key) : [], exclude_disks: v === "exclude" ? [key(disks.at(-1)!)] : [] })} of={[["all", "All disks of the array", "Disks that are added later too."], ["exclude", "All but some"], ["include", "Only some"]]} />
      <div class="over"><table class="diskpick"><thead><tr><th>Disk</th><th>Used</th>{way !== "all" && <th>{way === "include" ? "Shares use it" : "Left out"}</th>}<th>Being emptied</th><th>New files</th></tr></thead><tbody>{disks.map(d => { const k = key(d), last = way !== "all" && list.length === 1 && list[0] === k; return <tr key={k}>
        <td><strong>{capital(d.name)}</strong></td><td>{d.room_bytes ? <div class="room"><span class="small">{bytes(d.used_bytes ?? 0)} of {bytes(d.room_bytes)}</span><Meter part={(d.used_bytes ?? 0) / d.room_bytes * 100} label={`${capital(d.name)}, used`} /></div> : <span class="soft">not open</span>}</td>
        {way !== "all" && <td><input type="checkbox" aria-label={`${way === "include" ? "Shares use" : "Leave out"} ${d.name}`} checked={list.includes(k)} disabled={last} title={last ? "One disk has to be chosen. Otherwise choose “All disks”." : undefined} onChange={e => put({ [way === "include" ? "include_disks" : "exclude_disks"]: flip(list, k, e.currentTarget.checked) })} /></td>}
        <td><input type="checkbox" aria-label={`Empty ${d.name}`} checked={empty.includes(k)} onChange={e => put({ being_emptied: flip(empty, k, e.currentTarget.checked) })} /></td>
        <td class="small">{used(d) ? <span class="good">yes</span> : <span class="soft">no</span>}</td></tr>; })}</tbody></table></div>
      {!disks.some(used) && <Note kind="bad">No disk is left for new files. Shares on the array could only be read and changed, but nothing could be added.</Note>}
      <p class="soft small">A share can narrow this further in its own settings. Files that are on a disk stay there and stay visible, whatever is chosen here. {empty.length > 0 && <>To take the files off a disk, use <Link to="/tools/shift">Move between disks</Link>.</>}</p></div></Card>}
    <Card title="A new share begins with" icon="add"><div class="stack"><p class="soft">Only what the form shows at first. Shares that exist don't change.</p><div class="two">
      <Field label="New files go to"><Select value={n.primary} set={primary => fresh({ primary, ...(primary === "array" || !primary || primary === n.secondary ? { secondary: "" } : {}) })} of={[["", disks.length || !ps.length ? "the array" : `the pool ${ps[0]!.name}`], ...places.filter(p => p[0] !== (disks.length ? "array" : "pool:" + ps[0]?.name))]} /></Field>
      {first !== "array" && <Field label="The mover takes them later to"><Select value={n.secondary || "none"} set={v => fresh({ secondary: v === "none" ? "" : v, primary: first })} of={[["none", "nowhere, they stay there"], ...places.filter(p => p[0] !== first)]} /></Field>}
      <Field label="Least free space" help="When less is free, new files go to the next disk, or to the second place."><Text class="short" value={n.minimum_free} set={minimum_free => fresh({ minimum_free })} placeholder="50GB" /></Field>
      <Field label="Who may use it"><Select value={n.security || "private"} set={v => fresh({ security: v === "private" ? "" : v })} of={[["private", "Only the users that you choose"], ["secure", "Everybody reads, some also write"], ["public", "Everybody reads and writes"]]} /></Field></div>
      <Check on={n.hidden} set={hidden => fresh({ hidden })} help="It opens for those who type its name.">Don't list it in the network</Check></div></Card>
    <Card title="Whole disks and pools in the network" icon="globe"><Check on={!c.x.direct_off} set={on => c.put({ direct_off: !on })} help="Only for the people chosen below.">Offer them</Check></Card></fieldset>
    {change && <SaveBar changes={c.changed.map(k => named[k] ?? k)} busy={c.busy} error={c.error} saved={c.saved} save={c.save} undo={c.undo} />}
    {shares.data && <Whole array={array} pools={pools ?? []} shares={shares.data.shares} users={users.data?.users ?? []} change={change && me.role === "admin"} off={c.x.direct_off} />}
    <details class="unneeded"><summary>Settings that aren't needed here</summary><ul><li><strong>User shares</strong> are always on. They are what the server is for.</li><li><strong>Exclusive shares</strong>: a share that is only on a pool is as fast as the pool by itself.</li><li><strong>Hard links</strong> always work.</li><li><strong>Direct IO</strong> and the number of open files are set by the system.</li></ul></details></>;
}
