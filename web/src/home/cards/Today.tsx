import { ChartColumn } from "lucide-react";
import { goTo } from "../../state";
import { useT } from "../../i18n";
import { bytes } from "../../format";
import { CardTitle, useTodayByApp } from "../kit";
import type { CardProps, HomeCardDef } from "../types";

// Today: how much data was used, and the three apps that used most of it.
function Today(_: CardProps) {
  const { t } = useT();
  const series = useTodayByApp();
  const apps = (series?.items ?? []).filter((x) => !x.other).slice(0, 3);
  return (
    <>
      <CardTitle icon={<ChartColumn size={13} />} action={t("home.usageLink")} onAction={() => goTo("stats")}>
        {t("homecard.today")}
      </CardTitle>
      <div className="text-[18px] font-semibold tabular-nums" data-today-total>
        {series ? bytes(series.up + series.down) : "—"}
      </div>
      <ul className="mt-1 flex flex-1 flex-col justify-around">
        {apps.map((x) => (
          <li key={x.name} className="flex items-baseline justify-between gap-2 border-t border-line pt-0.5 text-[12px] leading-[20px]">
            <span className="min-w-0 break-words">{x.label || x.name}</span>
            <span className="shrink-0 font-mono text-[11px] tabular-nums text-muted">{bytes(x.up + x.down)}</span>
          </li>
        ))}
      </ul>
    </>
  );
}

export const todayCard: HomeCardDef = {
  id: "today",
  title: "homecard.today",
  summary: "homecard.today.summary",
  icon: ChartColumn,
  sizes: ["third", "full"],
  frameClass: "px-3.5 py-3",
  Component: Today,
};
