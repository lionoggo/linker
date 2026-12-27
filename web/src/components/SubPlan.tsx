import { AlertTriangle } from "lucide-react";
import type { Subscription, SubscriptionUsage } from "../api";
import { useT } from "../i18n";
import { bytes } from "../format";

type T = ReturnType<typeof useT>["t"];

const rank: Record<string, number> = { expired: 4, exhausted: 3, expiring: 2, low: 1 };

// byUrgency keeps the subscriptions that report a plan, the one that most
// needs attention first: an alert, then the least data or time left.
export function byUrgency(subs: Subscription[] | undefined): Subscription[] {
  const score = (u: SubscriptionUsage) => {
    const share = u.total > 0 ? u.remaining / u.total : 1;
    const time = u.days_left !== undefined ? Math.min(u.days_left / 30, 1) : 1;
    return (rank[u.alert ?? ""] ?? 0) * 10 + (1 - Math.min(share, time));
  };
  return (subs ?? []).filter((s) => s.usage && (s.usage.total > 0 || s.usage.expire)).sort((a, b) => score(b.usage!) - score(a.usage!));
}

export const urgent = (subs: Subscription[] | undefined): Subscription | undefined => byUrgency(subs)[0];

// planText: "50 GB left of 100 GB · expires in 40 days".
export function planText(u: SubscriptionUsage, t: T) {
  const parts: string[] = [];
  if (u.total > 0) parts.push(t("plan.left", { left: bytes(u.remaining), total: bytes(u.total) }));
  if (u.days_left !== undefined && u.expire) {
    const date = u.expire.slice(0, 10);
    parts.push(u.days_left <= 0 ? t("plan.expired", { date }) : t("plan.expires", { date, n: u.days_left }));
  }
  return parts.join(" · ");
}

export function alertText(u: SubscriptionUsage, t: T) {
  return u.alert ? t(`plan.alert.${u.alert}`) : "";
}

// PlanBar: data used against the plan, with the expiry; warning colours
// when an alert is on.
export function PlanBar({ usage, compact }: { usage: SubscriptionUsage; compact?: boolean }) {
  const { t } = useT();
  const bad = usage.alert === "expired" || usage.alert === "exhausted";
  const warn = usage.alert === "expiring" || usage.alert === "low";
  const pct = usage.total > 0 ? Math.min(100, (usage.used / usage.total) * 100) : 0;
  const tone = bad ? "bg-bad" : warn ? "bg-warn" : "bg-accent";
  return (
    <div className={compact ? "" : "mt-2"}>
      {usage.total > 0 && (
        <div
          className="h-1.5 overflow-hidden rounded-full bg-fg/[0.07]"
          role="meter"
          aria-valuemin={0}
          aria-valuemax={usage.total}
          aria-valuenow={usage.used}
          aria-label={t("plan.used")}
        >
          <div className={`h-full rounded-full ${tone}`} style={{ width: `${Math.max(pct, 1)}%` }} />
        </div>
      )}
      <div className={`mt-1 flex items-start gap-1.5 text-[12px] leading-snug ${bad ? "text-bad" : warn ? "text-warn" : "text-muted"}`}>
        {(bad || warn) && <AlertTriangle size={12} className="mt-0.5 shrink-0" />}
        <span className="min-w-0">
          {alertText(usage, t)}
          {usage.alert ? " · " : ""}
          {planText(usage, t)}
        </span>
      </div>
    </div>
  );
}
