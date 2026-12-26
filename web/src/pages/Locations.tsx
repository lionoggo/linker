import { useEffect } from "react";
import { useT } from "../i18n";
import { useStored } from "../components/filters";
import { Segmented } from "../components/ui";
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
  return (
    <Segmented<LinesTab>
      tabs="lines-tab"
      label={t("ln.tabsLabel")}
      value={value}
      onChange={onChange}
      options={[
        { value: "nodes", label: t("ln.tabNodes") },
        { value: "groups", label: t("ln.tabGroups") },
      ]}
    />
  );
}
