import { useRef, useState } from "react";
import { Gauge } from "lucide-react";
import type { Subscription } from "../../api";
import { goTo } from "../../state";
import { useT } from "../../i18n";
import { bytes } from "../../format";
import { ago } from "../../components/ui";
import { byUrgency } from "../../components/SubPlan";
import { CardTitle, useCardEmpty, useSubscriptions } from "../kit";
import { Popover } from "../Popover";
import type { CardProps, HomeCardDef } from "../types";

// Plan: what is left on up to three subscriptions, the one closest to
// running out first, with a note only where the daemon raised an alert.
// The rest of a plan is a click on its row. Nothing to show without a
// subscription that reports one.
function Plan({ editing }: CardProps) {
  const { t } = useT();
  const plans = byUrgency(useSubscriptions()).slice(0, 3);
  useCardEmpty(plans.length === 0);
  if (!plans.length) return null;
  return (
    <>
      <CardTitle icon={<Gauge size={13} />} action={t("home.subscriptions")} onAction={() => goTo("locations:nodes")}>
        {t("home.planTitle")}
      </CardTitle>
      <div className="flex flex-1 flex-col justify-around gap-2">
        {plans.map((s) => (
          <Row key={s.name} sub={s} only={plans.length === 1} editing={editing} />
        ))}
      </div>
    </>
  );
}

function Row({ sub, only, editing }: { sub: Subscription; only: boolean; editing: boolean }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const u = sub.usage!;
  const bad = u.alert === "expired" || u.alert === "exhausted";
  const tone = bad ? "text-bad" : u.alert ? "text-warn" : "";
  const share = u.total ? u.used / u.total : 0;
  const note = !u.alert ? "" : u.alert === "expiring" && u.days_left !== undefined ? t("home.endsIn", { n: u.days_left }) : t(`plan.alert.${u.alert}`);
  const amount = u.total > 0 ? t("home.left", { n: bytes(u.remaining) }) : u.days_left !== undefined ? t("home.endsIn", { n: u.days_left }) : "";
  const details = [
    u.total > 0 ? t("home.usedOf", { used: bytes(u.used), total: bytes(u.total) }) : "",
    u.expire ? t("home.expiresOn", { date: u.expire.slice(0, 10) }) : "",
    u.days_left !== undefined && u.days_left > 0 && u.alert !== "expiring" ? t("home.endsIn", { n: u.days_left }) : "",
    sub.updated_at ? t("home.updated", { ago: ago(sub.updated_at, t) }) : "",
  ].filter(Boolean);
  return (
    <div className="relative">
      <button ref={trigger} data-plan={sub.name} className="block w-full rounded-md text-left" aria-expanded={open} aria-haspopup="dialog" onClick={() => setOpen(!open)}>
        {/* One subscription: its amount is the card's main value. */}
        <span className={`text-[12px] ${only ? "block" : "flex items-baseline justify-between gap-2"}`}>
          <span className="block min-w-0 break-words">{sub.name}</span>
          <span className={`block shrink-0 font-semibold tabular-nums ${only ? "mt-1 text-[18px]" : ""} ${tone}`}>{amount}</span>
        </span>
        {u.total > 0 && (
          <span className="mt-1 block h-1 overflow-hidden rounded-full bg-fg/[0.08]">
            <span className={`block h-full rounded-full ${bad ? "bg-bad" : u.alert ? "bg-warn" : "bg-accent"}`} style={{ width: `${Math.min(100, Math.max(share * 100, 1))}%` }} />
          </span>
        )}
        {note && <span className={`mt-0.5 block text-[11px] ${tone}`}>{note}</span>}
      </button>
      {open && !editing && (
        <Popover label={sub.name} trigger={trigger} onClose={() => setOpen(false)} className="right-0 w-[220px]">
          {details.map((x) => (
            <div key={x} className="leading-[20px]">{x}</div>
          ))}
        </Popover>
      )}
    </div>
  );
}

export const planCard: HomeCardDef = {
  id: "plan",
  title: "homecard.plan",
  summary: "homecard.plan.summary",
  icon: Gauge,
  sizes: ["full", "twoThirds", "third"],
  frameClass: "px-3.5 py-3",
  Component: Plan,
};
