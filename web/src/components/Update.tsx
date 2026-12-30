import { Fragment, useEffect, useSyncExternalStore, type ReactNode } from "react";
import { ArrowUpCircle, Check, Loader2, X } from "lucide-react";
import { api, type UpdateInfo } from "../api";
import { goTo } from "../state";
import { updateFailure } from "../errors";
import { useT } from "../i18n";
import { Modal, useToast } from "./ui";

// DISMISSED_KEY is where this browser kept the dismissed release before the
// daemon did (update_dismissed): read once, handed to the daemon, removed.
const DISMISSED_KEY = "linker-update-dismissed";
const CHECK_EVERY = 30 * 60 * 1000;
const WHILE_DOWNLOADING = 500;

function oldDismissed(): string {
  try {
    return localStorage.getItem(DISMISSED_KEY) || "";
  } catch {
    return "";
  }
}

function forgetOldDismissed() {
  try {
    localStorage.removeItem(DISMISSED_KEY);
  } catch {
    /* nothing kept */
  }
}

// One update state for the whole app: the Settings row, the sidebar card
// and the release notes dialog show the same thing. It polls slowly, and
// twice a second while a download runs.
type Step = "idle" | "checking" | "starting" | "installing" | "relaunching";
interface UpdateState {
  info?: UpdateInfo;
  step: Step;
  notesOpen: boolean;
}

let state: UpdateState = { step: "idle", notesOpen: false };
const listeners = new Set<() => void>();
const set = (patch: Partial<UpdateState>) => {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
};
let timer: ReturnType<typeof setTimeout> | undefined;
let users = 0;

async function refresh(force = false) {
  try {
    let info = await api.update(force);
    // A release this browser dismissed before the daemon kept it: hand it
    // over once (unless the daemon has one already), then forget it here.
    const old = oldDismissed();
    if (old && "reminders" in info) {
      if (!info.dismissed) info = await api.dismissUpdate(old);
      forgetOldDismissed();
    }
    set({ info });
  } catch {
    /* the daemon is away; the offline screen says so */
  }
  schedule();
}

function schedule() {
  clearTimeout(timer);
  if (users === 0) return;
  timer = setTimeout(refresh, state.info?.downloading ? WHILE_DOWNLOADING : CHECK_EVERY);
}

function subscribe(l: () => void) {
  listeners.add(l);
  if (users++ === 0) refresh();
  return () => {
    listeners.delete(l);
    if (--users === 0) clearTimeout(timer);
  };
}

// reloadUpdate reads the update state again (after update_reminders
// changed), without asking GitHub.
export function reloadUpdate() {
  void refresh();
}

// openReleaseNotes shows "What's new in vX" (from the sidebar card, the
// Settings row or a notification).
export function openReleaseNotes() {
  set({ notesOpen: true });
}

function useUpdate() {
  const s = useSyncExternalStore(subscribe, () => state);
  const toast = useToast();
  const check = async () => {
    set({ step: "checking" });
    try {
      set({ info: await api.update(true) });
    } catch (e) {
      toast.fail(e);
    } finally {
      set({ step: "idle" });
      schedule();
    }
  };
  // download fetches the update (with progress) and stops at "restart to
  // update": restarting drops connections for a moment, so the person
  // picks when.
  const download = async () => {
    set({ step: "starting" });
    const req = api.downloadUpdate();
    // The download runs on; poll for its progress meanwhile.
    setTimeout(() => refresh(), 150);
    try {
      set({ info: await req });
    } catch {
      // Cancelled, or failed: the state says which (download_error).
    } finally {
      set({ step: "idle" });
      refresh();
    }
  };
  const cancel = async () => {
    try {
      set({ info: await api.cancelUpdate() });
    } catch (e) {
      toast.fail(e);
    }
  };
  // restart installs the downloaded update; Linker quits and opens again.
  const restart = async () => {
    set({ step: "installing" });
    // A newer release than the downloaded one is downloaded first: poll so
    // its progress shows.
    setTimeout(() => refresh(), 150);
    try {
      await api.installUpdate();
      set({ step: "relaunching" });
    } catch (e) {
      set({ step: "idle" });
      toast.fail(e);
    }
  };
  return { ...s, check, download, cancel, restart };
}

