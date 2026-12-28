// The pages of "Settings" and "Tools", as pictures in groups, and the search for all pages.
import type * as T from "./types";
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Icon } from "./icons";
import { choice } from "./look";
import { go, Link } from "./ui";

export interface Place { key: string; name: string; icon: string; words: string; admin?: boolean; letter?: ComponentChildren }
export interface Group { name: string; icon: string; places: Place[] }
const p = (key: string, name: string, icon: string, words: string, admin?: boolean): Place => ({ key, name, icon, words, admin });

export const settings: Group[] = [
  { name: "System Settings", icon: "gear", places: [
    p("server", "Server", "server", "name identification description model comment"), p("time", "Date and time", "clock", "clock zone ntp time servers"), p("access", "Management access", "key", "ssh telnet terminal console https http port certificate root web"), p("people", "User settings", "users", "sign in sign out time idle session password length rules"), p("net", "Network", "tree", "address interface bond bridge vlan dns gateway route proxy wifi"),
    p("storage", "Disk settings", "disks", "storage disk array parity check sleep spin down mover pool scrub trim smart"), p("shares", "Share settings", "folder", "global share settings disks include exclude user shares"), p("docker", "Docker", "box", "containers networks automatic updates appdata backup"), p("vms", "Virtual machines", "screens", "vm manager kvm"),
    p("schedules", "Schedules", "table", "scheduler cron plan mover trim parity check time"), p("history", "History", "history", "graphs charts temperature power network pools trend past"), p("system", "System folder", "folder", "system share appdata packages drivers logs history where kept stick wear", true), p("boot", "Boot options", "restart", "start of the server kernel parameters syslinux append vfio iommu passthrough", true), p("cores", "CPU pinning", "chip", "processor cores threads isolation containers machines", true), p("power", "Power", "power", "energy saving processor speed governor turbo boost button sleep suspend wake on lan s3 wol"),
    p("ups", "UPS", "battery", "battery backup power failure apc nut"), p("cooling", "Temperatures and fans", "gauge", "sensors heat cooling fan speed pwm motherboard processor noise"), p("tuning", "Fine tuning", "tools", "tips tweaks dirty cache sysctl network buffer offload tso gso 10gbe speed", true), p("keys", "Encryption keys", "lock", "unlock passphrase luks"), p("python", "Python", "script", "pip libraries venv requirements scripts packages", true)] },
  { name: "Network Services", icon: "globe", places: [p("smb", "SMB (Windows and Mac)", "windows", "samba workgroup time machine active directory domain shares"), p("nfs", "NFS (Linux)", "link", "nfs shares export linux"), p("logs", "Logs", "lines", "syslog server send receive keep remote router crash mirror"), p("names", "Local names", "out", "proxy media.local domain name jellyfin address reverse"), p("ddns", "Dynamic DNS", "globe", "ddns duckdns cloudflare no-ip dynu desec dyndns public address internet name"), p("public", "Public addresses", "lock", "https certificate lets encrypt acme public internet reverse proxy port forwarding"), p("firewall", "Firewall", "wall", "ports"), p("vpn", "VPN", "tunnel", "wireguard phone outside remote"), p("tailscale", "Tailscale", "mesh", "headscale vpn outside")] },
  { name: "User Preferences", icon: "star", places: [p("account", "Account", "account", "my account password second factor sessions sign"), p("users", "Users", "users", "people accounts passwords rights"), p("look", "Theme", "colours", "display settings colours themes dark light language numbers dates theme"), p("notices", "Notifications", "message", "messages email push telegram discord agents"), p("console", "Console", "keyboard", "keyboard screen terminal history"), p("home", "Home page", "house", "start page dashboard containers links apps portal", true)] },
];
export const tools: Group[] = [
  { name: "This Server", icon: "server", places: [p("update", "Update OS", "arrive", "system update version upgrade downgrade new release back"), p("problems", "Audit", "search", "look for problems fix common problems diagnostics check health help trouble", true), p("hardware", "Hardware", "board", "hardware profile motherboard memory slots processor network usb graphics card gpu", true), p("devices", "System devices", "card", "pci usb iommu group passthrough vfio reserve devices and drivers scsi", true), p("drivers", "System drivers", "chip", "kernel modules modprobe blacklist options nvidia", true), p("processes", "Processes", "gauge", "programs top running cpu memory activity monitor", true), p("logs", "Log viewer", "lines", "syslog system log sign in", true), p("notices", "Notices", "message", "alerts notifications"), p("scripts", "Scripts", "script", "user scripts cron schedule", true)] },
  { name: "Storage", icon: "disks", places: [p("files", "Files", "folder", "file manager browser copy move upload download delete explorer permissions rights owner repair", true), p("zfs", "ZFS", "tree", "datasets snapshots schedule rollback compression quota"), p("bays", "Drive bays", "server", "disk location locate light led slot tray map case enclosure warranty", true), p("shift", "Move between disks", "move", "unbalanced empty a disk gather scatter array free space consolidate", true), p("newdrive", "Move to a new drive", "disk", "replace upgrade larger bigger ssd nvme pool migrate swap drive", true), p("journal", "Changes to storage", "history", "journal array")] },
  { name: "Assistants", icon: "wand", places: [p("setup", "Setup assistant", "wand", "onboarding wizard first steps new server begin", true), p("unraid", "Coming from Unraid", "arrive", "import takeover migrate back", true), p("drive", "Boot drive", "disks", "internal boot start usb stick internal drive ssd nvme copy spare mirror", true), p("language", "Language", "globe", "translation english deutsch español français locale"), p("config", "Config", "archive", "new config backup settings restore reset save flash", true)] },
  { name: "About and Help", icon: "help", places: [p("guides", "Guides", "book", "manual documentation how to install migrate unraid failed disk replace trouble plugin author"), p("about", "About and credits", "info", "version licence bug report diagnostics open source"), p("terms", "Terms and warnings", "alert", "eula warranty liability data loss backup privacy")] },
];
/** Parts of pages that the search finds by themselves: where they are, their name, the page they belong to, and more words. */
const parts: [string, string, string, string, boolean?][] = [
  ["/settings/access/api", "API and keys for programs", "Management access", "api tokens keys openapi programs home assistant monitor"],
  ["/settings/net/names", "DNS and Routes", "Network", "name servers dns domain gateway static route table"],
  ["/settings/net/out", "Internet Connection", "Network", "proxy outgoing http_proxy", true],
];
/** Where pages were in earlier versions. */
export const moved: Record<string, string> = { "settings/start": "tools/drive", "settings/unraid": "tools/unraid", "settings/programs": "settings/access/api", "tools/plugins": "plugins", "tools/programs": "tools/processes", "docker/store": "apps", "settings/users": "users", "tools/repair": "tools/files", "tools/help": "tools/about" };

