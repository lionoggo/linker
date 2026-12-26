import { useEffect, useState } from "react";
import { BarChart3, X } from "lucide-react";
import { api, type UsageBy, type UsageDay, type UsagePoint, type UsageRange, type UsageSeries, type UsageSeriesItem } from "../api";
import { useT } from "../i18n";
import { bytes } from "../format";
import { Empty, PageHeader, PageLoad, Segmented, usePoll } from "../components/ui";

const total = (x: { up: number; down: number }) => x.up + x.down;

// localDate formats a day offset from today (local) as 2006-01-02.
function localDate(offset = 0): string {
  const d = new Date();
  const x = new Date(d.getFullYear(), d.getMonth(), d.getDate() + offset);
  return `${x.getFullYear()}-${String(x.getMonth() + 1).padStart(2, "0")}-${String(x.getDate()).padStart(2, "0")}`;
}

// bucketLabel: 2006-01-02T15 -> 15:00, 2006-01-02 -> 01-02.
const bucketLabel = (b: string) => (b.includes("T") ? `${b.slice(11, 13)}:00` : b.slice(5));

const lastMonth = () => api.stats(31);

export default function Stats() {
  const { t } = useT();
  const [range, setRange] = useState<UsageRange>("7d");
  const [by, setBy] = useState<UsageBy>("app");
  const [picked, setPicked] = useState<string>();
  // Days (for the tiles) and months; the series follows range and dimension.
  const usage = usePoll(lastMonth, 30000);
  const series = usePoll(() => api.statsSeries(by, range), 30000, false, api.statsSeries);
  const reloadSeries = series.reload;
  useEffect(() => {
    setPicked(undefined);
    reloadSeries();
  }, [by, range, reloadSeries]);

  const data = usage.data;
  const days = data?.days ?? [];
  const n = range === "today" ? 1 : range === "7d" ? 7 : 30;
  const since = localDate(1 - n);
  const inRange = days
    .filter((d) => d.date >= since)
    .reduce((a, d) => ({ up: a.up + d.up, down: a.down + d.down }), {
      up: 0,
      down: 0,
    });
  const zero = { up: 0, down: 0 };
  const today = days.find((d) => d.date === localDate()) ?? zero;
  const yesterday = days.find((d) => d.date === localDate(-1)) ?? zero;
  const month = data?.months[data.months.length - 1] ?? zero;
  const s = series.data;
  // A slower answer for the previous choice is shown dimmed until the new one comes.
  const fresh = s?.by === by && s?.range === range;

  return (
    <>
      <PageHeader title={t("stats.title")} subtitle={t("stats.subtitle")}>
        <Segmented<UsageRange>
          value={range}
          onChange={setRange}
          options={[
            { value: "today", label: t("stats.today") },
            { value: "7d", label: t("stats.days", { n: 7 }) },
            { value: "30d", label: t("stats.days", { n: 30 }) },
          ]}
        />
      </PageHeader>
      <div className="flex-1 space-y-4 overflow-y-auto px-10 pb-10">
        {!data ? (
          <PageLoad shape="tiles" error={usage.error} onRetry={usage.reload} />
        ) : data.months.length === 0 ? (
          <Empty icon={<BarChart3 size={28} />} title={t("stats.empty")}>
            {t("stats.emptyHint")}
          </Empty>
        ) : (
          <>
            <div className="grid grid-cols-3 gap-3.5">
              <Tile label={range === "today" ? t("stats.today") : t("stats.inRange", { n })} v={inRange} />
              <Tile label={range === "today" ? t("stats.yesterday") : t("stats.today")} v={range === "today" ? yesterday : today} />
              <Tile label={t("stats.thisMonth")} v={month} />
            </div>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <Segmented<UsageBy>
                value={by}
                onChange={setBy}
                options={[
                  { value: "app", label: t("stats.byApp") },
                  { value: "line", label: t("stats.byLine") },
                  { value: "device", label: t("stats.byDevice") },
                ]}
              />
              {s && fresh && s.items.length > 0 && <span className="text-[12px] text-muted">{t("stats.pickHint")}</span>}
            </div>
            {!s ? (
              <PageLoad error={series.error} onRetry={series.reload} />
            ) : (
              <div className={`space-y-4 transition-opacity ${fresh ? "" : "opacity-60"}`}>
                <SeriesView s={s} picked={picked} onPick={setPicked} />
              </div>
            )}
            <Months months={data.months} />
          </>
        )}
      </div>
    </>
  );
}

