import { AlertTriangle } from "lucide-react";
import type { GoneLine } from "../api";
import { useT } from "../i18n";

// GoneBadge marks an entry whose chosen line no subscription has now (the
// provider dropped or renamed it): the choice is kept and works again once
// the line is back; meanwhile its traffic uses the main group, or is
// blocked when that has no line left (never direct).
export function GoneBadge({ gone, className = "" }: { gone?: GoneLine; className?: string }) {
  const { t } = useT();
  if (!gone) return null;
  const reject = gone.using === "REJECT";
  return (
    <span
      className={`inline-flex shrink-0 items-center gap-1 rounded bg-warn/15 px-1.5 py-px text-[11px] text-warn ${className}`}
      title={reject ? t("gone.hintReject", { line: gone.line }) : t("gone.hint", { line: gone.line, using: gone.using })}
      data-gone={gone.line}
    >
      <AlertTriangle size={11} className="shrink-0" />
      {reject ? t("gone.badgeReject") : t("gone.badge", { using: gone.using })}
    </span>
  );
}
