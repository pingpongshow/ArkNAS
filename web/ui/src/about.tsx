// "System information", a window over the page, and the page "About and credits".
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { number, span, useGet } from "./api";
import type * as T from "./types";
import { Card, Dialog, go, Link, Note, Text, Wrong } from "./ui";
import { word } from "./words";

const ghz = (mhz?: number) => mhz ? number(mhz / 1000, 2) + " GHz" : "", gib = (n: number) => number(n / 2 ** 30, n % 2 ** 30 ? 1 : 0) + " GiB";
const list = (...x: (string | false | undefined | 0)[]) => x.filter(Boolean).join(", ");
const ways: Record<string, string> = { "balance-rr": word("by turns"), "active-backup": word("one works, the others wait"), "balance-xor": word("by address"), broadcast: word("all send the same"), "802.3ad": word("with the switch (LACP)"), "balance-tlb": word("by load when sending"), "balance-alb": word("by load") };

/** Puts text on the clipboard, also where the page came without HTTPS. */
export async function copy(text: string, near: Element) {
  try { await navigator.clipboard.writeText(text); return true; } catch { /* not allowed here, so the old way */ }
  const t = document.createElement("textarea");
  t.value = text; t.className = "unseen"; near.append(t); t.select();
  const ok = document.execCommand("copy"); t.remove(); return ok;
}

export function About({ me, close }: { me: T.Me; close: () => void }) {
  const g = useGet<T.AboutInfo>("/system/about"), sys = useGet<T.System>("/system"), [open, show] = useState(false), [told, tell] = useState("");
  const x = g.data, s = sys.data, m = x?.memory;
  // A line is only there if the computer tells it. The last part of one that isn't for everybody stays out of what is copied.
  const lines: [string, string, string?][] = x && s ? ([
    [word("Server"), list(me.server, me.description)],
    [word("Model"), list(x.maker, x.model)],
    [word("Motherboard"), list(x.board.maker, x.board.model, x.board.version && word(`version ${x.board.version}`)), x.board.serial && word(`serial number ${x.board.serial}`)],
    [word("BIOS"), list(x.bios.maker, x.bios.version && word(`version ${x.bios.version}`), x.bios.date)],
    [word("Processor"), list(x.cpu.model, x.cpu.threads > x.cpu.cores ? word(`${x.cpu.cores} cores, ${x.cpu.threads} threads`) : x.cpu.cores === 1 ? word("1 core") : word(`${x.cpu.cores} cores`), x.cpu.base_mhz && !x.cpu.model?.includes("GHz") && ghz(x.cpu.base_mhz), x.cpu.most_mhz && word(`up to ${ghz(x.cpu.most_mhz)}`))],
    [word("Virtual machines (HVM)"), x.virtual ? word("On") : word("Off in the BIOS, or the processor can't")],
    [word("IOMMU"), x.iommu ? word("On") : word("Off")],
    [word("Caches"), x.cpu.caches.map(c => `L${c.level}${c.kind === "data" ? " " + word("data") : c.kind ? " " + word("instructions") : ""}: ${c.bytes >= 1 << 20 ? Math.round(c.bytes / (1 << 20) * 10) / 10 + " MiB" : c.bytes / 1024 + " KiB"}`).join(", ")],
    [word("Memory"), list(gib(m!.bytes), m!.kind, m!.ecc && "ECC", m!.most_bytes && word(`up to ${gib(m!.most_bytes)} fit`))],
    [word("Network"), x.networks.map(c => list(`${c.name}: ${c.bond ? word(`bond of ${(c.of ?? []).join(" + ")}`) + ", " + (ways[c.bond] ?? c.bond) : c.up ? c.mbit ? c.mbit >= 1000 ? c.mbit / 1000 + " Gbit/s" : c.mbit + " Mbit/s" : word("connected") : word("no cable")}`, `MTU ${c.mtu}`)).join("\n")],
    [word("Kernel"), `Linux ${x.kernel}`],
    [word("OpenSSL"), x.openssl ?? ""],
    [word("ArkNAS"), s.version],
    [word("Uptime"), span((+new Date(s.now) - +new Date(s.booted)) / 1000)],
  ] as [string, string, string?][]).filter(l => l[1] || l[2]) : [];
  return <Dialog title="System information" close={close} wide cross>
    <Wrong error={g.error ?? sys.error} />
    <dl class="facts about-it">{lines.map(([a, b, c]) => <><dt>{a}</dt><dd>{a === word("Memory") && m!.modules.length > 0 ? <button type="button" class="link" aria-expanded={open} onClick={() => show(!open)}>{b}</button>
      : a === word("Network") ? <button type="button" class="link" onClick={() => { close(); go("/settings/net"); }}>{b}</button> : b}{c && (b ? ", " : "") + c}
      {a === word("Memory") && open && <div class="over"><table><thead><tr><th>Slot</th><th>Size</th><th>Kind</th><th>Part</th></tr></thead><tbody>{m!.modules.map((y, i) => <tr key={i}><td>{y.slot || i + 1}</td><td class="num nowrap">{gib(y.bytes)}</td><td class="nowrap">{list(y.kind, y.speed && `${y.speed} MT/s`)}</td><td>{[y.maker, y.part].filter(Boolean).join(" ")}</td></tr>)}</tbody></table>{!!m!.slots && m!.slots > m!.modules.length && <p class="small soft">{m!.slots - m!.modules.length} of {m!.slots} slots are free.</p>}</div>}</dd></>)}</dl>
    {told && <Note kind={told === "ok" ? "good" : "warn"}>{told === "ok" ? "It's copied, without the serial number." : "The browser doesn't allow copying here."}</Note>}
    <p class="small soft">Every part, with its slots and what slows it down, is on the page <button type="button" class="link" onClick={() => { close(); go("/tools/hardware"); }}>Hardware</button>.</p>
    <footer><button type="button" disabled={!lines.length} onClick={async e => tell(await copy(lines.map(l => `${l[0]}: ${l[1].replaceAll("\n", "; ")}`).join("\n"), e.currentTarget.parentElement!) ? "ok" : "no")}>Copy as text</button><button type="button" class="main" onClick={close}>Close</button></footer></Dialog>;
}

