import type { HomeLayoutData } from "../api";
import type { CardContext, CardSize, HomeCardDef } from "./types";

// Pure functions over the home page layout: what the daemon keeps
// (HomeLayoutData) made safe to show, and the edits the page makes.
// Nothing here knows a particular card; tests pass their own registry.

export interface LayoutItem {
  id: string;
  size: CardSize;
}
export type Layout = LayoutItem[];

export const LAYOUT_VERSION = 1;
export const COLUMNS = 3;

const SPANS: Record<CardSize, number> = { third: 1, twoThirds: 2, full: 3 };

// span is how many of the grid's columns a card takes (all of them on a
// one-column page).
export function span(size: CardSize, cols = COLUMNS): number {
  return Math.min(SPANS[size] ?? 1, cols);
}

// normalize turns a saved layout into one every card of which exists:
// unknown ids (from a newer or older Linker) and repeats are dropped, a
// size the card does not take becomes its default. Nothing saved: the
// default layout.
export function normalize(raw: HomeLayoutData | undefined | null, defs: readonly HomeCardDef[], fallback: Layout): Layout {
  const byId = new Map(defs.map((d) => [d.id, d]));
  const source = raw && Array.isArray(raw.cards) ? raw.cards : fallback;
  const seen = new Set<string>();
  const out: Layout = [];
  for (const c of source) {
    const def = c && typeof c.id === "string" ? byId.get(c.id) : undefined;
    if (!def || seen.has(def.id)) continue;
    seen.add(def.id);
    out.push({ id: def.id, size: c.size && def.sizes.includes(c.size) ? c.size : def.sizes[0] });
  }
  return out;
}

// visible leaves out the cards not offered here (CardContext); they stay
// in the saved layout for where they are.
export function visible(layout: Layout, defs: readonly HomeCardDef[], ctx: CardContext): Layout {
  const byId = new Map(defs.map((d) => [d.id, d]));
  return layout.filter((c) => {
    const def = byId.get(c.id);
    return !!def && (def.available?.(ctx) ?? true);
  });
}

// pack puts the cards into rows the way the grid flows them: in order,
// a card that does not fit the rest of a row starts the next one.
export function pack(layout: Layout, cols = COLUMNS): Layout[] {
  const rows: Layout[] = [];
  let row: Layout = [];
  let used = 0;
  for (const c of layout) {
    const w = span(c.size, cols);
    if (used + w > cols && row.length) {
      rows.push(row);
      row = [];
      used = 0;
    }
    row.push(c);
    used += w;
  }
  if (row.length) rows.push(row);
  return rows;
}

// unused lists the cards offered here that are not on the page, in
// registry order: what the card picker offers.
export function unused(layout: Layout, defs: readonly HomeCardDef[], ctx: CardContext): HomeCardDef[] {
  const on = new Set(layout.map((c) => c.id));
  return defs.filter((d) => !on.has(d.id) && (d.available?.(ctx) ?? true));
}

export function add(layout: Layout, def: HomeCardDef): Layout {
  if (layout.some((c) => c.id === def.id)) return layout;
  return [...layout, { id: def.id, size: def.sizes[0] }];
}

export function remove(layout: Layout, id: string): Layout {
  return layout.filter((c) => c.id !== id);
}

export function resize(layout: Layout, id: string, size: CardSize): Layout {
  return layout.map((c) => (c.id === id ? { ...c, size } : c));
}

// moveBy moves a card delta places among the cards shown (shown: the ids
// on the page; hidden ones keep their place relative to their
// neighbours as well as they can).
export function moveBy(layout: Layout, id: string, delta: number, shown?: readonly string[]): Layout {
  const order = shown ? layout.filter((c) => shown.includes(c.id)) : layout;
  const i = order.findIndex((c) => c.id === id);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= order.length) return layout;
  return place(layout, id, order[j].id, delta > 0);
}

// place moves card id next to card target: after it, or before it.
export function place(layout: Layout, id: string, target: string, after: boolean): Layout {
  if (id === target) return layout;
  const item = layout.find((c) => c.id === id);
  if (!item || !layout.some((c) => c.id === target)) return layout;
  const rest = layout.filter((c) => c.id !== id);
  const at = rest.findIndex((c) => c.id === target) + (after ? 1 : 0);
  return [...rest.slice(0, at), item, ...rest.slice(at)];
}

export function same(a: Layout, b: Layout): boolean {
  return a.length === b.length && a.every((c, i) => c.id === b[i].id && c.size === b[i].size);
}

export function toData(layout: Layout): HomeLayoutData {
  return { version: LAYOUT_VERSION, cards: layout.map((c) => ({ id: c.id, size: c.size })) };
}

// CARD_ID is what an id may look like; the daemon refuses others.
export const CARD_ID = /^[a-z0-9][a-z0-9-]{0,39}$/;

// checkRegistry lists what is wrong with a set of cards: the rules every
// card must follow (registry.test.ts runs it on the real one).
export function checkRegistry(defs: readonly HomeCardDef[], fallback: Layout): string[] {
  const problems: string[] = [];
  const ids = new Set<string>();
  for (const d of defs) {
    if (!CARD_ID.test(d.id)) problems.push(`${d.id}: id must match ${CARD_ID}`);
    if (ids.has(d.id)) problems.push(`${d.id}: registered twice`);
    ids.add(d.id);
    if (!d.sizes.length) problems.push(`${d.id}: no sizes`);
    if (new Set(d.sizes).size !== d.sizes.length) problems.push(`${d.id}: a size listed twice`);
    for (const s of d.sizes) if (!(s in SPANS)) problems.push(`${d.id}: unknown size ${s}`);
    if (!d.title || !d.summary) problems.push(`${d.id}: needs a title and a summary`);
    if (typeof d.Component !== "function" && typeof d.Component !== "object") problems.push(`${d.id}: no Component`);
  }
  const seen = new Set<string>();
  for (const c of fallback) {
    const def = defs.find((d) => d.id === c.id);
    if (!def) problems.push(`default layout: unknown card ${c.id}`);
    else if (!def.sizes.includes(c.size)) problems.push(`default layout: ${c.id} cannot be ${c.size}`);
    if (seen.has(c.id)) problems.push(`default layout: ${c.id} twice`);
    seen.add(c.id);
  }
  return problems;
}

// withUnknown is the layout to save over raw, the one saved before:
// cards this UI does not know (a newer Linker's) are kept, each after
// the known card it followed, so an older UI arranging the page does not
// remove them. null: nothing to keep (the layout alone).
export function withUnknown(layout: Layout, raw: HomeLayoutData | undefined | null, defs: readonly HomeCardDef[]): HomeLayoutData | null {
  if (!raw || !Array.isArray(raw.cards)) return null;
  const known = new Set(defs.map((d) => d.id));
  const kept = new Set(layout.map((c) => c.id));
  const after = new Map<string, HomeLayoutData["cards"]>();
  let anchor = "";
  let any = false;
  const seen = new Set<string>();
  for (const c of raw.cards) {
    if (!c || typeof c.id !== "string" || seen.has(c.id)) continue;
    seen.add(c.id);
    if (known.has(c.id)) {
      if (kept.has(c.id)) anchor = c.id;
      continue;
    }
    after.set(anchor, [...(after.get(anchor) ?? []), c.size ? { id: c.id, size: c.size } : { id: c.id }]);
    any = true;
  }
  if (!any) return null;
  const cards: HomeLayoutData["cards"] = [...(after.get("") ?? [])];
  for (const c of layout) cards.push({ id: c.id, size: c.size }, ...(after.get(c.id) ?? []));
  return { version: LAYOUT_VERSION, cards };
}
