// The plugins for graphics of Intel and AMD: what each unit can do, and its settings.
import type { Page } from "./main";
import { degrees, number, useGet } from "./api";
import { known } from "./gear";
import { Limits } from "./graphics";
import { Icon } from "./icons";
import { PackGet, PackNotes, PackRemove, PackState, PackVersion, PackWrong, usePack } from "./plugpack";
import type * as T from "./types";
import { Card, Link, Note, Wrong } from "./ui";
import { word } from "./words";

const about = {
  intel: { maker: "Intel", tool: "intel_gpu_top", first: "Install the tools", none: "No graphics unit from Intel was found. Most processors from Intel have one. If yours should, look in the BIOS: it's often off when another card is plugged in." },
  amd: { maker: "AMD", tool: "radeontop", first: "Install the tools", none: "No graphics unit from AMD was found. If your processor has one, look in the BIOS: it's often off when another card is plugged in." },
};

export function GraphicsPack({ of, me }: Page & { of: "intel" | "amd" }) {
  const p = usePack(of), g = useGet<T.Unit[]>(of === "intel" ? "/packages/intel/cards" : "/packages/amd/cards", 5), v = p.v, t = about[of], change = me.role === "admin" && me.can.includes("system:change");
  if (!v) return <PackWrong p={p} />;
  return <><p class="soft">{word(`The driver for graphics from ${t.maker} is a part of ArkNAS, so containers can use them without this plugin: switch on "It may use the graphics chip" in their settings. The plugin shows what each can do, and brings the maker's tools.`)}</p>
    <PackWrong p={p} /><PackNotes v={v} next="The new one is used after a restart." /><Wrong error={g.error} />
    {g.data && !g.data.length && <Note>{word(t.none)}</Note>}
    {g.data?.map(c => <Unit key={c.address} c={c} installed={!!v.package} change={change} again={g.again} />)}
    <div class="plugtwo"><Card title="Package" icon="box" right={<PackState v={v} />}><div class="stack">
      {v.package ? <><dl class="plugfacts"><dt>Version</dt><dd>{v.package.version}</dd><dt>Licence</dt><dd>{v.package.licence}</dd></dl><p class="small soft">In the <Link to="/terminal">terminal</Link>: <span class="mono">{t.tool}</span> shows its load, and <span class="mono">vainfo</span> all that its driver offers.</p></> : <p>Built from Debian packages and signed for ArkNAS. Kept on your storage.</p>}
      {change && <PackGet p={p} first={t.first} />}{change && v.package && <PackRemove p={p} title={`Remove the tools for ${t.maker}?`}><p>Containers go on using the graphics unit. Only the tools and this page's details go.</p></PackRemove>}</div></Card>
      <PackVersion p={p} change={change} usual="Recommended" /></div></>;
}

const Can = ({ yes, text }: { yes: boolean; text: string }) => <span class={yes ? "good" : "soft"}><Icon name={yes ? "check" : "cross"} size={16} thick={2.2} /><span class="unseen">{word(text)}: {yes ? word("Yes") : word("No")}</span></span>;

function Unit({ c, installed, change, again }: { c: T.Unit; installed: boolean; change: boolean; again: () => void }) {
  const facts: [string, preact.ComponentChildren][] = [["Driver", <span class="mono">{c.driver || "none"}</span>], ["Device", c.node && <span class="mono">{c.node}</span>], ["Temperature", c.celsius !== undefined && degrees(c.celsius)], ["Power", !!c.watts && `${c.watts} W`], ["Clock", !!c.clock_mhz && `${number(c.clock_mhz)} MHz`], ["Video library", c.library],
    ["Computing (ROCm)", c.compute && <>Ready. Give the container the device <span class="mono">/dev/kfd</span> too.</>], ["Used by", c.users.length > 0 && [...new Set(c.users.map(u => u.owner ?? u.name))].join(", ")]];
  return <Card title={known(c.name) || c.address} icon="card" right={<Link to="/tools/graphics">Load and history</Link>}><div class="stack">
    {c.by || c.held ? <p>{c.by ? word(`The machine ${c.by} has this card for itself, so the server can't use it.`) : "This card is kept for machines, so the server doesn't use it."}</p> : <>
      <dl class="plugfacts">{facts.filter(f => f[1]).map(([k, x]) => <><dt>{word(k)}</dt><dd>{x}</dd></>)}</dl>
      {c.formats.length > 0 ? <div class="over"><table class="formats"><thead><tr><th>Videos</th><th>Colour depth</th><th>Reads them</th><th>Makes them</th></tr></thead><tbody>{c.formats.map(f => <tr key={f.name + f.bits}><td><strong>{f.name}</strong></td><td>{f.bits} bit</td><td><Can yes={f.read} text="Reads them" /></td><td><Can yes={f.write} text="Makes them" /></td></tr>)}</tbody></table></div> : c.why ? <Note kind="warn">{word(c.why[0]!.toUpperCase() + c.why.slice(1))}.</Note> : !installed ? <p class="soft">Which videos it can convert is shown here once the plugin is installed.</p> : null}
      {c.formats.length > 0 && <p class="small soft">What it reads and makes by itself hardly costs the processor anything. Everything else is converted with the processor.</p>}
      <Limits c={c} change={change} set={again} /></>}</div></Card>;
}
