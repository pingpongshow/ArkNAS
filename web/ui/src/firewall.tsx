import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Choice, Field, Note, SaveBar, Select, Text, useDo, Wrong } from "./ui";

/** Who may reach the server itself. */
export function FirewallSettings({ me }: Page) {
  const g = useGet<T.FirewallView>("/firewall", 20), [mine, set] = useState<T.FirewallSettings>(), [more, type] = useState<string>(), [saved, mark] = useState(false), d = useDo();
  const v = g.data;
  if (!v) return <Wrong error={g.error} />;
  const x: T.FirewallSettings = mine ?? { off: v.off, everyone: v.everyone, networks: v.networks ?? [], ports: v.ports ?? [] }, ports = x.ports ?? [];
  const change = me.role === "admin" && me.can.includes("network:change");
  const put = (y: Partial<T.FirewallSettings>) => { set({ ...x, ...y }); mark(false); };
  const port = (i: number, y: Partial<T.FirewallPort>) => put({ ports: ports.map((p, j) => j === i ? { ...p, ...y } : p) });
  const save = () => d.go(async () => { g.set(await call<T.FirewallView>("PUT", "/firewall", { ...x, networks: more === undefined ? x.networks : more.split(/[\s,]+/).filter(Boolean) })); set(undefined); type(undefined); mark(true); });
  const other = (a: unknown, b: unknown) => JSON.stringify(a ?? []) !== JSON.stringify(b ?? []);
  const changes = [(x.off !== v.off || x.everyone !== v.everyone) && "Who may reach this server", more !== undefined && more.trim() !== (v.networks ?? []).join(" ") && "Other networks", other(x.ports, v.ports) && "Ports"].filter(Boolean) as string[];
  return <form onSubmit={e => { e.preventDefault(); save(); }}><fieldset disabled={!change}>
    <p class="soft">Which computers may reach this server.</p>
    {v.why && <Note kind="warn">{sentence(v.why)}</Note>}
    {v.paused && <Note kind="warn">It was switched off at the server's own screen. Saving switches it on again, and so does a restart.</Note>}
    <Card title="Who may reach this server"><div class="stack">
      <Choice label="The server's own pages, shares and services" value={x.off ? "off" : x.everyone ? "all" : "home"} set={w => put({ off: w === "off", everyone: w === "all" })} of={[["home", "Only my home network and the VPN (usual)"], ["all", "Every computer that gets through the router", "Don't make the server's pages reachable from the internet. Use the VPN for that."], ["off", "No firewall", "Every program on the server can be reached."]]} />
      {!x.off && !x.everyone && <Field label="Other networks that count as home" help="Such as 198.51.100.0/24, separated by spaces. Private networks are included."><Text value={more ?? (x.networks ?? []).join(" ")} set={s => { type(s); put({}); }} /></Field>}
      <p class="small soft">Containers are another matter. You choose their ports yourself, so whoever gets through your router can use those.</p>
    </div></Card>
    {!x.off && <Card title="More open ports" right={change && <button type="button" class="quiet" onClick={() => put({ ports: [...ports, { port: 0, protocol: "tcp" }] })}>Add one</button>}>
      {!ports.length ? <p class="soft">Only needed for programs that you run on the server yourself, outside of containers.</p> : <div class="stack">{ports.map((p, i) => <div class="row" key={i}>
        <Field label="Port"><input type="number" class="short" min={1} max={65535} value={p.port || ""} onInput={e => port(i, { port: +e.currentTarget.value })} required /></Field>
        <Field label="Kind"><Select value={p.protocol} set={protocol => port(i, { protocol })} of={["tcp", "udp"]} /></Field>
        <Field label="What for"><Text value={p.what ?? ""} set={what => port(i, { what })} /></Field>
        <button type="button" class="quiet pad" onClick={() => put({ ports: ports.filter((_, j) => j !== i) })}>Remove</button></div>)}</div>}</Card>}
  </fieldset>
    {!v.off && <Card flat title="What is let through"><div class="over"><table><thead><tr><th>Service</th><th>Ports</th><th>For whom</th></tr></thead><tbody>{v.services.map(s => <tr key={s.what}><td>{s.what}</td><td class="mono small">{s.ports.join(", ")}</td><td>{s.all || v.everyone ? "everybody" : "home"}</td></tr>)}</tbody></table></div></Card>}
    <p class="small soft">A service that is switched off can't be reached, whatever is written here. If you ever lock yourself out, sign in at the server's own screen and type <span class="mono">arknas-manager firewall-off</span>.</p>
    {change && <SaveBar changes={changes} busy={d.busy} error={d.error} saved={saved} save={save} undo={() => { set(undefined); type(undefined); d.clear(); }} />}
  </form>;
}