const used: [string, string, string, string, string][] = [ // group, name, what it does here, licence, where it's from
  ["The system", "Linux", word("The kernel: the heart of the system"), "GPL-2.0", "https://kernel.org"],
  ["", "Debian", word("The distribution that ArkNAS is built from"), word("several"), "https://www.debian.org"],
  ["", "systemd", word("Starts and watches services"), "LGPL-2.1", "https://systemd.io"],
  ["", "GRUB", word("The boot menu"), "GPL-3.0", "https://www.gnu.org/software/grub"],
  ["Storage", "NonRAID", word("The array with parity. It comes from the open driver of Unraid by Lime Technology"), "GPL-2.0", "https://github.com/qvr/nonraid"],
  ["", "mergerfs", word("Shows several disks as one share"), "ISC", "https://github.com/trapexit/mergerfs"],
  ["", "OpenZFS", word("Pools, snapshots and datasets"), "CDDL-1.0", "https://openzfs.org"],
  ["", "Btrfs", word("Pools and disks with checksums"), "GPL-2.0", "https://btrfs.readthedocs.io"],
  ["", "XFS", word("The usual filesystem of disks in the array"), "GPL-2.0", "https://xfs.org"],
  ["", "cryptsetup", word("Encryption of drives"), "GPL-2.0", "https://gitlab.com/cryptsetup/cryptsetup"],
  ["", "Clevis", word("Unlocks drives with a server at home"), "GPL-3.0", "https://github.com/latchset/clevis"],
  ["", "smartmontools", word("Asks drives how they are"), "GPL-2.0", "https://www.smartmontools.org"],
  ["", "rsync", word("Copies to other servers"), "GPL-3.0", "https://rsync.samba.org"],
  ["", "rclone", word("Copies to clouds"), "MIT", "https://rclone.org"],
  ["", "libarchive", word("Packs and unpacks archives"), "BSD-2-Clause", "https://www.libarchive.org"],
  ["Sharing and network", "Samba", word("Shares for Windows and Mac"), "GPL-3.0", "https://www.samba.org"],
  ["", "nfs-utils", word("Shares for Linux"), "GPL-2.0", "https://linux-nfs.org"],
  ["", "Avahi", word("Names such as server.local"), "LGPL-2.1", "https://avahi.org"],
  ["", "Tailscale", word("Access from outside"), "BSD-3-Clause", "https://tailscale.com"],
  ["", "WireGuard", word("VPN"), "GPL-2.0", "https://www.wireguard.com"],
  ["", "nftables", word("The firewall"), "GPL-2.0", "https://netfilter.org/projects/nftables"],
  ["", "OpenSSH", word("The command line from other computers"), "BSD", "https://www.openssh.com"],
  ["", "Network UPS Tools", word("Batteries for power cuts"), "GPL-2.0", "https://networkupstools.org"],
  ["Containers and virtual machines", "Docker Engine", word("Containers"), "Apache-2.0", "https://github.com/moby/moby"],
  ["", "Docker Compose", word("Groups of containers"), "Apache-2.0", "https://github.com/docker/compose"],
  ["", "QEMU", word("Virtual machines"), "GPL-2.0", "https://www.qemu.org"],
  ["", "libvirt", word("Looks after virtual machines"), "LGPL-2.1", "https://libvirt.org"],
  ["", "EDK II", word("The firmware of virtual machines"), "BSD-2-Clause-Patent", "https://github.com/tianocore/edk2"],
  ["", "swtpm", word("The security chip of virtual machines"), "BSD-3-Clause", "https://github.com/stefanberger/swtpm"],
  ["", "virtiofsd", word("Folders of the server in virtual machines"), "Apache-2.0", "https://gitlab.com/virtio-fs/virtiofsd"],
  ["These pages", "Preact", word("What these pages are made with"), "MIT", "https://preactjs.com"],
  ["", "noVNC", word("The screens of virtual machines in the browser"), "MPL-2.0", "https://novnc.com"],
  ["", "xterm.js", word("The terminal in the browser"), "MIT", "https://xtermjs.org"],
  ["", "Go", word("The language of ArkNAS's own programs"), "BSD-3-Clause", "https://go.dev"],
  ["", "toml", word("Reads and writes the settings"), "MIT", "https://github.com/BurntSushi/toml"],
  ["", "go-libvirt", word("Talks to libvirt"), "Apache-2.0", "https://github.com/digitalocean/go-libvirt"],
  ["", "qr", word("The square codes for phones"), "BSD-3-Clause", "https://github.com/rsc/qr"],
  ["", "Python", word("Runs your scripts"), "PSF-2.0", "https://www.python.org"],
];
const groups: Record<string, string> = { "The system": word("The system"), Storage: word("Storage"), "Sharing and network": word("Sharing and network"), "Containers and virtual machines": word("Containers and virtual machines"), "These pages": word("These pages") };

