// New versions of the system: from ArkNAS's releases on GitHub, an address of one's own, or a file.
import type { Page } from "./main";
import { useRef, useState } from "preact/hooks";
import { ago, bytes, call, day, sentence, span, useGet, when } from "./api";
import { Icon } from "./icons";
import { upload } from "./send";
import { Show } from "./text";
import { Power } from "./power";
import type * as T from "./types";
import { Card, Choice, Dialog, Field, Link, Meter, Note, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

/** What the server says it's doing. */
const steps: Record<string, string> = { "writing the update to the stick": word("Writing to the stick"), "checking what was written": word("Checking what was written") };

export function Updates({ me }: Page) {
  const g = useGet<T.UpdateView>("/system/update", 3), d = useDo(), [sent, far] = useState<number>(), [box, ask] = useState<"" | "back" | "restart">(""), [later, plan] = useState(false), [more, open] = useState(false), [too, take] = useState(false), pick = useRef<HTMLInputElement>(null);
  const v = g.data, change = me.role === "admin" && me.can.includes("system:change"), nvidia = useGet<T.ExtraView>(me.role === "admin" ? "/packages/nvidia" : null, 10).data;
  if (!v) return <Wrong error={g.error} />;
  const go = (what: string) => d.go(async () => { g.set(await call<T.UpdateView>("POST", "/system/update/" + what)); });
  const file = (f?: File) => f && d.go(async () => { far(0); try { g.set(await upload("/system/update/file", f, far) as T.UpdateView); } finally { far(undefined); if (pick.current) pick.current.value = ""; } });
  const sending = sent !== undefined && sent < 100, work = !!v.busy || sent !== undefined, busy = work || d.busy, newer = v.found && v.found.build > v.running.build && v.found.build !== v.other?.build ? v.found : undefined, trial = !!v.trial && !v.confirmed, next = !!v.next && !!v.other, failed = !!v.failed && !!v.other && !next, older = v.other && v.other.build < v.running.build;
  const state: [string, string, preact.ComponentChildren] = work ? ["arrive", "busy", sending ? "Sending the file" : steps[v.busy ?? ""] ?? sentence(v.busy ?? word("checking the file")).replace(/\.$/, "")] : next ? ["restart", "good", <>ArkNAS {v.other!.version} starts at the next restart</>] : trial ? ["clock", "", <>ArkNAS {v.running.version} is being tried</>] : newer ? ["arrive", "good", <>ArkNAS {newer.version} is ready</>] : failed ? ["alert", "warn", <>ArkNAS {v.other!.version} didn't work here</>] : v.from && !v.looked && !v.why ? ["note", "", <>ArkNAS {v.running.version}</>] : ["check", "good", v.from && v.looked ? "Up to date" : <>ArkNAS {v.running.version}</>];
  const facts = <dl class="facts"><dt>Current version</dt><dd>{v.running.version} <span class="soft">with Linux {v.running.kernel}</span></dd>
    <dt>New version</dt><dd>{newer ? <><strong>{newer.version}</strong> <span class="soft">with Linux {newer.kernel}, {bytes(newer.bytes)}</span></> : v.looked ? "None" : "–"}</dd>
    <dt>Last check</dt><dd>{v.looked ? ago(v.looked) : "Never"}</dd></dl>;
  const away = v.away_seconds ? span(v.away_seconds) : word("a few minutes");
  return <>
    <Wrong error={d.error ?? g.error} />
    <section class="card big"><div class={"stateIcon " + state[1]}><Icon name={state[0]} size={34} thick={1.8} /></div><div class="stack"><h2>{state[2]}</h2>
      {work ? <>{(sending || v.busy === "writing the update to the stick") && <div class="row"><div class="far"><Meter part={sending ? sent! : v.percent ?? 0} label="Update" /></div><span class="num">{Math.round(sending ? sent! : v.percent ?? 0)} %</span></div>}<p class="small soft">The server doesn't restart by itself.</p></>
        : next ? <><p>Until then everything goes on as before with {v.running.version}. {v.restart ? <strong>The server restarts by itself on {when(v.restart)}.</strong> : "The server doesn't restart by itself."} It's away for about {away}. If the new version doesn't run well, this one comes back.</p>
          {nvidia?.ahead && <Note kind={nvidia.ahead.state === "ready" ? "good" : "warn"}>{nvidia.ahead.state === "ready" ? "The driver for your Nvidia card fits the new version, and is here already." : nvidia.ahead.state === "working" ? "The driver for your Nvidia card is being fetched for the new version. Wait with the restart." : <>The driver for your Nvidia card doesn't fit the new version yet. Containers that use the card don't start until it's there. Look at the page <Link to="/plugins">Plugins</Link>.</>}</Note>}
          {change && <div class="row"><button class="main" onClick={() => ask("restart")}>Restart now …</button>{v.restart ? <button type="button" disabled={busy} onClick={() => d.go(async () => g.set(await call<T.UpdateView>("PUT", "/system/update/restart", { at: "0001-01-01T00:00:00Z" })))}>Don't restart by itself</button> : <button type="button" onClick={() => plan(true)}>Tonight at …</button>}<button type="button" class="quiet" disabled={busy} onClick={() => go("stay")}>Stay with {v.running.version}</button></div>}</>
        : trial ? <p>On trial. If it doesn't work, the server goes back to the previous version by itself.</p>
        : newer ? <>{facts}{!v.github && newer.notes && <div class="news">{newer.notes}</div>}
          <details open><summary>What to know before</summary><ul><li>Nothing stops while it's being installed. It's written beside the present version, and starts when you restart the server.</li><li>The restart takes about {away}. Shares, containers and machines are away meanwhile.</li><li>Your settings are kept as they are now, so that you can go back to them.</li>{nvidia && nvidia.state !== "none" && <li>The driver for your Nvidia card has to fit the new version. {nvidia.from ? "It's fetched with it." : <>Put it on the page <Link to="/plugins">Plugins</Link> before you restart.</>}</li>}</ul></details>
          {change && <div class="row"><button class="main" disabled={busy} onClick={() => go("install")}>Install</button></div>}</>
        : failed ? <><p>The server went back to {v.running.version} by itself{v.reason ? <>, because {v.reason.replace(/\.$/, "")}</> : ", because it didn't start up in time"}. Your files and settings weren't changed.</p><p class="soft small">Wait for another version.</p></>
        : facts}
      {v.why && !work && <Note kind="warn">{sentence(v.why)}{v.again && <> Next try: {when(v.again)}.</>}</Note>}
      {change && !work && !next && !trial && <div class="row">{v.from && !newer && <button class={failed ? "" : "main"} disabled={busy} onClick={() => go("look")}>Check now</button>}<button type="button" class="quiet" aria-expanded={more} onClick={() => open(!more)}>{more ? "Less" : "More"}</button></div>}
      {more && change && !work && !next && !trial && <div class="stack">{v.from && newer && <div class="row"><button type="button" disabled={busy} onClick={() => go("look")}>Check now</button></div>}<div class="row"><button type="button" disabled={busy} onClick={() => pick.current?.click()}>Install from a file …</button><span class="small soft">Only files that were signed by the makers of ArkNAS are accepted.</span></div></div>}
      <input ref={pick} type="file" accept=".update" hidden aria-label="Update file" onChange={e => file(e.currentTarget.files?.[0])} /></div></section>
    {more && <Address change={change} now={v.github ? "" : v.from} done={g.again} />}
    {v.other && !next && !work && !failed && <Card title={older ? "Going back" : "The other version"} icon="history"><div class="stack"><p><strong>{older ? <>Version before: {v.other.version}</> : <>ArkNAS {v.other.version}</>}</strong> <span class="soft">with Linux {v.other.kernel}, made {made(v.other.build)}</span></p>
      <p>{older ? "Go back if something that you need worked before and doesn't now. It's still on the boot drive, so nothing is loaded." : "It's on the boot drive, beside the present one."}{v.since && <> You have had {v.running.version} since {when(v.since)}.</>}</p>
      {older && v.running.notes && <details class="at"><summary>What would be missing then</summary><div class="news">{v.running.notes}</div></details>}
      {change && <div class="row"><button type="button" disabled={busy || trial} onClick={() => { take(false); ask("back"); }}>{older ? <>Go back to {v.other.version} …</> : <>Use {v.other.version} …</>}</button></div>}</div></Card>}
    {v.github && <Log now={v.running.version} next={newer?.version} />}
    {box === "restart" && <Power what="restart" close={() => ask("")} />}
    {later && <Tonight away={away} close={() => plan(false)} save={async at => g.set(await call<T.UpdateView>("PUT", "/system/update/restart", { at }))} />}
    {box === "back" && v.other && <Sure title={older ? `Go back to ArkNAS ${v.other.version}?` : `Use ArkNAS ${v.other.version}?`} yes={too ? "Go back and restart now" : "Use it from the next restart on"} close={() => ask("")} go={async () => g.set(await call<T.UpdateView>("POST", "/system/update/back", { settings: too }))}><p>{older ? "What only the present version knows is left out then. Your files stay as they are." : "Your files stay as they are."}</p>
      {v.kept ? <Choice label="Settings" value={too ? "old" : "now"} set={x => take(x === "old")} of={[["now", word("Keep the present settings"), word("The right choice for almost everybody.")], ["old", word(`Take the settings of ${when(v.kept)}`), word("As they were just before the present version came. Everything that was set since then is lost: also new users, passwords, containers and machines. The server restarts at once, and everybody has to sign in again.")]]} /> : <p>Your settings stay too.</p>}</Sure>}
  </>;
}

/** A restart at a time of one's own choice. */
function Tonight({ away, save, close }: { away: string; save: (at: string) => Promise<unknown>; close: () => void }) {
  const [at, set] = useState("03:30"), d = useDo(), t = new Date(), [h = 0, m = 0] = at.split(":").map(Number);
  t.setHours(h, m, 0, 0); if (+t < Date.now() + 60000) t.setDate(t.getDate() + 1);
  return <Dialog title="Restart by itself" close={close} submit={() => d.go(async () => { await save(t.toISOString()); close(); })}><div class="stack"><Wrong error={d.error} /><Field label="At"><input type="time" class="short" required value={at} onInput={e => set(e.currentTarget.value)} /></Field>
    <p>The server restarts on <strong>{when(t.toISOString())}</strong>, and is away for about {away}. Containers and machines are stopped first, and start again if they're set to. If storage is busy then, it waits for up to two hours.</p><footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !at}>Restart then</button></footer></div></Dialog>;
}

const made = (build: number) => build > 1e9 ? when(new Date(build * 1000).toISOString()) : String(build);

/** What is new in the last versions. Those that aren't installed yet are open. */
function Log({ now, next }: { now: string; next?: string }) {
  const g = useGet<T.UpdateRelease[]>("/system/update/log"), l = g.data ?? [], at = l.findIndex(x => x.version === now), first = next ? Math.max(0, l.findIndex(x => x.version === next)) : 0;
  return <Card title="Change log" icon="lines" right={<a href="https://github.com/pingpongshow/ArkNAS/releases" target="_blank" rel="noreferrer">GitHub</a>}>
    {g.error ? <p class="soft">{sentence(g.error.message)}</p> : !g.data ? <p class="soft">Looking …</p> : <div class="stack">{l.slice(0, 10).map((x, i) => <details key={x.version} class="at" open={!!next && i >= first && (at < 0 ? i === first : i < at)}><summary><strong>{x.version}</strong> <span class="soft">{day(new Date(x.at))}</span>{x.version === now && <> <Tag kind="good">installed</Tag></>}{x.version === next && <> <Tag>new</Tag></>}</summary><div class="guide" lang="en" translate={false}><Show text={x.text} /></div></details>)}</div>}</Card>;
}

function Address({ change, now, done }: { change: boolean; now: string; done: () => void }) {
  const [x, set] = useState<string>(), [saved, mark] = useState(false), d = useDo(), at = x ?? now;
  return <Card title="Address for updates"><form class="stack" onSubmit={e => { e.preventDefault(); d.go(async () => { await call("PUT", "/system/settings", { updates: at.trim() }); mark(true); done(); }); }}><Wrong error={d.error} />
    <Field label="Address" help="Empty for ArkNAS's releases on GitHub. Only for an update server of your own."><Text value={at} set={v => { set(v); mark(false); }} disabled={!change} placeholder="https://" inputMode="url" /></Field>
    {change && <div class="row"><button class="main" disabled={d.busy || at.trim() === now}>Save</button>{saved && <span class="good" role="status">Saved</span>}</div>}</form></Card>;
}
