// The guides from the folder docs. They're in the pages, so that they can be read without the
// internet.
import type { Page } from "./main";
import away from "../../../docs/away.md";
import every from "../../../docs/all-settings.md";
import apps from "../../../docs/apps.md";
import backups from "../../../docs/backups.md";
import back from "../../../docs/back-to-unraid.md";
import first from "../../../docs/first-steps.md";
import from from "../../../docs/from-unraid.md";
import install from "../../../docs/install.md";
import plugins from "../../../docs/plugins.md";
import settings from "../../../docs/settings.md";
import trial from "../../../docs/trial.md";
import trouble from "../../../docs/trouble.md";
import write from "../../../docs/write-a-plugin.md";
import addApp from "../../../docs/add-an-app.md";
import storage from "../../../docs/storage.md";
import tange from "../../../docs/tange.md";
import vms from "../../../docs/vms.md";
import security from "../../../docs/security.md";
import updates from "../../../docs/updates.md";
import names from "../../../docs/local-names.md";
import files from "../../../docs/files.md";
import netShares from "../../../docs/network-shares.md";
import notes from "../../../docs/notifications.md";
import net from "../../../docs/network.md";
import ups from "../../../docs/ups.md";
import scripts from "../../../docs/scripts.md";
import line from "../../../docs/command-line.md";
import { Icon } from "./icons";
import { Card, Link } from "./ui";

// Links: to the web they open, to another guide they lead there, and the rest is plain text.
const link = (x: string) => { const [, t, u] = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(x)!; return /^https?:/.test(u!) ? <a href={u} target="_blank" rel="noreferrer">{t}</a> : /^[\w-]+\.md$/.test(u!) ? <Link to={"/tools/guides/" + u!.slice(0, -3)}>{t}</Link> : t; };
const inside = (s: string) => s.split(/(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\))/).map(x => x.startsWith("**") ? <strong>{x.slice(2, -2)}</strong> : x.startsWith("`") ? <code>{x.slice(1, -1)}</code> : x.startsWith("[") ? link(x) : x);
const cells = (l: string) => l.replace(/^\||\|\s*$/g, "").split("|").map(c => inside(c.trim()));

/** The few kinds of text that the guides use: headings, lists, tables, commands and paragraphs. */
const Show = ({ text }: { text: string }) => <>{text.trim().split(/\n\n+(?=(?:[^`]|`(?!``))*(?:```(?:[^`]|`(?!``))*```(?:[^`]|`(?!``))*)*$)/).map(b => {
  const ls = b.split("\n"), one = ls[0]!;
  if (one.startsWith("```")) return <pre class="over small">{ls.slice(1, -1).join("\n")}</pre>;
  if (one.startsWith("## ")) return <h3>{one.slice(3)}</h3>;
  if (one.startsWith("### ")) return <h4>{one.slice(4)}</h4>;
  if (one.startsWith("# ") || one.startsWith("![")) return null; // pictures are for the guides on the web
  if (one.startsWith("- ")) return <ul>{ls.map(l => <li>{inside(l.slice(2))}</li>)}</ul>;
  if (/^\d+\. /.test(one)) return <ol>{ls.map(l => <li>{inside(l.replace(/^\d+\. /, ""))}</li>)}</ol>;
  if (one.startsWith("|")) return <div class="over"><table><thead><tr>{cells(one).map(c => <th>{c}</th>)}</tr></thead><tbody>{ls.slice(2).map(l => <tr>{cells(l).map(c => <td>{c}</td>)}</tr>)}</tbody></table></div>;
  return <p>{inside(b)}</p>;
})}</>;

const all: [string, string, string, string][] = [
  ["install", install, "start", "Write the stick, start from it, and look around before anything is changed."],
  ["from-unraid", from, "arrive", "Your drives, shares, users and containers come along. Nothing is copied or formatted."],
  ["back-to-unraid", back, "left", "Start Unraid again with the same drives, and what to look after then."],
  ["trial", trial, "search", "On a PC with Windows, or on a server that you already use. And what to look at."],
  ["first-steps", first, "check", "Storage, shares, people, notifications and programs, one after the other."],
  ["storage", storage, "disk", "Array, pools, shares, the mover, ZFS datasets and snapshots."],
  ["files", files, "folder", "Copy, search, unpack and edit files in the browser, and who may do what."],
  ["network-shares", netShares, "windows", "Open the shares from Windows, Mac, Linux and phones, and what helps if it fails."],
  ["notifications", notes, "message", "Messages by mail, Telegram, ntfy and others, and what is told."],
  ["tange", tange, "key", "A small ESP32 board that helps encrypted storage open at home."],
  ["vms", vms, "screens", "Make, run and copy virtual machines, and give them hardware."],
  ["security", security, "key", "Users and roles, second factor, HTTPS, SSH, API keys and the firewall."],
  ["network", net, "tree", "A fixed address, several cables, VLANs, Wi-Fi and a proxy."],
  ["ups", ups, "battery", "A battery for power cuts, and when the server switches off."],
  ["scripts", scripts, "script", "What runs by itself, and scripts of your own."],
  ["command-line", line, "lines", "The command arknas, over SSH or in the browser."],
  ["updates", updates, "history", "System updates on trial, going back, plugins and containers."],
  ["apps", apps, "cubes", "Install programs, every setting of a container, and how templates are written."],
  ["local-names", names, "out", "Names such as media.local for programs, and entering them in Pi-hole."],
  ["all-settings", every, "lines", "What each page under Settings and Tools is for."],
  ["backups", backups, "archive", "Copies of what you can't replace, and how to get files back."],
  ["away", away, "globe", "VPN, Tailscale, or a page for everybody. And what never to open."],
  ["settings", settings, "gear", "Save all settings, take them to another computer, or begin anew."],
  ["trouble", trouble, "buoy", "A disk fails, the power went out, the stick breaks, or nobody can sign in."],
  ["plugins", plugins, "plug", "Drivers for graphics cards, Tailscale, and plugins from others."],
  ["write-a-plugin", write, "script", "Build one yourself, or bring one over from another system."],
  ["add-an-app", addApp, "box", "Describe a program for a list of apps, try it, and offer it to everybody."],
], title = (t: string) => t.slice(2, t.indexOf("\n"));

/** Each one has an address of its own, such as /tools/guides/trouble. */
export function Guides({ path }: Page) {
  const at = all.find(g => g[0] === path[1])?.[1];
  return <>{document.documentElement.lang !== "en" && <p class="soft">The guides are in English only so far.</p>}
    {at ? <Card title={title(at)} right={<Link to="/tools/guides" class="button">All guides</Link>}><div class="guide" lang="en" translate={false}><Show text={at} /></div></Card>
      : <div class="cards ways">{all.map(([key, t, icon, text]) => <Link key={key} class="choice" to={"/tools/guides/" + key}><Icon name={icon} size={26} thick={1.6} /><span><strong>{title(t)}</strong><small>{text}</small></span></Link>)}</div>}</>;
}
