import { describe, expect, it } from "vitest";
import type { GroupState, NodeInfo } from "../../api";
import { duplicateCopies, hiddenCopies, leadingTo, offersAuto, offReturns } from "./nodes";

const node = (name: string, extra: Partial<NodeInfo> = {}): NodeInfo => ({ name, type: "ss", server: "192.0.2.1", port: 1, source: "profile", ...extra });
const group = (name: string, type: string, members: string[]) => ({ name, type, members, selected: members[0] ?? "" }) as GroupState;
const copy = node("Tokyo", { same_as: "Tokyo 2", same_as_subscription: "Nova" });
const src = (id: string, lines: number, on: boolean) => ({ id, lines, on });

describe("duplicateCopies", () => {
  const nodes = [copy, node("Paris"), node("Tokyo 2", { source: "subscription:Nova" })];
  it("lists copies while both sources are in use", () => expect(duplicateCopies(nodes, () => true)).toEqual([copy]));
  it("leaves pairs with a source turned off alone", () => {
    expect(duplicateCopies(nodes, (s) => s !== "subscription:Nova")).toEqual([]);
    expect(duplicateCopies(nodes, (s) => s !== "profile")).toEqual([]);
  });
});

describe("hiddenCopies", () => {
  const both = new Set(["Tokyo", "Tokyo 2"]);
  it("keeps the hand-added line unless the other is in use", () => {
    expect([...hiddenCopies([copy], both, [])]).toEqual(["Tokyo 2"]);
    expect([...hiddenCopies([copy], both, ["Tokyo 2", undefined])]).toEqual(["Tokyo"]);
    expect([...hiddenCopies([copy], both, ["Auto", "Tokyo 2"])]).toEqual(["Tokyo"]);
    expect([...hiddenCopies([copy], both, ["Tokyo", "Tokyo 2"])]).toEqual(["Tokyo 2"]);
  });
  it("hides none when the main group lacks one", () => expect(hiddenCopies([copy], new Set(["Tokyo"]), []).size).toBe(0));
});

describe("offReturns", () => {
  const sources = [src("profile", 2, true), src("subscription:Nova", 5, false)];
  it("is true once the last source in use is empty", () => {
    expect(offReturns(sources, "profile", 1)).toBe(false);
    expect(offReturns(sources, "profile", 2)).toBe(true);
    expect(offReturns(sources, "subscription:Nova")).toBe(false);
  });
  it("is false with no source off", () => expect(offReturns([src("profile", 2, true)], "profile")).toBe(false));
});

describe("offersAuto", () => {
  const main = (...m: string[]) => group("Proxy", "select", m);
  it("wants two lines and no automatic group", () => {
    expect(offersAuto(main("a", "b"), [])).toBe(true);
    expect(offersAuto(main("a", "DIRECT"), [])).toBe(false);
    expect(offersAuto(main("Auto", "a", "b"), [group("Auto", "url-test", ["a"])])).toBe(false);
    expect(offersAuto(main("US", "a", "b"), [group("US", "select", ["a"])])).toBe(true);
    expect(offersAuto(undefined, [])).toBe(false);
  });
  it("knows an automatic group emptied by sources turned off", () =>
    expect(offersAuto(main("Auto", "a", "b"), [group("Auto", "select", ["REJECT"])])).toBe(false));
});

describe("leadingTo", () => {
  it("follows groups and chains backwards, loops included", () => {
    const groups = [group("G", "select", ["b", "H"]), group("H", "select", ["a", "G"]), group("Other", "select", ["c"])];
    expect([...leadingTo("a", groups, { b: "a", d: "G" })].sort()).toEqual(["G", "H", "a", "b", "d"]);
  });
  it("is quick with thousands of lines", () => {
    const names = Array.from({ length: 5000 }, (_, i) => `n${i}`);
    const via = Object.fromEntries(names.slice(1).map((n) => [n, "G"]));
    expect(leadingTo("n0", [group("G", "select", names)], via).size).toBe(5001);
  });
});