const allowed = (gs: Group[], me: T.Me) => gs.map(g => ({ ...g, places: g.places.filter(x => (!x.admin || me.role === "admin") && (x.key !== "users" || choice().users_in === "settings") && (x.key !== "tailscale" || me.tailscale)) })).filter(g => g.places.length);
/** Pages without a sign of their own, for the line above them. */
const inner: Place[] = [p("graphics", "GPU", "card", "")];
export const placeOf = (gs: Group[], key?: string) => gs.flatMap(g => g.places).find(x => x.key === key) ?? (gs === tools ? inner.find(x => x.key === key) : undefined);

/** Pages that have a sign at the top right on every page. The search still finds them. */
const above = ["tools/files", "tools/notices"];

export const Places = ({ of, under, me, title }: { of: Group[]; under: string; me: T.Me; title: string }) => <>
  <h1 class="unseen">{title}</h1>
  {allowed(of, me).map(g => <section key={g.name} class="card"><header><h2><Icon name={g.icon} />{g.name}</h2></header>
    <ul class="places">{g.places.filter(x => (x.key !== "tailscale" || me.role !== "admin") && !above.includes(`${under}/${x.key}`)).map(x => <li key={x.key}><Link to={`/${under}/${x.key}`}>{x.letter ?? <Icon name={x.icon} size={32} thick={1.4} />}<span>{x.name}</span></Link></li>)}</ul></section>)}
