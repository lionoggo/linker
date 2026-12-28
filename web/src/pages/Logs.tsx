import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Activity, Copy, Download, Loader2, Pause, Play, ScrollText } from "lucide-react";
import { api, type LogEntry } from "../api";
import { goTo } from "../state";
import { useT, type Key } from "../i18n";
import { copyText } from "../clipboard";
import { Empty, PageHeader, PageLoad, useToast } from "../components/ui";
import { ActiveFilters, FilterChips, FilterPopover, FilterSection, FilterSummary, SearchToggle, useDebounced, useStored } from "../components/filters";
import { useSaveFile } from "../components/useSaveFile";

// Levels from most to least important; a filter shows its level and above.
const LEVELS = ["error", "warn", "info", "debug", "trace"] as const;
type Level = (typeof LEVELS)[number];
const rank = (l: string) => LEVELS.indexOf(l as Level);
const FILTERS = ["error", "warn", "info", "debug"];
const SOURCES = ["core", "linker"];
// The daemon keeps 2000 lines; the page holds as many.
const KEEP = 2000;
const BLOCK = 100;

const tone: Record<string, string> = {
  error: "bg-bad/15 text-bad",
  warn: "bg-warn/15 text-warn",
  info: "bg-accent/15 text-accent-ink",
  debug: "bg-fg/[0.07] text-muted",
  trace: "bg-fg/[0.07] text-muted",
};

function clock(iso: string) {
  const d = new Date(iso);
  const hms = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
  return `${hms}.${String(d.getMilliseconds()).padStart(3, "0")}`;
}

// lineText is one log line as copied: time, level, source and text.
const lineText = (l: LogEntry) => `${l.time} ${l.level.toUpperCase().padEnd(5)} [${l.source}] ${l.text}`;

// last is what the page read before it was left, so opening it again shows
// that at once and asks only for newer lines.
let last: { lines: LogEntry[]; next: number; boot?: string; level?: string } | undefined;