function SeriesView({ s, picked, onPick }: { s: UsageSeries; picked?: string; onPick: (name?: string) => void }) {
  const { t } = useT();
  const item = s.items.find((it) => it.name === picked);
  if (s.items.length === 0)
    return (
      <div className="card px-4 py-8 text-center text-[13px] text-muted">
        {s.by === "device" ? (
          <>
            <div className="font-medium text-fg">{t("stats.noDevices")}</div>
            <div className="mt-1">{t("stats.noDevicesHint")}</div>
          </>
        ) : (
          t("stats.none")
        )}
      </div>
    );
  const title = item ? itemName(item, t("stats.other")) : s.by === "device" ? t("stats.allDevices") : t("stats.all");
  return (
    <>
      <Chart
        title={title}
        sub={s.range === "today" ? t("stats.perHour") : t("stats.perDay")}
        buckets={s.buckets}
        points={item ? item.series : s.total}
        onClear={item ? () => onPick(undefined) : undefined}
      />
      <Ranking s={s} picked={picked} onPick={onPick} />
    </>
  );
}

// itemName is how the page names an app, line or device: a device by its
// name on the Devices page, else its address; the rest as one "Other".
function itemName(it: UsageSeriesItem, other: string) {
  return it.other ? other : it.label || it.name;
}

function Tile({ label, v }: { label: string; v: { up: number; down: number } }) {
  const { t } = useT();
  return (
    <div className="card p-4">
      <div className="text-[12px] text-muted">{label}</div>
      <div className="mt-1.5 font-mono text-[22px] font-semibold tabular-nums">{bytes(total(v))}</div>
      <div className="mt-0.5 font-mono text-[11px] tabular-nums text-muted">
        <span className="whitespace-nowrap">↓ {bytes(v.down)}</span> · <span className="whitespace-nowrap">↑ {bytes(v.up)}</span>
        <span className="sr-only"> {t("stats.downUp")}</span>
      </div>
    </div>
  );
}

// Chart: one bar per hour or day, download (accent) under upload (neutral
// grey), with a 2px gap between them; hover shows the bucket's numbers.
function Chart({ title, sub, buckets, points, onClear }: { title: string; sub: string; buckets: string[]; points: UsagePoint[]; onClear?: () => void }) {
  const { t } = useT();
  const [hover, setHover] = useState<number>();
  const max = Math.max(1, ...points.map(total));
  const H = 140;
  const h = hover !== undefined ? points[hover] : undefined;
  const hourly = buckets[0]?.includes("T");
  const at = (i: number) => (hourly ? `${bucketLabel(buckets[i])}–${String((Number(buckets[i].slice(11, 13)) + 1) % 24).padStart(2, "0")}:00` : buckets[i]);
  return (
    <div className="card p-4" data-chart>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-x-4 gap-y-1 text-[12px]">
        <span className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium" data-chart-title>
            {title}
          </span>
          <span className="shrink-0 text-muted">· {sub}</span>
          {onClear && (
            <button className="flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-accent2 hover:bg-fg/[0.06]" onClick={onClear}>
              <X size={12} />
              {t("stats.showAll")}
            </button>
          )}
        </span>
        <span className="flex items-center gap-3 text-muted">
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-sm bg-accent" />
            {t("ov.download")}
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-sm bg-fg/30" />
            {t("ov.upload")}
          </span>
        </span>
      </div>
      {/* Time runs left to right in every language, like the curves. */}
      <div className="relative">
        <div className="flex items-end gap-[2px]" style={{ height: H }} onMouseLeave={() => setHover(undefined)}>
          {points.map((r, i) => {
            const dh = (r.down / max) * H;
            const uh = (r.up / max) * H;
            return (
              <div
                key={buckets[i]}
                className="flex h-full min-w-0 flex-1 flex-col justify-end"
                onMouseEnter={() => setHover(i)}
                aria-label={`${at(i)}: ${bytes(total(r))}`}
              >
                <div className={`flex flex-col justify-end gap-[2px] ${hover === i ? "opacity-100" : hover === undefined ? "opacity-90" : "opacity-50"}`}>
                  {uh >= 1 && <div className="rounded-t-[3px] bg-fg/30" style={{ height: uh }} />}
                  {dh >= 1 && <div className={`bg-accent ${uh >= 1 ? "" : "rounded-t-[3px]"}`} style={{ height: dh }} />}
                </div>
              </div>
            );
          })}
        </div>
        {h && (
          <div
            data-chart-note
            className="floating pointer-events-none absolute top-0 z-10 whitespace-nowrap rounded-lg px-3 py-2 text-[12px]"
            style={
              hover! < points.length / 2
                ? { left: `${((hover! + 1) / points.length) * 100}%` }
                : {
                    right: `${((points.length - hover!) / points.length) * 100}%`,
                  }
            }
          >
            <div className="font-medium">{at(hover!)}</div>
            <div className="font-mono tabular-nums text-muted">
              ↓ {bytes(h.down)} · ↑ {bytes(h.up)}
            </div>
          </div>
        )}
      </div>
      <div className="mt-1.5 flex justify-between border-t border-line pt-1.5 font-mono text-[10.5px] text-muted">
        {hourly ? (
          <>
            <span>00:00</span>
            <span>06:00</span>
            <span>12:00</span>
            <span>18:00</span>
            <span>23:00</span>
          </>
        ) : (
          <>
            <span>{bucketLabel(buckets[0])}</span>
            <span>{bucketLabel(buckets[buckets.length - 1])}</span>
          </>
        )}
      </div>
    </div>
  );
}

