// Where the server's log goes, and the logs of other devices.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { ago, bytes, call, number, sentence, useGet, when } from "./api";
import type * as T from "./types";
import { Card, Check, Field, Link, Note, SaveBar, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";

/** What "in 5 days" means for something that ends by itself. */
const until = (t: string) => { const h = Math.max(0, (Date.parse(t) - Date.now()) / 36e5); return h >= 36 ? `${Math.round(h / 24)} days` : h >= 1.5 ? `${Math.round(h)} hours` : "less than two hours"; };
export const ends: Record<string, string> = { now: "It's running", off: "Shut down", restart: "Restarted", lost: "Power lost or crashed" };

export function Records({ me }: Page) {
  const g = useGet<T.JournalView>("/logs/settings", 5), d = useDo(), t = useDo(), w = useDo(), [mine, set] = useState<Partial<T.JournalSettings>>({}), [saved, mark] = useState(false), [sent, tell] = useState(false), admin = me.role === "admin", [sure, ask] = useState(false);
  const runs = useGet<T.RunLogs>(admin ? "/logs/runs" : null);
  const v = g.data, change = admin && me.can.includes("settings:change");
  if (!v) return <Wrong error={g.error} />;
  const x = { ...v, ...mine }, put = (y: Partial<T.JournalSettings>) => { set({ ...mine, ...y }); mark(false); tell(false); };
  const num = (k: "port" | "listen" | "days" | "megabytes", label: string, help?: string, most = 65535) => <Field label={label} help={help}><input type="number" class="short" min={1} max={most} value={x[k]} onInput={e => put({ [k]: +e.currentTarget.value })} /></Field>;
  const keeps = x.keep || x.receive;
  const changes = ([["keep_runs", "Last runs"], ["on_stick", "Write the log all the time"], ["keep", "Keep this server's log"], ["receive", "Take in the logs of other devices"], ["listen", "Port for other devices"], ["days", "Keep for days"], ["megabytes", "Most MB for each device"], ["send", "Send this server's log"], ["to", "Other computer"], ["port", "Port"], ["level", "What is sent"]] as const).filter(([k]) => x[k] !== v[k]).map(([, n]) => n);
  return <form onSubmit={e => e.preventDefault()}><fieldset disabled={!change}>
    <p class="soft prose">The <Link to="/tools/logs">log of this server</Link> is in memory while it runs, to spare the boot stick. What should be there after a restart has to be kept.</p>
    <Card title="Last runs" icon="disk" right={v.on_stick ? <Tag kind={v.stick_why ? "bad" : "warn"}>{v.stick_why ? "doesn't work" : "writes all the time"}</Tag> : undefined}><div class="stack">
      <Check on={x.keep_runs} set={keep_runs => put({ keep_runs })}>Keep the log when the server shuts down</Check>
      <p class="soft small">The last 5 runs are kept in the <Link to="/settings/system">system folder</Link>, in “logs/runs.bin”.</p>
      <Check on={x.on_stick} set={on_stick => put({ on_stick })} help="So that the last lines before a crash are there. The drives can't sleep, so it turns off after 7 days.">Write the log all the time</Check>
      {v.on_stick && v.stick_until && <p class="soft next">It ends by itself in {until(v.stick_until)}.</p>}
      {v.stick_why && <Note kind="bad">{sentence(v.stick_why)}</Note>}</div></Card>
    {admin && <Runs g={runs} change={change} forget={() => ask(true)} />}
    <Card title="In the system folder" icon="disks" right={v.keep_why ? <Tag kind="warn">waiting</Tag> : undefined}><div class="stack">
      {v.keep_why && <Note kind="warn">{sentence(v.keep_why)} Until then, lines wait in memory.</Note>}
      <Check on={x.keep} set={keep => put({ keep })}>Keep this server's log</Check>
      <Check on={x.receive} set={receive => put({ receive })} help="Local network only.">Take in the logs of other devices</Check>
      {x.receive && num("listen", "Port", `Enter ${location.hostname} and this port in the other device. 514 is the usual one.`)}
      {v.receive && v.take_why && <Note kind="bad">{sentence(v.take_why)}</Note>}
      {keeps && <><p class="soft small">They're in the folder “logs” of the <Link to="/settings/system">system folder</Link>, written every 15 minutes to spare the drives. Lines that came since wait in memory.</p>
        {v.keep && <div class="row"><button type="button" disabled={w.busy} onClick={() => w.go(() => call("POST", "/logs/write"))}>Write them now</button><Wrong error={w.error} /></div>}
        {num("days", "Keep for days", undefined, 3650)}{num("megabytes", "Most MB for each device", "The oldest days go first.", 100000)}</>}</div></Card>
    <Card title="Send this server's log" right={v.send ? <Tag kind={v.send_why ? "bad" : "good"}>{v.send_why ? "doesn't work" : "on"}</Tag> : undefined}><div class="stack">
      {v.send_why && <Note kind="bad">{sentence(v.send_why)}</Note>}
      <Field label="Send it" help={x.send ? "It isn't encrypted on its way, so only send it to a computer at home or over a VPN." : undefined}><Select value={x.send} set={send => put({ send })} of={[["", "No"], ["udp", "with UDP, which most know"], ["tcp", "with TCP, so that nothing gets lost"]]} /></Field>
      {x.send && <><Field label="To"><Text value={x.to} set={to => put({ to: to.trim() })} required placeholder="192.168.1.5" /></Field>{num("port", "Port")}
        <Field label="What"><Select value={String(x.level)} set={l => put({ level: +l })} of={[["3", "Only errors"], ["4", "Warnings and errors"], ["6", "Everything usual"], ["7", "Also what is only for programmers"]]} /></Field>
        <div class="row next"><button type="button" disabled={t.busy || !x.to} onClick={() => { tell(false); t.go(async () => { await call("POST", "/logs/test", mine); tell(true); }); }}>{t.busy ? "One moment …" : "Send a test line"}</button></div>
        <Wrong error={t.error} />{sent && <Note kind="good">{x.send === "tcp" ? "The other computer has taken the line." : "The line is on its way. With UDP nobody says whether it arrived."} Look there for “This is a test of the log”.</Note>}</>}</div></Card></fieldset>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => { set({}); d.clear(); }} save={() => d.go(async () => { g.set(await call<T.JournalView>("PUT", "/logs/settings", mine)); set({}); mark(true); })} />}
    {v.devices.length > 0 && <Card flat title="Logs on storage" right={<span class="small soft mono">{v.folder}</span>}><div class="over"><table><thead><tr><th>Device</th><th class="n">Days</th><th class="n">Size</th><th>Last line</th></tr></thead><tbody>{v.devices.map(q => <tr key={q.name}><td><strong>{q.name}</strong>{q.own && <span class="soft"> this server</span>}</td><td class="n">{number(q.days)}</td><td class="n">{bytes(q.bytes)}</td><td>{ago(q.last)}</td></tr>)}</tbody></table></div></Card>}
    {v.lost > 0 && <p class="small warn">{number(v.lost)} lines didn't fit in and are lost.</p>}
    {sure && <Sure title="Delete the logs of the last runs?" yes="Delete them" danger close={() => ask(false)} go={async () => runs.set(await call<T.RunLogs>("DELETE", "/logs/runs"))}><p>They're removed from the system folder. The log of the present run stays.</p></Sure>}</form>;
}

/** When the server was on lately, how each time ended, and the way to its log. */
function Runs({ g, change, forget }: { g: { data?: T.RunLogs; error?: Error }; change: boolean; forget: () => void }) {
  const l = g.data?.runs ?? [];
  return <Card flat title="Last runs" icon="history" right={change && l.some(r => r.kept) && <button type="button" onClick={forget}>Delete the logs …</button>}>{(g.error || g.data?.why) && <div class="in"><Wrong error={g.error} />{g.data?.why && <Note>{sentence(g.data.why)}</Note>}</div>}
    {l.length > 0 && <div class="over"><table><thead><tr><th>Started</th><th>How it ended</th><th>Log</th></tr></thead><tbody>{l.map(r => <tr key={r.id}><td>{when(r.began)}</td><td>{r.how === "lost" ? <Tag kind="warn">{ends.lost}</Tag> : ends[r.how] ?? "Not known"}{r.ended ? <span class="soft">, {when(r.ended)}</span> : r.how === "lost" && r.last && <span class="soft">, after {when(r.last)}</span>}</td>
      <td>{r.how === "now" ? <Link to="/tools/logs">Look at it</Link> : r.kept ? <><Link to={"/tools/logs?run=" + encodeURIComponent(r.id)}>Look at it</Link> <span class="soft small">{number(r.lines)} lines</span></> : <span class="soft">not kept</span>}</td></tr>)}</tbody></table></div>}</Card>;
}
