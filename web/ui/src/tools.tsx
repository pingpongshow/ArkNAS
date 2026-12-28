import type { Page } from "./main";
import { Guides } from "./guides";
import { Assistant } from "./assistant";
import { Config } from "./config";
import { StartDrive } from "./startdrive";
import { Takeover } from "./takeover";
import { Bays } from "./bays";
import { Shift } from "./shift";
import { NewDrive } from "./newdrive";
import { Places, tools, Trail } from "./places";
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
import { Note } from "./ui";

const pages: Record<string, (p: Page) => preact.JSX.Element | null> = { notices: Notices, update: Updates, files: Files, zfs: ZFS, problems: Problems, processes: Processes, hardware: Hardware, devices: Devices, drivers: Drivers, graphics: Graphics, unraid: Takeover, drive: StartDrive, config: Config, setup: Assistant, language: Language, guides: Guides, bays: Bays, shift: Shift, newdrive: NewDrive, logs: Logs, scripts: Scripts, about: Credits, terms: Terms };

export function Tools(p: Page) {
  const at = p.path[0], Body = at && Object.hasOwn(pages, at) ? pages[at] : undefined;
  if (!at) return <Places of={tools} under="tools" me={p.me} title="Tools" />;
  return <><Trail of={tools} under="tools" at={at} title="Tools" />{Body ? <Body key={at} {...p} /> : <Note kind="warn">There is no such page.</Note>}</>;
}
