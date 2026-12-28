import { Globe2 } from "lucide-react";
import { goTo } from "../../state";
import { useT } from "../../i18n";
import { placeOf } from "../../region";
import { Flag } from "../../components/Flag";
import { CardTitle, useCardEmpty } from "../kit";
import { useLineCountries } from "./Overview";
import type { CardProps, HomeCardDef } from "../types";

// Countries: where the lines come out, most lines first. Nothing to show
// before any line was located.
function Countries({ size }: CardProps) {
  const { t, lang } = useT();
  const { countries, unknown, dead } = useLineCountries();
  useCardEmpty(countries.length === 0);
  if (countries.length === 0) return null;
  const shown = countries.slice(0, size === "full" ? 8 : size === "twoThirds" ? 5 : 2);
  return (
    <>
    <CardTitle icon={<Globe2 size={13} />}>{t("homecard.countries")}</CardTitle>
    <div className="flex flex-wrap items-center gap-1.5">
      {shown.map(([code, n]) => (
        <button key={code} onClick={() => goTo("locations")} className="flex items-center gap-1.5 rounded-full bg-fg/[0.04] py-1 pl-2 pr-2.5 text-[12px] transition-colors hover:bg-fg/[0.07]">
          <Flag code={code} size={14} />
          <span>{placeOf(code, lang, code).place}</span>
          <span className="tabular-nums text-muted">{n}</span>
        </button>
      ))}
      {countries.length > shown.length && <span className="px-1 text-[12px] text-muted">+{countries.length - shown.length}</span>}
      {dead > 0 && (
        <button className="px-1 text-[12px] text-muted hover:text-fg" onClick={() => goTo("locations")}>
          {t("home.stat.dead", { n: dead })}
        </button>
      )}
      {unknown > 0 && <span className="px-1 text-[12px] text-muted">{t("home.stat.unknown", { n: unknown })}</span>}
    </div>
    </>
  );
}

export const countriesCard: HomeCardDef = {
  id: "countries",
  title: "homecard.countries",
  summary: "homecard.countries.summary",
  icon: Globe2,
  sizes: ["full", "twoThirds", "third"],
  Component: Countries,
};
