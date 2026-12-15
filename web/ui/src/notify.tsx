// How people are told elsewhere than on these pages: by which service, of what, and when.
import type { Page } from "./main";
import { useEffect, useRef, useState } from "preact/hooks";
import { ago, call, sentence, useGet, when } from "./api";
import type * as T from "./types";
import { Icon } from "./icons";
import { changed, Sign } from "./notices";
import { Card, Check, Dialog, Field, go, Note, Select, Text, useDo, Wrong } from "./ui";
import { word } from "./words";

const kinds: [string, string, string][] = [
  ["email", "Email", "M3 6h18v12.500H3zM3.500 6.500L12 13l8.500-6.500"], ["ntfy", "ntfy", "M4 5h16v12.500H8.500L4 20.500zM8 9l3 2.500L8 14M12.500 14H16"],
  ["telegram", "Telegram", "M3 11.500L21 4l-3.500 16-5.500-4.500-3 3v-5.500L17 7.500"], ["discord", "Discord", "M6 6.500c4-1.700 8-1.700 12 0 2 3.200 3 6.500 3 10-1.500 1.200-3 2-4.500 2.500l-1.200-2c-2.200.6-4.400.6-6.600 0l-1.200 2C6 18.500 4.500 17.700 3 16.500c0-3.500 1-6.800 3-10zM9 12.500h.01M15 12.500h.01"],
  ["slack", "Slack", "M9.500 3.500v17M14.500 3.500v17M3.500 9.500h17M3.500 14.500h17"], ["pushover", "Pushover", "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM9.500 17l3-10c3.500-.5 4.500 1.500 3.500 3.500s-3 2.700-4.800 2.500"],
  ["gotify", "Gotify", "M6 17V11a6 6 0 0 1 12 0v6l1.500 2h-15zM10 21.500h4M3 8a9 9 0 0 1 2.500-4M21 8a9 9 0 0 0-2.500-4"], ["bark", "Bark", "M5 10l2-6 4 3h2l4-3 2 6c0 6-3 10-7 10s-7-4-7-10zM9.500 11.500h.01M14.500 11.500h.01M12 15v1.500"],
  ["prowl", "Prowl", "M4 20C5 12 7 7 9.500 4M10 20c.5-7 2-12 4.500-16M16 20c.3-5 1.500-9 4-13"], ["pushbullet", "Pushbullet", "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM8.500 8v8M12 8v8c5 0 5-8 0-8z"],
  ["join", "Join", "M9.500 15.500a5 5 0 1 1 0-7M14.500 8.500a5 5 0 1 1 0 7M8.500 12h7"], ["pushplus", "Pushplus", "M4 4.500h16V17h-6l-4 4v-4H4zM12 7.500v6.500M8.750 10.750h6.500"],
  ["serverchan", "ServerChan", "M4 4h16v6.500H4zM4 13.500h8V20H4zM7.500 7.250h.01M7.500 16.750h.01M15 16.500l2 2 3.500-4"], ["webhook", "A web address", "M9 8.500a3.500 3.500 0 1 1 4.800 3.200L16 16M12.500 10L9 16.500M16 16.500H7.500M4.500 16.500a2.500 2.500 0 1 0 5 0 2.500 2.500 0 0 0-5 0zM14.500 16.500a2.500 2.500 0 1 0 5 0 2.500 2.500 0 0 0-5 0z"],
];
const name = (k: string) => kinds.find(x => x[0] === k)?.[1] ?? k;
const Mark = ({ of, size = 26 }: { of: string; size?: number }) => <svg class="icon" viewBox="0 0 24 24" width={size} height={size} aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" stroke-linecap="round"><path d={kinds.find(x => x[0] === of)?.[2] ?? ""} /></svg>;

