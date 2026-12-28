// The page of the array or of one pool: what it is, what can be done with it, and what was done.
import type { ComponentChildren } from "preact";
import { bytes, capital, sentence, useGet, when } from "./api";
import type { Do, Open } from "./drives";
import { Icon } from "./icons";
import { useTab, Tabs } from "./netparts";
import { Checks } from "./operation";
import type * as T from "./types";
import { Card, Link, Meter, Tag, Wrong } from "./ui";
import { word } from "./words";

/** Something that can be done: the button, what it does, and how. */
export type Act = false | undefined | [string, string, () => void, ("danger" | "main")?];
export type Acts = [string, Act[]][];
export const Fact = ({ name, children }: { name: string; children?: ComponentChildren }) => <div><dt>{name}</dt><dd>{children}</dd></div>;

export function OneStorage({ under, path, name, facts, table, acts, changes, right }: { under: string; path: string[]; name: string; facts: ComponentChildren; table: ComponentChildren; acts: Acts; changes: ComponentChildren; right?: ComponentChildren }) {
  const [tab, set] = useTab(under, path, ["options", "changes"]);
  const groups = acts.map(([t, l]) => [t, l.filter(Boolean) as Exclude<Act, false | undefined>[]] as const).filter(g => g[1].length);
  return <div class="one">
    <div class="head"><h1><Link to="/main" class="up">Main</Link> <Icon name="right" size={16} /> {name}</h1>{right && <div class="right">{right}</div>}</div>
    <Tabs label={`Parts of ${name}`} under={under} of={[["", "Overview"], ...(groups.length ? [["options", "Options"]] as [string, string][] : []), ["changes", "Changes"]]} at={tab} set={set} />
    {tab === "" && <><Card title="Information" icon="info"><dl class="facts">{facts}</dl></Card>{table}</>}
    {tab === "options" && groups.map(([t, l]) => <Card key={t} title={t}><div class="does whole"><dl>{l.map(([n, says, go, kind]) => <div key={n}><dt><button type="button" class={kind ?? ""} onClick={go}>{n}</button></dt><dd>{says}</dd></div>)}</dl></div></Card>)}
    {tab === "changes" && changes}
  </div>;
}

/** One change: when, what, how it went, and its steps. */
type Change = { key: string; time: string; what: string; how?: "failed" | "cut" | "runs"; steps: string[]; wrong?: string };
const how: Record<string, [string, string]> = { failed: ["bad", word("failed")], cut: ["warn", word("cut short")], runs: ["", word("running")] };

function Changes({ list, error, none }: { list?: Change[]; error?: Error; none: string }) {
  return <><Wrong error={error} />{list && <Card title="Changes" icon="history"><div class="changes">{!list.length ? <p class="soft">{none}</p> : list.map(c => {
    const line = <><span class="num soft">{when(c.time)}</span> <strong>{c.what}</strong> {c.how && <Tag kind={how[c.how]![0]}>{how[c.how]![1]}</Tag>}</>;
    return c.steps.length || c.wrong ? <details key={c.key}><summary>{line}</summary>{c.steps.length > 0 && <ol>{c.steps.map((s, i) => <li key={i}>{sentence(s)}</li>)}</ol>}{c.wrong && <p class="bad">{sentence(c.wrong)}</p>}</details> : <div key={c.key} class="plainly">{line}</div>;
  })}</div></Card>}</>;
}

