// "Console": the server's own screen and keyboard, and how terminals in the browser look.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, useGet } from "./api";
import { kept } from "./terminal";
import type * as T from "./types";
import { Card, Check, Field, SaveBar, Select, Sure, useDo, Wrong } from "./ui";
import { word } from "./words";

const names: Record<string, string> = { keyboard: "Keyboard", screen_minutes: "Screen goes dark", keep_commands: "Commands" };

export function Console({ me }: Page) {
  const change = me.can.includes("settings:change"), g = useGet<T.Machine>("/system/settings"), keys = useGet<T.Keyboard[]>("/system/keyboards"), d = useDo();
  const [mine, set] = useState<Partial<T.Machine>>({}), [saved, mark] = useState(false), [gone, ask] = useState(false), [done, say] = useState(false), [size, resize] = useState(kept("terminal size") ?? "14"), [lines, keep] = useState(kept("terminal lines") ?? "10000");
  if (!g.data || !keys.data) return <Wrong error={g.error ?? keys.error} />;
  const x = { ...g.data, ...mine }, put = (y: Partial<T.Machine>) => { set({ ...mine, ...y }); mark(false); }, at = keys.data.find(k => k.code === x.keyboard);
  const changes = (Object.keys(mine) as (keyof T.Machine)[]).filter(k => mine[k] !== g.data![k]).map(k => names[k] ?? k);
  return <><fieldset disabled={!change}><Card title="The server's own screen" icon="keyboard"><div class="stack">
    <Field label="Keyboard" help={at?.try.length ? <>{"With this one, "}{at.try.map((k, i) => <span key={k.at}>{i > 0 && (i === at.try.length - 1 ? " and " : ", ")}{`the key ${k.at} gives `}<kbd>{k.gives}</kbd></span>)}.</> : "Only for a keyboard that is plugged into the server."}>
      <Select value={x.keyboard} set={keyboard => put({ keyboard })} of={keys.data.map((k): [string, string] => [k.code, k.name])} /></Field>
    <Field label="Screen goes dark" help="Any key wakes it. It has no effect on computers without a screen."><Select value={String(x.screen_minutes)} set={v => put({ screen_minutes: +v })} of={[["0", word("never")], ["5", "after 5 minutes"], ["10", "after 10 minutes"], ["15", "after 15 minutes"], ["30", "after 30 minutes"], ["60", "after an hour"]]} /></Field></div></Card>
    <Card title="Commands" icon="script"><div class="stack"><Check on={x.keep_commands} set={keep_commands => put({ keep_commands })} help="The last 2000 commands of root. Off: cleared at each restart. A leading space leaves a command out.">Keep commands over a restart</Check>
      {me.role === "admin" && <div class="next row"><button type="button" onClick={() => ask(true)}>Forget them now …</button>{done && <span class="good" role="status">Forgotten</span>}</div>}</div></Card></fieldset>
    <Card title="Terminals in this browser" icon="windows"><div class="stack"><p class="small soft">Only for you, in this browser. It counts for the next terminal that you open.</p>
      <Field label="Size of text"><Select value={size} set={v => { kept("terminal size", v); resize(v); }} of={[...new Set([size, "10", "12", "13", "14", "16", "18", "20", "24", "28"])].sort((a, b) => +a - +b).map((v): [string, string] => [v, v === "14" ? "14, as usual" : v])} /></Field>
      <Field label="Lines to scroll back"><Select value={lines} set={v => { kept("terminal lines", v); keep(v); }} of={[["1000", "1,000"], ["10000", "10,000, as usual"], ["50000", "50,000"], ["100000", "100,000"]]} /></Field></div></Card>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} undo={() => set({})} save={() => d.go(async () => { g.set(await call<T.Machine>("PUT", "/system/settings", mine)); set({}); mark(true); })} />}
    {gone && <Sure title="Forget the commands?" yes="Forget them" close={() => ask(false)} go={async () => { await call("DELETE", "/system/commands"); say(true); }}><p>Deletes the stored history. Close open terminals first.</p></Sure>}</>;
}