</>;

/** The line above one page: where it is, and the way back. */
export const Trail = ({ of, under, at, title }: { of: Group[]; under: string; at: string; title: string }) => {
  const x = placeOf(of, at);
  return <div class="head"><h1><Icon name={x?.icon ?? "note"} />{x?.name ?? title}</h1><div class="right"><Link class="button" to={"/" + under}>{under === "tools" ? "All tools" : "All settings"}</Link></div></div>;
};

/** The field at the top. What it finds is in a list below it. */
export function Search({ me, tabs, close }: { me: T.Me; tabs: [string, string][]; close: (back?: boolean) => void }) {
  const [q, set] = useState(""), [at, move] = useState(0), box = useRef<HTMLFormElement>(null), w = q.toLowerCase().split(/\s+/).filter(Boolean);
  useEffect(() => { const f = (e: Event) => { if (!box.current?.contains(e.target as Node)) close(); }; addEventListener("pointerdown", f, true); return () => removeEventListener("pointerdown", f, true); }, []);
  const all = [...tabs.map(([k, n]) => ({ to: "/" + k, name: n, where: "", words: "", icon: "windows" })), ...([["settings", "Settings", settings], ["tools", "Tools", tools]] as const).flatMap(([k, n, gs]) => allowed(gs, me).flatMap(g => g.places.map(x => ({ to: `/${k}/${x.key}`, name: x.name, where: n, words: x.words, icon: x.icon })))),
    ...parts.filter(x => !x[4] || me.role === "admin").map(([to, name, where, words]) => ({ to, name, where, words, icon: "right" }))];
  const rank = (name: string) => { const i = name.toLowerCase().indexOf(w[0]!); return i === 0 ? 0 : i > 0 ? 1 : 2; }; // pages with that name come first
  const found = w.length ? all.filter(x => w.every(v => `${x.name} ${x.where} ${x.words}`.toLowerCase().includes(v))).sort((a, b) => rank(a.name) - rank(b.name)) : [], now = Math.min(at, found.length - 1), open = (to?: string) => { if (to) { close(); go(to); } };
  useEffect(() => { document.getElementById("found-" + now)?.scrollIntoView({ block: "nearest" }); }, [now]);
  return <form class="search" role="search" ref={box} onSubmit={e => { e.preventDefault(); open(found[now]?.to); }} onKeyDown={e => {
    if (e.key === "Escape") { e.preventDefault(); close(true); } else if (e.key === "Tab") close();
    else if ((e.key === "ArrowDown" || e.key === "ArrowUp") && found.length) { e.preventDefault(); move((now + (e.key === "ArrowDown" ? 1 : found.length - 1)) % found.length); }
  }}><Icon name="search" size={18} thick={2} />
    <input type="text" ref={x => { if (x && !x.dataset.here) { x.dataset.here = "1"; x.focus(); } }} spellcheck={false} autocomplete="off" role="combobox" aria-expanded={w.length > 0} aria-controls="found" aria-activedescendant={found.length ? "found-" + now : undefined} aria-label="What are you looking for?" placeholder="For example: password, parity, port" value={q} onInput={e => { set(e.currentTarget.value); move(0); }} />
    {w.length > 0 && <div class="hits"><ul id="found" role="listbox" aria-label="Pages">{found.map((x, i) => <li key={x.to} id={"found-" + i} role="option" aria-selected={i === now} onPointerMove={() => i !== now && move(i)} onClick={() => open(x.to)}><Icon name={x.icon} />{x.name}{x.where && <span class="soft small">{x.where}</span>}</li>)}</ul>{!found.length && <p class="soft">No page is about that.</p>}</div>}</form>;
}
