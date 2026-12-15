// What would be cut off at this moment, for the questions before the server or the array stops.
import type { ComponentChildren } from "preact";
import { capital, useGet } from "./api";
import type * as T from "./types";
import { Note } from "./ui";
import { word } from "./words";

const jobs: Record<string, string> = { files: word("Files are being copied, moved or deleted on the server."), "zfs folder": word("A folder is being turned into a dataset. It stays complete, and you can begin again later."), "docker app": word("A container is being set up or updated."), "docker stack": word("A group of containers is being set up or updated."), "docker renew": word("Containers are being updated."), "unraid docker": word("Containers from Unraid are being taken over."), "docker backup": word("A backup of the containers is being made."), "docker restore": word("Containers are being restored from a backup.") };

/** It asks when the window opens. Nobody has to wait for the answer. */
export function Going() {
  const g = useGet<T.Going>("/system/going"), a = useGet<T.Array>("/array"), p = useGet<T.Pool[]>("/pools");
  if (!g.data && !g.error || !a.data && !a.error) return <p class="soft" role="status">Looking for what is going on …</p>;
  const list: ComponentChildren[] = [], x = g.data, work = [...(a.data?.work ? [a.data.work] : []), ...(a.data?.jobs ?? []).filter(j => !j.ended)];
  for (const o of x?.open ?? []) list.push(<><strong>{o.who}</strong>{o.from && ` (${o.from})`} has {o.count === 1 ? "1 file" : `${o.count} files`} open{o.files?.length ? <>: <span class="small">{o.files.join(", ")}{o.count > o.files.length && " …"}</span></> : "."}</>);
  for (const w of work) list.push(`${capital(w.what)}: ${w.percent}%.`);
  for (const q of p.data ?? []) if (q.work || q.scrub_percent !== undefined) list.push(`${q.name}: ${q.work ?? word("checking files")}, ${q.work_percent ?? q.scrub_percent}%.`);
  for (const j of x?.jobs ?? []) if (jobs[j]) list.push(jobs[j]);
  if (x?.mover) list.push("The mover is moving files.");
  if (x?.scripts.length) list.push(<>Scripts are running: {x.scripts.join(", ")}.</>);
  if (x?.machines.length) list.push(<>Virtual machines are running: {x.machines.join(", ")}.</>);
  if (!x) list.push(<>It isn't known whether files are open on other computers.</>);
  return !list.length ? <p>Nothing is going on that would be cut off.</p> : <Note kind="warn"><strong>This is going on now:</strong><ul>{list.map((l, i) => <li key={i}>{l}</li>)}</ul></Note>;
}
