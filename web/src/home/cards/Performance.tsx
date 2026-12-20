import { useEffect, useState } from "react";
import { Cpu } from "lucide-react";
import { api, type Performance as Perf, type ProcessStats } from "../../api";
import { useT, type T } from "../../i18n";
import { bytes } from "../../format";
import { CardHeader } from "../kit";
import type { CardProps, HomeCardDef } from "../types";

// How often the card asks, and how much history its curve keeps.
const EVERY = 3000;
const KEEP = 100; // 5 minutes

// Kept while the page is away, so the curve goes on where it was.
let last: Perf | undefined;
let history: { at: number; memory: number }[] = [];

function usePerformance() {
  const [data, setData] = useState<Perf | undefined>(last);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    const load = () =>
      api.performance().then(
        (p) => {
          last = p;
          history = [...history, { at: Date.parse(p.at), memory: p.memory }].slice(-KEEP);
          if (live) (setData(p), setFailed(false));
        },
        () => live && setFailed(true),
      );
    load();
    const id = setInterval(() => document.visibilityState !== "hidden" && load(), EVERY);
    return () => {
      live = false;
      clearInterval(id);
    };
  }, []);
  return { data, failed, history };
}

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

// MemoryLine: memory over the last minutes, scaled to its own range so a
// slow climb shows.
function MemoryLine({ points, waiting }: { points: { memory: number }[]; waiting: string }) {
  const W = 240;
  const H = 40;
  if (points.length < 2)
    return (
      <div className="flex items-center text-[10.5px] text-muted" style={{ height: H }}>
        {waiting}
      </div>
    );
  const vals = points.map((p) => p.memory);
  const lo = Math.min(...vals);
  const hi = Math.max(...vals);
  const span = Math.max(hi - lo, hi * 0.05, 1);
  const base = lo - span * 0.15;
  const top = hi + span * 0.15;
  const xy = vals.map((v, i) => `${((i / (KEEP - 1)) * W + (KEEP - vals.length) * (W / (KEEP - 1))).toFixed(1)},${(H - ((v - base) / (top - base)) * H).toFixed(1)}`).join(" ");
  return (
    <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="w-full" style={{ height: H }} aria-hidden>
      <polyline points={xy} fill="none" stroke="rgb(var(--accent))" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

// Performance: the memory and CPU Linker's own processes use, and how
// memory moved over the last few minutes.
function Performance({ size }: CardProps) {
  const { t } = useT();
  const { data, failed, history } = usePerformance();
  const label = (p: ProcessStats) => (p.role === "helper" ? t("homecard.performance.helper") : t("homecard.performance.app"));
  const cpu = data?.processes.reduce<number | undefined>((sum, p) => (p.cpu_percent === undefined ? sum : (sum ?? 0) + p.cpu_percent), undefined);
  const self = data?.processes.find((p) => p.role === "linker");
  const vals = history.map((h) => h.memory);
  const wide = size !== "third";
  return (
    <>
      <CardHeader icon={<Cpu size={13} />}>{t("homecard.performance")}</CardHeader>
      {!data ? (
        <p className="mt-2.5 text-[12px] text-muted">{failed ? t("homecard.performance.unavailable") : t("homecard.performance.loading")}</p>
      ) : (
        <>
          <div className="mt-2 flex items-baseline gap-4">
            <div title={self?.memory_source === "go" ? t("homecard.performance.goOnly") : t("homecard.performance.memoryHint")}>
              <div className="font-mono text-[20px] font-semibold tabular-nums">{bytes(data.memory)}</div>
              <div className="text-[11px] text-muted">{t("homecard.performance.memory")}</div>
            </div>
            <div>
              <div className="font-mono text-[20px] font-semibold tabular-nums">{cpu === undefined ? "—" : `${cpu.toFixed(1)}%`}</div>
              <div className="text-[11px] text-muted" title={t("homecard.performance.cpuHint")}>
                {t("homecard.performance.cpu")}
              </div>
            </div>
          </div>
          <div className="mt-2">
            <MemoryLine points={history} waiting={t("homecard.performance.collecting")} />
            {vals.length > 1 && (
              <div className="text-[10.5px] tabular-nums text-muted">
                {t("homecard.performance.range", { min: bytes(Math.min(...vals)), max: bytes(Math.max(...vals)) })}
              </div>
            )}
          </div>
          <div className="mt-2 space-y-0.5 text-[11.5px] text-muted">
            {data.processes.map((p) => (
              <div key={p.role} className="flex items-baseline justify-between gap-2">
                <span className="truncate">{label(p)}</span>
                <span className="shrink-0 tabular-nums text-fg">
                  {p.unreported ? t("homecard.performance.updateHelper") : `${bytes(p.memory ?? 0)}${p.cpu_percent !== undefined ? ` · ${p.cpu_percent.toFixed(1)}%` : ""}`}
                </span>
              </div>
            ))}
            {self && (
              <div className="truncate pt-0.5 text-[10.5px]">
                {[uptime(self.started, t), wide && self.go_heap ? t("homecard.performance.heap", { heap: bytes(self.go_heap) }) : "", wide && self.goroutines ? t("homecard.performance.goroutines", { n: self.goroutines }) : ""]
                  .filter(Boolean)
                  .join(" · ")}
              </div>
            )}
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
