import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Info, Loader2, ScanSearch, Square, X } from "lucide-react";
import { api, LinkerError, type UnlockResult, type UnlockState, type UnlockTarget } from "../api";
import { countryName } from "../region";
import { useT, type Key, type Lang, type T } from "../i18n";
import { ago, ReasonButton, useKept, useToast } from "./ui";
import { markShape } from "./Overrides";

// Service checks on the Lines page (docs/service-checks.md): each line's
// last results as quiet tags, a check of the lines shown, and the
// "Works with" filter. Only where status.features.unlock is true (not in
// the phone apps).

// maxLines is how many lines one check covers (the daemon refuses more).
export const maxLines = 100;

// privacyURL is the privacy policy's section the first-use note links to.
const privacyURL = "https://github.com/chenhg5/linker/blob/main/docs/privacy.md#service-checks";

const NOTED = "linker.unl.noted";

// works says whether a result means the service can be used: available, or
// partial (works with limits; for Netflix: only its own titles).
export const works = (r?: UnlockResult) => r?.status === "available" || r?.status === "partial";

const rank: Record<string, number> = { available: 0, partial: 1, blocked: 2, unknown: 3, error: 4 };

function known(t: T, key: string): string | undefined {
  const s = t(key as Key);
  return s === key ? undefined : s;
}

// tagOf is a result as a tag: its text, its hover text (what it means and
// when it was checked; for an error, which kind: never an address) and
// its tone.
function tagOf(target: UnlockTarget, r: UnlockResult, t: T, lang: Lang): { text: string; title: string; tone: string } {
  const name = target.name;
  const region = r.region ?? "";
  const place = region ? `${countryName(region, lang)} (${region})` : "";
  let text: string;
  let what: string;
  let tone = "";
  switch (r.status) {
    case "available":
      text = region ? `${name} ${region}` : name;
      what = place ? t("unl.st.availableIn", { place }) : t("unl.st.available");
      tone = "text-fg/80";
      break;
    case "partial": {
      // Netflix's partial is its own titles; another service's (from a
      // downloaded list) is said in general words.
      const nf = target.id === "netflix";
      text = t(nf ? "unl.tag.partial" : "unl.tag.limited", { name: region ? `${name} ${region}` : name });
      what = place ? t(nf ? "unl.st.partialIn" : "unl.st.limitedIn", { place }) : t(nf ? "unl.st.partial" : "unl.st.limited");
      tone = "text-fg/80";
      break;
    }
    case "blocked":
      text = t("unl.tag.blocked", { name });
      what = t("unl.st.blocked");
      tone = "line-through decoration-fg/40";
      break;
    case "error":
      text = t("unl.tag.error", { name });
      {
        // The cause (where a failed check broke down) is a fixed word from
        // the daemon, never an address; an unknown one shows as it is.
        const kind = (r.error && known(t, `unl.err.${r.error}`)) || r.error || "";
        const cause = r.cause ? known(t, `unl.cause.${r.cause}`) || r.cause : "";
        what = cause ? t("unl.st.errorCause", { kind, cause }) : t("unl.st.error", { kind });
      }
      tone = "border-dashed";
      break;
    default:
      text = t("unl.tag.unknown", { name });
      what = t("unl.st.unknown");
      tone = "border-dashed";
  }
  const at = Date.parse(r.checked_at);
  const when = Number.isNaN(at) ? "" : `${ago(r.checked_at, t)} (${new Date(at).toLocaleString()})`;
  return { text, title: t("unl.tip", { name, what, when }), tone };
}

// ServiceTags are one line's results, works first, as quiet tags that
// wrap onto another line where the row is narrow. Nothing for a line
// never checked.
export function ServiceTags({ results, targets }: { results?: Record<string, UnlockResult>; targets: UnlockTarget[] }) {
  const { t, lang } = useT();
  if (!results) return null;
  const tags = targets
    .map((tg, i) => ({ tg, i, r: results[tg.id] }))
    .filter((x) => x.r)
    .sort((a, b) => (rank[a.r.status] ?? 3) - (rank[b.r.status] ?? 3) || a.i - b.i);
  if (!tags.length) return null;
  return (
    <div className="mt-1 flex min-w-0 flex-wrap items-center gap-1" data-unlock-tags>
      {tags.map(({ tg, r }) => {
        const tag = tagOf(tg, r, t, lang);
        return (
          <span
            key={tg.id}
            role="img"
            aria-label={tag.title}
            className={`${markShape} max-w-full border-fg/15 ${tag.tone}`}
            title={tag.title}
            data-unlock-tag={tg.id}
            data-unlock-status={r.status}
          >
            <span className="truncate">{tag.text}</span>
          </span>
        );
      })}
    </div>
  );
}

