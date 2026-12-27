import type { Layout } from "./layout";
import type { HomeCardDef } from "./types";
import { connectionCard } from "./cards/Connection";
import { locationCard } from "./cards/Location";
import { modeCard } from "./cards/Mode";
import { netCheckCard } from "./cards/NetCheck";
import { overviewCard } from "./cards/Overview";
import { planCard } from "./cards/Plan";
import { countriesCard } from "./cards/Countries";
import { fastestCard } from "./cards/Fastest";
import { performanceCard } from "./cards/Performance";
import { todayCard } from "./cards/Today";

// Every card the home page can show, in the order the card picker lists
// them. A new card: write cards/<Name>.tsx exporting a HomeCardDef, add
// it here and its homecard.<id> texts to i18n.tsx (docs/home.md).
export const CARDS: readonly HomeCardDef[] = [connectionCard, locationCard, modeCard, todayCard, netCheckCard, overviewCard, planCard, countriesCard, fastestCard, performanceCard];

// DEFAULT_LAYOUT is the home page nobody arranged: whether it works and
// through which line, then mode, today's usage and the plan. The other
// cards are offered under Customize.
export const DEFAULT_LAYOUT: Layout = [
  { id: "connection", size: "twoThirds" },
  { id: "location", size: "third" },
  { id: "mode", size: "third" },
  { id: "today", size: "third" },
  { id: "plan", size: "third" },
];

export const cardById = (id: string) => CARDS.find((c) => c.id === id);
