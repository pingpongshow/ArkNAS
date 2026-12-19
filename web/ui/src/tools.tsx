import type { Page } from "./main";
import { Guides } from "./guides";
import { Assistant } from "./assistant";
import { Config } from "./config";
import { StartDrive } from "./startdrive";
import { Takeover } from "./takeover";
import { Bays } from "./bays";
import { Shift } from "./shift";
import { NewDrive } from "./newdrive";
import { capital, sentence, useGet, when } from "./api";
import { Places, tools, Trail } from "./places";
import type * as T from "./types";
import { Notices } from "./notices";
import { Logs } from "./logs";
import { Processes } from "./processes";
import { Hardware } from "./hardware";
import { Devices } from "./devices";
import { Drivers } from "./drivers";
import { Problems } from "./problems";
import { Graphics } from "./graphics";
import { Credits } from "./about";
import { Terms } from "./terms";
import { ZFS } from "./zfs";
import { Files } from "./files";
import { Scripts } from "./scripts";
import { Language } from "./language";
import { Updates } from "./updates";
import { Card, Note, Tag, Wrong } from "./ui";

const pages: Record<string, (p: Page) => preact.JSX.Element | null> = { notices: Notices, update: Updates, files: Files, zfs: ZFS, problems: Problems, processes: Processes, hardware: Hardware, devices: Devices, drivers: Drivers, graphics: Graphics, unraid: Takeover, drive: StartDrive, config: Config, setup: Assistant, language: Language, guides: Guides, bays: Bays, shift: Shift, newdrive: NewDrive, logs: Logs, scripts: Scripts, journal: () => <Journal />, about: Credits, terms: Terms };

export function Tools(p: Page) {
  const at = p.path[0], Body = at && Object.hasOwn(pages, at) ? pages[at] : undefined;
  if (!at) return <Places of={tools} under="tools" me={p.me} title="Tools" />;
  return <><Trail of={tools} under="tools" at={at} title="Tools" />{Body ? <Body key={at} {...p} /> : <Note kind="warn">There is no such page.</Note>}</>;
}

function Journal() {
  const j = useGet<T.Event[]>("/array/journal", 10), ops = new Map<number, T.Event[]>();
  for (const e of j.data ?? []) ops.set(e.op, [...(ops.get(e.op) ?? []), e]);
  const list = [...ops.values()].reverse().slice(0, 100), failed = (es: T.Event[]) => es.some(e => /fail|error/.test(e.kind));
  return <><Wrong error={j.error} /><Card>{j.data && !list.length ? <p class="soft">Nothing has been changed yet.</p> : list.map(es => <details key={es[0]!.op}><summary><span class="num soft">{when(es[0]!.time)}</span> <strong>{capital(es.find(e => e.command)?.command ?? es[0]!.kind)}</strong> {failed(es) && <Tag kind="bad">failed</Tag>}</summary><ol>{es.filter(e => e.text).map((e, i) => <li key={i} class={/fail|error/.test(e.kind) ? "bad" : ""}>{sentence(e.text!)}</li>)}</ol></details>)}</Card></>;
}

