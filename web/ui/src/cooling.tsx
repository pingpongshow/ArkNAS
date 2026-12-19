// Temperatures and fans of the computer, and by what fans turn.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, degrees, number, sentence, useGet } from "./api";
import type * as T from "./types";
import { sensor } from "./words";
import { Card, Check, Dialog, Field, Menu, Meter, Note, Tag, Text, useDo, Wrong } from "./ui";

const kinds: [string, string][] = [["processor", "Processor"], ["board", "Motherboard"], ["memory", "Memory"], ["graphics", "Graphics"], ["network", "Network"], ["other", "Others"]];

export function Cooling({ me }: Page) {
  const v = useGet<T.CoolingView>("/system/cooling", 4), tasks = useGet<T.TaskTask[]>("/tasks", 2), d = useDo(), [edit, open] = useState<T.CoolingRule>(), change = me.can.includes("system:change");
  if (!v.data) return <Wrong error={v.error} />;
  const x = v.data, find = [...(tasks.data ?? [])].reverse().find(t => t.kind === "find sensors"), looking = find?.state === "running" || find?.state === "waiting", named = (f: T.CoolingFan) => x.rules.find(r => r.fan === f.key)?.name || sensor(f.name);
  const save = async (rules: T.CoolingRule[]) => v.set(await call<T.CoolingView>("PUT", "/system/cooling", { rules }));
  return <><Wrong error={d.error ?? v.error} />{x.problem && <Note kind="warn">{sentence(x.problem)}</Note>}
    <Card flat title="Temperatures">{!x.sensors.length && x.drives === undefined ? <p class="in soft">There are none that the server can read. That's usual in a virtual machine.</p> : <div class="over"><table><thead><tr><th>Where</th><th>Sensor</th><th class="n">Now</th><th class="n">Limit</th></tr></thead><tbody>
      {kinds.flatMap(([k, name]) => x.sensors.filter(s => s.kind === k).map(s => <tr key={s.key}><td>{name}</td><td>{sensor(s.name)}</td><td class={"n num " + (s.celsius !== undefined && s.high && s.celsius >= s.high - 10 ? "bad" : "")}>{s.celsius === undefined ? "–" : degrees(s.celsius)}</td><td class="n num soft">{s.high ? degrees(s.high) : "–"}</td></tr>))}
      {x.drives !== undefined && <tr><td>Drives</td><td>The warmest one that is awake</td><td class="n num">{degrees(x.drives)}</td><td class="n soft">–</td></tr>}</tbody></table></div>}</Card>
    <Card flat title="Fans" right={x.rules.length > 0 && <Tag kind={x.running ? "good" : "warn"}>{x.running ? "your rules are used" : "your rules aren't used"}</Tag>}>{!x.fans.length ? <p class="in soft">No fans are known yet.</p> : <div class="over"><table><thead><tr><th>Fan</th><th class="n">Turns</th><th>Power</th><th>Set by</th><th /></tr></thead><tbody>{x.fans.map(f => { const r = x.rules.find(y => y.fan === f.key); return <tr key={f.key}>
      <td>{named(f)}</td><td class="n num">{f.rpm === undefined ? "–" : `${number(f.rpm)} /min`}</td><td>{f.percent !== undefined ? <div class="row"><span class="num small">{f.percent ?? 0}%</span><div style={{ flex: 1 }}><Meter part={f.percent ?? 0} label={`Power of ${named(f)}`} /></div></div> : <span class="soft">–</span>}</td>
      <td class="small">{r ? <>{r.by.map(b => b === "drives" ? "warmest drive" : sensor(x.sensors.find(s => s.key === b)?.name ?? b)).join(", ")}<div class="soft">{r.least}% up to {degrees(r.cool)}, full from {degrees(r.warm)}</div></> : "the motherboard"}</td>
      <td class="act">{!f.can && f.percent !== undefined && <span class="small soft">The motherboard sets it</span>}{change && f.can && <Menu label="More" items={[["Set it …", () => open(r ?? { fan: f.key, by: ["drives"], cool: 35, warm: 45, least: 30 }), "gear"], !!r && ["Leave it to the motherboard", () => d.go(() => save(x.rules.filter(y => y !== r))), "undo"]]} />}</td></tr>; })}</tbody></table></div>}
      {change && <div class="in"><p class="small soft">Done by itself on each new motherboard. Again only if a sensor or fan is missing.</p><button disabled={looking || d.busy} onClick={() => d.go(async () => { await call("POST", "/system/cooling/find"); tasks.again(); })}>{looking ? "Looking …" : "Look for sensors and fans"}</button>{find?.state === "failed" && <p class="bad small">{sentence(find.error ?? "")}</p>}{find?.state === "done" && !x.chips.length && <p class="small">None of the known chips was found.</p>}</div>}</Card>
    {edit && <Rule of={edit} view={x} fan={x.fans.find(f => f.key === edit.fan)!} close={() => open(undefined)} save={async r => { await save([...x.rules.filter(y => y.fan !== r.fan), r]); open(undefined); }} />}</>;
}

function Rule({ of, view, fan, close, save }: { of: T.CoolingRule; view: T.CoolingView; fan: T.CoolingFan; close: () => void; save: (r: T.CoolingRule) => Promise<unknown> }) {
  const [r, set] = useState(of), d = useDo(), put = (y: Partial<T.CoolingRule>) => set({ ...r, ...y }), by = (k: string, on: boolean) => put({ by: on ? [...r.by, k] : r.by.filter(b => b !== k) });
  return <Dialog title={`Set ${sensor(fan.name)}`} close={close} submit={() => d.go(() => save(r))}><div class="stack"><Wrong error={d.error} />
    <Field label="Your own name for it"><Text value={r.name ?? ""} set={name => put({ name: name || undefined })} placeholder="Front, by the drives" /></Field>
    <fieldset class="picks"><legend>It follows the warmest of these</legend><Check on={r.by.includes("drives")} set={on => by("drives", on)}>Drives that are awake</Check>{view.sensors.filter(s => s.celsius !== undefined || r.by.includes(s.key)).map(s => <Check key={s.key} on={r.by.includes(s.key)} set={on => by(s.key, on)} help={s.celsius === undefined ? undefined : `now ${degrees(s.celsius)}`}>{sensor(s.name)}</Check>)}</fieldset>
    <div class="two"><Field label="Quiet up to, in °C"><input type="number" class="short" min={10} max={90} value={r.cool} onInput={e => put({ cool: +e.currentTarget.value })} /></Field><Field label="Full power from, in °C"><input type="number" class="short" min={15} max={95} value={r.warm} onInput={e => put({ warm: +e.currentTarget.value })} /></Field></div>
    <Field label="Least power, in percent" help="Many fans stop below 20 to 30 percent. Look at its turns after saving."><input type="number" class="short" min={0} max={100} value={r.least} onInput={e => put({ least: +e.currentTarget.value })} /></Field>
    {r.least < 20 && <Note kind="warn">The fan may stand still while it's cool. Never do that with the processor's own fan.</Note>}
    <p class="small soft">If a temperature can't be read, the fan runs at full speed. If this service fails, the motherboard takes over again.</p>
    <footer><button type="button" onClick={close}>Cancel</button><button class="main" disabled={d.busy || !r.by.length}>Save</button></footer></div></Dialog>;
}
