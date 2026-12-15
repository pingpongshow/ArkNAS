// Graphics cards: the tile on the dashboard, and the page with everything about each.
import type { Page } from "./main";
import { useRef, useState } from "preact/hooks";
import { bytes, call, degrees, number, sentence, useGet } from "./api";
import { Curve } from "./curve";
import { Tile } from "./dashboard";
import { known } from "./gear";
import type * as T from "./types";
import { Card, Check, Field, Link, Meter, Note, Select, Tag, useDo, Wrong } from "./ui";
import { word } from "./words";

const engines: Record<string, string> = { "3d": "3D", video: "Video", enhance: "Picture quality", compute: "Computing", copy: "Copying" };
const why: Record<string, string> = { power: word("It draws as much power as it may, so it's a little slower."), heat: word("It's too warm, so it slows down. Look at its fan and the air in the case."), cable: word("It doesn't get enough power. Look at the power cable of the card."), settings: word("Its speed is held at a fixed value by a setting.") };
type Told = T.GraphicsCard;

const Load = ({ name, part }: { name: string; part: number }) => <div class="load small"><span>{name}</span><span class="num">{Math.round(part)}%</span><Meter part={part} label={name} /></div>;

/** "PCIe 3 with 8 lanes", and when it could be more. */
const slot = (c: Told) => !c.pcie || !c.lanes ? "" : word(`PCIe ${c.pcie} with ${c.lanes} lanes`) + (c.most_pcie && (c.most_lanes ?? 0) > c.lanes ? `, ${word(`at most ${c.most_lanes}`)}` : "");
/** What a card tells besides its load. Only what it tells is shown. */
const facts = (c: Told): [string, preact.ComponentChildren][] => ([
  [word("Making videos smaller"), c.encode_percent !== undefined && `${c.encode_percent} %`], [word("Reading videos"), c.decode_percent !== undefined && `${c.decode_percent} %`], [word("Videos being made"), c.sessions !== undefined && number(c.sessions)],
  [word("Clock"), !!c.clock_mhz && `${number(c.clock_mhz)} MHz`], [word("Clock of the memory"), !!c.memory_clock_mhz && `${number(c.memory_clock_mhz)} MHz`],
  [word("Fan"), c.fan_rpm ? `${number(c.fan_rpm)} ${word("turns a minute")}` : c.fan_percent !== undefined && (c.fan_percent ? `${c.fan_percent} %` : word("stands still"))],
  [word("Power state"), c.state && <>{c.state} <span class="soft">({+c.state.slice(1) <= 2 ? word("at work") : +c.state.slice(1) >= 8 ? word("resting") : word("in between")})</span></>], [word("Slot"), slot(c)]] as [string, preact.ComponentChildren][]).filter(x => x[1]);

/** How busy each engine was between two looks. */
export function useShare(now?: { address: string; parts: T.GraphicsPart[] }[]) {
  const two = useRef<[typeof now, typeof now]>([undefined, undefined]);
  if (now !== two.current[1]) two.current = [two.current[1], now];
  return (at: string, p: T.GraphicsPart) => { const a = two.current[0]?.find(g => g.address === at)?.parts.find(x => x.name === p.name); return a && p.total > a.total && p.busy >= a.busy ? Math.min(100, (p.busy - a.busy) / (p.total - a.total) * 100) : 0; };
}
type Share = ReturnType<typeof useShare>;
const busiest = (c: Told, share: Share) => c.percent ?? Math.max(0, ...c.parts.map(p => share(c.address, p)));

/** What the tile always shows. Everything else is under "More". Both stay in this browser. */
const tileParts: [string, string][] = [["memory", word("Memory")], ["heat", word("Temperature")], ["watts", word("Power")], ["fan", word("Fan")], ["encode", word("Making videos smaller")], ["decode", word("Reading videos")], ["sessions", word("Videos being made")], ["clock", word("Clock")], ["engines", word("Its single parts")], ["state", word("Power state")], ["slot", word("Slot")]];
const usualParts = "memory heat watts";
const shown = () => new Set((stored("graphics show") || usualParts).split(" "));
const tileFacts = (c: Told, on: Set<string>) => facts(c).filter(([k]) => tileParts.some(([id, name]) => on.has(id) && (name === k || id === "clock" && k === word("Clock of the memory"))));

