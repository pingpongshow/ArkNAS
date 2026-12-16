// A few of the system's settings for fast networks and for writing.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, useGet } from "./api";
import type * as T from "./types";
import { Card, Check, Choice, Field, Link, Note, SaveBar, useDo, Wrong } from "./ui";

export function Tuning({ me }: Page) {
  const g = useGet<T.Tuning>("/system/tuning"), d = useDo(), [mine, set] = useState<Partial<T.TuneSettings>>({}), [saved, mark] = useState(false), change = me.can.includes("system:change");
  if (!g.data) return <Wrong error={g.error} />;
  const x = { ...g.data, ...mine }, put = (y: Partial<T.TuneSettings>) => { set({ ...mine, ...y }); mark(false); };
  const num = (key: "write_cache_percent" | "write_begin_percent" | "write_after_seconds", max: number, usual: string) => <input type="number" class="short" min={0} max={max} value={x[key] || ""} placeholder={usual} onInput={e => put({ [key]: +e.currentTarget.value || 0 })} />;
  const names: Partial<Record<keyof T.TuneSettings, string>> = { write_cache_percent: "At most, in percent of the memory", write_begin_percent: "Write without a break from, in percent", write_after_seconds: "At the latest after, in seconds", network: "Network", plain_cards: "Cards that leave all the work to the processor" };
  const changes = (Object.keys(mine) as (keyof T.TuneSettings)[]).filter(k => JSON.stringify(mine[k]) !== JSON.stringify(g.data![k])).map(k => names[k] ?? k);
  const save = () => d.go(async () => { const { cards: _, ...s } = x; g.set(await call<T.Tuning>("PUT", "/system/tuning", s)); set({}); mark(true); });
  return <form onSubmit={e => { e.preventDefault(); if (changes.length) save(); }}><fieldset disabled={!change}>
    <p class="soft">Defaults suit most servers. Empty fields use the default.</p>
    <Card title="Writing"><div class="stack"><p class="soft">Cache writes to memory are subject to corruption or loss with power failure</p>
      <div class="two"><Field label="At most, in percent of the memory">{num("write_cache_percent", 60, "20")}</Field><Field label="Write without a break from, in percent">{num("write_begin_percent", 50, "10")}</Field></div>
      <Field label="At the latest after, in seconds">{num("write_after_seconds", 300, "30")}</Field>
      <div class="row"><button type="button" onClick={() => put({ write_cache_percent: 5, write_begin_percent: 1, write_after_seconds: 10 })}>Even speed</button><button type="button" onClick={() => put({ write_cache_percent: 50, write_begin_percent: 5, write_after_seconds: 30 })}>Fast short copies</button><button type="button" onClick={() => put({ write_cache_percent: 0, write_begin_percent: 0, write_after_seconds: 0 })}>Usual</button></div>
      <p class="small soft">ZFS pools have their own memory. It's set in <Link to="/settings/storage">Disk settings</Link>.</p></div></Card>
    <Card title="Network"><div class="stack"><Choice label="How much one connection may have in memory" value={x.network} set={network => put({ network })} of={[["", "Usual", "Enough up to 2.5 Gbit/s."], ["fast", "For 10 Gbit/s", "Up to 64 MB for each connection."], ["fastest", "For 25 Gbit/s and more", "Up to 256 MB for each connection."]]} />
      {x.cards.length > 0 && <fieldset class="picks"><legend>Cards that leave all the work to the processor</legend>{[...new Set([...x.cards, ...x.plain_cards])].map(c => <Check key={c} on={x.plain_cards.includes(c)} set={on => put({ plain_cards: on ? [...x.plain_cards, c] : x.plain_cards.filter(y => y !== c) })}>{c}</Check>)}</fieldset>}
      <Note>Turn this on if the connection hangs during large copies, as with some Intel I217 and I219 cards.</Note></div></Card>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} save={save} undo={() => { set({}); d.clear(); }} />}</fieldset></form>;
}
