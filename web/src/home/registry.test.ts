import { describe, expect, it } from "vitest";
import { CARD_ID, checkRegistry, normalize } from "./layout";
import { CARDS, DEFAULT_LAYOUT } from "./registry";

// Every card in the real registry follows the rules (layout.ts
// checkRegistry), and the default layout is one normalize keeps as is.
describe("registry", () => {
  it("has no problems", () => {
    expect(checkRegistry(CARDS, DEFAULT_LAYOUT)).toEqual([]);
  });
  it("ids are stable names the daemon accepts", () => {
    for (const c of CARDS) expect(c.id).toMatch(CARD_ID);
  });
  it("texts follow homecard.<id>", () => {
    for (const c of CARDS) {
      expect(c.title).toBe(`homecard.${c.id}`);
      expect(c.summary).toBe(`homecard.${c.id}.summary`);
    }
  });
  it("the default layout survives a round trip", () => {
    expect(normalize(undefined, CARDS, DEFAULT_LAYOUT)).toEqual(DEFAULT_LAYOUT);
    expect(normalize({ version: 1, cards: DEFAULT_LAYOUT }, CARDS, DEFAULT_LAYOUT)).toEqual(DEFAULT_LAYOUT);
  });
  it("puts every card on the default page", () => {
    // A card left out of the default is only found through the picker;
    // say so here on purpose when adding one.
    const optional: string[] = ["performance"];
    for (const c of CARDS) if (!optional.includes(c.id)) expect(DEFAULT_LAYOUT.map((l) => l.id)).toContain(c.id);
  });
});