/** Who made what ArkNAS stands on, and what helps with a report of a fault. */
export function Credits({ me }: Page) {
  const s = useGet<T.System>("/system"), [open, show] = useState(false), can = me.can.includes("system:change");
  return <div class="reading">
    <Card title="ArkNAS" icon="server"><div class="stack"><p class="big">Version {me.version}{s.data && <span class="soft">, with Linux {s.data.kernel}</span>}</p>
      <p>A free and open-source system for storage, containers and virtual machines. It belongs to nobody alone: everybody may use, study, change and share it.</p>
      <p class="row"><Link class="button" to="/tools/terms">Terms and warnings</Link><Link class="button" to="/tools/update">Update OS</Link><Link class="button" to="/tools/guides">Guides</Link></p>
      {can && <p class="small soft"><a href="/api/v1/system/report" download="arknas-report.txt">Details for a bug report</a>: a text file for a report of a fault in ArkNAS. Names of files, shares, people and containers, serial numbers, addresses and keys are replaced. Read it yourself before you share it.</p>}</div></Card>
    <Card title="Credits" icon="heart" flat><div class="in"><p>ArkNAS stands on the work of many people. These are the largest parts:</p></div>
      <div class="over"><table class="credits"><thead><tr><th>Name</th><th>What it does here</th><th>Licence</th></tr></thead><tbody>{used.map(([g, n, w, l, at]) => <>{g && <tr key={g} class="under"><th colSpan={3} scope="colgroup">{groups[g]}</th></tr>}<tr key={n}><td><a href={at} target="_blank" rel="noreferrer" translate={false}>{n}</a></td><td>{w}</td><td class="small">{l}</td></tr></>)}</tbody></table></div>
      <div class="in"><p><button type="button" class="link" aria-expanded={open} onClick={() => show(!open)}>The full texts of all licences</button></p>{open && <Licences />}</div></Card>
    <Card title="Thank you" icon="star"><p>To everybody who runs a server at home and tells others how. Their ideas and questions showed what one needs. And to the people who write and look after the free programs that ArkNAS is made of.</p><p class="small soft">The names of other products belong to their owners. They haven't made, checked or approved ArkNAS.</p></Card>
  </div>;
}

function Licences() {
  const g = useGet<T.Licence[]>("/system/licences"), [find, look] = useState(""), l = (g.data ?? []).filter(x => x.name.toLowerCase().includes(find.toLowerCase())), part = (of: string, title: string) => { const here = l.filter(x => x.of === of); return here.length > 0 && <><h3>{title}</h3><ul class="texts">{here.map(x => <li key={x.name}><a href={`/api/v1/system/licences/${encodeURIComponent(x.of)}/${encodeURIComponent(x.name)}`} target="_blank" rel="noreferrer" translate={false}>{x.name.replace(/\.txt$/, "")}</a></li>)}</ul></>; };
  return <div class="stack"><Wrong error={g.error} /><Text class="short" value={find} set={look} placeholder="Look for …" aria-label="Look for a licence" />{g.data && !l.length && <p class="soft">There is none with this name.</p>}{part("arknas", word("Added by ArkNAS"))}{part("debian", word("From Debian"))}</div>;
}
