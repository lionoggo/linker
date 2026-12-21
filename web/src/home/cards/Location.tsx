import { ChevronRight, MapPin } from "lucide-react";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { placeOf } from "../../region";
import { autoMember, currentNode, mainGroup } from "../../simple";
import { Flag } from "../../components/Flag";
import type { CardProps, HomeCardDef } from "../types";

// Location: the line in use, where it comes out; the whole card opens the
// Lines page.
function Location({ editing }: CardProps) {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  if (!status) return null;
  const node = currentNode(status);
  const group = mainGroup(status);
  const isAuto = group && autoMember(status) === group.selected;
  const direct = node === "DIRECT";
  const place = node && !direct ? placeOf(node, lang, regions[node]?.country, regions[node]?.city) : undefined;
  return (
    <button
      onClick={() => goTo("locations")}
      tabIndex={editing ? -1 : undefined}
      className="-m-4 flex flex-1 flex-col rounded-[inherit] p-4 text-left transition-shadow hover:shadow-[0_0_0_1px_rgb(var(--accent2)/0.5)]"
    >
      <div className="flex w-full items-center justify-between text-[12px] text-muted">
        {t("home.location")}
        <span className="flex items-center text-accent2">
          {t("home.change")} <ChevronRight size={14} />
        </span>
      </div>
      <div className="mt-2.5 flex items-center gap-3">
        <Flag code={place?.code} size={30} />
        <div className="min-w-0">
          <div className="truncate text-[15px] font-semibold">{direct ? t("home.noLine") : isAuto ? t("home.auto") : place?.place ?? "—"}</div>
          <div className="truncate text-[11.5px] text-muted">{direct ? t("home.noLineHint") : (node && status.nicknames?.[node]) || place?.label}</div>
        </div>
      </div>
    </button>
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