// noted says whether the first-use note was already shown on this device.
function readNoted(): boolean {
  try {
    return localStorage.getItem(NOTED) === "1";
  } catch {
    return false;
  }
}

function writeNoted() {
  try {
    localStorage.setItem(NOTED, "1");
  } catch {
    /* fine without it: the note shows again next time */
  }
}

interface Run {
  lines: number;
  // The line and service pairs this check asks, with the time of their
  // result before it ("" for none): a pair whose time changed is done.
  before: Map<string, string>;
}

const pair = (line: string, svc: string) => `${line}\n${svc}`;

// useUnlock holds the service checks' state for the Lines page: the last
// results (read every 30 s, every 3 s while a check runs, so tags fill
// in as answers come; each read resolves the profile, so not faster), and starting and stopping a check.
export function useUnlock(on: boolean, coreRunning: boolean) {
  const { t } = useT();
  const toast = useToast();
  const [data, setData] = useKept<UnlockState>(api.unlock);
  const [run, setRun] = useState<Run>();
  const [stopping, setStopping] = useState(false);
  const [starting, setStarting] = useState(false);
  const [note, setNote] = useState(false);
  const [rateLimited, setRateLimited] = useState<string[]>([]);
  const stopped = useRef(false);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => void (live.current = false);
  }, []);

  const load = useCallback(() => {
    api.unlock().then(
      (d) => live.current && setData(d),
      () => {
        /* kept: the last results stay until Linker answers again */
      },
    );
  }, []);
  const running = !!run || !!data?.running || starting;
  useEffect(() => {
    if (!on) return;
    load();
    const id = setInterval(() => document.visibilityState !== "hidden" && load(), running ? 3000 : 30000);
    return () => clearInterval(id);
  }, [on, running, load]);
  useEffect(() => {
    if (!running) setStopping(false);
  }, [running]);

  const failed = useCallback(
    (e: unknown, n: number) => {
      if (e instanceof LinkerError) {
        if (e.body.error === "unavailable" && !coreRunning) return toast.fail(t("unl.off"));
        if (e.body.error === "unavailable" && /already running/.test(e.body.message)) return toast.fail(t("unl.busy"));
        if (e.body.error === "invalid" && /more than one check/.test(e.body.message)) return toast.fail(t("unl.tooMany", { n, max: maxLines }));
      }
      toast.fail(e);
    },
    [coreRunning, t, toast],
  );

  // start checks every service (or only targets) through lines: first a dry
  // run (what is due; recent results are reused), then the check itself.
  const start = useCallback(
    async (lines: string[], targets?: string[]) => {
      if (!lines.length || running) return;
      if (lines.length > maxLines) return toast.fail(t("unl.tooMany", { n: lines.length, max: maxLines }));
      if (!coreRunning) return toast.fail(t("unl.off"));
      setRateLimited([]);
      let dry;
      setStarting(true);
      try {
        dry = await api.checkUnlock({ nodes: lines, targets, dry_run: true });
      } catch (e) {
        return failed(e, lines.length);
      } finally {
        setStarting(false);
      }
      const before = new Map<string, string>();
      for (const [line, svcs] of Object.entries(dry.pending ?? {})) for (const s of svcs) before.set(pair(line, s), dry.results?.[line]?.[s]?.checked_at ?? "");
      if (!before.size) return toast.ok(t("unl.fresh"));
      if (!readNoted()) {
        writeNoted();
        setNote(true);
      }
      stopped.current = false;
      setRun({ lines: lines.length, before });
      setTimeout(load, 300);
      try {
        const res = await api.checkUnlock({ nodes: lines, targets });
        if (!live.current) return;
        setData((d) => (d ? { ...d, results: { ...d.results, ...res.results } } : d));
        if (res.rate_limited?.length) setRateLimited(res.rate_limited);
        if (res.canceled && !stopped.current) toast.info(t("unl.stopped"), t("unl.stoppedHint"));
        else if (!res.canceled) toast.ok(t("unl.done"));
      } catch (e) {
        if (live.current) failed(e, lines.length);
      } finally {
        if (live.current) {
          setRun(undefined);
          load();
        }
      }
    },
    [running, coreRunning, failed, load, t, toast],
  );

  const stop = useCallback(() => {
    stopped.current = true;
    setStopping(true);
    api.cancelUnlock().then(load, (e) => {
      setStopping(false);
      toast.fail(e);
    });
  }, [load, toast]);

  // How far the check this page started is: pairs answered of all asked.
  const progress = useMemo(() => {
    if (!run) return undefined;
    let done = 0;
    for (const [k, was] of run.before) {
      const [line, svc] = k.split("\n");
      const now = data?.results?.[line]?.[svc]?.checked_at;
      if (now && now !== was) done++;
    }
    return { lines: run.lines, done: Math.min(done, run.before.size), total: run.before.size };
  }, [run, data]);

  return { data, running, stopping, progress, start, stop, note, closeNote: () => setNote(false), rateLimited, closeRateLimited: () => setRateLimited([]) };
}

