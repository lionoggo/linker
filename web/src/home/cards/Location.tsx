import { useState } from "react";
import { ChevronRight, Eye, EyeOff, MapPin } from "lucide-react";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { placeOf } from "../../region";
import { autoMember, currentNode, mainGroup } from "../../simple";
import { Flag } from "../../components/Flag";
import { MiddleCut } from "../../components/MiddleCut";
import { maskIP } from "../text";
import type { CardProps, HomeCardDef } from "../types";

const HIDE_KEY = "linker.hideExitIP";

function storedHidden() {
  try {
    return localStorage.getItem(HIDE_KEY) === "1";
  } catch {
    return false;
  }
}

// ExitIP: where the line's traffic leaves for the internet (its exit
// location check), with a button that masks it for screenshots. The choice
// is kept on this device.
function ExitIP({ ip }: { ip?: string }) {
  const { t } = useT();
  const [hidden, setHidden] = useState(storedHidden);
  const toggle = () => {
    setHidden(!hidden);
    try {
      localStorage.setItem(HIDE_KEY, hidden ? "0" : "1");
    } catch {
      /* fine without it: the choice lasts until the page closes */
    }
  };
  const label = t(hidden ? "home.exitIPShow" : "home.exitIPHide");
  return (
    <div className="mx-4 mb-3 flex flex-wrap items-center gap-x-2 border-t border-line/70 pt-2 text-[11.5px]" data-exit-ip>
      <span className="shrink-0 text-muted">{t("home.exitIP")}</span>
      {/* The address and its button go below the words together when space is short. */}
      <span className="flex min-w-0 max-w-full flex-auto items-center gap-0.5">
        <span className={`min-w-0 flex-auto truncate ${ip ? "font-mono tabular-nums" : "text-muted"}`} data-exit-ip-value>
          {ip ? (hidden ? maskIP(ip) : ip) : t("home.exitIPUnknown")}
        </span>
        {ip && (
          <button className="btn-icon -my-1 -mr-1 h-6 w-6 shrink-0" onClick={toggle} title={label} aria-label={label} aria-pressed={hidden} data-exit-ip-toggle>
            {hidden ? <EyeOff size={13} /> : <Eye size={13} />}
          </button>
        )}
      </span>
    </div>
  );
}

// Location: the line in use, where it comes out and its exit IP; the card
// above the exit IP opens the Lines page.
function Location({ editing }: CardProps) {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  if (!status) return null;
  const node = currentNode(status);
  const group = mainGroup(status);
  const isAuto = group && autoMember(status) === group.selected;
  const direct = node === "DIRECT";
  const place = node && !direct ? placeOf(node, lang, regions[node]?.country, regions[node]?.city) : undefined;
  // Paused or going direct, no traffic leaves through the line.
  const exit = status.running && status.mode !== "direct" && !!node && !direct;
  return (
    <div className="-m-4 flex flex-1 flex-col rounded-[inherit] transition-shadow has-[[data-line-card]:hover]:shadow-[0_0_0_1px_rgb(var(--accent2)/0.5)]">
      <button
        onClick={() => goTo("locations")}
        tabIndex={editing ? -1 : undefined}
        className={`flex flex-1 flex-col rounded-[inherit] px-4 pt-4 text-left ${exit ? "pb-2.5" : "pb-4"}`}
        data-line-card
      >
        <div className="flex w-full items-center justify-between text-[12px] text-muted">
          {t("home.location")}
          <span className="flex items-center text-accent2">
            {t("home.change")} <ChevronRight size={14} />
          </span>
        </div>
        <div className="mt-2.5 flex w-full items-center gap-3">
          <Flag code={place?.code} size={30} />
          <div className="min-w-0 flex-1">
            <div className="truncate text-[15px] font-semibold">{direct ? t("home.noLine") : isAuto ? t("home.auto") : place?.place ?? "—"}</div>
            <MiddleCut lines={2} text={(direct ? t("home.noLineHint") : (node && status.nicknames?.[node]) || place?.label) ?? ""} className="block text-[11.5px] leading-snug text-muted" />
          </div>
        </div>
      </button>
      {exit && <ExitIP ip={regions[node!]?.ip} />}
    </div>
  );
}

export const locationCard: HomeCardDef = {
  id: "location",
  title: "homecard.location",
  summary: "homecard.location.summary",
  icon: MapPin,
  sizes: ["third", "twoThirds", "full"],
  Component: Location,
};
