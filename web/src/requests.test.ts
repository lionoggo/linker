import { describe, expect, it } from "vitest";
import type { Request } from "./api";
import { appTotals, drawnFrom, drawnRows, listRows, rowShift, SPARE } from "./requests";

const req = (id: string, host: string, extra: Partial<Request> = {}): Request => ({ id, host, network: "tcp", rule: "final", chain: ["Proxy", "jp"], upload: 1, download: 2, start: "2026-01-01T00:00:00Z", ...extra }) as Request;

describe("listRows", () => {
  const all = [req("5", "a"), req("4", "a"), req("3", "a"), req("2", "b"), req("1", "a")];
  it("folds repeats and still finds every request's row", () => {
    const { rows, at } = listRows(all, true);
    expect(rows.map((x) => [x.r.id, x.r.count ?? 1])).toEqual([["5", 3], ["2", 1], ["1", 1]]);
    expect(["5", "4", "3", "2", "1"].map((id) => at.get(id))).toEqual([0, 0, 0, 1, 2]);
  });
  it("is one row for each request when not folded", () => {
    const { rows, at } = listRows(all, false);
    expect(rows.map((x) => x.key)).toEqual(["5", "4", "3", "2", "1"]);
    expect(at.get("3")).toBe(2);
  });
  it("keeps a row's key and the selected request's row while its run grows", () => {
    const before = listRows(all, true);
    const after = listRows([req("6", "a"), ...all], true);
    expect(after.rows[0].r.id).toBe("6");
    expect(after.rows[0].key).toBe(before.rows[0].key);
    expect(after.at.get("5")).toBe(0);
  });
});

describe("rowShift", () => {
  const was = listRows([req("3", "c"), req("2", "b"), req("1", "a")], true).rows;
  const now = listRows([req("5", "e"), req("4", "d"), req("3", "c"), req("2", "b")], true).rows;
  it("says how far the rows being read moved", () => {
    expect(rowShift(was, now, [undefined, "3"])).toBe(2);
  });
  it("goes by the next one when one is gone", () => {
    expect(rowShift(was, now, ["1", "2"])).toBe(2);
    expect(rowShift(was, now, ["1"])).toBe(0);
  });
  it("does not move for a repeat folded into its row", () => {
    const grown = listRows([req("4", "c"), req("3", "c"), req("2", "b"), req("1", "a")], true).rows;
    expect(rowShift(was, grown, ["2"])).toBe(0);
  });
});

describe("the rows drawn", () => {
  it("cover what is in view, wherever the list is scrolled to", () => {
    const height = 34;
    const fit = 16; // rows in a 500px list, and one cut off
    for (let top = 0; top <= 1000 * height - 500; top += 11) {
      const [start, end] = drawnRows(drawnFrom(top, height), fit, 1000);
      expect(start * height).toBeLessThanOrEqual(top);
      expect(end * height).toBeGreaterThanOrEqual(Math.min(1000 * height, top + 500));
      expect(end - start).toBeLessThanOrEqual(fit + 5 + 2 * SPARE);
    }
  });
  it("stay within a list that got shorter", () => {
    expect(drawnRows(900, 16, 30)).toEqual([14, 30]);
    expect(drawnRows(900, 16, 3)).toEqual([0, 3]);
  });
});

describe("appTotals", () => {
  const rs = [
    req("1", "a", { app: "Chrome", active: true, up_bps: 10, down_bps: 100, upload: 1, download: 1 }),
    req("2", "b", { app: "Chrome", active: true, down_bps: 50, upload: 1, download: 1 }),
    req("3", "c", { app: "curl", upload: 0, download: 5000, up_bps: 9, down_bps: 9 }),
    req("4", "d", { active: true, upload: 0, download: 0 }),
  ];
  it("adds up open connections, their speed and all bytes", () => {
    expect(appTotals(rs, "speed")[0]).toEqual({ app: "Chrome", active: 2, requests: 2, up: 2, down: 2, upBps: 10, downBps: 150 });
    expect(appTotals(rs, "speed").find((a) => a.app === "curl")).toMatchObject({ active: 0, upBps: 0, downBps: 0, down: 5000 });
  });
  it("sorts by speed, then open connections, or by bytes", () => {
    expect(appTotals(rs, "speed").map((a) => a.app)).toEqual(["Chrome", "", "curl"]);
    expect(appTotals(rs, "total").map((a) => a.app)).toEqual(["curl", "Chrome", ""]);
  });
});
