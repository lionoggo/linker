import { useEffect, useRef } from "react";
import { useT } from "../i18n";
import { useStored } from "../components/filters";
import NodesTab from "./lines/NodesTab";
import GroupsTab from "./lines/GroupsTab";

export type LinesTab = "nodes" | "groups";
export const TAB_KEY = "linker.loc.tab";

// The Lines page: "Nodes" (sources and their lines; pick the line) and
// "Line groups" (policy groups). It took in the former Subscriptions and
// Policy groups pages; their old addresses open the matching tab.
export default function Locations() {
  const [tabS, setTab] = useStored(TAB_KEY, "nodes", (v) => v === "nodes" || v === "groups");
  const tab = tabS as LinesTab;
  useEffect(() => {
    const f = (e: Event) => setTab((e as CustomEvent<LinesTab>).detail);
    window.addEventListener("linker-lines-tab", f);
    return () => window.removeEventListener("linker-lines-tab", f);
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const tabs = <Tabs value={tab} onChange={setTab} />;
  return tab === "groups" ? <GroupsTab tabs={tabs} /> : <NodesTab tabs={tabs} />;
}

function Tabs({ value, onChange }: { value: LinesTab; onChange: (v: LinesTab) => void }) {
  const { t } = useT();
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const items: [LinesTab, string][] = [
    ["nodes", t("ln.tabNodes")],
    ["groups", t("ln.tabGroups")],
  ];
  return (
    <div className="inline-flex rounded-lg bg-fg/[0.06] p-0.5" role="tablist" aria-label={t("ln.tabsLabel")}>
      {items.map(([v, label], i) => (
        <button
          key={v}
          ref={(el) => (refs.current[i] = el)}
          type="button"
          role="tab"
          aria-selected={value === v}
          tabIndex={value === v ? 0 : -1}
          data-lines-tab={v}
          onClick={() => onChange(v)}
          onKeyDown={(e) => {
            if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
            e.preventDefault();
            const next = items[(i + 1) % items.length][0];
            onChange(next);
            refs.current[(i + 1) % items.length]?.focus();
          }}
          className={`h-8 whitespace-nowrap rounded-md px-5 text-[13.5px] font-medium transition-all ${value === v ? "bg-panel text-fg shadow-sm" : "text-muted hover:text-fg"}`}
        >
          {label}
        </button>
      ))}
    </div>
  );
}
