// The package with Tailscale's program.
import type { Page } from "./main";
import { PackGet, PackNotes, PackRemove, PackState, PackVersion, PackWrong, usePack } from "./plugpack";
import { Card, Link } from "./ui";

/** Tailscale's package: its version, and getting or removing it. */
export function TailscalePackage({ me, reload }: Page) {
  const p = usePack("tailscale", v => { if (!!v.package !== !!me.tailscale) reload(); }), v = p.v, change = me.role === "admin" && me.can.includes("system:change");
  if (!v) return <PackWrong p={p} />;
  return <>{!v.package && <p class="soft">Tailscale connects this server with your phone and computers from anywhere, with nothing opened in your router. You need an account with the company Tailscale, or a server of your own with Headscale. The built-in <Link to="/settings/vpn">VPN</Link> does much the same without a company in between, but needs one UDP port open in your router.</p>}
    <PackWrong p={p} /><PackNotes v={v} next="The new one is used after the next restart of Tailscale or of the server." />
    <div class="plugtwo"><Card title="Package" icon="box" right={<PackState v={v} />}><div class="stack">
      {v.package ? <dl class="plugfacts"><dt>Version</dt><dd>{v.package.version}</dd><dt>Licence</dt><dd>{v.package.licence}</dd></dl> : <p>Signed for ArkNAS and kept on the boot drive, so it works while the array is stopped. Without telemetry.</p>}
      {change && <PackGet p={p} first="Install Tailscale" />}{change && v.package && <PackRemove p={p} title="Remove Tailscale?"><p>Connections through it end. Settings and sign-in are kept unless you remove everything.</p></PackRemove>}</div></Card>
      <PackVersion p={p} change={change} usual="Recommended" /></div></>;
}
