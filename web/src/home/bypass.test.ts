import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { bypassDismissed, dismissBypass, seeSystemProxy, subscribeBypass } from "./bypass";

const saved = new Map<string, string>();
beforeEach(() => {
  saved.clear();
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => saved.get(k) ?? null,
    setItem: (k: string, v: string) => void saved.set(k, v),
    removeItem: (k: string) => void saved.delete(k),
  });
});
afterEach(() => vi.unstubAllGlobals());

describe("dismissing the system proxy warning", () => {
  it("is remembered until the system proxy is on again", () => {
    let changes = 0;
    const off = subscribeBypass(() => changes++);
    expect(bypassDismissed()).toBe(false);
    dismissBypass();
    expect(bypassDismissed()).toBe(true);
    expect(saved.get("linker.bypassDismissed")).toBe("1");
    seeSystemProxy(false);
    seeSystemProxy(undefined);
    expect(bypassDismissed()).toBe(true);
    seeSystemProxy(true);
    expect(bypassDismissed()).toBe(false);
    expect(changes).toBe(2);
    off();
  });
});
