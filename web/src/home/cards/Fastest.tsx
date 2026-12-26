import { useEffect, useRef, useState } from "react";
import { Zap } from "lucide-react";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { placeOf } from "../../region";
import { mainGroup } from "../../simple";
import { Flag } from "../../components/Flag";
import { MiddleCut } from "../../components/MiddleCut";
import { CardHeader } from "../kit";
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
function Fastest(_: CardProps) {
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
      <CardHeader action={t("home.all")} onAction={() => goTo("locations")}>
        {t("home.fastest")}
      </CardHeader>
      <div ref={ref} className="mt-2 min-h-0 flex-1 overflow-hidden">
        {lines.length === 0 && <p className="pt-2 text-[12px] text-muted">{t("home.fastestEmpty")}</p>}
        {lines.map((m) => {
          const p = placeOf(m, lang, regions[m]?.country, regions[m]?.city);
          const active = group?.selected === m;
          return (
            <div key={m} className={`flex h-[42px] w-full items-center gap-3 rounded-lg px-2 ${active ? "bg-soft/20" : ""}`}>
              <Flag code={p.code} size={18} />
              <MiddleCut text={status?.nicknames?.[m] || p.label} className="min-w-0 flex-1 text-[13px]" />
              <span className="shrink-0 text-[11.5px] text-muted">{p.place}</span>
              <span className="w-14 shrink-0 text-right font-mono text-[12px] tabular-nums">{delays[m]?.ms} ms</span>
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
