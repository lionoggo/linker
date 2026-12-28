import { useEffect, useRef, useState } from "react";
import { Zap } from "lucide-react";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { placeOf } from "../../region";
import { mainGroup } from "../../simple";
import { Flag } from "../../components/Flag";
import { MiddleCut } from "../../components/MiddleCut";
import { CardTitle } from "../kit";
import type { CardProps, HomeCardDef } from "../types";

// useFit counts how many rows of rowHeight fit in the element.
function useFit(rowHeight: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [n, setN] = useState(4);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setN(Math.max(1, Math.floor(el.clientHeight / rowHeight))));
    ro.observe(el);
    return () => ro.disconnect();
  }, [rowHeight]);
  return [ref, n] as const;
}

// Fastest: the quickest lines right now, as many as fit. Display only:
// switching lives on the Lines page, so a stray click here cannot change
// the line.
function Fastest({ size }: CardProps) {
  // A narrow card has no room for the place and the delay beside the
  // name: they go under it.
  const narrow = size === "third";
  const { status, delays, regions } = useApp();
  const { t, lang } = useT();
  const [ref, fit] = useFit(42);
  const group = mainGroup(status);
  const lines = (group?.members ?? [])
    .filter((m) => delays[m]?.ms && !delays[m]?.error)
    .sort((a, b) => (delays[a]?.ms ?? 0) - (delays[b]?.ms ?? 0))
    .slice(0, fit);
  return (
    <>
      <CardTitle icon={<Zap size={13} />} action={t("home.all")} onAction={() => goTo("locations")}>
        {t("home.fastest")}
      </CardTitle>
      <div ref={ref} className="min-h-0 flex-1 overflow-hidden">
        {lines.length === 0 && <p className="pt-2 text-[12px] text-muted">{t("home.fastestEmpty")}</p>}
        {lines.map((m) => {
          const p = placeOf(m, lang, regions[m]?.country, regions[m]?.city);
          const active = group?.selected === m;
          return (
            <div key={m} className={`flex h-[42px] w-full items-center gap-3 rounded-lg px-2 ${active ? "bg-soft/20" : ""}`}>
              <Flag code={p.code} size={18} />
              <div className={`flex min-w-0 flex-1 ${narrow ? "flex-col" : "items-center gap-3"}`}>
                <MiddleCut text={status?.nicknames?.[m] || p.label} className={`min-w-0 text-[13px] leading-tight ${narrow ? "" : "flex-1"}`} />
                <div className={`flex shrink-0 items-center gap-3 ${narrow ? "justify-between gap-2" : ""}`}>
                  <span className="text-[11px] text-muted">{p.place}</span>
                  <span className="w-14 text-right font-mono text-[12px] tabular-nums">{delays[m]?.ms} ms</span>
                </div>
              </div>
            </div>
          );
        })}
      </div>
    </>
  );
}

export const fastestCard: HomeCardDef = {
  id: "fastest",
  title: "homecard.fastest",
  summary: "homecard.fastest.summary",
  icon: Zap,
  sizes: ["full", "twoThirds", "third"],
  fill: true,
  Component: Fastest,
};
