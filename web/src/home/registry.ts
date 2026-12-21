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

// Every card the home page can show, in the order the card picker lists
// them. A new card: write cards/<Name>.tsx exporting a HomeCardDef, add
// it here and its homecard.<id> texts to i18n.tsx (docs/home.md).
export const CARDS: readonly HomeCardDef[] = [connectionCard, locationCard, modeCard, netCheckCard, overviewCard, planCard, countriesCard, fastestCard, performanceCard];

// DEFAULT_LAYOUT is the home page nobody arranged: the page as it was
// before it could be arranged.
export const DEFAULT_LAYOUT: Layout = [
  { id: "connection", size: "full" },
  { id: "location", size: "third" },
  { id: "mode", size: "third" },
  { id: "netcheck", size: "third" },
  { id: "overview", size: "full" },
  { id: "plan", size: "full" },
  { id: "countries", size: "full" },
  { id: "fastest", size: "full" },
];

export const cardById = (id: string) => CARDS.find((c) => c.id === id);
