import { describe, expect, it } from "vitest";
import type { Delay, Diagnosis, NodeInfo, Probe, Status, Subscription } from "../api";
import { healthOf, lineDown, serviceNotes, spentPlan, suggestLines, localCause, type HealthInput } from "./health";

const status = (over: Partial<Status> = {}): Status =>
  ({
    running: true,
    mode: "rule",
    nodes: 3,
    tun: false,
    system_proxy: { enabled: true, owned: true, server: "127.0.0.1:7890" },
    groups: [{ name: "Proxy", type: "select", selected: "hk", members: ["hk", "jp", "sg"] }],
    ...over,
  }) as Status;
const probe = (over: Partial<Probe> = {}): Probe => ({ samples: 10, lost: 0, avg_ms: 20, jitter_ms: 2, bad: false, ...over });
const diag = (over: Partial<Diagnosis> = {}): Diagnosis => ({ verdict: "ok", local: probe(), line: probe(), node: "hk", checked_at: "2026-12-26T10:00:00Z", ...over });
const delay = (ms?: number, error?: string, at = "2026-12-26T09:00:00Z"): Delay => ({ name: "hk", ms, error, at });
const input = (over: Partial<HealthInput> = {}): HealthInput => ({ status: status(), delays: { hk: delay(50) }, server: false, dismissed: false, ...over });

const proxyOff = status({ system_proxy: { enabled: false, owned: false, server: "" } });
const gone = probe({ lost: 6, samples: 6, avg_ms: undefined, bad: true });
const offline = diag({ verdict: "offline", local: probe({ lost: 10, bad: true }), line: undefined, node: undefined });
const unsteadyLocal = diag({ verdict: "local", local: probe({ lost: 3, bad: true }) });
const unsteady = diag({ verdict: "line", line: probe({ lost: 3, samples: 6, bad: true }) });

describe("healthOf", () => {
  it.each<[string, Partial<HealthInput>]>([
    ["loading", { status: undefined }],
    ["noLines", { status: status({ nodes: 0 }) }],
    ["off", { status: status({ running: false }) }],
    ["paused", { status: status({ mode: "direct" }) }],
    ["offline", { diagnosis: offline }],
    ["down", { delays: { hk: delay(undefined, "timeout") } }],
    ["down", { diagnosis: diag({ line: gone }) }],
    ["bypass", { status: proxyOff }],
    ["local", { diagnosis: unsteadyLocal }],
    ["unsteady", { diagnosis: unsteady }],
    ["slow", { delays: { hk: delay(900) } }],
    ["ok", { diagnosis: diag() }],
    ["ok", {}],
  ])("%s", (want, over) => {
    expect(healthOf(input(over))).toBe(want);
  });

  // Each case also has everything ranked below it.
  it("takes the most severe of several", () => {
    const bad: Partial<HealthInput> = { status: proxyOff, delays: { hk: delay(900) }, diagnosis: { ...unsteady, local: probe({ bad: true }) } };
    const dead = { hk: delay(undefined, "timeout", "2026-12-26T11:00:00Z") };
    expect(healthOf(input({ ...bad, status: status({ nodes: 0, running: false }) }))).toBe("noLines");
    expect(healthOf(input({ ...bad, status: { ...proxyOff, running: false } }))).toBe("off");
    expect(healthOf(input({ ...bad, status: { ...proxyOff, mode: "direct" }, diagnosis: offline }))).toBe("paused");
    expect(healthOf(input({ ...bad, delays: dead, diagnosis: offline }))).toBe("offline");
    expect(healthOf(input({ ...bad, delays: dead }))).toBe("down");
    expect(healthOf(input(bad))).toBe("bypass");
    expect(healthOf(input({ ...bad, status: status() }))).toBe("local");
    expect(healthOf(input({ ...bad, status: status(), diagnosis: unsteady }))).toBe("unsteady");
  });

  it("never shows a dead line as connected", () => {
    for (const over of [{ delays: { hk: delay(undefined, "refused") } }, { diagnosis: diag({ line: gone }) }]) {
      expect(healthOf(input(over))).toBe("down");
    }
  });

  it("does not show the old line's result after a switch", () => {
    const after = status({ groups: [{ name: "Proxy", type: "select", selected: "jp", members: ["hk", "jp"] }] });
    expect(healthOf(input({ status: after, delays: {}, diagnosis: diag({ line: gone }) }))).toBe("ok");
    expect(healthOf(input({ status: after, delays: {}, diagnosis: unsteady }))).toBe("ok");
  });

  it("warns about the system proxy only where it matters", () => {
    expect(healthOf(input({ status: proxyOff, dismissed: true }))).toBe("ok");
    expect(healthOf(input({ status: proxyOff, server: true }))).toBe("ok");
    expect(healthOf(input({ status: proxyOff, server: undefined }))).toBe("ok");
    expect(healthOf(input({ status: { ...proxyOff, tun: true } }))).toBe("ok");
    expect(healthOf(input({ status: status({ system_proxy: undefined }) }))).toBe("ok");
    expect(healthOf(input({ status: { ...proxyOff, mode: "global" } }))).toBe("bypass");
  });

  it("is not about a line when none is used", () => {
    const direct = status({ groups: [{ name: "Proxy", type: "select", selected: "DIRECT", members: ["DIRECT", "hk"] }] });
    expect(healthOf(input({ status: direct, delays: { DIRECT: delay(undefined, "timeout") }, diagnosis: unsteady }))).toBe("ok");
  });
});

