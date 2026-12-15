import icon from "./icon.svg";
import { useState } from "preact/hooks";
import { call, Refused } from "./api";
import type * as T from "./types";
import { Danger, termsText, TermsText, Understood } from "./terms";
import { Field, go, Note, Text, Wrong } from "./ui";

/** Signing in, and the first steps on a new server. */
export function Sign({ me, done }: { me: T.Me; done: (m: T.Me) => void }) {
  const [name, setName] = useState(""), [password, setPassword] = useState(""), [again, setAgain] = useState(""), [code, setCode] = useState("");
  const [second, need] = useState(false), [busy, work] = useState(false), [error, fail] = useState<Error>(), [know, understand] = useState(false), [all, read] = useState(false), [lost, lose] = useState(false), anew = lost && !!me.forgotten, fresh = me.setup || anew;
  const submit = async (e: Event) => {
    e.preventDefault();
    if (fresh && password !== again) return fail(new Error("The two passwords are different."));
    work(true); fail(undefined);
    try {
      const first = me.setup;
      done(await (anew ? call<T.Me>("POST", "/auth/forgotten", { code, name, password }) : me.setup ? call<T.Me>("POST", "/auth/setup", { name, password, terms: termsText }) : call<T.Me>("POST", "/auth/login", { name, password, code: second ? code : undefined })));
      if (first) go("/tools/setup");
    } catch (x) {
      if (x instanceof Refused && x.code === "second") { if (second) fail(x); need(true); setCode(""); } else fail(x as Error);
    } finally { work(false); }
  };
  return <div class={"sign" + (me.setup ? " new" : "")}><form class="card" onSubmit={submit}><div class="in stack">
    <div class="row"><span dangerouslySetInnerHTML={{ __html: icon }} /><h1>{me.setup ? "Welcome to ArkNAS" : lost ? "Forgotten password" : me.server}</h1></div>
    {me.setup && <p>This server is new. Choose the name and password of its first administrator.</p>}
    {lost && !anew && <><p>For safety, a new password can only be chosen with a code from the server's own screen.</p>
      <ol><li>Connect a screen and a keyboard to the server, and restart it.</li><li>In the menu at the start, choose “ArkNAS: forgotten password”. The menu waits 3 seconds. Any arrow key stops that.</li><li>The server's screen shows a code. Load this page again, and choose “Forgotten your password?”.</li></ol>
      <p class="small soft">If another administrator can sign in, they can give you a new password under Users.</p></>}
    {anew && <p>Choose a new password for an administrator. Their second factor is switched off, in case it was lost too.</p>}
    <Wrong error={error} />
    {anew && <Field label="Code" help="The server shows it on its own screen."><Text class="mono" value={code} set={setCode} required autocomplete="off" autofocus placeholder="ABCDE-FGHJK" /></Field>}
    {!second && (!lost || anew) && <Field label="Name"><Text value={name} set={s => setName(s.toLowerCase())} required autocomplete="username" autofocus={!anew} /></Field>}
    {!second && (!lost || anew) && <Field label={anew ? "New password" : "Password"} help={me.setup && "At least 8 characters."}><Text type="password" value={password} set={setPassword} required autocomplete={fresh ? "new-password" : "current-password"} /></Field>}
    {fresh && <Field label="Password, once more"><Text type="password" value={again} set={setAgain} required autocomplete="new-password" /></Field>}
    {second && <><Note>Open your authenticator app, and type the code that it shows for this server. One of your recovery codes works too.</Note><Field label="Code"><Text class="mono" value={code} set={setCode} required autofocus autocomplete="one-time-code" inputMode="text" /></Field></>}
    {me.setup && <><Danger /><p class="small"><button type="button" class="link" aria-expanded={all} onClick={() => read(!all)}>Read all terms and warnings</button></p>{all && <TermsText />}<Understood on={know} set={understand} /></>}
    {(!lost || anew) && <button class="main" disabled={busy || !!me.setup && !know}>{me.setup ? "Set up this server" : anew ? "Save and sign in" : "Sign in"}</button>}
    {!me.setup && !second && <button type="button" class="quiet" onClick={() => { lose(!lost); setCode(""); setPassword(""); setAgain(""); fail(undefined); }}>{lost ? "Back" : "Forgotten your password?"}</button>}
    {second && <button type="button" class="quiet" onClick={() => { need(false); setCode(""); fail(undefined); }}>Back</button>}
  </div></form></div>;
}
