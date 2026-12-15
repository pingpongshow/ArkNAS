// What the server is called, and what it is.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, useGet } from "./api";
import type * as T from "./types";
import { Card, Field, Link, SaveBar, Text, useDo, Wrong } from "./ui";

export function Server({ me, reload }: Page) {
  const s = useGet<T.System>("/system"), g = useGet<T.Machine>("/system/settings"), d = useDo();
  const [name, rename] = useState<string>(), [says, tell] = useState<string>(), [saved, mark] = useState(false);
  if (!s.data || !g.data) return <Wrong error={s.error ?? g.error} />;
  const was = s.data, may = me.can.includes("system:change"), tells = me.can.includes("settings:change");
  const other = name !== undefined && name !== was.name, says2 = says !== undefined && says !== g.data.description, board = [was.board.maker, was.board.model].filter(Boolean).join(" ");
  const save = () => d.go(async () => {
    if (says2) { g.set(await call<T.Machine>("PUT", "/system/settings", { description: says })); tell(undefined); }
    if (other) { s.set(await call<T.System>("PUT", "/system/name", { name })); rename(undefined); }
    mark(true); reload();
  });
  return <><Card title="Name" icon="server"><div class="stack">
    <Field label="Name in the network" help="Letters, digits and -. Computers that are connected to shares may have to connect again."><Text value={name ?? was.name} set={v => { rename(v); mark(false); }} disabled={!may} /></Field>
    <Field label="Description" help="Shown on the dashboard. For example “In the cellar”."><Text value={says ?? g.data.description} set={v => { tell(v); mark(false); }} maxLength={80} disabled={!tells} /></Field></div></Card>
    <Card title="This computer" icon="board" right={<Link to="/tools/hardware">Hardware</Link>}><dl class="facts">{board && <><dt>Board</dt><dd>{board}</dd></>}<dt>Processor</dt><dd>{was.cpu.model}</dd><dt>Memory</dt><dd>{bytes(was.memory.total)}</dd><dt>Addresses</dt><dd class="mono small">{was.networks.flatMap(n => n.addresses).join(", ") || "–"}</dd><dt>Version</dt><dd>ArkNAS {me.version} · <Link to="/tools/update">Update OS</Link></dd></dl></Card>
    {(may || tells) && <SaveBar changes={[other && "Name", says2 && "Description"].filter(Boolean) as string[]} busy={d.busy} error={d.error} saved={saved} save={save} undo={() => { rename(undefined); tell(undefined); d.clear(); }} />}</>;
}