// useUpdatesOff: this build does not update itself, so there is nothing to
// check, remind of or install.
export function useUpdatesOff(): boolean {
  return !!useSyncExternalStore(subscribe, () => state).info?.disabled;
}

type Phase = "disabled" | "checking" | "unreachable" | "rate_limited" | "check_failed" | "latest" | "newer" | "downloading" | "failed" | "downloaded" | "installing" | "relaunching" | "loading";

function phaseOf(u: UpdateInfo | undefined, step: Step): Phase {
  if (step === "relaunching") return "relaunching";
  if (step === "installing") return u?.downloading ? "downloading" : "installing";
  if (!u) return "loading";
  if (u.disabled) return "disabled";
  if (step === "checking") return "checking";
  if (u.downloading || step === "starting") return "downloading";
  if (u.newer && u.downloaded) return "downloaded";
  if (u.newer && u.download_error) return "failed";
  if (u.newer) return "newer";
  if (u.error) return u.error_kind === "rate_limited" ? "rate_limited" : u.error_kind === "unreachable" ? "unreachable" : "check_failed";
  return u.latest ? "latest" : "loading";
}

function percent(u?: UpdateInfo) {
  const p = u?.progress;
  return p && p.total > 0 ? Math.min(100, Math.floor((p.done * 100) / p.total)) : undefined;
}

// megabytes formats a size in bytes: one decimal under 10 MB, whole above.
function megabytes(n: number) {
  const mb = n / 1e6;
  return `${mb < 10 ? mb.toFixed(1) : Math.round(mb)} MB`;
}

function Progress({ u }: { u?: UpdateInfo }) {
  const { t } = useT();
  const pct = percent(u);
  const done = u?.progress?.done ?? 0;
  const total = u?.progress?.total ?? 0;
  // The percentage and the file's size when it is known; else what has
  // arrived so far; nothing until the first bytes do.
  const label = pct !== undefined ? `${pct}% · ${megabytes(total)}` : done > 0 ? megabytes(done) : "";
  return (
    <span
      className="flex items-center gap-2"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={pct}
      aria-label={t("upd.downloading", { v: u?.latest ?? "" })}
    >
      <span className="h-1.5 w-28 overflow-hidden rounded-full bg-fg/10">
        <span
          className={`block h-full rounded-full bg-accent transition-[width] ${pct === undefined ? "w-1/3 animate-pulse" : ""}`}
          style={pct === undefined ? undefined : { width: `${pct}%` }}
        />
      </span>
      {label && (
        <span className="whitespace-nowrap text-end text-[12px] tabular-nums text-muted" data-progress>
          {label}
        </span>
      )}
    </span>
  );
}