const did: Record<string, string> = {
  "array import": word("Take over an array"), "array start": word("Start the array"), "array start --maintenance": word("Start in maintenance mode"), "array stop": word("Stop the array"), "array settle": word("Look into the change"), "array rescan": word("Look for the disks again"), "array hold": word("Writing was stopped"), "array allow-writes": word("Allow writing again"),
  "disk add": word("Add a disk"), "disk replace": word("Replace a disk"), "disk unassign": word("Take a disk out of use"), "disk rebuild": word("Rebuild a disk"), "disk restore": word("Put the replaced disk back"), "disk check": word("Check a filesystem"), "disk repair": word("Repair a filesystem"), "disk test": word("Test a drive"), "disk test --stop": word("End the test"), "disk clear": word("Clear a drive"), "disk clear --stop": word("Stop clearing a drive"), "disk format": word("Prepare a disk for files"), "disk encrypt": word("Encrypt a disk"), "disk decrypt": word("Take away a disk's encryption"), "disk remove": word("Empty a disk and take it out"), "disk remove --stop": word("Stop emptying a disk"), "follow up": word("Go on with a change"),
  unlock: word("Unlock"), lock: word("Lock"), "key change": word("Change the passphrase"), "header restore": word("Put back a header"),
  "parity check": word("Check parity"), "parity pause": word("Pause the check"), "parity resume": word("Go on with the check"), "parity cancel": word("End the check"), "parity swap": word("Replace parity with a larger drive"), "parity swap --stop": word("Give up copying parity"), "config new": word("Set up the array"), "config restore": word("Back to the earlier layout"),
  "pool import": word("Use the pool"), "pool create": word("Make the pool"), "pool open": word("Open the pool"), "pool close": word("Close the pool"), "pool forget": word("Forget the pool"), "pool add": word("Add drives"), "pool replace": word("Replace a drive"), "pool remove": word("Remove a drive"), "pool convert": word("Change the protection"), "pool encrypt": word("Encrypt the pool"), "pool decrypt": word("Take away the encryption"), "pool key": word("Change the passphrase"), "pool header restore": word("Put back a header"), "pool scrub": word("Check every file"), "pool scrub --stop": word("End the check"), "pool trim": word("Tell SSDs which space is free"), "pool move": word("Move to another drive"), "pool move --stop": word("Stop moving to another drive"),
};

export function ArrayChanges({ array }: { array: T.Array }) {
  const j = useGet<T.Event[]>("/array/journal", 10), ops = new Map<number, T.Event[]>();
  for (const e of j.data ?? []) ops.set(e.op, [...(ops.get(e.op) ?? []), e]);
  const list = [...ops.values()].reverse().slice(0, 100).map((es, i): Change => {
    const is = (...k: string[]) => es.some(e => k.includes(e.kind)), c = es.find(e => e.command)?.command, wrong = es.filter(e => ["failed", "stuck"].includes(e.kind) && e.text).map(e => e.text!);
    return { key: String(es[0]!.op), time: es[0]!.time, what: c ? did[c] ?? capital(c) : capital(es[0]!.kind), how: is("failed", "stuck") ? "failed" : is("done", "settled") ? undefined : !i && array.busy ? "runs" : "cut", steps: es.filter(e => e.text && !["failed", "stuck", "doing"].includes(e.kind)).map(e => e.text!), wrong: wrong.join(". ") };
  });
  return <><Changes list={j.data && list} error={j.error} none={word("Nothing has been changed yet.")} /><Checks /></>;
}

export function PoolChanges({ pool }: { pool: T.Pool }) {
  const j = useGet<T.PoolEvent[]>("/pools/journal", 10);
  const list = j.data?.filter(e => e.pool === pool.name).reverse().map((e, i): Change => ({ key: e.time + i, time: e.time, what: e.command ? did[e.command] ?? capital(e.command) : sentence(e.text ?? ""), how: e.error ? "failed" : !e.command || e.ended ? undefined : pool.busy ? "runs" : "cut", steps: e.steps ?? [], wrong: e.error }));
  return <Changes list={list} error={j.error} none={word("Nothing yet. Changes are listed from ArkNAS 1.4.0 on.")} />;
}

export const Used = ({ used, all }: { used?: number; all?: number }) => !all ? <>–</> : <>{bytes(used)} of {bytes(all)}<Meter part={(used ?? 0) / all * 100} kind={(used ?? 0) / all > .95 ? "bad" : (used ?? 0) / all > .9 ? "warn" : ""} label="Space used" /></>;

