// How fast the processor may run, what the switch at the computer does, and sleep when somebody asks for it.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, number, sentence, useGet } from "./api";
import type * as T from "./types";
import { word } from "./words";
import { Card, Check, Choice, Link, Meter, Note, SaveBar, Sure, useDo, Wrong } from "./ui";

const ways: Record<string, [string, string?]> = { saving: [word("Save power")], balanced: [word("Balanced")], fast: ["Fast", "It's always as fast as it can be, and needs more power."] };

export function Energy({ me }: Page) {
  const g = useGet<T.Machine>("/system/settings"), p = useGet<T.Clocks>("/system/power", 3), s = useGet<T.IdleView>("/system/sleep", 15), d = useDo(), change = me.can.includes("settings:change"),
    boxes = useGet<T.DockerDaemon>(me.can.some(c => c.startsWith("docker:")) ? "/docker/settings" : null), machines = useGet<T.VmService>(me.can.some(c => c.startsWith("vms:")) ? "/vms/settings" : null), rest = me.can.includes("system:change");
  const [mine, set] = useState<Partial<T.Machine>>({}), [wake, wakes] = useState<boolean>(), [saved, mark] = useState(false), [sure, ask] = useState(false);
  if (!g.data || !p.data || !s.data) return <Wrong error={g.error ?? p.error ?? s.error} />;
  const x = { ...g.data, ...mine }, c = p.data, v = s.data, put = (y: Partial<T.Machine>) => { set({ ...mine, ...y }); mark(false); }, mean = c.mhz.length ? c.mhz.reduce((a, b) => a + b, 0) / c.mhz.length : 0;
  const can = v.cards.filter(c => c.can), woken = wake ?? v.wake_by_network, own = c.own_mode && ways[c.own_mode]?.[0];
  const differs = (k: keyof T.Machine) => k in mine && mine[k] !== g.data![k], changes = [(differs("power_mode") || differs("no_boost")) && "Processor", differs("power_button") && "Power switch", woken !== v.wake_by_network && "Sleep"].filter(Boolean) as string[];
  const save = () => d.go(async () => {
    if (changes.some(c => c !== "Sleep")) g.set(await call<T.Machine>("PUT", "/system/settings", mine));
    if (woken !== v.wake_by_network) s.set(await call<T.IdleView>("PUT", "/system/sleep", { wake_by_network: woken }));
    set({}); wakes(undefined); mark(true); p.again();
  });
  return <><fieldset disabled={!change}>
    <Card title="Processor" right={c.most_mhz ? <span class="small soft">now {number(mean / 1000, 1)} GHz of {number(c.most_mhz / 1000, 1)}</span> : undefined}><div class="stack">
      {c.modes.length ? <div class="field" role="radiogroup" aria-label="Speed"><span>Speed</span><div class="radios">
        <label class="check"><input type="radio" name="speed" checked={!x.power_mode} onChange={() => put({ power_mode: "" })} /><span>As the system chose{own && ` (${own})`}</span></label>
        {Object.entries(ways).map(([m, [n, help]]) => { const has = c.modes.includes(m); return <label key={m} class={"check" + (has ? "" : " soft")}><input type="radio" name="speed" disabled={!has} checked={x.power_mode === m} onChange={() => put({ power_mode: m })} /><span>{n}{(!has || help) && <small>{has ? help : "This processor, or the way Linux controls it, doesn't have this."}</small>}</span></label>; })}</div></div>
        : <Note>Speed control isn't available. Look for “SpeedStep”, “Cool'n'Quiet” or “CPPC” in the BIOS.</Note>}
      {c.boost !== undefined && <Check on={!x.no_boost} set={on => put({ no_boost: !on })}>Allow the CPU short high workload burst (uses more energy and increases temperature)</Check>}
      {c.mhz.length > 0 && <details><summary>Each core now</summary><div class="loads">{c.mhz.map((n, i) => <div class="row small" key={i}><span class="num">CPU {i}</span><div style={{ flex: 1 }}><Meter part={100 * n / (c.most_mhz || 1)} label={`Speed of CPU ${i}`} /></div><span class="num">{number(n)} MHz</span></div>)}</div><p class="small soft">Controlled by {c.driver}.</p></details>}</div></Card>
    <Card title="Power switch" icon="power"><Choice label="When it's pressed" value={x.power_button} set={power_button => put({ power_button })} of={[["shutdown", "Turn off the server"], ["restart", "Restart the server"], ...(v.can || x.power_button === "sleep" ? [["sleep", "Sleep"] as [string, string]] : []), ["nothing", "Nothing"]]} /></Card></fieldset>
    {(boxes.data?.enabled || machines.data?.enabled) && <Card title="Graceful shutdown" icon="clock"><div class="stack"><p>Seconds to give these services enough time to shut down gracefully.</p>
      <dl class="facts">{boxes.data?.enabled && <><dt>Each container</dt><dd>{boxes.data.stop_seconds} seconds · <Link to="/settings/docker">Change</Link></dd></>}{machines.data?.enabled && <><dt>Each virtual machine</dt><dd>{machines.data.stop_seconds} seconds · <Link to="/settings/vms">Change</Link></dd></>}</dl></div></Card>}
    <Card title="Sleep" icon="moon" right={rest && v.can && <button type="button" onClick={() => ask(true)}>Sleep now …</button>}><div class="stack">
      {!v.can && <Note>This computer can't sleep in a way that Linux knows. Look for “S3” or “Suspend to RAM” in its firmware (BIOS).</Note>}{v.error && <Note kind="bad">The last try didn't work. {sentence(v.error)}</Note>}
      <Check on={woken} set={on => { wakes(on); mark(false); }} disabled={!can.length || !rest} help={can.length ? undefined : "No network card here can do this."}>Enable WOL (Wake-on-LAN)</Check></div></Card>
    {(change || rest) && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} save={save} undo={() => { set({}); wakes(undefined); d.clear(); }} />}
    {sure && <Sure title="Let the server sleep now?" yes="Sleep" close={() => ask(false)} go={() => call("POST", "/system/sleep")}><p>These pages don't answer until it wakes. {v.wake_by_network ? "Another device can wake it through the network." : "Only the switch at the computer wakes it."}</p>{v.busy.length > 0 && <Note kind="warn">This would be interrupted: {v.busy.join(", ")}.</Note>}</Sure>}</>;
}