// UpdateRow is the Settings row about Linker's version and updates: one
// line, the version on the left, the state and its action on the right.
export function UpdateRow() {
  const { t } = useT();
  const { info: u, step, check, download, cancel, restart } = useUpdate();
  const phase = phaseOf(u, step);
  const notesLink = u?.newer && (u.notes ? (
    <button className="text-[12px] text-accent2 hover:underline" onClick={openReleaseNotes} data-release-notes>
      {t("upd.whatsNew")}
    </button>
  ) : u.url ? <a className="text-[12px] text-accent2 hover:underline" href={u.url} target="_blank" rel="noreferrer" data-release-link>{t("upd.releasePage")}</a> : null);
  const quiet = (children: ReactNode, tone = "text-muted") => <span className={`text-[12px] ${tone}`}>{children}</span>;
  let right: ReactNode = null;
  switch (phase) {
    case "disabled":
      right = quiet(u?.disabled ? t("upd.disabled") : "");
      break;
    case "checking":
      right = (
        <button className="btn-ghost" disabled>
          <Loader2 size={13} className="animate-spin" />
          {t("upd.checking")}
        </button>
      );
      break;
    case "latest":
      right = (
        <>
          {quiet(
            <span className="flex items-center gap-1">
              <Check size={12} />
              {t("upd.upToDate")}
            </span>,
            "text-good",
          )}
          <button className="btn-ghost" onClick={check}>
            {t("upd.check")}
          </button>
        </>
      );
      break;
    case "unreachable":
    case "rate_limited":
    case "check_failed":
      right = (
        <>
          <span className="max-w-[20rem] truncate text-[12px] text-bad" title={u?.error}>
            {t(phase === "rate_limited" ? "upd.rateLimited" : phase === "unreachable" ? "upd.unreachable" : "upd.checkFailed")}
          </span>
          <button className="btn-ghost" onClick={check}>
            {t("upd.retry")}
          </button>
        </>
      );
      break;
    case "newer":
      right = (
        <>
          {quiet(t("upd.newVersion", { v: u?.latest ?? "" }), "font-medium text-accent2")}
          {notesLink}
          {u?.can_install ? (
            <button className="btn-primary" onClick={download}>
              {t("upd.update")}
            </button>
          ) : (
            u?.url && (
              <a className="btn-primary" href={u.url} target="_blank" rel="noreferrer">
                {t("upd.download")}
              </a>
            )
          )}
        </>
      );
      break;
    case "downloading":
      right = (
        <>
          <Progress u={u} />
          <button className="btn-ghost" onClick={cancel} disabled={!u?.downloading}>
            {t("upd.cancel")}
          </button>
        </>
      );
      break;
    case "failed":
      right = (
        <>
          <span className="max-w-[16rem] truncate text-[12px] text-bad" title={u?.download_error}>
            {updateFailure(u ?? {}, t)}
          </span>
          {notesLink}
          <button className="btn-primary" onClick={download}>
            {t("upd.retry")}
          </button>
        </>
      );
      break;
    case "downloaded":
      right = (
        <>
          {quiet(t("upd.ready", { v: u?.latest ?? "" }), "text-good")}
          {notesLink}
          <button className="btn-primary" onClick={restart}>
            {t("upd.restart")}
          </button>
        </>
      );
      break;
    case "installing":
    case "relaunching":
      right = quiet(
        <span className="flex items-center gap-1.5">
          <Loader2 size={12} className="animate-spin" />
          {t("upd.reopening")}
        </span>,
      );
      break;
  }
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 border-b border-line/60 px-5 py-3.5 last:border-0" data-update={phase}>
      <div className="flex min-w-0 items-baseline gap-2">
        <span className="font-medium">{t("upd.title")}</span>
        {u && <span className="font-mono text-[12px] text-muted">{u.current}</span>}
      </div>
      <div className="flex min-w-0 flex-wrap items-center justify-end gap-x-3 gap-y-2">{right}</div>
    </div>
  );
}

