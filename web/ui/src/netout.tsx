// The proxy through which the server reaches the internet, if a network demands one.
import { useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import type * as T from "./types";
import { Card, Check, Field, Note, Tag, Text, useDo, Wrong } from "./ui";

export function Outgoing() {
  const g = useGet<T.OutgoingConfig>("/system/proxy"), [mine, set] = useState<T.OutgoingConfig>(), d = useDo(), t = useDo(), [saved, mark] = useState(false), [how, tell] = useState<T.OutgoingTested>();
  if (!g.data) return <Wrong error={g.error} />;
  const x = mine ?? g.data, some = !!g.data.server, shown = !!mine || some;
  const put = (y: Partial<T.OutgoingConfig>) => { set({ ...x, ...y }); mark(false); tell(undefined); };
  const clean = (y: T.OutgoingConfig) => ({ ...y, direct: y.direct.filter(Boolean) });
  const save = (y: T.OutgoingConfig) => d.go(async () => { g.set(await call<T.OutgoingConfig>("PUT", "/system/proxy", clean(y))); set(undefined); mark(true); tell(undefined); });
  const test = () => t.go(async () => { tell(undefined); tell(await call<T.OutgoingTested>("POST", "/system/proxy/test", clean(x))); });
  const result = <><Wrong error={t.error} />{how && <Note kind={how.works ? "good" : "bad"}><span role="status">{how.works ? `The internet is reached. A page answered after ${how.milliseconds} ms.` : `The internet isn't reached. ${sentence(how.why ?? "")}`}</span></Note>}</>;
  return <Card title="Way to the internet" icon="globe" right={<Tag kind={some ? "good" : ""}>{some ? "through a proxy" : "direct"}</Tag>}><form class="stack" onSubmit={e => { e.preventDefault(); save(x); }}><Wrong error={d.error} />
    {!shown ? <><p>The server reaches the internet directly. That's right for nearly every home.</p><p class="soft">If your network uses a proxy for internet access.</p>{result}
      <div class="row"><button type="button" onClick={() => put({})}>Use a proxy …</button><button type="button" disabled={t.busy} onClick={test}>{t.busy ? "Testing …" : "Test the internet"}</button>{saved && <span class="good" role="status">Saved</span>}</div></> : <>
      <p>Updates, apps, messages, Docker and Tailscale go through this proxy. Computers at home are always asked directly.</p>
      <Field label="Proxy" help="Its address and port."><Text value={x.server} set={server => put({ server })} placeholder="proxy.example.com:3128" required /></Field>
      <Field label="Name" help="Only if the proxy wants one."><Text value={x.user} set={user => put({ user, known: user === g.data!.user && g.data!.known })} autocomplete="off" /></Field>
      <Field label="Password" help={x.known ? "Empty to keep the one that's saved." : undefined}><input type="password" autocomplete="new-password" value={x.password ?? ""} disabled={!x.user} onInput={e => put({ password: e.currentTarget.value || undefined })} /></Field>
      <Check on={x.tls} set={tls => put({ tls })}>The way to the proxy is encrypted too</Check>
      <Field label="Not for" help="More names and networks that are asked directly, separated by spaces."><Text value={x.direct.join(" ")} set={s => put({ direct: s.split(/[\s,]+/) })} placeholder="example.com 203.0.113.0/24" /></Field>{result}
      <div class="row next"><button class="main" disabled={d.busy || !mine || !x.server}>Save</button><button type="button" disabled={t.busy || !x.server} onClick={test}>{t.busy ? "Testing …" : "Test"}</button>
        {some ? <button type="button" disabled={d.busy} onClick={() => save({ server: "", tls: false, user: "", known: false, direct: [] })}>Use none</button> : <button type="button" onClick={() => { set(undefined); tell(undefined); }}>Cancel</button>}{saved && <span class="good" role="status">Saved. Docker, Tailscale and scripts use it when they start again.</span>}</div></>}</form></Card>;
}
