// Where programs keep their own files. The same setting is on two pages, and kept once.
import { useState } from "preact/hooks";
import { call, useGet } from "./api";
import type * as T from "./types";
import { Card, Field, Select, useDo, Wrong } from "./ui";

/** The share of a folder such as "/mnt/user/appdata". */
export const shareOf = (path: string) => /^\/mnt\/user\/([^/]+)/.exec(path)?.[1];

/** Programs keep their settings in a share. It's best on a fast pool. */
export function Place({ path, change, again }: { path: string; change: boolean; again: () => void }) {
  const pools = useGet<T.Pool[]>(change ? "/pools" : null), [on, set] = useState<string>(), d = useDo(), open = (pools.data ?? []).filter(p => p.state !== "closed").map(p => p.name), x = on ?? (open[0] ? "pool:" + open[0] : "array"), share = shareOf(path);
  if (!share) return null;
  return <Card title="A place for the programs' settings" icon="folder"><div class="stack"><p>Programs keep their settings in <span class="mono">{path}</span>. The share <strong>{share}</strong> isn't there yet.</p><Wrong error={d.error} />
    {change && <><Field label="Put it on" help="A pool of SSDs is best. On the array, its disks would never sleep."><Select value={x} set={set} of={[...open.map((p): [string, string] => ["pool:" + p, "the pool " + p]), ["array", "the array"]]} /></Field>
      <div class="row"><button type="button" class="main" disabled={d.busy} onClick={() => d.go(async () => { await call("PUT", "/shares/" + encodeURIComponent(share), { name: share, comment: "Settings of programs", placement: { primary: x } }); again(); })}>Make the share</button></div></>}</div></Card>;
}