export const poolActs = (p: T.Pool, plan: Do, show: Open): Acts => {
  const open = p.state === "open", many = p.filesystem !== "xfs", btrfs = p.filesystem === "btrfs";
  const ask = (command: string, title: string, yes?: string) => () => plan({ title: `${title.replace(" …", "")}: ${p.name}`, yes, ask: { command, pool: p.name } }), form = (kind: string) => () => show({ kind: "pool " + kind, pool: p });
  return [
    ["Care", [
      open && many && (p.scrub_percent === undefined ? ["Check every file", "Reads everything and compares it with its checksums. Damaged files are repaired if there is another copy.", ask("pool scrub", "Check every file")] : ["End the check", "The check that is running stops. Nothing is lost.", ask("pool scrub --stop", "End the check")]),
      open && ["Trim SSDs", "Tells its SSDs which space is free, so that they stay fast.", ask("pool trim", "Tell its SSDs which space is free")]]],
    ["Drives", [
      open && many && ["Add drives …", "For more space or more copies.", form("add")],
      open && many && ["Replace a drive …", "For one that is failing, or for a larger one.", form("replace")],
      open && btrfs && p.drives.length > 1 && ["Remove a drive …", "Its files move to the other drives first.", form("remove")],
      open && btrfs && ["Change its protection …", "How many copies of each file there are.", form("convert")]]],
    ["Encryption", [
      open && (p.encrypted ? ["Remove encryption …", "The files stay. Afterwards, whoever has the drives can read them.", ask("pool decrypt", "Take its encryption away …")] : ["Encrypt …", "With everything on it. Without the passphrase, nobody can read the files any more, not even you.", form("encrypt")]),
      open && !!p.encrypted && ["Change passphrase …", "The files stay as they are.", form("key")]]],
    ["Open and close", [
      !open && p.known && ["Open", "Makes its files available again.", () => plan({ title: `Open the pool ${p.name}`, yes: "Open", ask: { command: "pool open", pool: p.name, degraded: p.missing.length > 0 || undefined } }), "main"],
      open && ["Close …", "Its shares, containers and machines can't be used until it's opened again.", ask("pool close", "Close it …", "Close")],
      !open && p.known && ["Forget …", "Takes it off the list. The files on its drives stay.", ask("pool forget", "Forget it …", "Forget")]]],
  ];
};

export const arrayActs = (a: T.Array, can: (c: string) => boolean, plan: Do, show: Open, setup: () => void): Acts => {
  const ask = (command: string, title: string, yes?: string) => () => plan({ title, yes, ask: { command } }), locked = a.slots.some(s => !s.parity && s.encrypted), checking = ["working", "paused"].includes(a.state) && can("parity cancel");
  return [
    ["Start and stop", [
      can("array start") && ["Start", "Opens the array, the pools and the shares.", ask("array start", "Start the array", "Start"), "main"],
      can("array start --maintenance") && ["Maintenance mode …", "Starts without opening the disks, to check or repair them.", ask("array start --maintenance", "Start in maintenance mode", "Start")],
      can("array stop") && ["Stop …", "Shares, containers and machines that use the array end first.", ask("array stop", "Stop the array", "Stop")]]],
    ["Parity", [
      can("parity check") && !checking && ["Check parity …", "Reads every disk and compares it with parity. Nothing is changed.", ask("parity check", "Check parity", "Start the check")],
      checking && a.state === "working" && can("parity pause") && ["Pause the check", "It goes on from the same place later.", ask("parity pause", "Pause the check", "Pause")],
      checking && a.state === "paused" && can("parity resume") && ["Go on", "The check goes on from where it was paused.", ask("parity resume", "Go on with the check", "Go on")],
      checking && ["End the check", "The check that is running stops. Nothing is lost.", ask("parity cancel", "End the check", "End it")],
      can("parity swap --stop") && a.alerts.some(x => x.text.includes("parity swap --stop")) && ["Give up copying parity …", "The disks stay as they were before.", ask("parity swap --stop", "Give up copying parity")]]],
    ["Disks", [
      can("disk add") && ["Add a disk …", "For more space. To replace or repair a disk, use its menu under Overview.", () => show({ kind: "add" })],
      can("array rescan") && ["Look for the disks again", "After a disk was plugged in or its cable was changed.", ask("array rescan", "Look for the disks again")]]],
    ["Encryption", [
      can("key change") && locked && ["Change passphrase …", "The files stay as they are.", () => show({ kind: "key change" })],
      can("lock") && locked && ["Lock …", "Forgets the key until somebody enters it again.", ask("lock", "Lock the encrypted disks")]]],
    ["Layout", [
      can("array settle") && ["Look into the change …", "Shows how far a change got that was cut short, and what can be done.", ask("array settle", "Look into the change"), "main"],
      can("config restore") && ["Back to the earlier layout …", "Which disk is where, as before the array was set up anew.", ask("config restore", "Back to the earlier layout")],
      can("config new") && ["Set up anew …", "Chooses again which disk is where. Read what it says carefully before you agree.", setup, "danger"]]],
  ];
};