// UpdateNotice is a small card at the foot of the sidebar when a newer
// Linker is out. Closing it hides that version (a later one shows again).
export function UpdateNotice() {
  const { t } = useT();
  const { info: u, step, download, restart } = useUpdate();
  const toast = useToast();
  const phase = phaseOf(u, step);
  // Reminders off (settings update_reminders): no card until a download
  // the person started is under way or ready.
  if (!u?.newer || !u.latest || u.disabled || (phase === "newer" && (u.reminders === false || u.dismissed === u.latest))) return null;
  const dismiss = async () => {
    try {
      set({ info: await api.dismissUpdate(u.latest!) });
    } catch (e) {
      toast.fail(e);
    }
  };
  const pct = percent(u);
  return (
    <div
      className="relative flex flex-col gap-0.5 rounded-xl bg-accent/10 px-3 py-2.5 text-[12px] text-muted ring-1 ring-inset ring-accent/30"
      role="status"
      data-update-notice
    >
      <b className="flex items-center gap-1.5 pe-4 text-[12.5px] font-semibold text-fg">
        <ArrowUpCircle size={14} className="shrink-0 text-accent" />
        {phase === "downloaded" ? t("upd.ready", { v: u.latest }) : t("upd.out", { v: u.latest })}
      </b>
      <span className="flex items-center gap-1.5">
        {(phase === "downloading" || phase === "installing" || phase === "relaunching") && <Loader2 size={11} className="animate-spin" />}
        {phase === "downloading"
          ? `${t("upd.downloading", { v: u.latest })}${pct === undefined ? "" : ` ${pct}%`}`
          : phase === "installing" || phase === "relaunching"
            ? t("upd.reopening")
            : t("upd.youHave", { v: u.current })}
      </span>
      {(phase === "newer" || phase === "failed" || phase === "downloaded") && (
        <span className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1 whitespace-nowrap">
          {u.can_install ? (
            <button className="btn-primary h-[26px] px-3 text-[12px]" onClick={phase === "downloaded" ? restart : download}>
              {phase === "downloaded" ? t("upd.restart") : phase === "failed" ? t("upd.retry") : t("upd.update")}
            </button>
          ) : (
            <button className="btn-ghost h-[26px] px-3 text-[12px]" onClick={() => goTo("settings", "version")}>
              {t("upd.how")}
            </button>
          )}
          {u.notes ? (
            <button className="text-accent2 hover:underline" onClick={openReleaseNotes}>
              {t("upd.whatsNew")}
            </button>
          ) : u.url ? <a className="text-accent2 hover:underline" href={u.url} target="_blank" rel="noreferrer" data-release-link>{t("upd.releasePage")}</a> : null}
        </span>
      )}
      {phase === "newer" && (
        <button
          className="absolute end-1.5 top-1.5 rounded p-0.5 text-muted hover:bg-fg/5 hover:text-fg"
          aria-label={t("upd.dismiss")}
          title={t("upd.dismiss")}
          onClick={dismiss}
        >
          <X size={12} />
        </button>
      )}
    </div>
  );
}

// ReleaseNotesDialog is "What's new in vX", opened by openReleaseNotes;
// it lives at the app's root so every entry point shows the same one.
export function ReleaseNotesDialog() {
  const { t, lang } = useT();
  const { info: u, step, notesOpen, download, restart } = useUpdate();
  // A notification asks for it with the "whats-new" page.
  useEffect(() => {
    const open = () => openReleaseNotes();
    window.addEventListener("linker-whats-new", open);
    return () => window.removeEventListener("linker-whats-new", open);
  }, []);
  if (!notesOpen || !u?.newer || !u.latest || u.disabled) return null;
  const close = () => set({ notesOpen: false });
  const phase = phaseOf(u, step);
  const pct = percent(u);
  const main =
    phase === "downloaded" ? (
      <button className="btn-primary" onClick={() => (close(), restart())}>
        {t("upd.restart")}
      </button>
    ) : phase === "downloading" ? (
      <button className="btn-primary" disabled>
        <Loader2 size={13} className="animate-spin" />
        {pct === undefined ? t("upd.downloading", { v: u.latest }) : `${t("upd.downloading", { v: u.latest })} ${pct}%`}
      </button>
    ) : u.can_install ? (
      <button className="btn-primary" onClick={() => (close(), download())}>
        {t("upd.update")}
      </button>
    ) : (
      u.url && (
        <a className="btn-primary" href={u.url} target="_blank" rel="noreferrer" onClick={close}>
          {t("upd.download")}
        </a>
      )
    );
  return (
    <Modal
      title={t("upd.notesTitle", { v: u.latest })}
      onClose={close}
      wide
      footer={
        <>
          <button className="btn-ghost" onClick={close}>
            {t("upd.later")}
          </button>
          {main}
        </>
      }
    >
      <div className="space-y-2.5 text-[13px] leading-relaxed" data-release-notes-body>
        {u.notes ? <Markdown text={notesFor(u.notes, lang)} /> : u.url && <a className="text-accent2 hover:underline" href={u.url} target="_blank" rel="noreferrer" data-release-link>{t("upd.releasePage")}</a>}
      </div>
    </Modal>
  );
}

