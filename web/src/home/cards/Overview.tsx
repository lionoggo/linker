import { LayoutGrid } from "lucide-react";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { mainGroup } from "../../simple";
import { CardTitle, useSubscriptions } from "../kit";
import { StatusChips } from "../StatusChips";
import type { CardProps, HomeCardDef } from "../types";

// lineCountries counts the main group's lines by measured exit country;
// lines not measured yet and lines whose check failed are counted apart.
export function useLineCountries() {
  const { status, regions } = useApp();
  const group = mainGroup(status);
  const nodes = (group?.members ?? []).filter((m) => m !== "DIRECT" && m !== "REJECT" && !status?.groups?.some((g) => g.name === m));
  const counts = new Map<string, number>();
  let unknown = 0;
  let dead = 0;
  for (const n of nodes) {
    const c = regions[n]?.country?.toUpperCase();
    if (c) counts.set(c, (counts.get(c) ?? 0) + 1);
    else if (regions[n]?.error) dead++;
    else unknown++;
  }
  return { nodes, countries: [...counts.entries()].sort((a, b) => b[1] - a[1]), unknown, dead };
}

// Overview: subscriptions, lines, countries, active requests and the
// settings that change how traffic flows, at a glance.
function Overview({ size }: CardProps) {
  const { status, traffic } = useApp();
  const { t } = useT();
  const subs = useSubscriptions();
  const { nodes, countries } = useLineCountries();
  const tiles = [
    { label: t("home.stat.subs", { n: subs?.length ?? "—" }), value: subs?.length ?? "—", page: "locations:nodes" },
    { label: t("home.stat.nodes", { n: status?.nodes ?? nodes.length }), value: status?.nodes ?? nodes.length, page: "locations" },
    { label: t("home.stat.countries", { n: countries.length }), value: countries.length, page: "locations" },
    { label: t("home.stat.requests"), value: traffic?.connections ?? "—", page: "requests" },
  ];
  // Four in a row on a full-width card, two by two when narrower, one
  // under another where two would not fit their names; there the name is
  // beside the number.
  return (
    <>
      <CardTitle icon={<LayoutGrid size={13} />}>{t("homecard.overview")}</CardTitle>
      <div className="[container-type:inline-size]">
        <div className={`grid gap-2 ${size === "full" ? "grid-cols-4" : "grid-cols-2"} [@container(max-width:200px)]:grid-cols-1 [@container(max-width:200px)]:gap-1`}>
          {tiles.map((x) => (
            <button key={x.label} onClick={() => goTo(x.page)} className="flex min-w-0 flex-col items-start rounded-lg bg-fg/[0.035] px-2 py-1 text-left transition-colors hover:bg-fg/[0.06] [@container(max-width:200px)]:flex-row [@container(max-width:200px)]:items-baseline [@container(max-width:200px)]:gap-2 [@container(max-width:200px)]:py-0.5">
              <span className="font-mono text-[18px] font-semibold tabular-nums [@container(max-width:200px)]:text-[14px]">{x.value}</span>
              <span className="min-w-0 break-words text-[12px] leading-tight text-muted">{x.label}</span>
            </button>
          ))}
        </div>
      </div>
      <div className="mt-2 text-[11px] text-muted">
        <StatusChips />
      </div>
    </>
  );
}

export const overviewCard: HomeCardDef = {
  id: "overview",
  title: "homecard.overview",
  summary: "homecard.overview.summary",
  icon: LayoutGrid,
  sizes: ["full", "twoThirds", "third"],
  Component: Overview,
};
