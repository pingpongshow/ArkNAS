// How values went over time: charts for the tiles of the dashboard, and where they are kept.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, day, degrees, hour, number, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Dialog, Field, Select, Sides, Sure, useDo, Wrong } from "./ui";
import { word } from "./words";

export type Unit = "%" | "°C" | "W" | "B" | "B/s";
export interface Graph { title: string; unit: Unit; lines: [string, string][] } // key, label

const spans = (): [string, string][] => [["1h", word("1 hour")], ["1d", word("1 day")], ["1w", word("1 week")], ["1m", word("1 month")], ["1y", word("1 year")]];
const show = (v: number, u: Unit) => u === "°C" ? degrees(v) : u === "B" ? bytes(v) : u === "B/s" ? bytes(v) + "/s" : u === "W" ? `${number(Math.round(v))} W` : `${number(Math.round(v))}%`;

/** Charts of some series, over a time one chooses. */
export function History({ title, graphs, close }: { title: string; graphs: Graph[]; close: () => void }) {
  const [span, set] = useState("1d"), keys = [...new Set(graphs.flatMap(g => g.lines.map(l => l[0])))];
  const g = useGet<Record<string, T.HistoryLine>>(`/history?span=${span}&keys=${keys.map(encodeURIComponent).join(",")}`, span === "1h" ? 60 : 300);
  const shown = graphs.map(x => ({ ...x, lines: x.lines.filter(l => g.data?.[l[0]]) })).filter(x => x.lines.length);
  return <Dialog wide title={`${title}: ${word("History")}`} close={close}>
    <div class="row"><Sides label="Time" value={span} set={set} of={spans()} /></div>
    <Wrong error={g.error} />
    {!g.data ? <p class="soft">Looking …</p> : !shown.length ? <p class="soft">Nothing has been kept yet. Values are measured each minute.</p> : shown.map(x => <Chart key={x.title} graph={x} lines={g.data!} span={span} />)}
    <footer><button type="button" class="main" onClick={close}>Close</button></footer></Dialog>;
}

function Chart({ graph, lines, span }: { graph: Graph; lines: Record<string, T.HistoryLine>; span: string }) {
  const all = graph.lines.map(([k, name]) => ({ k, name, l: lines[k]! })), vals = all.flatMap(x => (x.l.values as (number | null)[]).filter((v): v is number => v !== null));
  if (!vals.length) return <div class="graph"><h3>{graph.title}</h3><p class="small soft">Nothing in this time.</p></div>;
  const from = Math.min(...all.map(x => +new Date(x.l.from))), to = Math.max(...all.map(x => +new Date(x.l.from) + x.l.values.length * x.l.step * 1000));
  const low = graph.unit === "°C" ? Math.floor(Math.min(...vals) / 10) * 10 : 0, top = graph.unit === "%" ? 100 : Math.max(low + 1, Math.max(...vals) * 1.08);
  const x = (t: number) => (t - from) / Math.max(1, to - from) * 600, y = (v: number) => 150 - (v - low) / (top - low) * 146;
  const path = (l: T.HistoryLine) => { let d = "", gap = true; (l.values as (number | null)[]).forEach((v, i) => { if (v === null) { gap = true; return; } d += `${gap ? "M" : "L"}${x(+new Date(l.from) + (i + .5) * l.step * 1000).toFixed(1)} ${y(v).toFixed(1)}`; gap = false; }); return d; };
  const at = (t: number) => span === "1h" || span === "1d" ? hour(new Date(t)) : day(new Date(t));
  return <div class="graph"><h3>{graph.title}</h3>
    <svg class="chart big" viewBox="0 0 600 150" preserveAspectRatio="none" role="img" aria-label={`${graph.title}, ${show(low, graph.unit)} to ${show(top, graph.unit)}`}><line x1="0" x2="600" y1={y((low + top) / 2)} y2={y((low + top) / 2)} class="mid" />{all.map((s, i) => <path key={s.k} class={"c" + i} d={path(s.l)} />)}</svg>
    <div class="row small soft axis"><span>{at(from)}</span><span>{show(top, graph.unit)} at the top</span><span>{at(to)}</span></div>
    <table class="small"><tbody>{all.map((s, i) => { const v = (s.l.values as (number | null)[]).filter((n): n is number => n !== null); return v.length > 0 && <tr key={s.k}><td><span class={"line-key c" + i} />{s.name}</td><td class="num">{word("now")} {show(v[v.length - 1]!, graph.unit)}</td><td class="num">{word("average")} {show(v.reduce((a, b) => a + b, 0) / v.length, graph.unit)}</td><td class="num">{word("highest")} {show(Math.max(...v), graph.unit)}</td></tr>; })}</tbody></table></div>;
}

