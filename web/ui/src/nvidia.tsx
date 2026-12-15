// The driver for Nvidia's graphics cards: what is there, and which version is used.
import { copy } from "./dockerparts";
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { useGet } from "./api";
import { PackGet, PackNotes, PackRemove, PackState, PackVersion, PackWrong, usePack } from "./plugpack";
import type * as T from "./types";
import { Card, Link, Note, Wrong } from "./ui";
import { Icon } from "./icons";

export function Nvidia({ me }: Page) {
  const p = usePack("nvidia"), cards = useGet<T.Graphics[]>("/packages/nvidia/cards", 10), v = p.v, change = me.role === "admin" && me.can.includes("system:change"), busy = cards.data?.flatMap(c => c.users) ?? [];
  if (!v) return <PackWrong p={p} />;
  const boxes = [...new Set(busy.filter(u => u.kind === "container").map(u => u.name))];
  return <><p class="soft">Containers get a card with the option <span class="mono">--gpus all</span> or <span class="mono">--runtime=nvidia</span>. A virtual machine can have a card too, but not at the same time.</p>
    <PackWrong p={p} /><PackNotes v={v} next="The new one is used as soon as no container needs the cards, or after a restart." />
    <div class="plugtwo"><div>
      <Card title="Driver" icon="chip" right={<PackState v={v} />}><div class="stack">
        {v.package ? <dl class="plugfacts"><dt>Version</dt><dd>{v.package.version}</dd><dt>Kind</dt><dd>{v.package.kind === "open" ? "Nvidia's open kernel module" : "Nvidia's closed kernel module"}</dd><dt>For the kernel</dt><dd class="mono">{v.package.kernel}</dd><dt>Licence</dt><dd>{v.package.licence}</dd></dl>
          : <p>Nvidia's proprietary driver, built and signed for each ArkNAS version and kept on the boot drive.</p>}
        {change && <PackGet p={p} first="Install the driver" />}
        {change && v.package && <PackRemove p={p} title="Remove Nvidia's driver?"><p>Containers that use a card don't start without it.{boxes.length > 0 && ` Now these use one: ${boxes.join(", ")}.`}</p></PackRemove>}</div></Card>
      <Card title="Cards" icon="card" right={<Link to="/tools/graphics">All graphics cards</Link>}><Wrong error={cards.error} />{cards.data && !cards.data.length ? <p class="soft">No card from Nvidia was found, so its driver isn't needed.</p> : <div class="stack">{cards.data?.map(c => <section key={c.place} class="plugcard"><h3>{c.name}</h3>
        <dl class="plugfacts small"><dt>Family</dt><dd>{c.family || "not known"}{c.chip && <span class="soft"> ({c.chip})</span>}</dd><dt>Place</dt><dd class="mono">{c.place}</dd><dt>Maker and product</dt><dd class="mono">{c.number}</dd>
          <dt>Number</dt><dd>{c.uuid ? <Copy text={c.uuid} /> : <span class="soft">It has one once the driver is loaded.</span>}</dd>
          <dt>Used by</dt><dd>{c.users.length ? <ul class="plain">{c.users.map(u => <li key={u.kind + u.name}><Link to={u.kind === "machine" ? "/vms" : "/docker"}>{u.name}</Link> <span class="soft">{u.kind === "machine" ? "virtual machine" : "container"}</span></li>)}</ul> : <span class="soft">nothing now</span>}</dd></dl>
        {c.driver === "vfio-pci" && <p class="small soft">It's kept for virtual machines, so containers can't use it.</p>}</section>)}</div>}
        {!!cards.data?.length && <p class="small soft">With its number, a container can ask for one certain card.</p>}</Card>
    </div><div><PackVersion p={p} change={change} usual="Recommended for this card" all="The newest steady one that knows the cards in this computer." />
      {boxes.length > 0 && v.package && <Note>A change waits until nothing uses the cards, or for a restart. Now these containers do: {boxes.join(", ")}.</Note>}</div></div></>;
}

function Copy({ text }: { text: string }) {
  const [done, tell] = useState(false);
  return <span class="row"><span class="mono">{text}</span><button type="button" class="quiet" aria-label="Copy the number" title="Copy the number" onClick={() => copy(text).then(() => { tell(true); setTimeout(() => tell(false), 2000); })}><Icon name="note" size={15} /></button>{done && <span class="good small" role="status">Copied</span>}</span>;
}
