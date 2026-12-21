import { describe, expect, it } from "vitest";
import { Activity } from "lucide-react";
import { add, checkRegistry, moveBy, normalize, pack, place, remove, resize, same, span, toData, unused, visible, withUnknown, type Layout } from "./layout";
import type { HomeCardDef } from "./types";

const card = (id: string, sizes: HomeCardDef["sizes"] = ["third", "full"], extra: Partial<HomeCardDef> = {}): HomeCardDef => ({
  id,
  title: "nav.home",
  summary: "nav.home",
  icon: Activity,
  sizes,
  Component: () => null,
  ...extra,
});

const defs = [card("a"), card("b", ["full"]), card("c"), card("d", ["third"], { available: (ctx) => !ctx.server })];
const def: Layout = [
  { id: "a", size: "third" },
  { id: "b", size: "full" },
  { id: "c", size: "third" },
];
const ctx = { server: false };

describe("normalize", () => {
  it("uses the default when nothing is saved", () => {
    expect(normalize(undefined, defs, def)).toEqual(def);
    expect(normalize(null, defs, def)).toEqual(def);
  });
  it("drops unknown ids and repeats, fixes sizes", () => {
    const got = normalize(
      {
        version: 1,
        cards: [{ id: "c", size: "full" }, { id: "from-newer-linker" }, { id: "c" }, { id: "b", size: "third" }, { id: "a", size: "twoThirds" }],
      },
      defs,
      def,
    );
    expect(got).toEqual([
      { id: "c", size: "full" },
      { id: "b", size: "full" }, // b only takes full
      { id: "a", size: "third" }, // a cannot be twoThirds: its default
    ]);
  });
  it("keeps an empty layout empty", () => {
    expect(normalize({ version: 1, cards: [] }, defs, def)).toEqual([]);
  });
  it("survives junk", () => {
    expect(normalize({ version: 1, cards: [null, 3, { id: 5 }] } as never, defs, def)).toEqual([]);
    expect(normalize({ version: 2 } as never, defs, def)).toEqual(def);
  });
});

describe("visible and unused", () => {
  const all: Layout = [...def, { id: "d", size: "third" }];
  it("hides cards not offered here, keeping them in the layout", () => {
    expect(visible(all, defs, ctx).map((c) => c.id)).toEqual(["a", "b", "c", "d"]);
    expect(visible(all, defs, { server: true }).map((c) => c.id)).toEqual(["a", "b", "c"]);
  });
  it("offers what is not on the page", () => {
    expect(unused(def, defs, ctx).map((d) => d.id)).toEqual(["d"]);
    expect(unused(def, defs, { server: true })).toEqual([]);
  });
});

describe("pack", () => {
  it("flows cards into rows of three columns", () => {
    const l: Layout = [
      { id: "1", size: "full" },
      { id: "2", size: "third" },
      { id: "3", size: "twoThirds" },
      { id: "4", size: "twoThirds" },
      { id: "5", size: "twoThirds" },
      { id: "6", size: "third" },
    ];
    expect(pack(l).map((r) => r.map((c) => c.id))).toEqual([["1"], ["2", "3"], ["4"], ["5", "6"]]);
  });
  it("one card a row on one column", () => {
    expect(pack(def, 1).length).toBe(3);
    expect(span("full", 1)).toBe(1);
  });
});

describe("edits", () => {
  it("adds once, at the end, at the card's default size", () => {
    const l = add(def, defs[3]);
    expect(l[l.length - 1]).toEqual({ id: "d", size: "third" });
    expect(add(l, defs[3])).toBe(l);
  });
  it("removes and resizes", () => {
    expect(remove(def, "b").map((c) => c.id)).toEqual(["a", "c"]);
    expect(resize(def, "a", "full")[0]).toEqual({ id: "a", size: "full" });
  });
  it("places a card before or after another", () => {
    expect(place(def, "c", "a", false).map((c) => c.id)).toEqual(["c", "a", "b"]);
    expect(place(def, "a", "c", true).map((c) => c.id)).toEqual(["b", "c", "a"]);
    expect(place(def, "a", "a", true)).toBe(def);
    expect(place(def, "x", "a", true)).toBe(def);
  });
  it("moves among the cards shown, stepping over hidden ones", () => {
    const l: Layout = [...def, { id: "d", size: "third" }];
    expect(moveBy(l, "a", 1).map((c) => c.id)).toEqual(["b", "a", "c", "d"]);
    expect(moveBy(l, "a", -1)).toBe(l);
    expect(moveBy(l, "d", 1)).toBe(l);
    // b hidden: a moves past c directly.
    expect(moveBy(l, "a", 1, ["a", "c", "d"]).map((c) => c.id)).toEqual(["b", "c", "a", "d"]);
  });
  it("compares and serialises", () => {
    expect(same(def, [...def])).toBe(true);
    expect(same(def, resize(def, "a", "full"))).toBe(false);
    expect(toData(def)).toEqual({ version: 1, cards: def });
  });
});

describe("withUnknown", () => {
  it("keeps cards this UI does not know where they were", () => {
    const raw = {
      version: 1,
      cards: [
        { id: "new-first", size: "full" as const },
        { id: "a", size: "third" as const },
        { id: "new-after-a" },
        { id: "b", size: "full" as const },
        { id: "new-after-b", size: "third" as const },
      ],
    };
    // b removed, c added, a moved to the end.
    const next: Layout = [
      { id: "c", size: "third" },
      { id: "a", size: "full" },
    ];
    expect(withUnknown(next, raw, defs)?.cards).toEqual([
      { id: "new-first", size: "full" },
      { id: "c", size: "third" },
      { id: "a", size: "full" },
      { id: "new-after-a" },
      { id: "new-after-b", size: "third" },
    ]);
  });
  it("is null when there is nothing to keep", () => {
    expect(withUnknown(def, null, defs)).toBeNull();
    expect(withUnknown(def, toData(def), defs)).toBeNull();
  });
});

describe("checkRegistry", () => {
  it("passes a good registry", () => {
    expect(checkRegistry(defs, def)).toEqual([]);
  });
  it("names what is wrong", () => {
    const bad = [card("Bad Id"), card("a"), card("a"), card("e", []), card("f", ["third", "third"])];
    const problems = checkRegistry(bad, [{ id: "zzz", size: "third" }, { id: "a", size: "twoThirds" }]);
    expect(problems.join("\n")).toMatch(/Bad Id: id must match/);
    expect(problems.join("\n")).toMatch(/a: registered twice/);
    expect(problems.join("\n")).toMatch(/e: no sizes/);
    expect(problems.join("\n")).toMatch(/f: a size listed twice/);
    expect(problems.join("\n")).toMatch(/unknown card zzz/);
    expect(problems.join("\n")).toMatch(/a cannot be twoThirds/);
  });
});
