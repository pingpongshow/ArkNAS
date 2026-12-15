import type { Page } from "./main";
import { useState } from "preact/hooks";
import { Tile } from "./dashboard";
import { call, number, sentence, span, useGet, when } from "./api";
import { Copy, Fold, Values } from "./netparts";
import type * as T from "./types";
import { Icon } from "./icons";
import { Card, Check, Choice, Field, Link, Meter, Note, SaveBar, Select, Sure, Tag, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const names: Record<string, string> = { "usbhid-ups": "Usual (APC, CyberPower, Eaton and most others)", nutdrv_qx: "Simple ones of many makers (Megatec, Voltronic)", blazer_usb: "Older simple ones", tripplite_usb: "Older Tripp Lite", bcmxcp_usb: "Powerware", richcomm_usb: "Richcomm", riello_usb: "Riello", nutdrv_atcl_usb: "ATCL" };

/** What the UPS says now. */
export function Battery({ v }: { v: T.UpsView }) {
  const s = v.state;
  if (v.ending) return <Note kind="bad"><strong>The server is being switched off.</strong> {sentence(v.ending)}</Note>;
  if (!s) return v.why ? <Note kind="warn">{sentence(v.why)}</Note> : <p class="soft">Nothing is known about it yet.</p>;
  const most = s.nominal_watts !== undefined ? `${s.nominal_watts} W` : s.nominal_va !== undefined ? `${s.nominal_va} VA` : undefined, charge = s.charge_percent, load = s.load_percent;
  return <div class="stack">
    <p><span class={"dot " + (s.battery ? "bad" : "good")} />{s.battery ? <strong>The power has failed{v.since && ` since ${when(v.since)}`}. The server runs on the battery.</strong> : v.test.running ? "The UPS is testing its battery. There is power from outside." : "There is power from outside."}</p>
    <Values of={[
      charge !== undefined && ["Battery", <><span class={charge < 30 ? "bad" : charge < 60 ? "warn" : ""}>{charge}%</span><Meter part={charge} kind={charge < 30 ? "bad" : charge < 60 ? "warn" : ""} label="Charge of the battery" /></>],
      s.seconds_left !== undefined && ["Lasts for about", span(s.seconds_left)],
      load !== undefined && ["Load", <><span class={load >= 90 ? "bad" : load >= 70 ? "warn" : ""}>{load}%{s.watts !== undefined && `, about ${s.watts} W`}</span><Meter part={load} kind={load >= 90 ? "bad" : load >= 70 ? "warn" : ""} label="Load" /></>],
      most !== undefined && ["It can give", most], s.input_volts !== undefined && ["Power from outside", `${s.input_volts} V`], s.output_volts !== undefined && ["To the server", `${s.output_volts} V`], !!s.model && ["Model", s.model]]} />
    {s.replace && <Note kind="warn">The UPS says that its battery is worn out and has to be replaced.</Note>}
  </div>;
}

export function BatteryTile() {
  const g = useGet<T.UpsView>("/ups", 10), v = g.data, s = v?.state;
  if (!v) return null;
  const line = (icon: string, name: string, value: preact.ComponentChildren, kind = "good") => <div><dt><Icon name={icon} size={17} />{name}</dt><dd class={"num " + kind}>{value}</dd></div>;
  return <Tile icon="battery" title="UPS" to="/settings/ups" sub={v.settings.mode === "off" ? v.found.length ? "Not in use yet" : "No UPS connected" : s?.model || "Connected"}>
    {v.settings.mode === "off" ? v.found.length ? <p><strong>{v.found[0]!.name || "A UPS"}</strong> is connected by USB, but it isn't used yet. <Link to="/settings/ups" class="button">Set it up</Link></p>
      : <p class="soft">With a UPS, the server switches itself off in order when the power fails. <Link to="/settings/ups">Settings</Link></p>
      : v.ending || !s ? <Battery v={v} /> : <><dl class="lines">{line("power", "UPS status", s.battery ? word("on battery") : word("online"), s.battery ? "bad" : "good")}
        {s.load_percent !== undefined && line("gauge", "UPS load", `${s.watts !== undefined ? s.watts + " W, " : ""}${s.load_percent}%`, s.load_percent >= 90 ? "bad" : "good")}
        {s.charge_percent !== undefined && line("battery", "Battery charge", `${s.charge_percent}%`, s.charge_percent < 30 ? "bad" : s.charge_percent < 60 ? "warn" : "good")}
        {s.seconds_left !== undefined && line("clock", "Runtime left", span(s.seconds_left))}
        {(s.nominal_watts ?? s.nominal_va) !== undefined && line("bolt", "Nominal power", s.nominal_watts !== undefined ? `${s.nominal_watts} W` : `${s.nominal_va} VA`)}
        {s.output_volts !== undefined ? line("wave", "Output voltage", `${s.output_volts} V`) : s.input_volts !== undefined && line("wave", "Input voltage", `${s.input_volts} V`)}</dl>
        {s.battery && v.since && <p class="small bad">There has been no power since {when(v.since)}.</p>}{s.replace && <p class="small warn">The UPS says that its battery is worn out. Replace it.</p>}</>}</Tile>;
}

const known: Record<string, string> = {
  "battery.charge": "Charge of the battery, percent", "battery.charge.low": "Charge it calls low, percent", "battery.charge.warning": "Charge at which it warns, percent", "battery.runtime": "Time the battery lasts, seconds", "battery.runtime.low": "Time it calls low, seconds", "battery.voltage": "Voltage of the battery", "battery.voltage.nominal": "Voltage the battery should have", "battery.type": "Kind of battery", "battery.date": "Date of the battery", "battery.mfr.date": "Day the battery was made", "battery.temperature": "Temperature of the battery, °C",
  "device.mfr": "Maker", "device.model": "Model", "device.serial": "Serial number", "device.type": "Kind of device", "driver.name": "Driver", "driver.version": "Version of the driver", "driver.state": "State of the driver", "driver.parameter.port": "Connection",
  "input.voltage": "Voltage from outside", "input.voltage.nominal": "Voltage it expects from outside", "input.transfer.low": "It uses the battery below, volts", "input.transfer.high": "It uses the battery above, volts", "input.transfer.reason": "Why it last used the battery", "input.sensitivity": "How sensitive it is", "input.frequency": "Frequency from outside, Hz",
  "output.voltage": "Voltage to the devices", "output.voltage.nominal": "Voltage it should give", "output.frequency": "Frequency to the devices, Hz",
  "ups.status": "State", "ups.load": "Load, percent", "ups.realpower": "Power used, watts", "ups.realpower.nominal": "Power it can give, watts", "ups.power": "Power used, VA", "ups.power.nominal": "Power it can give, VA", "ups.mfr": "Maker", "ups.model": "Model", "ups.serial": "Serial number", "ups.firmware": "Its own software", "ups.firmware.aux": "Second part of its software", "ups.beeper.status": "Beeper", "ups.delay.shutdown": "It waits before it switches off, seconds", "ups.delay.start": "It waits before it switches on, seconds", "ups.test.result": "Last test of the battery", "ups.test.date": "Day of the last test", "ups.test.interval": "Time between its own tests, seconds", "ups.temperature": "Temperature, °C", "ups.mfr.date": "Day it was made", "ups.alarm": "Alarm",
  STATUS: "State", MODEL: "Model", SERIALNO: "Serial number", BCHARGE: "Charge of the battery", TIMELEFT: "Time the battery lasts", LOADPCT: "Load", LINEV: "Voltage from outside", OUTPUTV: "Voltage to the devices", NOMPOWER: "Power it can give", NOMINV: "Voltage it expects from outside", BATTV: "Voltage of the battery", NOMBATTV: "Voltage the battery should have", BATTDATE: "Date of the battery", LASTXFER: "Why it last used the battery", NUMXFERS: "How often it used the battery", TONBATT: "Time on battery now", CUMONBATT: "Time on battery in all", SELFTEST: "Last test of the battery", LOTRANS: "It uses the battery below", HITRANS: "It uses the battery above", SENSE: "How sensitive it is", FIRMWARE: "Its own software", HOSTNAME: "Name of the other computer", VERSION: "Version of apcupsd", MBATTCHG: "It switches off at this charge", MINTIMEL: "It switches off with this time left", MAXTIME: "It switches off after", DRIVER: "Driver", CABLE: "Cable", UPSNAME: "Name of the UPS", STARTTIME: "Watched since", XONBATT: "Last time on battery from", XOFFBATT: "Last time on battery until", ITEMP: "Temperature", LINEFREQ: "Frequency from outside",
};

/** Everything the UPS says, only asked for when somebody looks. */
function All() {
  const g = useGet<T.UpsValue[]>("/ups/values", 10), l = g.data ?? [];
  return <><Wrong error={g.error} />{g.data && (l.length ? <><div class="over"><table class="allvalues"><thead><tr><th>Meaning</th><th>Value</th><th>Its own word</th></tr></thead><tbody>{l.map(v => <tr key={v.key}><td>{known[v.key] ?? <span class="soft">–</span>}</td><td><strong>{v.value}</strong></td><td class="mono small soft">{v.key}</td></tr>)}</tbody></table></div>
    <p class="row"><Copy text={l.map(v => `${v.key}: ${v.value}`).join("\n")} label="Copy all values" words="Copy" /></p></> : <p class="soft">It says nothing now.</p>)}</>;
}

/** The end of the server's work in order, in words. Nothing is switched. */
function Ahead({ v, me }: { v: T.UpsView; me: T.Me }) {
  const w = v.would!, may = (g: string) => me.can.some(c => c.startsWith(g + ":")), boxes = useGet<T.DockerView>(may("docker") ? "/docker" : null), vms = useGet<T.VmView>(may("vms") ? "/vms" : null), cut = v.settings.cut && (v.settings.mode === "usb" || v.settings.mode === "serial");
  const c = boxes.data?.apps.filter(a => a.state === "running").length ?? 0, m = vms.data?.machines.filter(a => a.state !== "stopped").map(a => a.name) ?? [];
  return <ol class="ahead"><li>The UPS takes over at once. Everything goes on, and you get a message.</li>
    <li>{w.known ? <>After about <strong>{w.after_seconds < 60 ? "less than a minute" : span(w.after_seconds)}</strong>, {w.because}.</> : <>At some time, {w.because}. This UPS doesn't say how long that takes, so choose a time below.</>} If the power comes back before, nothing else happens.</li>
    <li>The server ends its work: {[m.length > 0 && `${m.length === 1 ? "the virtual machine" : m.length + " virtual machines"} (${m.slice(0, 4).join(", ")}${m.length > 4 ? " …" : ""})`, c > 0 && `${number(c)} ${c === 1 ? "container" : "containers"}`, "the shares", "the array and the pools"].filter(Boolean).join(", ")}. Then it switches itself off.</li>
    <li>{cut ? "At the very end, the UPS switches itself off, with everything that is connected to it. When the power is back, it switches on again, and the server starts if its BIOS is set so." : "The UPS stays on until its battery is empty. When the power is back, somebody has to switch the server on."}</li></ol>;
}

export function UpsSettings({ me }: Page) {
  const g = useGet<T.UpsView>("/ups", 5), [mine, set] = useState<T.UpsSettings>(), [saved, mark] = useState(false), d = useDo(), [sure, ask] = useState(false), [usual, back] = useState(false);
  const x = mine ?? g.data?.settings, v = g.data;
  if (!x || !v) return <Wrong error={g.error} />;
  const was = v.settings, change = me.can.includes("settings:change"), on = was.mode !== "off", own = x.mode === "usb" || x.mode === "serial";
  const put = (y: Partial<T.UpsSettings>) => { set({ ...x, ...y }); mark(false); };
  const number = (label: string, after: string, k: "charge_percent" | "minutes_left" | "after_minutes", max: number) => <Field label={label}><span class="row"><input type="number" class="short" min={0} max={max} value={x[k]} onInput={e => put({ [k]: Math.round(+e.currentTarget.value) || 0 })} /> {after}</span></Field>;
  const changes = ([["mode", "Where it is"], ["driver", "Kind"], ["line", "Serial port"], ["host", "Other computer"], ["port", "Port"], ["name", "Name of the UPS"], ["charge_percent", "Charge"], ["minutes_left", "Minutes left"], ["after_minutes", "Minutes without power"], ["cut", "The UPS switches off"], ["share", "Other computers"], ["most_watts", "Most power"]] as const).filter(([k]) => (x[k] || "") !== (was[k] || "")).map(([, t]) => t);
  return <form onSubmit={e => e.preventDefault()}>
    <p class="soft prose">The server shuts down cleanly before the UPS battery runs out.</p>
    {on && <Card title="Now"><Battery v={v} /></Card>}
    {on && v.would && <Fold title="What would happen if the power failed now?" icon="help"><Ahead v={v} me={me} /></Fold>}
    {on && v.state && <Fold title="Everything the UPS says" icon="book"><All /></Fold>}
    {on && <Fold title="Test of the battery" icon="check" right={v.test.running ? <Tag kind="warn">running</Tag> : v.test.result ? <Tag>{v.test.result}</Tag> : undefined}><div class="stack">{v.test.can ? <><p>The UPS switches to its battery for some seconds, to see whether it's still good. {v.test.result && <>The last time it said “{v.test.result}”.</>}</p><div class="row"><button type="button" disabled={!change || v.test.running || !!v.state?.battery} onClick={() => ask(true)}>{v.test.running ? "It's being tested …" : "Test it …"}</button></div></> : <p class="soft">{own ? "This UPS can't be told to test its battery. Many have a button for that." : "The other computer is in charge of the UPS, so its battery can only be tested there."}</p>}</div></Fold>}
    {on && <Fold title="Last power failures" icon="history" right={<Tag>{v.outages.length ? when(v.outages[0]!.start) : "none"}</Tag>}>{v.outages.length ? <div class="over"><table><thead><tr><th>When</th><th>How long</th><th>Lowest charge</th></tr></thead><tbody>{v.outages.map(o => <tr key={o.start}><td>{when(o.start)}</td><td>{o.off ? <>The server was switched off after {span(o.seconds)}.</> : span(o.seconds)}</td><td class="num">{o.charge_percent !== undefined ? o.charge_percent + "%" : "–"}</td></tr>)}</tbody></table></div> : <p class="soft">There were none since ArkNAS watches the UPS.</p>}</Fold>}
    <fieldset disabled={!change}><Card title="Where it is"><div class="stack">
      {x.mode === "off" && v.found.map(f => <Note key={f.name}><strong>{f.name || "A battery backup"}</strong> is connected to this server by USB. {change && <button type="button" onClick={() => put({ mode: "usb", driver: f.driver && names[f.driver] ? f.driver : "usbhid-ups" })}>Use it</button>}</Note>)}
      <Choice label="Battery backup" value={x.mode} set={mode => put({ mode, driver: mode === "usb" ? "" : mode === "serial" ? v.serial[0]?.driver : undefined, line: mode === "serial" ? v.lines[0]?.device : undefined, port: undefined })} of={[["off", "There is none"], ["usb", "Connected to this server by USB"], ...(v.lines.length || x.mode === "serial" ? [["serial", "Connected to this server by a serial cable", "Only for older ones."]] as [string, string, string][] : []), ["network", "Connected to another computer that runs NUT", "Synology and QNAP servers and other ArkNAS servers can do that."], ["apcupsd", "Connected to another computer that runs apcupsd", "Its network server has to be on there."]]} />
      {x.mode === "usb" && <Field label="Kind" help="Only change this if it isn't found."><Select value={x.driver || "usbhid-ups"} set={driver => put({ driver })} of={v.drivers.filter(n => names[n]).map(n => [n, names[n]!] as [string, string])} /></Field>}
      {x.mode === "serial" && <><Field label="Serial port"><Select value={x.line ?? ""} set={line => put({ line })} of={v.lines.map(l => [l.device, l.name ? `${l.name} (${l.device})` : `Port ${+l.device.replace(/\D/g, "") + 1} of the server (${l.device})`] as [string, string])} /></Field>
        <Field label="Kind" help="Most makers use cables of their own. Another one doesn't work, even if it fits."><Select value={x.driver ?? ""} set={driver => put({ driver })} of={v.serial.map(k => [k.driver, k.name] as [string, string])} /></Field></>}
      {(x.mode === "network" || x.mode === "apcupsd") && <><Field label="Name or address of the computer"><Text value={x.host ?? ""} set={host => put({ host })} required /></Field>{x.mode === "network" && <Field label="Name of the UPS there" help="Usually “ups”."><Text value={x.name ?? ""} set={name => put({ name })} placeholder="ups" /></Field>}
        <Field label="Port" help="Only if it was changed there."><input type="number" class="short" min={1} max={65535} placeholder={x.mode === "network" ? "3493" : "3551"} value={x.port || ""} onInput={e => put({ port: +e.currentTarget.value || undefined })} /></Field></>}
      {x.mode !== "off" && <Field label="Most power it can give, in watts" help={v.state && !was.most_watts && (v.state.nominal_watts ?? v.state.nominal_va) === undefined ? "Yours doesn't say it. It's on its label, and then the load can be shown in watts." : "0 takes what the UPS says."}><input type="number" class="short" min={0} max={100000} value={x.most_watts} onInput={e => put({ most_watts: Math.round(+e.currentTarget.value) || 0 })} /></Field>}
    </div></Card>
    {x.mode !== "off" && <Card title="When to switch the server off" right={<button type="button" onClick={() => back(true)}>As it came …</button>}><div class="stack">
      <p class="soft">On battery, when either is reached. 0 turns a limit off. A low-battery signal from the UPS always shuts down.</p>
      {number("The battery's charge is down to", word("percent"), "charge_percent", 95)}
      {number("The battery lasts only for", "more minutes", "minutes_left", 600)}
      {number("There has been no power for", word("minutes"), "after_minutes", 1440)}
      <p class="small soft">Containers, virtual machines and the array can take a few minutes to end. Leave enough time for that.</p>
      {own && <><Check on={x.cut} set={cut => put({ cut })} help="The server restarts when power returns, if the BIOS allows it. Everything on the UPS loses power. Not every UPS supports this.">Switch the UPS off at the very end</Check>
        <Check on={x.share} set={share => put({ share })} help="Other computers on the UPS can shut down in time. Read-only; the UPS is called “ups”.">Let other computers in the network ask this server</Check></>}
    </div></Card>}</fieldset>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => { set(undefined); d.clear(); }} save={() => d.go(async () => { g.set(await call<T.UpsView>("PUT", "/ups", x)); set(undefined); mark(true); })} />}
    {usual && <Sure title="Set the limits as they came?" yes="Fill them in" close={() => back(false)} go={async () => put({ charge_percent: 30, minutes_left: 5, after_minutes: 0, cut: false, share: false, most_watts: 0 })}><p>Shutdown at 30 % or 5 minutes left.</p></Sure>}
    {sure && <Sure title="Test the battery now?" yes="Test it" close={() => ask(false)} go={async () => g.set(await call<T.UpsView>("POST", "/ups/test"))}><p>Everything on the UPS runs on battery for a few seconds. A worn battery can cut power to all of it.</p></Sure>}
  </form>;
}