// Ranking lists the items largest first ("Other" last): name, a small
// curve, share of the total and bytes. Clicking one shows it in the chart.
function Ranking({ s, picked, onPick }: { s: UsageSeries; picked?: string; onPick: (name?: string) => void }) {
  const { t } = useT();
  const all = Math.max(1, total(s));
  const top = Math.max(1, ...s.items.map(total));
  // Today's curves stop at the current hour rather than falling to zero.
  const d = new Date();
  const hourNow = `${localDate()}T${String(d.getHours()).padStart(2, "0")}`;
  const upTo = s.range === "today" && s.buckets.includes(hourNow) ? s.buckets.indexOf(hourNow) + 1 : s.buckets.length;
  return (
    <ul className="card p-2" aria-label={t("stats.ranking")}>
      {s.items.map((it) => {
        const on = it.name === picked;
        const share = (total(it) / all) * 100;
        const name = itemName(it, t("stats.other"));
        return (
          <li key={it.name}>
            <button
              aria-pressed={on}
              data-item={it.name}
              title={`↓ ${bytes(it.down)} · ↑ ${bytes(it.up)}`}
              onClick={() => onPick(on ? undefined : it.name)}
              className={`grid w-full grid-cols-[minmax(0,1fr)_96px_minmax(64px,140px)_72px] items-center gap-4 rounded-lg px-2.5 py-2 text-start max-[960px]:grid-cols-[minmax(0,1fr)_72px_minmax(48px,96px)_68px] max-[960px]:gap-3 ${
                on ? "bg-accent/[0.12]" : "hover:bg-fg/[0.04]"
              }`}
            >
              <span className="min-w-0">
                <span dir="auto" className={`block truncate text-[13px] ${it.other ? "text-muted" : ""}`}>{name}</span>
                {s.by === "device" && it.label && <span className="block truncate font-mono text-[11px] text-muted">{it.name}</span>}
              </span>
              <Spark points={it.series.slice(0, upTo)} />
              <span className="flex items-center gap-2">
                <span className="h-1 min-w-0 flex-1 rounded-full bg-fg/[0.06]">
                  <span
                    className={`block h-1 rounded-full ${it.other ? "bg-fg/30" : "bg-accent"}`}
                    style={{
                      width: `${Math.max(1, (total(it) / top) * 100)}%`,
                    }}
                  />
                </span>
                <span className="w-9 shrink-0 text-end font-mono text-[11px] tabular-nums text-muted">{share < 1 ? "<1" : Math.round(share)}%</span>
              </span>
              <span className="text-end font-mono text-[12px] tabular-nums">{bytes(total(it))}</span>
            </button>
          </li>
        );
      })}
    </ul>
  );
}

// Spark is a small line of an item's usage per bucket.
function Spark({ points }: { points: UsagePoint[] }) {
  const W = 96;
  const H = 22;
  const max = Math.max(1, ...points.map(total));
  const step = points.length > 1 ? W / (points.length - 1) : W;
  const d = points.map((p, i) => `${i ? "L" : "M"}${(i * step).toFixed(1)},${(H - 1 - (total(p) / max) * (H - 2)).toFixed(1)}`).join(" ");
  return (
    <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="h-[22px] w-full text-accent" aria-hidden>
      <path d={`${d} L${W},${H} L0,${H} Z`} className="fill-current opacity-15" />
      <path d={d} fill="none" stroke="currentColor" strokeWidth={1.5} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  );
}

function Months({ months }: { months: UsageDay[] }) {
  const { t } = useT();
  return (
    <div className="card overflow-hidden">
      <div className="px-4 pb-1 pt-4 text-[12px] font-medium">{t("stats.perMonth")}</div>
      <table className="w-full text-[13px]">
        <thead>
          <tr className="border-b border-line text-start">
            <th className="label px-4 py-2">{t("stats.month")}</th>
            <th className="label px-2 py-2 text-end">{t("ov.download")}</th>
            <th className="label px-2 py-2 text-end">{t("ov.upload")}</th>
            <th className="label px-4 py-2 text-end">{t("stats.total")}</th>
          </tr>
        </thead>
        <tbody>
          {[...months].reverse().map((m) => (
            <tr key={m.date} className="border-b border-line/60 last:border-0">
              <td className="px-4 py-1.5 font-mono">{m.date}</td>
              <td className="px-2 py-1.5 text-end font-mono tabular-nums text-muted">{bytes(m.down)}</td>
              <td className="px-2 py-1.5 text-end font-mono tabular-nums text-muted">{bytes(m.up)}</td>
              <td className="px-4 py-1.5 text-end font-mono font-medium tabular-nums">{bytes(total(m))}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