const stored = (k: string, v?: string) => { try { if (v !== undefined) localStorage.setItem(k, v); return localStorage.getItem(k) ?? ""; } catch { return ""; } };

/** One tile for all cards. Which one it shows, and how much of it, stays chosen in this browser. */
export function GraphicsTile({ cards }: { cards: Told[] }) {
  const share = useShare(cards), [at, pick] = useState(() => stored("graphics card")), [more, unfold] = useState(() => stored("graphics more") === "1"), one = cards.find(c => c.address === at);
  if (!cards.length) return null;
  const list = at === "all" && cards.length > 1 ? cards : [one ?? cards[0]!], on = shown(), names = cards.map(c => [c.address, known(c.name) || c.address] as [string, string]);
  return <Tile icon="card" title="GPU" to="/tools/graphics" sub={cards.length > 1 ? <Select aria-label="GPU" value={at === "all" ? "all" : list[0]!.address} set={v => { pick(v); stored("graphics card", v); }} of={[...names, ["all", word("All cards")]]} /> : known(cards[0]!.name)}>
    {list.map(c => { const all = facts(c); return <div key={c.address} class="part">{list.length > 1 && <strong class="small">{known(c.name)}</strong>}
      {c.percent !== undefined || c.parts.length ? <Load name={word("Load")} part={busiest(c, share)} /> : <p class="small soft">This one doesn't tell how busy it is.</p>}
      {on.has("memory") && !!c.memory && <Load name={word("Memory")} part={(c.memory_used ?? 0) / c.memory * 100} />}
      {(on.has("heat") && c.celsius !== undefined || on.has("watts") && !!c.watts) && <p class="small num">{[on.has("heat") ? degrees(c.celsius) : "", on.has("watts") && c.watts ? `${c.watts} W` : ""].filter(Boolean).join(", ")}</p>}
      {c.slow_by?.map(w => why[w] && <p key={w} class="small warn">{why[w]}</p>)}
      {!more && on.has("engines") && c.parts.length > 1 && <div class="loads">{c.parts.map(p => <Load key={p.name} name={engines[p.name] ?? p.name} part={share(c.address, p)} />)}</div>}
      {!more && tileFacts(c, on).length > 0 && <dl class="facts small">{tileFacts(c, on).map(([k, v]) => <><dt>{k}</dt><dd>{v}</dd></>)}</dl>}
      {more && <>{c.parts.length > 1 && <div class="loads">{c.parts.map(p => <Load key={p.name} name={engines[p.name] ?? p.name} part={share(c.address, p)} />)}</div>}{all.length > 0 && <dl class="facts small">{all.map(([k, v]) => <><dt>{k}</dt><dd>{v}</dd></>)}</dl>}</>}</div>; })}
    {list.some(c => facts(c).length || c.parts.length > 1) && <p><button type="button" class="link small" aria-expanded={more} onClick={() => { unfold(!more); stored("graphics more", more ? "" : "1"); }}>{more ? "Less" : "More"}</button></p>}</Tile>;
}

export function Graphics({ me }: Page) {
  const g = useGet<T.CardSeen[]>("/system/graphics", 4), share = useShare(g.data), v = g.data;
  if (!v) return <><Wrong error={g.error} />{!g.error && <p class="soft">Looking …</p>}</>;
  if (!v.length) return <Note>This server has no graphics card. It doesn't need one: the pages and almost all programs work without.</Note>;
  return <><Wrong error={g.error} />{v.map(c => <One key={c.address} c={c} share={share} change={me.role === "admin" && me.can.includes("system:change")} admin={me.role === "admin"} set={g.set} />)}<OnDashboard cards={v} /></>;
}

function OnDashboard({ cards }: { cards: T.CardSeen[] }) {
  const [on, set] = useState(shown), [at, pick] = useState(() => stored("graphics card") || cards[0]!.address), turn = (k: string, b: boolean) => { const n = new Set(on); if (b) n.add(k); else n.delete(k); stored("graphics show", [...n].join(" ") || "none"); set(n); };
  return <Card title="On the dashboard" icon="table"><div class="stack"><p class="soft">What the tile GPU shows besides the load. This stays in this browser.</p>
    {cards.length > 1 && <Field label="Card"><Select value={at === "all" || cards.some(c => c.address === at) ? at : cards[0]!.address} set={v => { pick(v); stored("graphics card", v); }} of={[...cards.map(c => [c.address, known(c.name) || c.address] as [string, string]), ["all", word("All cards")]]} /></Field>}
    <div class="gpuparts">{tileParts.map(([k, t]) => <Check key={k} on={on.has(k)} set={b => turn(k, b)}>{t}</Check>)}</div><p class="small soft">A card only shows what it tells. Older ones and those from Intel tell less than others.</p></div></Card>;
}

function One({ c, share, change, admin, set }: { c: T.CardSeen; share: Share; change: boolean; admin: boolean; set: (x: T.CardSeen[]) => void }) {
  const gone = c.held || !!c.by, all = facts(c), nvidia = /nvidia/i.test(c.name) || c.driver === "nvidia", tells = c.percent !== undefined || c.parts.length > 0, past = c.past.map(p => ({ time: p.time, value: p.percent })), top = Math.max(0, ...past.map(p => p.value));
  const used = <>{c.users.filter(u => u.of === "container" && u.owner).map(u => <Link key={u.path + u.owner} to="/docker" class="tag">{u.owner}</Link>)}{c.users.filter(u => u.of !== "container" || !u.owner).map(u => <Tag key={u.path + u.of + u.owner}>{u.owner ?? u.name}</Tag>)}</>;
  return <Card title={known(c.name) || c.address} icon="card" right={c.by ? <Tag kind="good">{word(`In use by ${c.by}`)}</Tag> : c.held ? <Tag>Reserved for machines</Tag> : null}><div class="stack">
    {gone ? <p>{c.by ? <>The machine <Link to="/vms">{c.by}</Link> has this card for itself, so the server can't see what it's doing.</> : <>This card is kept for machines, so the server doesn't use it. That's set on the page <Link to="/tools/devices">System devices</Link>.</>}</p> : <>
      {c.slow_by?.map(w => why[w] && <Note key={w} kind={w === "settings" ? "" : "warn"}>{why[w]}</Note>)}
      {tells ? <div class="meterTiles"><div class="meterTile"><span class="small soft">Load</span><strong class="num">{Math.round(busiest(c, share))} %</strong><Meter part={busiest(c, share)} label="Load" /></div>
        {!!c.memory && <div class="meterTile"><span class="small soft">Memory</span><strong class="num">{bytes(c.memory_used)}</strong><span class="small soft">of {bytes(c.memory)}</span><Meter part={(c.memory_used ?? 0) / c.memory * 100} label="Memory" /></div>}
        {c.celsius !== undefined && <div class="meterTile"><span class="small soft">Temperature</span><strong class="num">{degrees(c.celsius)}</strong></div>}
        {!!c.watts && <div class="meterTile"><span class="small soft">Power</span><strong class="num">{c.watts} W</strong>{!!c.limit_watts && <><span class="small soft">at most {c.limit_watts} W</span><Meter part={c.watts / c.limit_watts * 100} label="Power" /></>}</div>}</div> : <p class="soft">This card doesn't tell how busy it is.</p>}
      {past.length > 1 && <div><p class="small soft">Load of the last hour, at most {Math.round(top)} %</p><Curve tall of={past} most={100} label={word(`Load of the last hour, at most ${Math.round(top)} percent`)} /></div>}
      {admin && <p>{c.users.length ? <><span class="soft">In use now by</span> <span class="tags">{used}</span></> : <span class="soft">Nothing uses it at the moment.</span>}</p>}
      {c.parts.length > 1 && <details class="at"><summary>Its single parts</summary><div class="loads">{c.parts.map(p => <Load key={p.name} name={engines[p.name] ?? p.name} part={share(c.address, p)} />)}</div></details>}
      {all.length > 0 && <dl class="facts">{all.map(([k, t]) => <><dt>{k}</dt><dd>{t}</dd></>)}</dl>}
      <p class="small"><span class="soft">Driver:</span> {c.driver ? <span class="mono">{c.driver}</span> : "none"}{nvidia && <>. {c.driver === "nvidia" ? "It comes from the page" : "Nvidia's own driver is needed for video and computing. It's on the page"} <Link to="/plugins/nvidia">Nvidia driver</Link>.</>}{c.driver === "i915" || c.driver === "xe" ? <>. <Link to="/plugins/intel">Which videos it can convert</Link></> : c.driver === "amdgpu" ? <>. <Link to="/plugins/amd">Which videos it can convert</Link></> : null}</p>
      <Limits c={c} change={change} set={set} /></>}</div></Card>;
}

/** What can be set at a card: the power of Nvidia's and AMD's, and the clock of Intel's. */
export const Limits = ({ c, change, set }: { c: T.CardSeen; change: boolean; set: (x: T.CardSeen[]) => void }) => <>{!!c.most_watts && <Most c={c} change={change} set={set} />}{!!c.most_clock_mhz && <Fastest c={c} change={change} set={set} />}</>;

/** The highest clock that a unit of Intel may use. */
function Fastest({ c, change, set }: { c: T.CardSeen; change: boolean; set: (x: T.CardSeen[]) => void }) {
  const [own, put] = useState<number>(), d = useDo(), [saved, mark] = useState(false), least = c.least_clock_mhz || 100, most = c.most_clock_mhz!, now = c.cap_mhz || most, x = own ?? now;
  return <form class="stack" onSubmit={e => { e.preventDefault(); d.go(async () => { set(await call<T.CardSeen[]>("PUT", `/system/graphics/${encodeURIComponent(c.address)}`, { mhz: x >= most ? 0 : x })); put(undefined); mark(true); }); }}><Wrong error={d.error} />
    <label class="field"><span>The highest clock</span><span class="row"><input type="range" min={least} max={most} step={50} value={x} disabled={!change} onInput={e => { const v = +e.currentTarget.value; put(v + 50 > most ? most : v); mark(false); }} /><span class="num nowrap">{number(x)} MHz</span>{change && <button class="main" disabled={d.busy || x === now}>Save</button>}{saved && <span class="good" role="status">Saved</span>}</span>
      <small>Between {number(least)} and {number(most)} MHz. A lower one makes a small computer cooler and quieter. Converting videos then takes longer. It's set again after each start.</small></label></form>;
}

/** The most power that a card may draw. */
function Most({ c, change, set }: { c: T.CardSeen; change: boolean; set: (x: T.CardSeen[]) => void }) {
  const [own, put] = useState<string>(), d = useDo(), [saved, mark] = useState(false), now = c.cap_watts ? String(c.cap_watts) : "", x = own ?? now, n = +x, good = !x || n >= (c.least_watts ?? 0) && n <= c.most_watts!;
  return <form class="stack" onSubmit={e => { e.preventDefault(); d.go(async () => { set(await call<T.CardSeen[]>("PUT", `/system/graphics/${encodeURIComponent(c.address)}`, { watts: x ? n : 0 })); put(undefined); mark(true); }); }}><Wrong error={d.error} />
    {c.wrong && <Note kind="warn">The limit isn't in use. {sentence(c.wrong)}</Note>}
    <label class="field"><span>The most power it may draw</span><span class="row"><input type="number" class="short" min={c.least_watts} max={c.most_watts} value={x} placeholder={c.usual_watts ? String(c.usual_watts) : word("as usual")} disabled={!change} onInput={e => { put(e.currentTarget.value); mark(false); }} /> W {change && <><button class="main" disabled={d.busy || x === now || !good}>Save</button>{now && <button type="button" disabled={d.busy} onClick={() => put("")}>As the maker set it</button>}</>}{saved && <span class="good" role="status">Saved</span>}</span>
      <small>Between {c.least_watts} and {c.most_watts} W. Empty is as the maker set it{c.usual_watts ? ` (${c.usual_watts} W)` : ""}. A little less makes the card much cooler and quieter, and hardly slower. It's set again after each start.</small></label></form>;
}
