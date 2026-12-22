// The system folder: where ArkNAS keeps what it makes and adds to itself, so that nothing of it
// wears the boot stick. The administrator chooses it; what is in it moves along.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Field, Note, Select, Sure, useDo, Wrong } from "./ui";
import { word } from "./words";

/** What ArkNAS keeps in it, by name. */
const whats = (): Record<string, string> => ({ packages: word("Drivers and tools"), python: word("Libraries for Python"), history: word("History of the dashboard"), drives: word("Health history of the drives"), logs: word("Logs"), "README.txt": word("What this folder is") });
const what = (x: T.SystemItem) => whats()[x.name] ?? (x.name.endsWith(".update") ? word("Update of ArkNAS") : "");

export function SystemFolder({ me }: Page) {
  const g = useGet<T.SystemFolderView>("/system/folder", 5), d = useDo(), [pool, setPool] = useState<string>(), [sure, ask] = useState(false);
  const change = me.role === "admin" && me.can.includes("system:change");
  const v = g.data;
  if (!v) return <Wrong error={g.error} />;
  const nowPool = v.now.split("/")[2] ?? "", p = pool ?? nowPool, to = p ? `/mnt/${p}/system` : "";
  const same = to === v.now, total = v.items.reduce((a, x) => a + x.bytes, 0), moves = v.items.filter(x => what(x) && !["python"].includes(x.name)).reduce((a, x) => a + x.bytes, 0);
  return <>
    <Card title="System folder" icon="folder"><div class="stack">
      <p>ArkNAS keeps what it makes and adds to itself here: drivers, the dashboard's history, the drives' health and the logs. It's on a pool, not on the boot stick, so the stick isn't worn by it.</p>
      <dl class="facts"><dt>Folder</dt><dd class="mono">{v.now || "–"}</dd><dt>Chosen</dt><dd>{v.folder ? word("Yes") : word("No, found by itself")}</dd><dt>Size</dt><dd>{bytes(total)}</dd></dl>
      {!v.folder && !v.moving && /^\/mnt\/disk[0-9]+\/system$/.test(v.now) && <Note>It's on a disk of the array, because there was no pool yet. Once there is one, it moves there by itself, so that the disk and parity can sleep.</Note>}
      {v.why && !v.moving && <Note kind="warn">{sentence(v.why)}</Note>}
      {v.moving && <Note kind="warn">It's being moved now. The history and the logs wait in memory until then.</Note>}
      {v.failed && <Note kind="bad">The last move failed: {sentence(v.failed)} It stays where it was.</Note>}
      {change && <form class="stack" onSubmit={e => { e.preventDefault(); if (to && !same) ask(true); }}><fieldset disabled={v.moving || d.busy} class="stack">
        <Field label="On the pool" help="It's the folder “system” at the top of the pool. That share is never shared on the network. Choose a pool that is always on, such as an SSD."><Select value={p} set={setPool} of={[["", word("Choose one")], ...v.pools.map((x): [string, string] => [x, x])]} /></Field>
        <Wrong error={d.error} />
        <div class="row"><button class="main" disabled={!to || same}>Move it …</button>{v.folder && <button type="button" class="quiet" onClick={() => d.go(async () => g.set(await call<T.SystemFolderView>("PUT", "/system/folder", { folder: "" })))}>Let it be found by itself</button>}</div></fieldset></form>}</div></Card>
    {v.items.length > 0 && <Card flat title="What is in it"><div class="over"><table><thead><tr><th>Name</th><th>What it is</th><th class="n">Size</th></tr></thead><tbody>{v.items.map(x => <tr key={x.name}><td class="mono">{x.name}</td><td>{what(x) || <span class="soft">{word("Not from ArkNAS")}</span>}</td><td class="num">{bytes(x.bytes)}</td></tr>)}</tbody></table></div></Card>}
    {sure && <Sure title={`Move it to ${to}?`} yes="Move it" close={() => ask(false)} go={async () => { g.set(await call<T.SystemFolderView>("PUT", "/system/folder", { folder: to })); ask(false); }}>
      <p>What ArkNAS keeps in it is moved there{v.now ? `, ${bytes(moves)}` : ""}. On the same pool that takes a moment; to another pool it's copied, and then deleted here. What isn't from ArkNAS stays.</p>
      <p>Libraries for Python aren't moved: they're installed there anew. Drivers that are loaded stay loaded.</p></Sure>}
  </>;
}
