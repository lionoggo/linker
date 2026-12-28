import { useEffect, useRef, useState } from "react";
import { ChevronDown, Cpu, TriangleAlert } from "lucide-react";
import { api, type CoreStart, type Performance as Perf, type ProcessStats } from "../../api";
import { useT, type T } from "../../i18n";
import { bytes } from "../../format";
import { ago } from "../../components/ui";
import { CardTitle } from "../kit";
import { Popover } from "../Popover";
import type { CardProps, HomeCardDef } from "../types";

// How often the card asks; the hour of memory (sampled by Linker every
// 10 seconds) comes with every HISTORY_EVERY-th answer.
const EVERY = 3000;
const HISTORY_EVERY = 4;

// Kept while the page is away, so the card shows at once when it is back.
let last: Perf | undefined;
let lastHistory: { at: string; memory: number }[] = [];

// paused: the page is being arranged; the card shows what it last had.
function usePerformance(paused: boolean) {
  const [data, setData] = useState<Perf | undefined>(last);
  const [history, setHistory] = useState(lastHistory);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (paused) return;
    let live = true;
    let n = 0;
    const load = () => {
      const withHistory = n++ % HISTORY_EVERY === 0;
      api.performance(withHistory).then(
        (p) => {
          last = p;
          if (withHistory) lastHistory = p.history ?? [];
          if (live) (setData(p), setFailed(false), withHistory && setHistory(lastHistory));
        },
        () => live && setFailed(true),
      );
    };
    load();
    const id = setInterval(() => document.visibilityState !== "hidden" && load(), EVERY);
    return () => {
      live = false;
      clearInterval(id);
    };
  }, [paused]);
  return { data, failed, history };
}

// took: "850 ms", "1.2 s".
const took = (ms: number, t: T) => (ms < 1000 ? t("homecard.performance.ms", { n: ms }) : t("homecard.performance.seconds", { s: (ms / 1000).toFixed(1) }));

// uptime: "3 d 4 h", "5 h 12 min", "8 min".
function uptime(started: string | undefined, t: T): string {
  if (!started) return "";
  const min = Math.max(0, Math.floor((Date.now() - Date.parse(started)) / 60000));
  const d = Math.floor(min / 1440);
  const h = Math.floor((min % 1440) / 60);
  if (d) return t("homecard.performance.upDays", { d, h });
  if (h) return t("homecard.performance.upHours", { h, m: min % 60 });
  return t("homecard.performance.upMinutes", { m: min });
}

// Details: how long Linker has run and how long the core's latest starts
// took, a click away. A failed latest start turns the button red.
function Details({ up, starts, wide, editing }: { up: string; starts?: CoreStart[]; wide: boolean; editing: boolean }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const lastStart = starts?.[starts.length - 1];
  const ok = (starts ?? []).filter((c) => !c.failed);
  return (
    <div className="relative mt-1.5">
      <button ref={trigger} className={`flex items-center gap-1 text-[11px] hover:underline ${lastStart?.failed ? "text-bad" : "text-muted"}`} aria-expanded={open} aria-haspopup="dialog" title={starts && t("homecard.performance.restartsHint")} onClick={() => setOpen(!open)} data-perf-details>
        {t(starts ? "homecard.performance.restarts" : "homecard.performance.app")}
        <ChevronDown size={12} className={open ? "rotate-180" : ""} aria-hidden />
      </button>
      {open && !editing && (
        <Popover label={t("homecard.performance.restarts")} trigger={trigger} onClose={() => setOpen(false)} className={wide ? "right-0 w-[240px]" : "inset-x-0"}>
          {up && <div className="leading-[20px] tabular-nums">{up}</div>}
          {starts && (
            <>
              {!lastStart ? (
                <div className="mt-1 text-muted">{t("homecard.performance.noStarts")}</div>
              ) : (
                <div className={`mt-1 tabular-nums ${lastStart.failed ? "text-bad" : ""}`}>
                  {lastStart.failed
                    ? t("homecard.performance.lastFailed", { ago: ago(lastStart.at, t) })
                    : t("homecard.performance.lastStart", { took: took(lastStart.took_ms, t), ago: ago(lastStart.at, t) })}
                  {lastStart.enhanced && <span className="text-muted"> · {t("homecard.performance.enhanced")}</span>}
                </div>
              )}
              {ok.length > 1 && (
                <div className="text-[11px] tabular-nums text-muted">
                  {t("homecard.performance.startStats", {
                    n: ok.length,
                    avg: took(Math.round(ok.reduce((a, c) => a + c.took_ms, 0) / ok.length), t),
                    max: took(Math.max(...ok.map((c) => c.took_ms)), t),
                  })}
                </div>
              )}
            </>
          )}
        </Popover>
      )}
    </div>
  );
}