const sorts: [string, string, string][] = [["urgent", "Urgent", "Data is at risk, or the server is about to stop."], ["warning", "Warnings", "Something needs attention."], ["note", "Notes", "Good to know, such as finished work."], ["system", "Updates of the system", ""], ["plugins", "Updates of plugins", ""], ["containers", "Updates of containers", ""], ["report", "Report on the array", "How storage is, as often as you choose below."]];
/** Mail services with their addresses, so that nobody has to look for them. */
const mails: [string, string, string, string][] = [["gmail", "Gmail", "smtp.gmail.com:465", "Gmail wants an app password. Your Google account makes one under “Security”, once signing in there takes two steps."], ["outlook", "Outlook", "smtp-mail.outlook.com:587", "Microsoft often refuses passwords from programs for private addresses. If the test fails, take another mail service."], ["icloud", "iCloud", "smtp.mail.me.com:587", "iCloud wants an app-specific password. You make one at account.apple.com."], ["yahoo", "Yahoo", "smtp.mail.yahoo.com:465", "Yahoo wants an app password. Your account makes one under “Security”."]];

const tidy = (w: T.NotifyWay): T.NotifyWay => ({ ...w, name: w.name.trim(), to: w.to?.map(s => s.trim()).filter(Boolean) });
const every: [string, string][] = [["", "every day"], ["weekly", "every week"], ["never", word("never")]];