/** Settings, History: which pool keeps it. */
export function HistorySettings({ me }: Page) {
  const g = useGet<T.GraphsView>("/history/settings", 30), d = useDo(), [gone, drop] = useState(false), change = me.role === "admin" && me.can.includes("system:change");
  if (!g.data) return <Wrong error={g.error} />;
  const v = g.data, usual = v.usual ? `${word("Usual")} (${v.usual})` : word("Usual");
  return <><Card title="History" icon="history"><div class="stack">
    <p>The dashboard keeps how the processor, memory, power, network and pools did: each minute for a day, each 5 minutes for a month, and each hour for a year. Open it with the clock on a tile.</p>
    <Field label="Kept on the pool" help="Not on the boot stick or the array. It's written every 15 minutes, a few bytes, and not while the pool's drives sleep. Usual is the pool of the share system."><Select value={v.pool} disabled={!change || d.busy} set={pool => d.go(async () => g.set(await call<T.GraphsView>("PUT", "/history/settings", { pool })))} of={[["", usual], ...v.pools.map((p): [string, string] => [p, p])]} /></Field>
    <dl class="facts small"><dt>Folder</dt><dd class="mono">{v.folder || "–"}</dd><dt>Values</dt><dd>{number(v.state.series)}</dd><dt>Written since the start</dt><dd>{bytes(v.state.written_bytes)}</dd></dl>
    {v.state.why && <p class="small warn">{sentence(v.state.why)}</p>}
    <Wrong error={d.error} />
    {change && <div class="row"><button type="button" class="danger" onClick={() => drop(true)}>Delete the history …</button></div>}</div></Card>
    {gone && <Sure title="Delete the history?" yes="Delete it" danger close={() => drop(false)} go={async () => { g.set(await call<T.GraphsView>("DELETE", "/history")); drop(false); }}><p>All values that were kept are deleted, also their files. New ones are measured from now on.</p></Sure>}</>;
}

/** A small chart of values at times that are far apart, such as one a day. */
function Trend({ title, points, unit }: { title: string; points: [number, number][]; unit: Unit }) {
  if (points.length < 2) return null;
  const from = points[0]![0], to = points[points.length - 1]![0], vs = points.map(p => p[1]);
  const low = unit === "°C" ? Math.floor(Math.min(...vs) / 10) * 10 : 0, top = unit === "%" ? 100 : Math.max(low + 1, Math.max(...vs) * 1.1);
  const d = points.map(([t, v], i) => `${i ? "L" : "M"}${((t - from) / Math.max(1, to - from) * 600).toFixed(1)} ${(100 - (v - low) / (top - low) * 96).toFixed(1)}`).join("");
  return <div class="graph"><h3 class="small">{title}</h3><svg class="chart" viewBox="0 0 600 100" preserveAspectRatio="none" role="img" aria-label={`${title}, ${show(low, unit)} to ${show(top, unit)}`}><path class="c0" d={d} /></svg>
    <div class="row small soft axis"><span>{day(new Date(from))}</span><span>{show(Math.min(...vs), unit)} – {show(Math.max(...vs), unit)}</span><span>{day(new Date(to))}</span></div></div>;
}

/** A drive's health over the years: what grew, and how warm it was. */
export function DriveHistory({ id, ssd }: { id: string; ssd: boolean }) {
  const [on, open] = useState(false), g = useGet<T.HealthView>(on ? `/drives/${encodeURIComponent(id)}/history` : null), v = g.data;
  const series = (k: keyof T.HealthPoint) => (v?.points ?? []).filter(p => typeof p[k] === "number" && (p[k] as number) >= 0).map((p): [number, number] => [+new Date(p.time), p[k] as number]);
  const counts = v?.points.length ? (["replaced", "pending", "uncorrectable", "crc"] as const).map(k => [k, v.points[0]![k], v.points[v.points.length - 1]![k]] as const) : [];
  const names: Record<string, string> = { replaced: word("Replaced sectors"), pending: word("Unreadable sectors"), uncorrectable: word("Uncorrectable errors"), crc: word("Transfer errors") };
  return <details onToggle={e => open(e.currentTarget.open)}><summary>Health history</summary><Wrong error={g.error} />
    {v && (!v.points.length ? <p class="soft">Nothing has been kept yet. A reading is kept each day the drive is awake, and after each of its tests.</p> : <>
      <p><span class={"tag " + (v.verdict === "good" ? "good" : v.verdict === "bad" ? "bad" : "warn")}>{v.verdict === "good" ? word("No worsening") : v.verdict === "bad" ? word("Getting worse") : word("Watch it")}</span> <span class="small soft">{v.points.length} {word("readings since")} {day(new Date(v.points[0]!.time))}</span></p>
      {v.notes.length > 0 && <ul class="small">{v.notes.map(n => <li key={n}>{sentence(n)}</li>)}</ul>}
      <table class="small"><thead><tr><th /><th class="n">{word("First")}</th><th class="n">{word("Now")}</th></tr></thead><tbody>{counts.filter(([, a, b]) => a >= 0 || b >= 0).map(([k, a, b]) => <tr key={k}><td>{names[k]}</td><td class="num">{a < 0 ? "–" : number(a)}</td><td class={"num" + (b > a && a >= 0 ? " bad" : "")}>{b < 0 ? "–" : number(b)}</td></tr>)}</tbody></table>
      <Trend title={word("Temperature")} unit="°C" points={series("celsius")} />
      {ssd && <Trend title={word("Worn")} unit="%" points={series("wear")} />}
      {ssd && <Trend title={word("Spare blocks left")} unit="%" points={series("spare")} />}
      {v.points.some(p => p.test) && <table class="small"><tbody>{v.points.filter(p => p.test).slice(-5).reverse().map(p => <tr key={p.time}><td>{day(new Date(p.time))}</td><td>{p.test}</td></tr>)}</tbody></table>}
      {v.why && <p class="small soft">{sentence(v.why)}</p>}</>)}</details>;
}
