import type { ComponentType } from "react";
import type { LucideIcon } from "lucide-react";
import type { HomeCardSize, Status } from "../api";
import type { Key } from "../i18n";

// The home page is a list of cards. Each card is one HomeCardDef in
// registry.ts; the page (HomeGrid) lays them out, lets people add, remove,
// move and resize them, and keeps the layout (layout.ts). A card only
// draws its content: the frame, the edit controls and error handling are
// the page's. See docs/home.md, "Adding a card".

export type CardSize = HomeCardSize;

// CardContext is what decides whether a card can be offered here.
export interface CardContext {
  status?: Status;
  server: boolean; // `linker server`: a headless service, no enhanced mode
}

export interface CardProps {
  size: CardSize; // the width it was given
  editing: boolean; // the page is being arranged: show the content, act on nothing
}

export interface HomeCardDef {
  // Stable id, kept in the saved layout: never rename one. Lower-case
  // letters, digits and dashes (the daemon checks the same).
  id: string;
  title: Key; // shown in the card picker and on the card's edit bar
  summary: Key; // one line in the card picker: what it shows
  icon: LucideIcon;
  // The widths it can take; the first is its default.
  sizes: CardSize[];
  // fill: the card's row takes the height left over (a list that shows
  // as many rows as fit); otherwise the row is as tall as its content.
  fill?: boolean;
  // frameClass replaces the frame's padding (default "px-3.5 py-3").
  frameClass?: string;
  // available: false hides the card here, from the page and the picker
  // (a platform without the feature). It stays in the saved layout.
  available?: (ctx: CardContext) => boolean;
  Component: ComponentType<CardProps>;
}