export default function Logs() {
  const { t } = useT();
  const toast = useToast();
  const [lines, setLines] = useState<LogEntry[] | undefined>(last?.lines);
  const [kept, setKept] = useState<string | undefined>(last?.level);
  const [error, setError] = useState<unknown>();
  const next = useRef(last?.next ?? 0);
  const [q, setQ] = useStored("linker.logs.q", "");
  const qd = useDebounced(q);
  const [level, setLevel] = useStored("linker.logs.level", "all", (v) => v === "all" || FILTERS.includes(v));
  const [source, setSource] = useStored("linker.logs.source", "all", (v) => v === "all" || SOURCES.includes(v));
  // While paused the list stays as it was; lines after `frozen` are counted.
  const [frozen, setFrozen] = useState<number>();
  const paused = frozen !== undefined;

  // New lines are fetched a second after the last answer, after the last
  // line seen; never two requests at once, and none while the window is
  // hidden. When the daemon restarted (another boot) the list starts over.
  const boot = useRef<string | undefined>(last?.boot);
  // What to start from when the page is opened again.
  useEffect(() => {
    if (lines) last = { lines, next: next.current, boot: boot.current, level: kept };
  }, [lines, kept]);
  const pausedRef = useRef(false);
  pausedRef.current = paused;
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let busy = false;
    const later = (ms: number) => {
      if (live && document.visibilityState !== "hidden") timer = setTimeout(run, ms);
    };
    const run = async () => {
      timer = undefined;
      if (!live || busy) return;
      busy = true;
      let wait = 1000;
      try {
        const r = await api.logs({ since: next.current, limit: KEEP });
        if (!live) return;
        if (boot.current !== undefined && r.boot !== undefined && r.boot !== boot.current) {
          // A new daemon: read its lines from the first.
          boot.current = r.boot;
          next.current = 0;
          setLines([]);
          setFrozen(undefined);
          wait = 0;
        } else {
          boot.current = r.boot;
          next.current = r.next;
          setKept(r.level);
          setError(undefined);
          setLines((cur) => {
            if (cur && !r.logs.length) return cur;
            const all = (cur ?? []).concat(r.logs);
            // While paused the frozen lines stay: the list may grow to
            // twice its size before the oldest go.
            const keep = pausedRef.current ? 2 * KEEP : KEEP;
            return all.length > keep ? all.slice(all.length - keep) : all;
          });
        }
      } catch (e) {
        if (live) setError(e);
      } finally {
        busy = false;
      }
      later(wait);
    };
    const onShow = () => {
      if (document.visibilityState === "visible" && !timer && !busy) run();
    };
    run();
    document.addEventListener("visibilitychange", onShow);
    return () => {
      live = false;
      if (timer) clearTimeout(timer);
      document.removeEventListener("visibilitychange", onShow);
    };
  }, [retry]);

  const all = useMemo(() => lines ?? [], [lines]);
  const needle = qd.trim().toLowerCase();
  const match = (l: LogEntry, skip: string) =>
    (skip === "level" || level === "all" || rank(l.level) <= rank(level)) &&
    (skip === "source" || source === "all" || l.source === source) &&
    (!needle || l.text.toLowerCase().includes(needle));
  const filtered = useMemo(() => all.filter((l) => match(l, "")), [all, level, source, needle]); // eslint-disable-line react-hooks/exhaustive-deps
  const rows = paused ? filtered.filter((l) => l.id <= frozen) : filtered;
  const waiting = filtered.length - rows.length;
  // Counts for the level chips: lines at that level or above.
  const levelCounts = useMemo(() => {
    const base = all.filter((l) => match(l, "level"));
    return new Map(FILTERS.map((f) => [f, base.filter((l) => rank(l.level) <= rank(f)).length]));
  }, [all, source, needle]); // eslint-disable-line react-hooks/exhaustive-deps
  const sourceCounts = useMemo(() => {
    const base = all.filter((l) => match(l, "source"));
    return new Map(SOURCES.map((s) => [s, base.filter((l) => l.source === s).length]));
  }, [all, level, needle]); // eslint-disable-line react-hooks/exhaustive-deps

  // The list follows new lines while it is scrolled to the bottom and not
  // paused; scrolling up stops following.
  const box = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && follow.current && !paused) el.scrollTop = el.scrollHeight;
  }, [rows.length ? rows[rows.length - 1].id : 0, paused]); // eslint-disable-line react-hooks/exhaustive-deps
  const onScroll = () => {
    const el = box.current;
    if (el) follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  };

  const togglePause = () => {
    if (paused) {
      follow.current = true;
      setFrozen(undefined);
    } else setFrozen(all.length ? all[all.length - 1].id : 0);
  };
  const copy = async () => {
    if (await copyText(rows.map(lineText).join("\n") + "\n")) toast.ok(t("logs.copied", { n: rows.length }));
    else toast.fail(new Error(t("logs.copyFailed")));
  };
  // Export saves the support report: no passwords, UUIDs, tokens or
  // subscription addresses in it.
  const [exporting, setExporting] = useState(false);
  const saveFile = useSaveFile();
  const exportReport = async () => {
    setExporting(true);
    try {
      const { blob, filename } = await api.diagnosticsZip();
      await saveFile(filename, blob);
    } catch (e) {
      toast.fail(e);
    } finally {
      setExporting(false);
    }
  };
  const setKeep = async (v: string) => {
    try {
      await api.patchSettings({ log_level: v });
      setKept(v);
      toast.ok(t("logs.keepSaved"));
    } catch (e) {
      toast.fail(e);
    }
  };

  const levelLabel = (l: string) => t(`logs.l.${l}` as Key);
  const active = [source !== "all" && { key: "source", label: t(`logs.s.${source}` as Key), clear: () => setSource("all") }].filter(Boolean) as {
    key: string;
    label: string;
    clear: () => void;
  }[];
  const clear = () => (setQ(""), setLevel("all"), setSource("all"));

  return (
    <>
      <PageHeader title={t("logs.title")} subtitle={t("logs.subtitle")}>
        <button className={`btn-ghost whitespace-nowrap ${paused ? "text-accent" : ""}`} onClick={togglePause} aria-pressed={paused} data-logs-pause>
          {paused ? <Play size={14} /> : <Pause size={14} />}
          {paused ? (waiting ? t("logs.resumeN", { n: waiting }) : t("logs.resume")) : t("logs.pause")}
        </button>
        <button className="btn-ghost whitespace-nowrap" disabled={!rows.length} onClick={copy} title={t("logs.copyHint")} data-logs-copy>
          <Copy size={14} /> {t("logs.copy")}
        </button>
        <button className="btn-ghost whitespace-nowrap" disabled={exporting} onClick={exportReport} title={t("logs.exportHint")} data-logs-export>
          {exporting ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />} {t("logs.export")}
        </button>
        <button className="btn-ghost whitespace-nowrap" onClick={() => goTo("diagnostics")} data-logs-diagnose>
          <Activity size={14} /> {t("logs.diagnose")}
        </button>
      </PageHeader>
      <div className="shrink-0 space-y-2 px-10 pb-4" data-filters>
        <div className="flex items-center gap-2">
          <FilterChips
            fit
            max={4}
            label={t("logs.fLevel")}
            value={level}
            onChange={setLevel}
            options={FILTERS.map((k) => ({ key: k, label: t(`logs.f.${k}` as Key), count: levelCounts.get(k) ?? 0 }))}
          />
          <SearchToggle hotkey value={q} onChange={setQ} placeholder={t("logs.filter")} />
          <FilterPopover count={active.length}>
            <FilterSection label={t("logs.fSource")}>
              <FilterChips
                compact
                label={t("logs.fSource")}
                value={source}
                onChange={setSource}
                options={SOURCES.map((k) => ({ key: k, label: t(`logs.s.${k}` as Key), count: sourceCounts.get(k) ?? 0 }))}
              />
            </FilterSection>
          </FilterPopover>
          {/* What Linker keeps is a setting, not a filter: beside them, on its own. */}
          <label className="ms-auto flex shrink-0 items-center gap-2 text-[12px] text-muted" title={t("logs.keepHint")}>
            <span className="whitespace-nowrap">{t("logs.keep")}</span>
            <select className="field h-8 w-auto py-0 text-[12.5px]" value={kept ?? "info"} onChange={(e) => setKeep(e.target.value)} data-logs-keep>
              {LEVELS.map((l) => (
                <option key={l} value={l}>
                  {t(`logs.f.${l}` as Key)}
                </option>
              ))}
            </select>
          </label>
        </div>
        <ActiveFilters items={active} />
        <FilterSummary
          active={level !== "all" || active.length > 0 || needle !== ""}
          onClear={clear}
          text={t("logs.shown", { n: rows.length, total: all.length })}
        />
      </div>
      <div className="flex min-h-0 flex-1 px-10 pb-10">
        {!lines ? (
          <div className="flex-1">
            <PageLoad shape="rows" error={error} onRetry={() => setRetry((n) => n + 1)} />
          </div>
        ) : rows.length === 0 ? (
          <div className="flex-1">
            <Empty icon={<ScrollText size={28} />} title={all.length ? t("logs.noMatch") : t("logs.empty")}>
              {all.length ? t("req.noMatchHint") : t("logs.emptyHint", { level: levelLabel(kept ?? "info") })}
            </Empty>
          </div>
        ) : (
          <div ref={box} onScroll={onScroll} className="card min-w-0 flex-1 overflow-y-auto overflow-x-hidden py-1 font-mono text-[11.5px] leading-[1.55]" role="log" data-logs>
            {blocks(rows).map((block) => (
              <div key={Math.floor(block[0].id / BLOCK)} style={{ contentVisibility: "auto", containIntrinsicSize: `auto ${block.length * 20}px` }}>
                {block.map((l) => (
                  <Line key={l.id} l={l} label={levelLabel(l.level)} />
                ))}
              </div>
            ))}
          </div>
        )}
      </div>
    </>
  );
}

// blocks groups the lines by their number, not their place in the list: a
// full list drops its oldest line as each new one comes, and blocks by place
// would then rebuild every row.
function blocks(rows: LogEntry[]): LogEntry[][] {
  const out: LogEntry[][] = [];
  let at = -1;
  for (const l of rows) {
    const n = Math.floor(l.id / BLOCK);
    if (n !== at) out.push([]);
    at = n;
    out[out.length - 1].push(l);
  }
  return out;
}

const Line = memo(function Line({ l, label }: { l: LogEntry; label: string }) {
  return (
    <div className="flex gap-2 px-3 py-[1px] hover:bg-fg/[0.03]" data-log-level={l.level}>
      <span className="shrink-0 tabular-nums text-muted">{clock(l.time)}</span>
      <span className={`h-[17px] w-12 shrink-0 rounded px-1 text-center text-[10.5px] leading-[17px] ${tone[l.level] ?? tone.debug}`}>{label}</span>
      <span className="w-12 shrink-0 truncate text-muted">{l.source}</span>
      <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">{l.text}</span>
    </div>
  );
});
