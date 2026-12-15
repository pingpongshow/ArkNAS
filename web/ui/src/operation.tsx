// What can be done with all of storage and the server, in one place at the end of Main.
import { useState } from "preact/hooks";
import { call, capital, span, useGet, when } from "./api";
import type { Do, Turn } from "./drives";
import { stateOf } from "./main";
import type * as T from "./types";
import { Card, Check, Choosable, Link, Menu, Meter, useDo, Wrong } from "./ui";

const power = (what: string, safe = false) => dispatchEvent(new CustomEvent("power", { detail: safe ? "safe" : what }));

export function Operation({ me, array, pools, can, plan, turn, spinning, mover, discs, more }: { me: T.Me; array: T.Array; pools?: T.Pool[]; can: (c: string) => boolean; plan: Do; turn: Turn; spinning: boolean; mover: { data?: T.Mover; again: () => void }; discs: T.Drive[]; more: Choosable[] }) {
  const change = me.can.includes("storage:change"), moves = change || me.can.includes("shares:change"), whole = me.can.includes("system:change");
  const [correct, set] = useState(false), [safe, calm] = useState(false), d = useDo(), [kind, text] = stateOf(array, pools), last = array.last_check, checking = ["working", "paused"].includes(array.state) && can("parity cancel");
  const cmd = (command: string, title: string, yes: string, label: string, main = false) => <button type="button" class={main ? "main" : ""} onClick={() => plan({ title, yes, ask: { command } })}>{label}</button>;
  return <Card title="Array operation"><Wrong error={d.error} /><div class="does">
    <div class="is"><strong><span class={"dot " + kind} />{text}</strong>{array.work && <div class="row small"><span>{capital(array.work.what)}</span><Meter part={array.work.percent} label={array.work.what} /><span class="num">{array.work.percent}%</span></div>}</div>
    <dl>
      {change && (can("array start") || can("array start --maintenance")) && <div><dt>{can("array start") && cmd("array start", "Start the array", "Start", "Start", true)}</dt><dd>{can("array start") && <><strong>Start</strong> opens the array, the pools and the shares.</>}{can("array start --maintenance") && <> <button type="button" class="link" onClick={() => plan({ title: "Start in maintenance mode", yes: "Start", ask: { command: "array start --maintenance" } })}>Start without opening the disks …</button></>}</dd></div>}
      {can("array stop") && <div><dt>{cmd("array stop", "Stop the array", "Stop", "Stop")}</dt><dd><strong>Stop</strong> closes the array. Shares, containers and machines that use it end first.</dd></div>}
      {change && <div><dt><button type="button" disabled={spinning || !discs.some(x => x.power === "asleep")} onClick={() => turn([], false)}>Spin up</button><button type="button" disabled={spinning || !discs.some(x => x.power === "awake")} onClick={() => turn([], true)}>Spin down</button></dt><dd>{discs.length ? <><strong>Spin up</strong> wakes all hard disks now.<br /><strong>Spin down</strong> lets all hard disks sleep until somebody needs them.</> : <span class="soft">There are no hard disks that can sleep.</span>}</dd></div>}
      {moves && <div><dt>{mover.data?.now ? <button type="button" disabled={d.busy} onClick={() => d.go(() => call("POST", "/mover/stop")).then(mover.again)}>Stop moving</button> : <button type="button" disabled={d.busy} onClick={() => d.go(() => call("POST", "/mover/start", {})).then(mover.again)}>Move</button>}</dt><dd><strong>Move</strong> starts the mover now. It brings files to where each share keeps them. <Link to="/settings/storage">Schedule</Link></dd></div>}
      {(can("parity check") || checking || last) && <div><dt>{can("parity check") && !checking && <button type="button" onClick={() => plan({ title: "Check parity", yes: "Start the check", ask: { command: "parity check", correct } })}>Check</button>}{checking && <>{array.state === "working" && can("parity pause") && cmd("parity pause", "Pause the check", "Pause", "Pause")}{array.state === "paused" && can("parity resume") && cmd("parity resume", "Go on with the check", "Go on", "Go on")}{cmd("parity cancel", "End the check", "End it", "End")}</>}</dt>
        <dd><strong>Check</strong> reads every disk and compares it with parity.{last && <div class="soft">Last: {when(last.ended || last.began)}{last.ended && <>, took {span((+new Date(last.ended) - +new Date(last.began)) / 1000)}</>}, {last.errors ? <span class="bad">{last.errors} errors</span> : "no errors"}.</div>}{can("parity check") && !checking && <Check on={correct} set={set}>Write corrections to parity</Check>}</dd></div>}
      {whole && <div><dt><button type="button" onClick={() => power("restart", safe)}>Restart</button><button type="button" onClick={() => power("shutdown")}>Switch off</button></dt><dd><strong>Restart</strong> closes everything in order and starts the server again.<br /><strong>Switch off</strong> closes everything in order and switches the server off.
        <Check on={safe} set={calm} help="Once without plugins, packages, scripts, containers and VMs. Storage starts as usual.">Restart in safe mode</Check></dd></div>}
      {more.some(x => x && x !== "-") && <div><dt><Menu label="More" items={more} /></dt><dd>Seldom needed: changing the array's disks, passphrases and repairs.</dd></div>}
    </dl></div></Card>;
}

/** On every page, as long as the server runs without what was added to it. */
export const SafeBar = ({ me }: { me: T.Me }) => !me.safe ? null : <div class="trying" role="status"><div class="wrap"><span><strong>Safe mode.</strong> This start is without plugins, added packages and own scripts, and no container or virtual machine started by itself. The next start is a usual one.</span>{me.can.includes("system:change") && <span class="row"><button type="button" onClick={() => power("restart")}>Restart …</button></span>}</div></div>;

/** Parity checks until now. */
export function Checks() {
  const [on, show] = useState(false), c = useGet<T.Check[]>(on ? "/array/checks" : null);
  return <Card title="Parity checks" flat={!!c.data?.length} right={<button class="quiet" onClick={() => show(!on)}>{on ? "Hide" : "Show the history"}</button>}>
    {on && c.data && (c.data.length ? <div class="over"><table><thead><tr><th>Began</th><th>Took</th><th>By</th><th class="n">Errors</th><th>Result</th></tr></thead><tbody>{[...c.data].reverse().slice(0, 50).map(x => <tr key={x.began}><td>{when(x.began)}</td><td>{x.ended && span((+new Date(x.ended) - +new Date(x.began)) / 1000)}</td><td>{x.by}</td><td class={"n " + (x.errors ? "bad" : "")}>{x.errors}</td><td class="small">{x.outcome || `${x.percent}%`}{x.advice && <div class="soft">{capital(x.advice)}.</div>}</td></tr>)}</tbody></table></div> : <p class="soft">There were none yet.</p>)}
  </Card>;
}