export type Unlock = ReturnType<typeof useUnlock>;

// CheckButton is the toolbar's Check services, or Stop while a check runs.
// off: Linker is off, so nothing can be checked; the button says so.
export function CheckButton({ u, lines, disabled, off }: { u: Unlock; lines: string[]; disabled?: boolean; off?: boolean }) {
  const { t } = useT();
  if (u.running)
    return (
      <button className="btn-ghost" onClick={u.stop} disabled={u.stopping} data-unlock-stop>
        {u.stopping ? <Loader2 size={13} className="animate-spin" /> : <Square size={11} />} {t("unl.stop")}
      </button>
    );
  return (
    <ReasonButton
      className="btn-ghost"
      off={off && lines.length > 0 ? t("unl.off") : undefined}
      disabled={disabled || lines.length === 0}
      onClick={() => u.start(lines)}
      title={t("unl.checkHint")}
      data-unlock-check
    >
      <ScanSearch size={13} /> {t("unl.check")}
    </ReasonButton>
  );
}

const noteClass = "flex items-center gap-2 rounded-lg bg-accent/[0.08] px-3 py-2 text-[12.5px]";

// UnlockNotes are the lines under the toolbar: the check under way, the
// first-use note (once on this device), services that asked to slow down.
export function UnlockNotes({ u }: { u: Unlock }) {
  const { t } = useT();
  const names = (ids: string[]) => ids.map((id) => u.data?.targets.find((x) => x.id === id)?.name ?? id).join(t("unl.listSep"));
  const services = names((u.data?.targets ?? []).map((x) => x.id));
  return (
    <>
      {u.running && (
        <div className={noteClass} role="status" data-unlock-running>
          <Loader2 size={13} className="shrink-0 animate-spin text-accent" />
          <span className="min-w-0 flex-1 truncate">
            {u.progress ? t("unl.running", { n: u.progress.lines, done: u.progress.done, total: u.progress.total }) : t("unl.runningOther")}
          </span>
        </div>
      )}
      {u.note && (
        <div className={noteClass} role="note" data-unlock-note>
          <Info size={13} className="shrink-0 text-accent" />
          <span className="min-w-0 flex-1">{t("unl.note", { services })}</span>
          <a className="shrink-0 text-accent2 hover:underline" href={privacyURL} target="_blank" rel="noreferrer">
            {t("unl.privacy")}
          </a>
          <button className="shrink-0 rounded p-0.5 text-muted hover:text-fg" onClick={u.closeNote} aria-label={t("unl.closeNote")} title={t("unl.closeNote")}>
            <X size={13} />
          </button>
        </div>
      )}
      {u.rateLimited.length > 0 && (
        <div className={noteClass} role="status" data-unlock-rate-limited>
          <Info size={13} className="shrink-0 text-warn" />
          <span className="min-w-0 flex-1">{t("unl.rateLimited", { names: names(u.rateLimited) })}</span>
          <button className="shrink-0 rounded p-0.5 text-muted hover:text-fg" onClick={u.closeRateLimited} aria-label={t("unl.closeNote")} title={t("unl.closeNote")}>
            <X size={13} />
          </button>
        </div>
      )}
    </>
  );
}

