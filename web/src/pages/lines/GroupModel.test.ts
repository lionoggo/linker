import { describe, expect, it } from "vitest";
import type { GroupState, NodeInfo, ProfileGroup } from "../../api";
import { groupRequest, leadsTo, linesOf, pickItems, selectionsOf, tailnetRefused, type GroupForm } from "./GroupModel";

const group = (name: string, members: string[], type = "select", selected = members[0]): GroupState => ({ name, type, members, selected });
const byName = (...gs: GroupState[]) => new Map(gs.map((g) => [g.name, g]));
const node = (name: string, source = "profile") => ({ name, source, type: "ss", server: "192.0.2.1", port: 1 }) as NodeInfo;

describe("selectionsOf", () => {
  const top = group("Top", ["a", "Mid"]);
  const mid = group("Mid", ["b", "Low"]);
  const low = group("Low", ["c", "d"]);
  it("chooses the innermost group first", () => {
    expect(selectionsOf([{ g: top, m: "Mid" }, { g: mid, m: "Low" }, { g: low, m: "d" }])).toEqual([
      { group: "Low", member: "d" },
      { group: "Mid", member: "Low" },
      { group: "Top", member: "Mid" },
    ]);
  });
  it("leaves out choices already made and groups that pick by themselves", () => {
    const auto = group("Auto", ["Low"], "url-test", "Low");
    expect(selectionsOf([{ g: top, m: "a" }])).toEqual([]);
    expect(selectionsOf([{ g: auto, m: "Low" }, { g: low, m: "d" }])).toEqual([{ group: "Low", member: "d" }]);
  });
});

describe("linesOf", () => {
  it("expands nested groups, each line once, without built-ins", () => {
    const groups = byName(group("A", ["x", "B", "DIRECT"]), group("B", ["y", "x", "A"]));
    expect(linesOf(["A", "y", "REJECT"], groups, (n) => ["x", "y"].includes(n))).toEqual(["x", "y"]);
  });
});

describe("leadsTo", () => {
  it("finds a group further down", () => {
    const groups = byName(group("A", ["B"]), group("B", ["C"]), group("C", ["x"]), group("D", ["x"]));
    expect(leadsTo(groups, "A", "C")).toBe(true);
    expect(leadsTo(groups, "D", "C")).toBe(false);
  });
});

describe("groupRequest", () => {
  const form: GroupForm = { name: " G ", type: "select", members: ["x"], use: [], filter: "HK", url: "http://t", interval: "5m", strategy: "consistent-hashing" };
  const json = (g: ProfileGroup) => JSON.parse(JSON.stringify(g));
  it("sends only what its type uses", () => {
    expect(json(groupRequest(form))).toEqual({ name: "G", type: "select", proxies: ["x"] });
    expect(json(groupRequest({ ...form, type: "load-balance", use: ["Sub"] }))).toEqual({
      name: "G", type: "load-balance", proxies: ["x"], use: ["Sub"], filter: "HK", url: "http://t", interval: "5m", strategy: "consistent-hashing",
    });
  });
  it("keeps settings without a field, and pick only with the same type", () => {
    const was: ProfileGroup = { name: "Old", type: "url-test", country: "JP", include_all: true, tolerance: 50, timeout: 900, pick: "speed" };
    const kept = { country: "JP", include_all: true, tolerance: 50, timeout: 900 };
    expect(groupRequest({ ...form, type: "url-test" }, was)).toMatchObject({ ...kept, name: "G", pick: "speed" });
    const changed = groupRequest({ ...form, type: "smart" }, was);
    expect(changed).toMatchObject(kept);
    expect(changed.pick).toBeUndefined();
  });
});

describe("pickItems", () => {
  const nodes = [node("jp"), node("hk", "subscription:S"), node("us")];
  const opts = { members: ["hk", "lost"], groups: ["G"], tailnet: "TAILNET", nodes };
  it("lists gone members, policies, then lines by source", () => {
    expect(pickItems(opts).map((x) => ("m" in x ? `${x.m}:${x.kind}` : `# ${x.head === "source" ? x.source : x.head}`))).toEqual([
      "# gone", "lost:gone", "# policies", "DIRECT:builtin", "REJECT:builtin", "TAILNET:tailnet", "G:group",
      "# profile", "jp:line", "us:line", "# subscription:S", "hk:line",
    ]);
  });
  it("drops empty sections when filtered", () => {
    expect(pickItems({ ...opts, match: (n) => n === "hk" })).toEqual([{ head: "source", source: "subscription:S" }, { m: "hk", kind: "line" }]);
  });
  it("shows the ticked ones alone in the group's order", () => {
    expect(pickItems({ ...opts, onlyTicked: true })).toEqual([{ m: "hk", kind: "line" }, { m: "lost", kind: "gone" }]);
  });
});

describe("tailnetRefused", () => {
  it("allows the tailnet only where a person picks", () => {
    const g: ProfileGroup = { name: "G", type: "select", proxies: ["TAILNET"] };
    expect(tailnetRefused(g, "TAILNET")).toBe(false);
    expect(tailnetRefused({ ...g, type: "smart" }, "TAILNET")).toBe(true);
    expect(tailnetRefused({ ...g, pick: "speed" }, "TAILNET")).toBe(true);
    expect(tailnetRefused({ ...g, type: "smart" }, "")).toBe(false);
  });
});