// notesFor keeps the reader's language: release notes hold English, then
// Chinese after a **中文** line, and may add Traditional Chinese after a
// **繁體中文** line (without one, Traditional readers get the Chinese
// part); everyone else reads the English. The download list is left out.
export function notesFor(notes: string | undefined, lang: string): string {
  const parts: Record<string, string> = {};
  let key = "en";
  for (const chunk of (notes ?? "").split(/\n?\*\*(中文|繁體中文)\*\*\n?/)) {
    if (chunk === "中文" || chunk === "繁體中文") key = chunk;
    else parts[key] = (parts[key] ?? "") + chunk;
  }
  const text = (lang === "zh-TW" && (parts["繁體中文"] || parts["中文"])) || (lang === "zh" && parts["中文"]) || parts.en || "";
  return text
    .split(/\n\s*\n/)
    .filter((p) => !/^\s*\*\*(Downloads|下载|下載)/.test(p))
    .join("\n\n")
    .trim();
}

// Markdown draws the little Markdown release notes use (paragraphs,
// headings, lists, bold, inline code; links as their text) as React
// elements: never as HTML, so nothing in the notes can run.
function Markdown({ text }: { text: string }) {
  const blocks: ReactNode[] = [];
  let list: { ordered: boolean; items: string[] } | undefined;
  let para: string[] = [];
  const flush = () => {
    if (para.length) blocks.push(<p key={blocks.length}>{inline(para.join(" "))}</p>);
    para = [];
    if (list) {
      const items = list.items.map((it, i) => <li key={i}>{inline(it)}</li>);
      blocks.push(
        list.ordered ? (
          <ol key={blocks.length} className="list-decimal space-y-1 ps-5">
            {items}
          </ol>
        ) : (
          <ul key={blocks.length} className="list-disc space-y-1 ps-5">
            {items}
          </ul>
        ),
      );
    }
    list = undefined;
  };
  for (const raw of text.split("\n")) {
    const line = raw.trimEnd();
    const item = /^\s*(?:([-*+])|(\d+)[.)])\s+(.*)$/.exec(line);
    const heading = /^#{1,6}\s+(.*)$/.exec(line);
    if (!line.trim()) flush();
    else if (heading) {
      flush();
      blocks.push(
        <p key={blocks.length} className="pt-1 font-semibold">
          {inline(heading[1])}
        </p>,
      );
    } else if (item) {
      const ordered = item[2] !== undefined;
      if (para.length || (list && list.ordered !== ordered)) flush();
      list ??= { ordered, items: [] };
      list.items.push(item[3]);
    } else if (list && /^\s+/.test(raw)) list.items[list.items.length - 1] += " " + line.trim();
    else {
      if (list) flush();
      para.push(line.trim());
    }
  }
  flush();
  return <>{blocks}</>;
}

// inline: **bold**, `code` and [text](link) as text.
function inline(s: string): ReactNode {
  const out: ReactNode[] = [];
  const re = /\*\*(.+?)\*\*|`([^`]+)`|\[([^\]]+)\]\([^)]*\)/g;
  let last = 0;
  for (const m of s.matchAll(re)) {
    if (m.index! > last) out.push(s.slice(last, m.index));
    if (m[1] !== undefined) out.push(<strong key={m.index}>{m[1]}</strong>);
    else if (m[2] !== undefined)
      out.push(
        <code key={m.index} className="rounded bg-fg/[0.07] px-1 font-mono text-[12px]">
          {m[2]}
        </code>,
      );
    else out.push(<Fragment key={m.index}>{m[3]}</Fragment>);
    last = m.index! + m[0].length;
  }
  if (last < s.length) out.push(s.slice(last));
  return out;
}