// LineChecks is what the last service checks say about lines, for a menu
// that picks one (the AI tools route on the Sites page): only the services
// of one category, only results Linker already has.
export interface LineChecks {
  u: Unlock;
  targets: UnlockTarget[];
  coreRunning: boolean;
}

// checksFor is the category's checks, or undefined where there are none to
// show (the phone apps, or before the first answer).
export function checksFor(u: Unlock, category: string, coreRunning: boolean): LineChecks | undefined {
  const targets = (u.data?.targets ?? []).filter((x) => x.category === category);
  return targets.length ? { u, targets, coreRunning } : undefined;
}

const resultsOf = (c: LineChecks, line: string) => c.u.data?.results?.[line];
const worksCount = (c: LineChecks, line: string) => c.targets.filter((x) => works(resultsOf(c, line)?.[x.id])).length;

// bestFirst puts the lines more of the services work through first, and
// otherwise keeps the order.
export function bestFirst<L extends { name: string }>(lines: L[], c?: LineChecks): L[] {
  if (!c) return lines;
  const n = new Map(lines.map((l) => [l.name, worksCount(c, l.name)]));
  return [...lines].sort((a, b) => n.get(b.name)! - n.get(a.name)!);
}

// LineCheckOffer is the menu's part about the checks: an offer to check
// while no line has a result (nothing is asked before the click), and how
// far a check is, with Stop.
export function LineCheckOffer({ c, lines }: { c: LineChecks; lines: string[] }) {
  const { t } = useT();
  const { u, targets } = c;
  const names = (ids: string[]) => ids.map((id) => u.data?.targets.find((x) => x.id === id)?.name ?? id).join(t("unl.listSep"));
  const services = names(targets.map((x) => x.id));
  const cached = lines.some((l) => targets.some((x) => resultsOf(c, l)?.[x.id]));
  const box = "mx-1 my-1 rounded-md bg-fg/[0.04] px-2.5 py-2 text-[12px] leading-relaxed text-muted";
  if (u.running)
    return (
      <div className={`${box} flex items-center gap-2`} role="status" data-line-checks="running">
        <Loader2 size={13} className="shrink-0 animate-spin text-accent" />
        <span className="min-w-0 flex-1">
          {u.progress ? t("unl.running", { n: u.progress.lines, done: u.progress.done, total: u.progress.total }) : t("unl.runningOther")}
        </span>
        <button className="btn-ghost h-7 shrink-0 px-2.5 text-[12px]" onClick={u.stop} disabled={u.stopping}>
          {t("unl.stop")}
        </button>
      </div>
    );
  if (u.rateLimited.length)
    return (
      <p className={box} role="status">
        {t("unl.rateLimited", { names: names(u.rateLimited) })}
      </p>
    );
  if (cached || !lines.length) return null;
  const ask = lines.slice(0, maxLines);
  return (
    <div className={box} data-line-checks="none">
      <p>
        {ask.length < lines.length ? t("unl.pick.first", { services, n: ask.length }) : t("unl.pick.none", { services, n: ask.length })}{" "}
        <a className="text-accent2 hover:underline" href={privacyURL} target="_blank" rel="noreferrer">
          {t("unl.privacy")}
        </a>
      </p>
      <button
        className="btn-ghost mt-1.5 h-7 px-2.5 text-[12px]"
        disabled={!c.coreRunning}
        title={c.coreRunning ? undefined : t("unl.off")}
        onClick={() => u.start(ask, targets.map((x) => x.id))}
        data-line-checks-start
      >
        <ScanSearch size={13} /> {t("unl.pick.check")}
      </button>
      {!c.coreRunning && <p className="mt-1">{t("unl.off")}</p>}
    </div>
  );
}

// LineCheckTags are one line's results in the menu.
export function LineCheckTags({ c, line }: { c: LineChecks; line: string }) {
  return <ServiceTags results={resultsOf(c, line)} targets={c.targets} />;
}
