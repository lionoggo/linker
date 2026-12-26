import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Diagnosis } from "../api";
import { createDiagnosisStore } from "./diagnosis";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

function setup() {
  const calls: { resolve: (d: Diagnosis) => void; reject: (e: unknown) => void }[] = [];
  const store = createDiagnosisStore(() => new Promise<Diagnosis>((resolve, reject) => calls.push({ resolve, reject })), { hidden: () => false });
  const answer = (i: number, node: string) => calls[i].resolve({ verdict: "ok", node, local: { samples: 1, lost: 0, bad: false }, checked_at: new Date(Date.now()).toISOString() });
  return { store, calls, answer };
}

describe("diagnosis store", () => {
  it("runs once however many ask, and retests while watched", async () => {
    const { store, calls, answer } = setup();
    store.setLine("hk");
    const a = store.watch();
    const b = store.watch();
    store.run();
    expect(calls).toHaveLength(1);
    answer(0, "hk");
    await vi.advanceTimersByTimeAsync(90_000);
    expect(calls).toHaveLength(2);
    answer(1, "hk");
    a();
    b();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(calls).toHaveLength(2);
  });

  it("drops the old line's result and runs again after a switch", async () => {
    const { store, calls, answer } = setup();
    store.setLine("hk");
    store.watch();
    answer(0, "hk");
    await vi.advanceTimersByTimeAsync(0);
    expect(store.get().result?.node).toBe("hk");
    store.setLine("jp");
    expect(store.get().result).toBeUndefined();
    expect(calls).toHaveLength(2);
    store.setLine("sg");
    answer(1, "jp"); // late: for a line no longer in use
    await vi.advanceTimersByTimeAsync(0);
    expect(store.get().result).toBeUndefined();
    answer(2, "sg");
    await vi.advanceTimersByTimeAsync(0);
    expect(store.get().result?.node).toBe("sg");
  });

  it("does not run by itself while Linker is off", async () => {
    const { store, calls } = setup();
    store.watch();
    await vi.advanceTimersByTimeAsync(200_000);
    expect(calls).toHaveLength(0);
  });

  it("can run again after a failure", async () => {
    const { store, calls } = setup();
    store.setLine("hk");
    const first = store.run();
    calls[0].reject(new Error("no"));
    await expect(first).rejects.toThrow("no");
    expect(store.get().busy).toBe(false);
    store.run();
    expect(calls).toHaveLength(2);
  });
});
