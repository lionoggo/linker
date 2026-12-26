import type { Key, T } from "./i18n";
import type { ApiError, Change } from "./api";

// Linker says what a change did and which known problem an error is with
// codes (docs/api.md, "Summary and reason codes"), so the app shows them
// in the person's language. Without a code, or with one this app does not
// know (a newer Linker), the daemon's English text is shown as it is.

export type Args = Record<string, string>;

export interface Human {
  text: string;
  hint?: string;
  raw: string; // the daemon's own message, shown on hover
}

// known is t(key), or undefined when no language has the key.
function known(t: T, key: string, args?: Args): string | undefined {
  const s = t(key as Key, args);
  return s === key ? undefined : s;
}

// updateFailure is why an update download failed, in the app's language.
export function updateFailure(u: { download_error_code?: string }, t: T): string {
  return (u.download_error_code && known(t, `reason.${u.download_error_code}`)) || t("upd.failed");
}

// changeText is what a change did, in the app's language.
export function changeText(ch: Pick<Change, "summary" | "summary_code" | "summary_args" | "selected">, t: T): string {
  const args = ch.summary_args ?? {};
  const text = ch.summary_code ? known(t, `chg.${ch.summary_code}`, args) : undefined;
  if (text === undefined) return ch.summary ?? "";
  let s = text;
  if (args.new_group) s += t("chg.newGroup", { group: args.new_group });
  if (args.until) s += t("chg.until", { until: whenText(args.until) });
  if (ch.selected) s += t("chg.selected", { group: ch.selected.group, member: ch.selected.member });
  return s;
}

// proposedText is a change not made yet (an assistant's card), worded as
// what applying it will do. Rule positions use the Rules page's numbers;
// position 0 reads "at the top".
export function proposedText(ch: Pick<Change, "summary" | "summary_code" | "summary_args">, t: T): string {
  return plannedText(ch, t) ?? t("asst.will.other", { what: changeText(ch, t) });
}

// plannedText is proposedText without its fallback: undefined for a change
// that has no words of its own for "will do".
export function plannedText(ch: Pick<Change, "summary_code" | "summary_args">, t: T): string | undefined {
  const args = ch.summary_args ?? {};
  let code = ch.summary_code ?? "";
  if ((code === "rule.added" || code === "rule.added_replacing") && args.pos === "0") code += "_top";
  let s = code ? known(t, `asst.will.${code}`, args) : undefined;
  if (s === undefined) return undefined;
  if (args.until) s += t("chg.until", { until: whenText(args.until) });
  return s;
}

// reasonText is a known problem in the app's language, with a next step.
export function reasonText(code: string | undefined, args: Args | undefined, raw: string, t: T): Human | undefined {
  if (!code) return undefined;
  let key = `reason.${code}`;
  if (code === "sub.http") {
    const status = args?.status;
    if (status === "404") key += ".404";
    else if (status === "401" || status === "403") key += ".denied";
  }
  const text = known(t, key, args);
  if (text === undefined) return undefined;
  return { text, hint: known(t, `reason.${code}.hint`, args), raw };
}

// errorText is an API error for people: its reason translated when known,
// otherwise the daemon's message and suggestion.
export function errorText(body: ApiError, t: T): Human {
  return reasonText(body.reason_code, body.reason_args, body.message, t) ?? { text: body.message, hint: body.suggestion, raw: body.message };
}

// delayFailure is a failed latency test for people: "Timed out", or
// "Not reachable" with the cause when Linker knows it; raw is the core's
// message, for a tooltip.
export function delayFailure(d: { error?: string; error_code?: string } | undefined, t: T): { label: string; cause?: string; raw: string } | undefined {
  if (!d?.error) return undefined;
  const code = d.error_code;
  if (code === "delay.timeout") return { label: t("q.timeout"), raw: d.error };
  const cause = code && code !== "delay.failed" ? known(t, `reason.${code}`) : undefined;
  return { label: t("q.down"), cause, raw: d.error };
}

// connFailure is why a request failed, in the app's language: the kind
// of failure (error_code) and, in node, the line that failed. raw is the
// daemon's English text.
export function connFailure(r: { error?: string; error_code?: string; chain?: string[] }, t: T): { text: string; node?: string; raw: string } | undefined {
  if (!r.error) return undefined;
  const text = (r.error_code && known(t, `reason.${r.error_code}`)) || r.error;
  const node = r.chain?.length ? r.chain[r.chain.length - 1] : undefined;
  return { text, node: node && r.error.startsWith(`${node}: `) ? node : undefined, raw: r.error };
}

// noteText is a notification's title and line in the app's language; the
// Go side words system notifications with the same texts (internal/notify).
export function noteText(n: { code: string; args?: Args; text: string }, t: T): { title: string; body: string } {
  const title = known(t, `note.${n.code}.title`, n.args);
  const body = known(t, `note.${n.code}.body`, n.args);
  return title === undefined || body === undefined ? { title: "Linker", body: n.text } : { title, body };
}

// whenText is a time (RFC 3339) as people read it here, the same in every
// language: 23:59 today, else 12/2 23:59.
export function whenText(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const today = new Date();
  const sameDay = d.toDateString() === today.toDateString();
  const hm = `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  return sameDay ? hm : `${d.getMonth() + 1}/${d.getDate()} ${hm}`;
}