// MemoryLine: memory over the last hour, scaled to its own range so a
// slow climb shows. Time runs left to right over what there is (5 minutes
// at least, an hour at most), so a gap where Linker was not running shows
// as one.
function MemoryLine({ points, waiting, warn }: { points: { at: string; memory: number }[]; waiting: string; warn: boolean }) {
  const W = 240;
  const H = 32;

  if (points.length < 2)
    return (
      <div className="flex items-center text-[10.5px] text-muted" style={{ height: H }}>
        {waiting}
      </div>
    );
  const end = Date.parse(points[points.length - 1].at);
  const across = Math.min(Math.max(end - Date.parse(points[0].at), 300_000), 3600_000);
  const vals = points.map((p) => p.memory);
  const lo = Math.min(...vals);
  const hi = Math.max(...vals);
  const span = Math.max(hi - lo, hi * 0.05, 1);
  const base = lo - span * 0.15;
  const top = hi + span * 0.15;
  const xy = points
    .map((p) => `${(W - ((end - Date.parse(p.at)) / across) * W).toFixed(1)},${(H - ((p.memory - base) / (top - base)) * H).toFixed(1)}`)
    .join(" ");
  return (
    <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="w-full" style={{ height: H }} aria-hidden>
      <polyline points={xy} fill="none" stroke={warn ? "rgb(var(--warn))" : "rgb(var(--accent))"} strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

// Performance: the memory and CPU Linker's own processes use, and how
// memory moved over the last few minutes.
function Performance({ size, editing }: CardProps) {
  const { t } = useT();
  const { data, failed, history } = usePerformance(editing);
  const label = (p: ProcessStats) => (p.role === "helper" ? t("homecard.performance.helper") : t("homecard.performance.app"));
  const cpu = data?.processes.reduce<number | undefined>((sum, p) => (p.cpu_percent === undefined ? sum : (sum ?? 0) + p.cpu_percent), undefined);
  const self = data?.processes.find((p) => p.role === "linker");
  const vals = history.map((h) => h.memory);
  // A wider card puts the process split beside the numbers and the chart.
  const wide = size !== "third";
  const alert = data?.alert;
  return (
    <>
      <CardTitle icon={<Cpu size={13} />}>{t("homecard.performance")}</CardTitle>
      {!data ? (
        <p className="text-[12px] text-muted">{failed ? t("homecard.performance.unavailable") : t("homecard.performance.loading")}</p>
      ) : (
        <>
          {alert && (
            <div role="status" data-perf-alert={alert.kind} className="mb-2 flex items-start gap-1.5 rounded-md bg-warn/10 px-2 py-1.5 text-[11px] leading-snug text-warn">
              <TriangleAlert size={13} className="mt-px shrink-0" aria-hidden />
              <span>{alert.kind === "high" ? t("homecard.performance.alert.high") : t("homecard.performance.alert.growing", { from: bytes(alert.from ?? 0) })}</span>
            </div>
          )}
          <div className={wide ? "grid grid-cols-2 items-start gap-x-4" : ""}>
            <div className="min-w-0">
              <div className="flex flex-wrap items-baseline gap-x-4">
                <div title={self?.memory_source === "go" ? t("homecard.performance.goOnly") : t("homecard.performance.memoryHint")}>
                  <div className={`font-mono text-[18px] font-semibold tabular-nums ${alert ? "text-warn" : ""}`}>{bytes(data.memory)}</div>
                  <div className="text-[11px] text-muted">{t("homecard.performance.memory")}</div>
                </div>
                <div>
                  <div className="font-mono text-[18px] font-semibold tabular-nums">{cpu === undefined ? "—" : `${cpu.toFixed(1)}%`}</div>
                  <div className="text-[11px] text-muted" title={t("homecard.performance.cpuHint")}>
                    {t("homecard.performance.cpu")}
                  </div>
                </div>
              </div>
              <div className="mt-1.5">
                <MemoryLine points={history} waiting={t("homecard.performance.collecting")} warn={!!alert} />
                {vals.length > 1 && (
                  <div className="text-[10px] tabular-nums text-muted">
                    {t("homecard.performance.range", { min: bytes(Math.min(...vals)), max: bytes(Math.max(...vals)) })}
                  </div>
                )}
              </div>
            </div>
            <div className={`min-w-0 ${wide ? "" : "mt-1.5"}`}>
              <div className="space-y-0.5 text-[11px] text-muted" data-perf-processes>
                {data.processes.map((p) => (
                  <div key={p.role} className="flex flex-wrap items-baseline justify-between gap-x-2">
                    <span className="min-w-0">{label(p)}</span>
                    <span className="ml-auto tabular-nums text-fg">
                      {p.unreported ? t("homecard.performance.updateHelper") : `${bytes(p.memory ?? 0)}${p.cpu_percent !== undefined ? ` · ${p.cpu_percent.toFixed(1)}%` : ""}`}
                    </span>
                  </div>
                ))}
              </div>
              {(self || data.core_starts) && <Details up={uptime(self?.started, t)} starts={data.core_starts} wide={wide} editing={editing} />}
            </div>
          </div>
        </>
      )}
    </>
  );
}

export const performanceCard: HomeCardDef = {
  id: "performance",
  title: "homecard.performance",
  summary: "homecard.performance.summary",
  icon: Cpu,
  sizes: ["third", "twoThirds", "full"],
  Component: Performance,
};