/** The page "Notifications" in the settings. Each choice is kept at once. */
export function NoticeSettings({ me, only }: Page & { only?: boolean }) {
  const g = useGet<T.NotifySettings>("/notices/settings"), v = useGet<T.NotifyView>("/notices", 10), d = useDo(), x = g.data, change = me.can.includes("settings:change");
  const [edit, open] = useState<{ way: T.NotifyWay; fresh: boolean }>(), [told, tell] = useState<{ way: string; text: string; bad?: boolean }>();
  if (!x) return <Wrong error={g.error} />;
  const send = async (y: Partial<T.NotifySettings>) => { g.set(await call<T.NotifySettings>("PUT", "/notices/settings", y)); v.again(); }, put = (y: Partial<T.NotifySettings>) => d.go(() => send(y));
  const on = x.ways.filter(w => w.on), off = x.ways.filter(w => !w.on), swap = (w: T.NotifyWay, y: Partial<T.NotifyWay>) => x.ways.map(o => o === w ? { ...o, ...y } : o);
  const add = (kind: string) => { const n = name(kind); let k = 2, t = n; while (x.ways.some(w => w.name.toLowerCase() === t.toLowerCase())) t = `${n} ${k++}`; open({ fresh: true, way: { name: t, kind, on: true, takes: ["urgent", "warning"], ...(kind === "ntfy" ? { url: "https://ntfy.sh" } : {}) } }); };
  const test = (w: T.NotifyWay) => d.go(async () => { tell({ way: w.name, text: "Sending …" }); try { await call("POST", "/notices/test", tidy(w)); tell({ way: w.name, text: "A message was sent. Look whether it arrived." }); v.again(); } catch (e) { tell({ way: w.name, text: (e as Error).message, bad: true }); } });
  const tick = (l: string[], s: string, yes: boolean) => yes ? [...l, s] : l.filter(o => o !== s);
  const box = (label: string, is: boolean, f: (yes: boolean) => void) => <input type="checkbox" aria-label={label} checked={is} disabled={d.busy} onChange={e => f(e.currentTarget.checked)} />;
  return <fieldset disabled={!change}>{!only && <p class="soft">Notifications always appear under the bell. Choose where else they go.</p>}<Wrong error={d.error} />
    <Card title="Where to"><div class="ways">
      {on.map(w => { const bad = v.data?.faults.find(f => f.way === w.name), good = v.data?.sent[w.name], t = told?.way === w.name ? told : undefined; return <div class="way" key={w.name}><Mark of={w.kind} /><div><strong>{w.name}</strong>{w.name !== name(w.kind) && <span class="soft small"> {name(w.kind)}</span>}
        <div class="small" role="status">{t ? <span class={t.bad ? "bad" : t.text.endsWith("…") ? "" : "good"}>{t.text}</span> : bad ? <span class="bad">Nothing can be sent since {when(bad.since)}: {bad.problem}.</span> : good ? <span class="good">It works. The last message was sent {ago(good)}.</span> : <span class="soft">Nothing was sent yet. Send a test to see whether it works.</span>}</div></div>
        <div class="row end">{box(`${w.name} is on`, true, () => put({ ways: swap(w, { on: false }) }))}<button type="button" disabled={d.busy} onClick={() => test(w)}>Test</button><button type="button" onClick={() => open({ way: w, fresh: false })}>Settings</button></div></div>; })}
      {on.length === 0 && <p>No service is switched on. Click on one that you use.</p>}</div>
      <ul class="services">{off.map(w => <li key={w.name}><button type="button" disabled={d.busy} onClick={() => { put({ ways: swap(w, { on: true }) }); open({ way: { ...w, on: true }, fresh: false }); }}><Mark of={w.kind} size={30} /><span>{w.name}</span><small>off, its settings are kept</small></button></li>)}
        {kinds.filter(k => !x.ways.some(w => w.kind === k[0])).map(([k, n]) => <li key={k}><button type="button" disabled={d.busy} onClick={() => add(k)}><Mark of={k} size={30} /><span>{n}</span><small>off</small></button></li>)}</ul></Card>
    {!only && <><Card flat title="What"><div class="over"><table class="what"><thead><tr><th>Messages</th><th class="c">Pop-up in the browser</th>{on.map(w => <th class="c" key={w.name}>{w.name}</th>)}</tr></thead><tbody>{sorts.map(([s, n, help]) => <tr key={s}><td>{n}{help && <div class="small soft">{help}</div>}</td><td class="c">{box(`${n}: as a pop-up`, x.pop_ups.takes.includes(s), yes => put({ pop_ups: { ...x.pop_ups, takes: tick(x.pop_ups.takes, s, yes) } }))}</td>{on.map(w => <td class="c" key={w.name}>{box(`${n}: ${w.name}`, w.takes.includes(s), yes => put({ ways: swap(w, { takes: tick(w.takes, s, yes) }) }))}</td>)}</tr>)}</tbody></table></div>
      <div class="in stack"><Check on={x.tell_solved} set={tell_solved => put({ tell_solved })}>Also say when something is in order again</Check>
        <Check on={x.only_titles} set={only_titles => put({ only_titles })} help="Then services on the internet learn as little as possible. The whole text is on these pages.">Send only the title of a message</Check></div></Card>
    <Card title="When"><div class="stack">
      <Field label="Look for updates of the system"><Select value={x.look_for_updates.system} set={system => put({ look_for_updates: { ...x.look_for_updates, system } })} of={every} /></Field>
      <Field label="Of plugins"><Select value={x.look_for_updates.plugins} set={plugins => put({ look_for_updates: { ...x.look_for_updates, plugins } })} of={every} /></Field>
      <Field label="Of containers" help="Containers that are updated by themselves are looked at every day."><Select value={x.look_for_updates.containers} set={containers => put({ look_for_updates: { ...x.look_for_updates, containers } })} of={every} /></Field>
      <Field label="Report on the array"><Select value={x.report.every} set={e => put({ report: { ...x.report, every: e } })} of={[["", word("never")], ["daily", "every day"], ["weekly", "every Monday"], ["monthly", "on the first of each month"]]} /></Field>
      {x.report.every && <Clock label="Report at" value={x.report.at} set={at => put({ report: { ...x.report, at } })} />}
      {x.report.every && !x.pop_ups.takes.includes("report") && !on.some(w => w.takes.includes("report")) && <p class="small soft next">No service gets the report yet. It's only behind the bell. Tick it in the table above.</p>}
      <Check on={x.quiet.on} set={yes => put({ quiet: { ...x.quiet, on: yes } })} help="Only urgent messages are sent in them. The others follow afterwards.">Quiet hours</Check>
      {x.quiet.on && <><Clock label="From" value={x.quiet.from} set={from => put({ quiet: { ...x.quiet, from } })} /><Clock label="Until" value={x.quiet.to} set={to => put({ quiet: { ...x.quiet, to } })} /></>}</div></Card>
    <Card title="Pop-ups"><div class="stack"><p>While somebody has these pages open, new messages appear in a corner. Which ones is in the table above.</p>
      <Field label="Where"><Select value={x.pop_ups.place} set={place => { put({ pop_ups: { ...x.pop_ups, place } }).then(ok => ok && show({ place, seconds: x.pop_ups.seconds })); }} of={[["top-right", word("top right")], ["top-left", word("top left")], ["bottom-right", "bottom right"], ["bottom-left", "bottom left"]]} /></Field>
      <Field label="How long"><Select value={String(x.pop_ups.seconds)} set={s => put({ pop_ups: { ...x.pop_ups, seconds: +s } })} of={[4, 8, 15, 30, 60].map((n): [string, string] => [String(n), `${n} seconds`])} /></Field></div></Card>
    </>}
    {edit && <Service key={edit.way.name} {...edit} more={() => { const k = edit.way.kind; open(undefined); setTimeout(() => add(k)); }} close={() => open(undefined)}
      save={async (w, was) => { await send({ ways: edit.fresh ? [...x.ways, tidy(w)] : x.ways.map(o => o.name === was ? tidy({ ...w, was }) : o) }); tell(undefined); open(undefined); }}
      remove={async was => { await send({ ways: x.ways.filter(o => o.name !== was) }); open(undefined); }} />}
  </fieldset>;
}

const Clock = ({ label, value, set }: { label: string; value: string; set: (s: string) => void }) => <Field label={label}><input type="time" class="short" value={value} onChange={e => e.currentTarget.value && e.currentTarget.value !== value && set(e.currentTarget.value)} /></Field>;

/** The settings of one service, and nothing of the others. */
function Service({ way, fresh, close, save, remove, more }: { way: T.NotifyWay; fresh: boolean; close: () => void; save: (w: T.NotifyWay, was: string) => Promise<void>; remove: (was: string) => Promise<void>; more: () => void }) {
  const [w, set] = useState(way), d = useDo(), [sent, say] = useState(false), [mail, pick] = useState(() => mails.find(m => m[2] === way.server)?.[0] ?? (way.server ? "own" : "")), put = (y: Partial<T.NotifyWay>) => { set(o => ({ ...o, ...y })); say(false); };
  const secret = (label: string, help?: preact.ComponentChildren) => <Field label={label} help={help}><Text type="password" autocomplete="new-password" value={w.secret ?? ""} set={v => put({ secret: v || undefined })} placeholder={w.has_secret ? word("saved") : ""} /></Field>;
  const to = (label: string, help?: string) => <Field label={label} help={help}><Text value={(w.to ?? []).join(", ")} set={v => put({ to: w.kind === "email" ? v.split(/,\s*/) : v.trim() ? [v.trim()] : [] })} /></Field>;
  const url = (label: string, help?: string, hidden = false, usual = "https://") => <Field label={label} help={help}><Text value={w.url ?? ""} set={v => put({ url: v.trim() || undefined })} placeholder={hidden && w.has_secret ? word("saved") : usual} /></Field>;
  const known = mails.find(m => m[0] === mail);
  const fields: Record<string, () => preact.JSX.Element> = {
    email: () => <><Field label="Your mail service"><Select value={mail} set={k => { pick(k); const m = mails.find(y => y[0] === k); if (m) put({ server: m[2], plain: undefined }); }} of={[["", "Choose …"], ...mails.map((m): [string, string] => [m[0], m[1]]), ["own", "another one"]]} /></Field>
      {known && <p class="small soft pad">{known[3]}</p>}
      {mail === "own" && <><Field label="Mail server and port" help="465 is usual, or 587."><Text value={w.server ?? ""} set={v => put({ server: v.trim() })} placeholder="smtp.example.org:465" /></Field><Check on={!!w.plain} set={v => put({ plain: v || undefined })} help="Only for a mail server in your own network.">Without encryption</Check></>}
      {mail && <>{to("To", "Several with commas between them.")}<Field label={known ? "Your address there" : "From"}><Text type="email" value={w.from ?? ""} set={v => put(known ? { from: v, user: v || undefined } : { from: v })} /></Field>{!known && <Field label="Name for signing in" help="Empty if the server wants none."><Text value={w.user ?? ""} set={v => put({ user: v || undefined })} autocomplete="off" /></Field>}{secret(known ? "App password" : "Password")}</>}</>,
    ntfy: () => <>{url("Server")}{to("Topic", "On a public server, anyone who guesses it can read along. Choose a long one.")}{secret("Token", "Only if the server wants one.")}</>,
    telegram: () => <>{secret("Token of your bot", "Write /newbot to @BotFather in Telegram. It makes a bot and gives you its token.")}<Chats w={w} set={id => put({ to: id ? [id] : [] })} /></>,
    discord: () => url("Address of the webhook", "In Discord, it's in the settings of a channel, under “Integrations”. Whoever has it can write there.", true),
    slack: () => url("Address of the webhook", "Slack makes it for a channel, under “Incoming Webhooks”. Whoever has it can write there.", true),
    pushover: () => <>{secret("Token of the application", "You make an application on the pages of Pushover.")}{to("Your user key")}</>,
    gotify: () => <>{url("Server", "PushBits works too, as it speaks the same language.")}{secret("Token of the application")}</>,
    bark: () => <>{secret("Key of your device", "The app shows it, between the two last strokes of its address.")}{url("Server", "Empty for the usual one.", false, "https://api.day.app")}</>,
    prowl: () => secret("API key", "You make one on the pages of Prowl."),
    pushbullet: () => secret("Access token", "You make one in the settings of your account there."),
    join: () => <>{secret("API key", "The app or its page shows it.")}{to("Device or group", "Empty for all your devices. Otherwise such as group.phone.")}</>,
    pushplus: () => secret("Token"),
    serverchan: () => secret("SendKey"),
    webhook: () => <>{url("Address", "It gets each message as JSON.")}{secret("Token", "Sent as “Authorization: Bearer …”. Only if it's needed.")}</>,
  };
  return <Dialog title={fresh ? name(w.kind) : `Settings of ${way.name}`} close={close} cross submit={() => d.go(() => save(w, way.name))}><div class="stack"><Wrong error={d.error} />{sent && <Note kind="good">A message was sent. Look whether it arrived.</Note>}
    {fields[w.kind]?.()}<Field label="Name" help="As you want to call it."><Text value={w.name} set={n => put({ name: n })} maxLength={40} required /></Field></div>
    <footer>{!fresh && <><button type="button" class="quiet" disabled={d.busy} onClick={() => d.go(() => remove(way.name))}>Remove</button><button type="button" class="quiet" onClick={more}>Another one of this kind</button></>}<button type="button" disabled={d.busy} onClick={() => d.go(async () => { say(false); await call("POST", "/notices/test", tidy({ ...w, was: way.name })); say(true); })}>Send a test</button><button class="main" disabled={d.busy}>Save</button></footer></Dialog>;
}

/** Finds the chat with a Telegram bot, as nobody knows its number. */
function Chats({ w, set }: { w: T.NotifyWay; set: (id: string) => void }) {
  const [l, show] = useState<T.NotifyChat[]>(), [look, seek] = useState(false), [bad, fail] = useState(""), [own, type] = useState(false), id = w.to?.[0] ?? "", now = useRef(w);
  now.current = w;
  useEffect(() => {
    if (!look) return;
    let t = 0, n = 0, over = false;
    const f = async () => {
      try { const x = await call<T.NotifyChat[]>("POST", "/notices/telegram", tidy(now.current)); if (over) return; show(x); if (x.length === 1) set(x[0]!.id); if (x.length || ++n > 40) return seek(false); } catch (e) { if (!over) { fail((e as Error).message); seek(false); } return; }
      t = window.setTimeout(f, 3000);
    };
    f();
    return () => { over = true; clearTimeout(t); };
  }, [look]);
  return <><div class="field"><span>Chat</span><div class="stack">{id && <div>{l?.find(c => c.id === id)?.name ?? <span class="mono">{id}</span>} <Icon name="check" size={16} thick={2.4} /></div>}
    <div class="row"><button type="button" disabled={look || !w.secret && !w.has_secret} onClick={() => { fail(""); show(undefined); seek(true); }}>{id ? "Find another chat" : "Find the chat"}</button>{!own && <button type="button" class="link" onClick={() => type(true)}>Give its number</button>}</div>
    {look && <p class="small" role="status">Now write anything to your bot, or add it to a group and write there. The chat is found by itself.</p>}{!look && l?.length === 0 && <p class="small warn">Nobody has written to the bot yet.</p>}{bad && <p class="small bad">{bad}</p>}
    {l && l.length > 1 && <Select aria-label="Chat" value={id} set={set} of={[["", "Which one?"], ...l.map((c): [string, string] => [c.id, c.name])]} />}</div></div>
    {own && <Field label="Number of the chat"><Text value={id} set={v => set(v.trim())} /></Field>}</>;
}

type Pop = { id: number; level: string; title: string; text?: string; page?: string };
/** Shows how a pop-up looks with these settings. */
const show = (s: { place: string; seconds: number }) => dispatchEvent(new CustomEvent("pop-up", { detail: s }));

/** New messages in a corner of the page. The bell asks for them, and says what it gets. */
export function PopUps() {
  const [l, set] = useState<(Pop & { till: number })[]>([]), [place, put] = useState("top-right"), last = useRef<number>(), gone = (id: number) => set(o => o.filter(p => p.id !== id));
  useEffect(() => {
    const pop = (ps: Pop[], seconds: number) => ps.length && set(o => [...o.filter(p => !ps.some(q => q.id === p.id)), ...ps.map(p => ({ ...p, till: Date.now() + seconds * 1000 }))].slice(-4));
    const f = (e: Event) => {
      const v = (e as CustomEvent<T.NotifyView>).detail, top = Math.max(0, ...v.notices.map(n => n.id)), from = last.current;
      last.current = Math.max(top, from ?? 0); put(v.pop_ups.place);
      if (from !== undefined) pop(v.notices.filter(n => n.id > from && !n.archived && v.pop_ups.takes.includes(n.sort || n.level)).reverse(), v.pop_ups.seconds); // not what was there before
    };
    const g = (e: Event) => { const s = (e as CustomEvent<{ place: string; seconds: number }>).detail; put(s.place); pop([{ id: -1, level: "note", title: "Pop-ups appear here now" }], s.seconds); };
    addEventListener("noticed", f); addEventListener("pop-up", g);
    return () => { removeEventListener("noticed", f); removeEventListener("pop-up", g); };
  }, []);
  useEffect(() => { if (!l.length) return; const t = setTimeout(() => set(o => o.filter(p => p.till > Date.now())), Math.max(50, Math.min(...l.map(p => p.till)) - Date.now() + 20)); return () => clearTimeout(t); }, [l]);
  return <div class={"popups " + place} role="status" onPointerEnter={() => set(o => o.map(p => ({ ...p, till: p.till + 10000 })))}>{l.map(p => <article key={p.id}><Sign of={p.level} /><div><strong>{p.title}</strong>{p.text && <p class="small">{sentence(p.text)}</p>}{p.page && <button type="button" class="link small" onClick={() => { gone(p.id); go(p.page!); }}>View</button>}</div>
    <button type="button" class="quiet cross" aria-label="Close" title="Close" onClick={() => { gone(p.id); if (p.id > 0) changed(); }}><Icon name="cross" size={16} thick={2.2} /></button></article>)}</div>;
}