describe("lineDown", () => {
  const failed = (at: string) => delay(undefined, "timeout", at);
  it("believes the newer of speed test and check", () => {
    expect(lineDown("hk", failed("2026-12-26T09:00:00Z"), diag())).toBe(false);
    expect(lineDown("hk", failed("2026-12-26T11:00:00Z"), diag())).toBe(true);
    expect(lineDown("hk", delay(50, undefined, "2026-12-26T11:00:00Z"), diag({ line: gone }))).toBe(false);
    expect(lineDown("hk", delay(50), diag({ line: gone }))).toBe(true);
  });
});

it("names the trouble with the router", () => {
  expect(localCause(probe({ lost: 2 }))).toBe("loss");
  expect(localCause(probe({ jitter_ms: 90 }))).toBe("jitter");
  expect(localCause(probe({ avg_ms: 400 }))).toBe("slow");
});

describe("suggestLines", () => {
  const members = ["auto", "hk", "cn", "nowhere", "dead", "untested", "DIRECT", "REJECT", "us", "jp", "sg"];
  const s = status({
    nicknames: { jp: "Tokyo" },
    groups: [
      { name: "Proxy", type: "select", selected: "hk", members },
      { name: "auto", type: "url-test", selected: "hk", now: "hk", members: ["hk", "jp"] },
    ],
  });
  const d = (ms?: number, error?: string) => ({ name: "", ms, error });
  const delays = { auto: d(1), hk: d(1), cn: d(2), nowhere: d(3), dead: d(4, "timeout"), DIRECT: d(5), REJECT: d(5), us: d(300), jp: d(40), sg: d(80) };
  const regions = { hk: { country: "HK" }, cn: { country: "CN" }, dead: { country: "DE" }, us: { country: "US" }, jp: { country: "JP" }, sg: { country: "SG" } };

  it("offers the two fastest lines that answer and leave mainland China", () => {
    expect(suggestLines(s, delays, regions, "en").map((x) => [x.name, x.ms])).toEqual([["jp", 40], ["sg", 80]]);
    expect(suggestLines(s, delays, regions, "en")[0].label).toBe("Tokyo");
  });

  it("offers no line of a subscription that is used up or expired", () => {
    const nodes = [
      { name: "jp", source: "subscription:out" },
      { name: "sg", source: "subscription:over" },
      { name: "us", source: "subscription:low" },
    ] as NodeInfo[];
    const subs = [
      { name: "out", usage: { alert: "exhausted" } },
      { name: "over", usage: { alert: "expired" } },
      { name: "low", usage: { alert: "low" } },
    ] as Subscription[];
    const got = suggestLines(s, delays, regions, "en", (n) => !spentPlan(n, nodes, subs));
    expect(got.map((x) => x.name)).toEqual(["us"]);
  });

  it("offers nothing without a main group", () => {
    expect(suggestLines(status({ groups: [] }), delays, regions, "en")).toEqual([]);
  });
});

describe("spentPlan", () => {
  const nodes = [
    { name: "a", source: "subscription:A" },
    { name: "mine", source: "profile" },
  ] as NodeInfo[];
  const subs = (alert?: string) => [{ name: "A", usage: { alert } }] as Subscription[];

  it("says when the line's subscription is used up or expired", () => {
    expect(spentPlan("a", nodes, subs("exhausted"))).toBe("exhausted");
    expect(spentPlan("a", nodes, subs("expired"))).toBe("expired");
  });

  it("says nothing otherwise", () => {
    for (const alert of [undefined, "low", "expiring"]) expect(spentPlan("a", nodes, subs(alert))).toBeUndefined();
    expect(spentPlan("mine", nodes, subs("exhausted"))).toBeUndefined();
    expect(spentPlan("a", undefined, subs("exhausted"))).toBeUndefined();
    expect(spentPlan("a", nodes, undefined)).toBeUndefined();
  });
});

it("names no service under a line that does not answer", () => {
  const services = [
    { name: "YouTube", status: "partial" },
    { name: "Claude", status: "blocked" },
    { name: "Netflix", status: "available" },
  ];
  expect(serviceNotes("ok", services)).toEqual({ limited: ["YouTube"], blocked: ["Claude"] });
  expect(serviceNotes("slow", services)).toEqual({ limited: ["YouTube"], blocked: ["Claude"] });
  expect(serviceNotes("down", services)).toEqual({ limited: [], blocked: [] });
  expect(serviceNotes("offline", services)).toEqual({ limited: [], blocked: [] });
});
