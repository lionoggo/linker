import { Gauge } from "lucide-react";
import { goTo } from "../../state";
import { useT } from "../../i18n";
import { PlanBar, urgent } from "../../components/SubPlan";
import { useCardEmpty, useSubscriptions } from "../kit";
import type { CardProps, HomeCardDef } from "../types";

// Plan: the subscription plan closest to running out (data or days).
// Nothing to show without a subscription that reports its plan.
function Plan(_: CardProps) {
  const { t } = useT();
  const plan = urgent(useSubscriptions());
  useCardEmpty(!plan?.usage);
  if (!plan?.usage) return null;
  return (
    <button onClick={() => goTo("locations:nodes")} className="block w-full rounded-lg px-1 text-left transition-colors hover:bg-fg/[0.03]" title={plan.name}>
      <div className="text-[12px] text-muted">{t("plan.of", { name: plan.name })}</div>
      <PlanBar usage={plan.usage} compact />
    </button>
  );
}

export const planCard: HomeCardDef = {
  id: "plan",
  title: "homecard.plan",
  summary: "homecard.plan.summary",
  icon: Gauge,
  sizes: ["full", "twoThirds", "third"],
  frameClass: "px-4 py-3",
  Component: Plan,
};
