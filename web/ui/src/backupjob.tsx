// One backup job: what, where, when, how many versions, and all of it at a glance.
import { useEffect, useState } from "preact/hooks";
import { Kept, SetEditor, sized, sizeOf, type Part } from "./backup";
import { bytes, call, number } from "./api";
import { kinds, PlaceEditor, placeSays } from "./backupplace";
import { Often, Plan, read, write, type Said } from "./fields";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Check, Choice, Field, go, Link, Note, Select, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** Parts of a set, as people call them. */
export const itemName = (i: string) => i === "arknas:settings" ? "The server's settings" : i === "arknas:containers" ? "Containers" : i.replace(/^\/mnt\/user\//, "");
export const What = ({ items, most = 8 }: { items: string[]; most?: number }) => <>{items.slice(0, most).map(itemName).join(", ")}{items.length > most && ` and ${items.length - most} more`}</>;

const steps: [string, string][] = [["what", "What"], ["where", "Where"], ["when", "When"], ["keep", "Keep"], ["review", "Review"]];
type Rhythm = Said["kind"] | "hand";
const rhythms: [Rhythm, string, string, string][] = [["hour", "Every hour", "clock", "For files that change all the time"], ["day", "Every day", "sun", "Right for most people"], ["week", "Every week", "note", "On the weekdays that you choose"], ["month", "Every month", "book", "For what hardly changes"], ["hand", "Only by hand", "start", "When you click on Run now"], ["own", "Own plan", "script", "Five fields, as in cron"]];
const first: Record<string, string> = { hour: "0 * * * *", day: "0 2 * * *", week: "0 2 * * 0", month: "0 2 1 * *", own: "0 2 * * *" };
const clever = { last: 0, hours: 0, days: 14, weeks: 8, months: 12, years: 3 };

export const metered = (v: T.BackupView, p?: T.BackupPlaceSeen) => !!p?.internet && v.rules.internet.on && v.rules.internet.budget_bytes > 0;
/** How long the first copy takes with the limit of each month. */
export function Takes({ v, size }: { v: T.BackupView; size: number }) {
  const m = size / v.rules.internet.budget_bytes;
  return m <= 1 ? null : <Note>{`The first copy of ${bytes(size)} takes about ${number(Math.ceil(m))} months with your limit of ${bytes(v.rules.internet.budget_bytes)} each month. After that, only changes are sent.`} If it's for another server, you can also carry the first copy there on a USB drive. That's in the menu of the job.</Note>;
}

export function JobEditor(p: Part) {
  const { v, change } = p, old = p.at[0] === "job" ? v.jobs.find(j => j.id === p.at[1]) : undefined;
  if (p.at[0] === "job" && !old) return <Note kind="warn">This job isn't there any more. <Link to="/backup/jobs">See all jobs</Link></Note>;
  if (!change) return <Note>You may not change backups.</Note>;
  return <Wizard {...p} old={old} />;
}

function Wizard({ old, ...p }: Part & { old?: T.BackupJobSeen }) {
  const { v, again } = p;
  const [x, put] = useState<T.BackupJob>(() => old ? { id: old.id, name: old.name, set: old.set, place: old.place, on: old.on, when: old.when, when_connected: old.when_connected, keep: old.keep, make_room: old.make_room, rank: old.rank, proof: old.proof, taken_over: old.taken_over, folder: old.folder }
    : { id: "", name: "", set: v.sets.length === 1 ? v.sets[0]!.id : "", place: v.places.length === 1 ? v.places[0]!.id : "", on: true, when: first.day, keep: { last: 14 }, make_room: false });
  const [named, own] = useState(!!old), [at, turn] = useState(old ? "review" : "what"), [making, make] = useState<"" | "set" | "place">(""), [now, run] = useState(true), d = useDo();
  const [rhythm, beat] = useState<Rhythm>(!x.when ? "hand" : read(x.when).kind);
  const s = v.sets.find(y => y.id === x.set), to = v.places.find(y => y.id === x.place), size = sizeOf(v, s), drives = to?.kind === "drive" || to?.kind === "drives";
  const used = (n: string) => v.jobs.some(j => j.id !== x.id && j.name.toLowerCase() === n.trim().toLowerCase()), offer = s && to ? `${s.name} → ${to.name}` : "", free = [offer, 2, 3, 4, 5, 6, 7].find(n => !used(typeof n === "string" ? n : `${offer} ${n}`));
  const name = named ? x.name : typeof free === "number" ? `${offer} ${free}` : offer, twice = used(name);
  const lack: [string, string][] = [...(!s ? [["what", "Choose what is backed up"]] : []), ...(!to ? [["where", "Choose where it goes"]] : []), ...(!name.trim() && s && to ? [["review", "Give the job a name"]] : []), ...(twice ? [["review", "There is another job with this name"]] : [])] as [string, string][];
  const open = (k: string) => k === "what" || k === "where" && !!s || !!s && !!to, i = steps.findIndex(y => y[0] === at), next = steps[i + 1]?.[0], before = steps[i - 1]?.[0];
  const change = (y: Partial<T.BackupJob>) => put({ ...x, ...y });
  const save = () => d.go(async () => {
    const { id } = await call<T.BackupMade>("PUT", "/backup/jobs", { ...x, name: name.trim(), when: rhythm === "hand" ? "" : x.when, when_connected: drives && x.when_connected });
    if (!old && now && x.on) await call("POST", `/backup/jobs/${id}/start`);
    again(); go("/backup/jobs");
  });
  if (making === "set") return <SetEditor {...p} done={id => { again(); change({ set: id }); make(""); }} cancel={() => make("")} />;
  if (making === "place") return <PlaceEditor {...p} done={id => { again(); change({ place: id }); make(""); }} cancel={() => make("")} />;
  const full = to && size > 0 && drives && !!to.size_bytes && size > to.size_bytes * .92;
  return <form onSubmit={e => { e.preventDefault(); if (next) { if (open(next)) turn(next); } else save(); }}>
    <Card title={old ? old.name : "New backup job"} icon="archive">
      <ol class="steps" aria-label="Steps">{steps.map(([k, t], n) => { const can = open(k), done = k === "what" ? !!s : k === "where" ? !!to : n < i && can; return <li key={k} class={(k === at ? "on " : "") + (done ? "done" : "")}><button type="button" disabled={!can} aria-current={k === at ? "step" : undefined} onClick={() => turn(k)}><span class="nr">{done && k !== at ? <Icon name="check" size={14} thick={3} /> : n + 1}</span>{t}</button></li>; })}</ol>
      <div class="stepbody"><Wrong error={d.error} />
        {at === "what" && <><p>What should be backed up?</p><div class="cards" role="radiogroup" aria-label="What">{v.sets.map(y => <Pick key={y.id} on={x.set === y.id} set={() => change({ set: y.id })} icon="cubes" title={y.name} right={sized(v, y) ? bytes(sizeOf(v, y)) : "size unknown"}><What items={y.items} most={5} /></Pick>)}
          <Pick add set={() => make("set")} title="New backup set">Choose shares and folders</Pick></div></>}
        {at === "where" && <><p>Where should it go?</p><div class="cards" role="radiogroup" aria-label="Where">{v.places.map(y => <Pick key={y.id} on={x.place === y.id} set={() => change({ place: y.id })} icon={kinds[y.kind]?.[0] ?? "folder"} title={y.name} right={y.free_bytes ? `${bytes(y.free_bytes)} free` : ""}>{placeSays(y)}</Pick>)}
          <Pick add set={() => make("place")} title="New destination">A USB drive, several drives, another server, a cloud …</Pick></div>
          {full && <Note kind="warn">{`${s!.name} has ${bytes(size)}, and there is room for ${bytes(to.size_bytes)}.`} {to.kind === "drive" ? "Use a destination with several USB drives, over which the folders are spread." : "Add another drive to this destination."}</Note>}
          {to && metered(v, to) && <Takes v={v} size={size} />}
          {to?.kind === "pool" && s && <Sendable items={s.items} />}
          {to?.kind === "folder" && <Note>Protects against deleted files, not fire, theft or a broken server. Add a second job to another place.</Note>}</>}
        {at === "when" && <><p>When should it run?</p><div class="cards six" role="radiogroup" aria-label="When">{rhythms.map(([k, t, icon, help]) => <Pick key={k} on={rhythm === k} icon={icon} title={t} set={() => { beat(k); if (k !== "hand") { const r = read(x.when ?? ""), keep = r.kind !== "own" && r.kind !== "hour" && k !== "hour" && k !== "own" && x.when; change({ when: keep ? write({ ...r, kind: k, on: r.kind === "week" ? r.on : ["0"] }) : k === "own" && x.when ? x.when : first[k] }); } }}>{help}</Pick>)}</div>
          <div class="stack">{rhythm !== "hand" && <Often key={rhythm} as={rhythm} value={x.when || first[rhythm]!} set={when => change({ when })} />}
            {drives && <Check on={!!x.when_connected} set={when_connected => change({ when_connected })} help="At any time, as soon as it's plugged in.">{to!.kind === "drive" ? "Also when the drive is connected" : "Also when one of the drives is connected"}</Check>}
            {rhythm === "hand" && !x.when_connected && <p class="small soft">You won't be reminded if you forget it.</p>}</div></>}
        {at === "keep" && <Keep x={x} set={change} kind={to?.kind ?? ""} days={v.rules.stale_days} />}
        {at === "review" && <div class="stack">
          <Field label="Name"><Text value={name} set={n => { own(true); change({ name: n }); }} required maxLength={80} placeholder="Such as Photos on the blue drive" /></Field>
          <dl class="review">{([["what", "What", s ? <><strong>{s.name}</strong>{size > 0 && `, ${bytes(size)}`}<div class="small soft"><What items={s.items} /></div></> : null], ["where", "Where", to ? <><strong>{to.name}</strong><div class="small soft">{placeSays(to)}</div></> : null],
            ["when", "When", <>{rhythm === "hand" ? "Only by hand" : <span class="cap"><Plan of={x.when || ""} /></span>}{drives && x.when_connected && <div>{to!.kind === "drive" ? "Also when the drive is connected" : "Also when one of the drives is connected"}</div>}</>], ["keep", "Keep", <><Kept of={x.keep} />{x.make_room && <div class="small soft">Fewer, if there's no room</div>}</>]] as [string, string, preact.ComponentChildren][])
            .map(([k, t, c]) => <div key={k}><dt>{t}</dt><dd>{c ?? <span class="bad">Nothing is chosen yet</span>}</dd><button type="button" class="link" onClick={() => turn(k)}>Change</button></div>)}</dl>
          {to?.internet && v.rules.internet.on && <Field label="Turn" help="If several jobs wait for the internet, those with a lower number go first."><input type="number" class="short" min={0} max={99} value={x.rank ?? 0} onInput={e => change({ rank: +e.currentTarget.value })} /></Field>}
          <Check on={x.on} set={on => change({ on })} help="Switched off, it only runs when you click on it.">Switched on</Check>
          {!old && x.on && <Check on={now} set={run} help="The first one copies everything, so it takes longest.">Run it now for the first time</Check>}
          {to?.encrypt && !to.key_saved && <Note kind="warn">This destination is encrypted, and its key isn't saved anywhere else yet. The job waits until that's done. <Link to={"/backup/place/" + to.id}>Save the key</Link></Note>}
          {lack.length > 0 && <Note kind="warn"><strong>Something is missing</strong><ul>{lack.map(([k, t]) => <li key={t}>{k === "review" ? t : <button type="button" class="link" onClick={() => turn(k)}>{t}</button>}</li>)}</ul></Note>}
        </div>}
      </div></Card>
    <div class="save wizard"><button type="button" onClick={() => go("/backup/jobs")}>Cancel</button><span class="end" />{before && <button type="button" onClick={() => turn(before)}>Back</button>}
      {old && at !== "review" && <button type="button" disabled={d.busy || lack.length > 0} onClick={save}>Save</button>}
      {next ? <button class="main" disabled={!open(next)}>Next</button> : <button class="main" disabled={d.busy || lack.length > 0}>{old ? "Save" : "Create job"}</button>}</div></form>;
}

/** Which folders can't go to a pool by snapshots. */
function Sendable({ items }: { items: string[] }) {
  const [x, set] = useState<Record<string, string>>(), d = useDo();
  useEffect(() => { d.go(async () => set(await call<Record<string, string>>("POST", "/backup/sendable", { paths: items }))); }, [items.join("\n")]);
  const bad = Object.entries(x ?? {}).filter(([, why]) => why);
  return <><Wrong error={d.error} />{bad.length > 0 && <Note kind="warn"><strong>This set can't go to a pool yet</strong><ul>{bad.map(([n, why]) => <li key={n}><strong>{itemName(n)}</strong>: {why}</li>)}</ul><p>Turn these folders into datasets on the page <Link to="/tools/zfs">ZFS</Link>, or choose a folder on the pool as the destination.</p></Note>}
    <p class="small soft">Whole datasets are sent, also files that a set leaves out by their names.</p></>;
}

/** One card to choose. */
export const Pick = ({ on, add, set, icon, title, right, children }: { on?: boolean; add?: boolean; set: () => void; icon?: string; title: string; right?: string; children?: preact.ComponentChildren }) =>
  <button type="button" class={"choice" + (on ? " on" : "") + (add ? " add" : "")} role={add ? undefined : "radio"} aria-checked={add ? undefined : !!on} onClick={set}><Icon name={add ? "add" : icon ?? "folder"} size={26} thick={1.5} /><span><strong>{title}</strong>{right && <em>{right}</em>}<small>{children}</small></span></button>;

function Keep({ x, set, kind, days }: { x: T.BackupJob; set: (y: Partial<T.BackupJob>) => void; kind: string; days: number }) {
  const k = x.keep, many = !k.last, n = (v: string) => Math.max(0, Math.min(1000, Math.floor(+v) || 0)), all = (k.hours ?? 0) + (k.days ?? 0) + (k.weeks ?? 0) + (k.months ?? 0) + (k.years ?? 0);
  const pool = kind === "pool";
  return <><p>How many versions should be kept?</p><p class="soft small">{pool ? "Each version is a snapshot. Only blocks that changed need room." : kind === "cloud" ? "Each version is complete when you look at it. A file that didn't change is stored only once." : "Each version is a complete folder. A file that didn't change needs no more room, so many versions cost little."}</p><div class="stack">
    <Choice label="Versions" value={many ? "many" : "last"} set={v => set({ keep: v === "many" ? { ...clever } : { last: 14 } })} of={[["last", "The last ones", "Simple: the oldest goes when there's a new one."], ["many", "Many now, fewer later", "One for each day, then for each week, month and year. So you can go back far."]]} />
    {many ? <><div class="chain">{([["hours", word("hours")], ["days", word("days")], ["weeks", word("weeks")], ["months", word("months")], ["years", word("years")]] as const).map(([f, t]) => <label key={f}><input type="number" min={0} max={1000} value={k[f] ?? 0} onInput={e => set({ keep: { ...k, last: 0, [f]: n(e.currentTarget.value) } })} /><span>{t}</span></label>)}</div>{!all && <p class="bad small">Keep at least one.</p>}</>
      : <Field label="How many"><input type="number" class="short" min={1} max={1000} value={k.last} onInput={e => set({ keep: { last: Math.max(1, n(e.currentTarget.value)) } })} /></Field>}
    {!pool && kind !== "cloud" && <Check on={!!x.make_room} set={make_room => set({ make_room })} help="Two versions always stay. Without this, the job stops and tells you.">Remove the oldest ones when the destination is full</Check>}
    {!pool && <Field label="Read all of it again" help={kind === "cloud" ? "All of it is loaded again and compared, so it counts for the internet." : "Each copy is compared with the checksum that was made when it was copied. This finds drives that lose data."}><Select value={x.proof ?? ""} set={proof => set({ proof })} of={[["", "Never by plan"], ["0 4 1 * *", "Every month"], ["0 4 1 */3 *", "Every three months"], ["0 4 1 */6 *", "Twice a year"]]} /></Field>}
    {days > 0 && <p class="small soft next">{`You get a message if there was no complete backup for ${days} days.`}</p>}</div></>;
}
