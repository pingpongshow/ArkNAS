import { Refused, sentence } from "./api";

/** Sends a large file, and says how far it is. */
export const upload = (path: string, f: File, far: (percent: number) => void, stop?: AbortSignal) => new Promise<unknown>((yes, no) => {
  const r = new XMLHttpRequest();
  r.open("POST", "/api/v1" + path);
  r.setRequestHeader("Content-Type", "application/octet-stream");
  r.upload.onprogress = e => far(e.total ? 100 * e.loaded / e.total : 0);
  r.onerror = () => no(new Refused("The server ended the connection before the whole file was there.", "away", 0));
  r.onload = () => {
    const p = (() => { try { return JSON.parse(r.responseText); } catch { return {}; } })();
    if (r.status < 300) yes(p); else no(new Refused(sentence(p.error ?? r.statusText), p.code ?? "failed", r.status));
  };
  stop?.addEventListener("abort", () => { r.abort(); no(new Refused("It was stopped.", "stopped", 0)); });
  r.send(f);
});

